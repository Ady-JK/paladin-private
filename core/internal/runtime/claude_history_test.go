package runtime

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/Ady-JK/paladin/core/internal/transcript"
)

func entries(lines ...string) []claude.Raw {
	out := make([]claude.Raw, len(lines))
	for i, l := range lines {
		out[i] = claude.Decode([]byte(l))
	}
	return out
}

func rowsOf(turns []transcript.Turn) []string {
	var rows []string
	for _, t := range turns {
		for _, m := range t.Messages {
			label := string(m.Role)
			if m.IsCompaction() {
				label = "compaction"
			}
			rows = append(rows, label+":"+strings.SplitN(m.Content, "\n", 2)[0])
		}
	}
	return rows
}

// What the CLI writes for /model, /goal and /compact typed in its own prompt.
func TestClaudeHistoryShowsOnlyWhatTheUserWrote(t *testing.T) {
	turns := claudeTurns(entries(
		`{"type":"user","uuid":"u1","message":{"content":"fix the bug"}}`,
		`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"text","text":"done"}]}}`,
		// /compact: boundary and summary come first, then the command and its output.
		`{"type":"system","subtype":"compact_boundary","uuid":"b1","compactMetadata":{"trigger":"manual","preTokens":5000,"postTokens":500}}`,
		`{"type":"user","uuid":"s1","isCompactSummary":true,"isVisibleInTranscriptOnly":true,"message":{"content":"This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. The bug"}}`,
		`{"type":"user","uuid":"c0","isMeta":true,"message":{"content":"<local-command-caveat>The command below was run directly</local-command-caveat>"}}`,
		`{"type":"user","uuid":"c1","message":{"content":"<command-name>/compact</command-name>\n<command-message>compact</command-message>\n<command-args></command-args>"}}`,
		`{"type":"user","uuid":"c2","message":{"content":"<local-command-stdout>Compacted </local-command-stdout>"}}`,
		// /model and /goal: not messages the user wrote.
		`{"type":"user","uuid":"m0","isMeta":true,"message":{"content":"<local-command-caveat>The command below was run directly</local-command-caveat>"}}`,
		`{"type":"user","uuid":"m1","message":{"content":"<command-name>/model</command-name>\n<command-message>model</command-message>\n<command-args>claude-sonnet-5-5</command-args>"}}`,
		`{"type":"user","uuid":"m2","message":{"content":"<local-command-stdout>Set model to claude-sonnet-5-5</local-command-stdout>"}}`,
		`{"type":"system","subtype":"local_command","uuid":"g1","content":"<local-command-stdout>Goal set: x</local-command-stdout>"}`,
		`{"type":"user","uuid":"u2","message":{"content":"next question"}}`,
		`{"type":"assistant","uuid":"a2","message":{"id":"m2","content":[{"type":"text","text":"answer"}]}}`,
	))
	want := "user:fix the bug|assistant:done|user:/compact|compaction:**Summary**|user:next question|assistant:answer"
	if got := strings.Join(rowsOf(turns), "|"); got != want {
		t.Fatalf("rows\n got %s\nwant %s", got, want)
	}
	compaction := turns[1].Messages[1]
	if compaction.Compaction.Reason != "manual" || compaction.Compaction.TokensBefore != 5000 || !strings.Contains(compaction.Content, "1. The bug") || strings.Contains(compaction.Content, "This session is being continued") {
		t.Fatalf("compaction row %+v", compaction)
	}
}

// An automatic compaction happens inside a turn: its divider sits where it
// happened, with the text before it above and after it below, in the same turn.
func TestClaudeAutoCompactionStaysInsideItsTurn(t *testing.T) {
	turns := claudeTurns(entries(
		`{"type":"user","uuid":"u1","message":{"content":"big task"}}`,
		`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"text","text":"part one"}]}}`,
		`{"type":"system","subtype":"compact_boundary","uuid":"b1","compactMetadata":{"trigger":"auto","preTokens":800000}}`,
		`{"type":"user","uuid":"s1","isCompactSummary":true,"message":{"content":"This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Big task"}}`,
		`{"type":"assistant","uuid":"a2","message":{"id":"m2","content":[{"type":"text","text":"part two"}]}}`,
	))
	if len(turns) != 1 {
		t.Fatalf("a compaction split the turn into %d", len(turns))
	}
	if got, want := strings.Join(rowsOf(turns), "|"), "user:big task|assistant:part one|compaction:**Summary**|assistant:part two"; got != want {
		t.Fatalf("rows\n got %s\nwant %s", got, want)
	}
}

// A session whose history was imported before compactions were followed has a
// current checkpoint and a short history. The next sync must redo it, keep the
// turns' change snapshots on their own turns, and show the whole conversation.
func TestClaudeSyncRestoresHistoryCutByACompactionAndKeepsSnapshots(t *testing.T) {
	rt, sess, file := linkedClaudeSyncFixture(t)
	cwd := sess.Meta.Cwd
	data := `{"type":"user","uuid":"u1","parentUuid":null,"cwd":"` + cwd + `","message":{"content":"first question"}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"id":"m1","model":"claude-haiku-5-5","content":[{"type":"text","text":"first answer"}]}}
{"type":"system","subtype":"compact_boundary","uuid":"b1","parentUuid":null,"logicalParentUuid":"a1","compactMetadata":{"trigger":"auto","preTokens":900}}
{"type":"user","uuid":"s1","parentUuid":"b1","isCompactSummary":true,"message":{"content":"This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. First"}}
{"type":"user","uuid":"c1","parentUuid":"s1","message":{"content":"<command-name>/model</command-name><command-args>x</command-args>"}}
{"type":"user","uuid":"c2","parentUuid":"c1","message":{"content":"<local-command-stdout>Set model</local-command-stdout>"}}
{"type":"user","uuid":"u2","parentUuid":"c2","message":{"content":"second question"}}
{"type":"assistant","uuid":"a2","parentUuid":"u2","message":{"id":"m2","model":"claude-haiku-5-5","content":[{"type":"text","text":"second answer"}]}}
`
	if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	// What an older build stored: the history cut at the compaction, one snapshot
	// on its only user row, and a checkpoint that says nothing is left to sync.
	old := transcript.UserMessage("second question")
	old.HarnessTurn = "u2"
	if err := sess.ReplaceTurns([]transcript.Turn{{Messages: []transcript.Message{old, {Role: transcript.RoleAssistant, Content: "second answer"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := writeTurnSnapshots(sess.Dir, []TurnSnapshot{{Turn: 0, Tree: "tree-second", After: "tree-second-end", At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if changed, err := rt.SyncSession(sess.Meta.SessionID, cwd); err != nil || !changed {
		t.Fatalf("sync = %v, %v", changed, err)
	}
	turns, err := sess.HistoryTurns()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(rowsOf(turns), "|"), "user:first question|assistant:first answer|compaction:**Summary**|user:second question|assistant:second answer"; got != want {
		t.Fatalf("history\n got %s\nwant %s", got, want)
	}
	// "second question" moved from row 0 to row 3, and its snapshot with it.
	snaps, err := readTurnSnapshots(sess.Dir)
	if err != nil || len(snaps) != 1 || snaps[0].Tree != "tree-second" || snaps[0].Turn != 3 {
		t.Fatalf("snapshots %+v err=%v", snaps, err)
	}
}
