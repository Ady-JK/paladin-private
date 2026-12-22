package runtime

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/Ady-JK/paladin/core/internal/codex"
	"github.com/Ady-JK/paladin/core/internal/transcript"
)

// newCodexThread starts the thread of a session that has none yet. A fork goes
// first to Codex's own fork, which keeps everything the model saw (tool outputs
// and reasoning too), when Codex runs Paladin's MCP server to give it the
// browser. Otherwise, as for a session whose thread an undo let go, the session
// gets a new thread with Paladin's tools and the conversation so far as earlier
// messages (seedCodexThread).
//
// hosted names the dynamic tools the thread has; seeded is how many of the
// session's turns came before it. fresh is a thread that still needs telling
// what was said (the first message carries it).
func (r *AgentRuntime) newCodexThread(ctx context.Context, client *codex.Client, sess *transcript.Session, params codex.ThreadParams) (threadID string, hosted []string, seeded int, fresh bool, err error) {
	if fork := forkSource(sess); fork != nil && r.browser != nil && r.codexBridgeRuns(ctx, client) {
		forked := params
		forked.DynamicTools, forked.Config = nil, r.codexBridgeConfig(sess.Meta.SessionID)
		id, ferr := client.ForkThread(ctx, fork.ThreadID, fork.LastTurn, forked)
		if ferr == nil {
			// Codex's fork lists the source's turns itself, under their ids.
			return id, nil, 0, false, nil
		}
		log.Printf("codex: forking %s for %s: %v; starting a new thread instead", fork.ThreadID, sess.Meta.SessionID, ferr)
	} else if fork != nil && r.browser == nil {
		// No browser to give it: Codex's own fork loses nothing.
		if id, ferr := client.ForkThread(ctx, fork.ThreadID, fork.LastTurn, params); ferr == nil {
			return id, nil, 0, false, nil
		}
	}
	return r.seedCodexThread(ctx, client, sess, params)
}

// seedCodexThread starts a thread with Paladin's tools, the agent browser among
// them, and gives it the session's conversation so far as earlier messages. It
// is the way to the browser for a session whose thread cannot have it: a fork
// or a thread from before Paladin offered it, where Codex will not run
// Paladin's MCP server. The model gets what was said, not the raw tool outputs
// or reasoning. When Codex will not take the messages, the first message of the
// turn carries the conversation instead (fresh).
func (r *AgentRuntime) seedCodexThread(ctx context.Context, client *codex.Client, sess *transcript.Session, params codex.ThreadParams) (threadID string, hosted []string, seeded int, fresh bool, err error) {
	history, err := sess.History()
	if err != nil {
		return "", nil, 0, false, err
	}
	turns, err := sess.HistoryTurns()
	if err != nil {
		return "", nil, 0, false, err
	}
	if threadID, err = client.StartThread(ctx, params); err != nil {
		return "", nil, 0, false, err
	}
	hosted, seeded = dynamicToolNames(params.DynamicTools), len(turns)
	items := codexSeedItems(history)
	if len(items) == 0 {
		return threadID, hosted, seeded, true, nil
	}
	if ierr := client.InjectItems(ctx, threadID, items); ierr != nil {
		log.Printf("codex: %v; the first message carries the conversation instead", ierr)
		return threadID, hosted, seeded, true, nil
	}
	return threadID, hosted, seeded, false, nil
}

// codexSeedItems is the conversation so far as Responses API messages for a
// new thread: what the user and Codex said. Tool calls, their outputs and the
// reasoning stay out; a long conversation keeps its newest part.
func codexSeedItems(history []transcript.Message) []map[string]any {
	type said struct{ role, text string }
	var all []said
	for _, m := range history {
		if m.IsCompaction() || strings.TrimSpace(m.Content) == "" {
			continue
		}
		switch m.Role {
		case transcript.RoleUser, transcript.RoleAssistant:
			all = append(all, said{string(m.Role), m.Content})
		}
	}
	if len(all) == 0 {
		return nil
	}
	start, size := len(all), 0
	for start > 0 && size+len(all[start-1].text) <= codexPriorContextMax {
		start--
		size += len(all[start].text)
	}
	kept := all[start:]
	if len(kept) == 0 {
		// The newest message alone is over the limit: keep its end.
		last := all[len(all)-1]
		kept = []said{{last.role, "…" + last.text[len(last.text)-codexPriorContextMax:]}}
		start = len(all) - 1
	}
	note := "The messages below are this conversation so far, carried over when it moved to a new Codex thread. Tool calls, their outputs and earlier reasoning are not included; look again if you need them."
	if start > 0 {
		note += fmt.Sprintf(" The %d oldest messages were left out for length.", start)
	}
	items := []map[string]any{codexMessage("user", note)}
	for _, s := range kept {
		items = append(items, codexMessage(s.role, s.text))
	}
	return items
}

// codexMessage is one Responses API message item.
func codexMessage(role, text string) map[string]any {
	kind := "input_text"
	if role == "assistant" {
		kind = "output_text"
	}
	return map[string]any{"type": "message", "role": role, "content": []map[string]any{{"type": kind, "text": text}}}
}
