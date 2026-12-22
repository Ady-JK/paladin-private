// Local history projection and reconciliation for linked Claude sessions.

package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ady-JK/paladin/core/internal/atomicfile"
	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/Ady-JK/paladin/core/internal/harness/claudeadapter"
	"github.com/Ady-JK/paladin/core/internal/transcript"
)

// claudeProjectionVersion changes whenever claudeTurns would write different
// rows for the same Claude transcript, so sessions already synced are redone.
const claudeProjectionVersion = "5"

// claudeTurns projects Claude Code's own transcript into Paladin's turns.
//
// Some entries are not messages the user wrote and must not become user rows: a
// compaction's summary, which is shown as the body of the divider the boundary
// draws; the output of local commands (/model, /goal, …) and their caveats; the
// command lines themselves; and prompts Claude Code injected, such as a
// background task's notification or an "interrupted" marker. /compact is the
// exception, kept as the user row that started the compaction, placed before its
// divider.
func claudeTurns(entries []claude.Raw) []transcript.Turn {
	out := []transcript.Turn{}
	p := claudeadapter.NewProjection()
	var user *transcript.Message
	// held is a compaction that is not placed yet: what follows decides whether it
	// belongs after a /compact row or inside the turn that was running.
	var held *transcript.Message
	flush := func() {
		p.Flush(nil)
		rows := append([]transcript.Message{}, p.Records...)
		if user != nil {
			rows = append([]transcript.Message{*user}, rows...)
		}
		if len(rows) > 0 {
			out = append(out, transcript.Turn{Messages: rows})
		}
		p = claudeadapter.NewProjection()
		user = nil
	}
	place := func() {
		if held != nil {
			p.Flush(nil)
			p.Records = append(p.Records, *held)
			held = nil
		}
	}
	for _, raw := range entries {
		switch {
		case raw.Str("type") == "system" && raw.Str("subtype") == "compact_boundary":
			place()
			row := claudeadapter.Compaction(raw)
			held = &row
		case claudeadapter.IsCompactSummary(raw):
			if held == nil {
				held = &transcript.Message{Role: transcript.RoleSystem, Content: "Context compacted", Compaction: &transcript.Compaction{Reason: "auto"}, CreatedAt: time.Now().UTC()}
			}
			if summary := claudeadapter.CompactSummary(claude.UserText(raw.Obj("message"))); summary != "" {
				held.Content = summary
			}
		case claude.IsLocalOutput(raw), claude.IsInjectedPrompt(raw):
		case raw.Str("type") == "user" && raw.Bool("isMeta"):
			p.Apply(raw)
		default:
			if name, args, ok := claude.LocalCommand(raw); ok {
				if name != "/compact" {
					continue
				}
				flush()
				text := strings.TrimSpace(name + " " + args)
				rec := transcript.UserMessage(text)
				rec.HarnessTurn = raw.Str("uuid")
				stampTime(&rec, raw)
				user = &rec
				place()
				continue
			}
			place()
			if raw.Str("type") == "user" && claude.UserText(raw.Obj("message")) != "" {
				flush()
				rec := transcript.UserMessage(claude.UserText(raw.Obj("message")))
				rec.HarnessTurn = raw.Str("uuid")
				stampTime(&rec, raw)
				user = &rec
			} else {
				p.Apply(raw)
			}
		}
	}
	place()
	flush()
	return out
}

// stampTime gives a row the time Claude Code logged it, not the time of the sync.
func stampTime(m *transcript.Message, raw claude.Raw) {
	if at, err := time.Parse(time.RFC3339Nano, raw.Str("timestamp")); err == nil {
		m.CreatedAt = at
	}
}

func (r *AgentRuntime) syncClaudeSession(id, cwd string) (bool, error) {
	sess, err := r.transcripts.Load(cwd, id)
	if err != nil {
		return false, err
	}
	h := sess.Meta.Harness
	if h == nil || h.Name != HarnessClaude || h.ThreadID == "" || sess.Meta.Revert != nil {
		return false, nil
	}
	// A running CLI still owns its transcript, even between root turns.
	r.claudeMu.Lock()
	th := r.claudeThreads[id]
	r.claudeMu.Unlock()
	if th != nil {
		select {
		case <-th.client.Done():
		default:
			return false, nil
		}
	}
	before, err := sess.HistoryTurns()
	if err != nil {
		return false, err
	}
	beforeBytes, err := json.Marshal(before)
	if err != nil {
		return false, err
	}
	beforeHash := sha256.Sum256(beforeBytes)
	_, entries, err := claude.ReadSession(h.ThreadID)
	if err != nil {
		return false, err
	}
	source := claudeTurns(entries)
	if len(source) == 0 {
		return false, nil
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return false, err
	}
	// The projection is part of what the checkpoint vouches for: a session
	// synced by an older one must be projected again when it changes.
	hash := sha256.Sum256(append(data, claudeProjectionVersion...))
	checkpoint := filepath.Join(sess.Dir, "claude-sync.json")
	changed := false
	defer r.undo.lock(id)()
	err = r.hub.Gated(id, func() error {
		// Shutdown can cancel this refresh while it waits for persistence.
		if err := r.sideCtx.Err(); err != nil {
			return err
		}
		if r.hub.Running(id) {
			return nil
		}
		current, err := r.transcripts.Load(cwd, id)
		if err != nil {
			return err
		}
		if current.Meta.Harness == nil || current.Meta.Harness.ThreadID != h.ThreadID || current.Meta.Revert != nil {
			return nil
		}
		previous, err := os.ReadFile(checkpoint)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if string(previous) == string(hash[:]) {
			return nil
		}
		local, err := current.HistoryTurns()
		if err != nil {
			return err
		}
		localBytes, err := json.Marshal(local)
		if err != nil {
			return err
		}
		if sha256.Sum256(localBytes) != beforeHash {
			return nil
		}
		byID := map[string]transcript.Turn{}
		for _, t := range local {
			if key := harnessTurnID(t); key != "" {
				byID[key] = t
			}
		}
		for i := range source {
			if old, ok := byID[harnessTurnID(source[i])]; ok {
				source[i].Stats = old.Stats
				for j := range source[i].Messages {
					if source[i].Messages[j].Role == transcript.RoleUser && len(old.Messages) > 0 {
						source[i].Messages[j].Attachments = old.Messages[0].Attachments
						source[i].Messages[j].Display = old.Messages[0].Display
					}
				}
			}
		}
		if err := current.ReplaceTurns(source); err != nil {
			return err
		}
		if err := remapTurnSnapshots(current.Dir, local, source); err != nil {
			return err
		}
		changed = true
		return atomicfile.Write(checkpoint, hash[:])
	})
	return changed, err
}
