package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Ady-JK/paladin/core/internal/agent"
	"github.com/Ady-JK/paladin/core/internal/atomicfile"
	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/Ady-JK/paladin/core/internal/session"
)

func TestClaudeNewTransportBillsEqualNativeTotals(t *testing.T) {
	rt, _ := claudeRuntime(t)
	id, cwd := openClaude(t, rt)
	sess, err := rt.transcripts.Load(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		run := &claudeRun{r: rt, th: &claudeThread{r: rt}, sess: sess, req: agent.Request{SessionID: id, Cwd: cwd}, ctx: context.Background(), model: "claude-haiku-5-5", tx: make(chan agent.ChatChunk, 8)}
		if err := run.persistClaudeUsage(claude.Decode([]byte(`{"total_cost_usd":0.01,"usage":{"input_tokens":1,"output_tokens":1}}`))); err != nil {
			t.Fatal(err)
		}
	}
	ledger, err := session.ReadLedger(sess.UsagePath())
	if err != nil || ledger.SpendUsd() < 0.0199 || ledger.SpendUsd() > 0.0201 {
		t.Fatalf("restart spend=%v err=%v", ledger.SpendUsd(), err)
	}
}

// The CLI restores a resumed conversation's cost, so a restarted host must
// treat its first total as history plus what is new, not as all new.
func TestClaudeRestartedHostBillsOnlyWhatIsNew(t *testing.T) {
	rt, _ := claudeRuntime(t)
	id, cwd := openClaude(t, rt)
	sess, err := rt.transcripts.Load(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	result := func(total float64) claude.Raw {
		return claude.Decode([]byte(fmt.Sprintf(`{"total_cost_usd":%v,"modelUsage":{"claude-haiku-5-5":{"costUSD":%v}},"usage":{"input_tokens":1,"output_tokens":1}}`, total, total)))
	}
	persist := func(th *claudeThread, total float64) {
		t.Helper()
		run := &claudeRun{r: rt, th: th, sess: sess, req: agent.Request{SessionID: id, Cwd: cwd}, ctx: context.Background(), model: "claude-haiku-5-5", tx: make(chan agent.ChatChunk, 8)}
		if err := run.persistClaudeUsage(result(total)); err != nil {
			t.Fatal(err)
		}
	}
	persist(&claudeThread{r: rt, threadID: "thread-1"}, 10)
	// Host restarts: the next process reports 10.5, of which 0.5 is new.
	cp, ok := readClaudeCost(sess.Dir, "thread-1")
	if !ok || cp.Cost != 10 {
		t.Fatalf("checkpoint %+v ok=%v", cp, ok)
	}
	persist(&claudeThread{r: rt, threadID: "thread-1", cost: cp.Cost, costModels: cp.Models}, 10.5)
	ledger, err := session.ReadLedger(sess.UsagePath())
	if err != nil || ledger.SpendUsd() < 10.49 || ledger.SpendUsd() > 10.51 {
		t.Fatalf("spend=%v err=%v, want 10.5", ledger.SpendUsd(), err)
	}
	// Another conversation's figures are not this one's baseline.
	if _, ok := readClaudeCost(sess.Dir, "thread-2"); ok {
		t.Fatal("a checkpoint was taken for a different conversation")
	}
}

func TestClaudeOutputTokensAreTheFinalCountNotTheFirstBlocks(t *testing.T) {
	rt, _ := claudeRuntime(t)
	id, cwd := openClaude(t, rt)
	sess, err := rt.transcripts.Load(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	run := &claudeRun{r: rt, th: &claudeThread{r: rt, threadID: "t"}, sess: sess, req: agent.Request{SessionID: id, Cwd: cwd}, ctx: context.Background(), model: "claude-haiku-5-5", tx: make(chan agent.ChatChunk, 8)}
	for _, frame := range []string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","model":"claude-haiku-5-5","usage":{"input_tokens":5,"output_tokens":1}}}}`,
		`{"type":"assistant","message":{"id":"m1","model":"claude-haiku-5-5","usage":{"input_tokens":5,"output_tokens":9},"content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"stream_event","event":{"type":"message_delta","usage":{"output_tokens":800}}}`,
		// A subagent's stream, interleaved, keeps its own count.
		`{"type":"stream_event","parent_tool_use_id":"c","event":{"type":"message_start","message":{"id":"m2","model":"claude-haiku-5-5","usage":{"input_tokens":3,"output_tokens":1}}}}`,
		`{"type":"stream_event","event":{"type":"message_delta","usage":{"output_tokens":800}}}`,
		`{"type":"stream_event","parent_tool_use_id":"c","event":{"type":"message_delta","usage":{"output_tokens":50}}}`,
	} {
		run.noteUsage(claude.Decode([]byte(frame)))
	}
	if err := run.persistClaudeUsage(claude.Decode([]byte(`{"total_cost_usd":0.01,"usage":{"input_tokens":1,"output_tokens":1}}`))); err != nil {
		t.Fatal(err)
	}
	ledger, err := session.ReadLedger(sess.UsagePath())
	if err != nil || ledger.Calls != 2 || ledger.CompletionTokens != 850 {
		t.Fatalf("calls=%d completion=%d err=%v, want 2 calls and 850 output tokens", ledger.Calls, ledger.CompletionTokens, err)
	}
}

// Resuming a conversation reads its saved running cost and repairs a ledger
// that billed the history again on earlier restarts.
func TestClaudeResumeRepairsRepeatedHistoryInTheLedger(t *testing.T) {
	rt, _ := claudeRuntime(t)
	id, cwd := openClaude(t, rt)
	if final := awaitTurn(t, submitClaude(t, rt, id, cwd, "hello", "full-access")); final.Error != "" {
		t.Fatalf("first turn %+v", final)
	}
	sess, err := rt.transcripts.Load(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	thread := sess.Meta.Harness.ThreadID
	// Earlier restarts re-added the same 2.00 five times.
	for range 5 {
		session.RecordCall(sess.UsagePath(), id, "claude-haiku-5-5", session.Counters{PromptTokens: 1, ListCost: 2, HasCost: true, CostEstimated: true})
	}
	cp := []byte(fmt.Sprintf(`{"threadId":%q,"cost":2,"models":{"claude-haiku-5-5":2}}`, thread))
	if err := atomicfile.Write(filepath.Join(sess.Dir, claudeCostFile), cp); err != nil {
		t.Fatal(err)
	}
	rt.forgetClaudeThread(id)
	if final := awaitTurn(t, submitClaude(t, rt, id, cwd, "again", "full-access")); final.Error != "" {
		t.Fatalf("resumed turn %+v", final)
	}
	ledger, err := session.ReadLedger(sess.UsagePath())
	if err != nil || ledger.SpendUsd() < 1.99 || ledger.SpendUsd() > 2.1 {
		t.Fatalf("spend=%v err=%v, want about 2", ledger.SpendUsd(), err)
	}
}

// Showing a session is enough to repair its spend: a user who opens an old
// session after updating must not read the inflated figure until they type.
func TestClaudeUsageViewRepairsRepeatedHistory(t *testing.T) {
	rt, _ := claudeRuntime(t)
	id, cwd := openClaude(t, rt)
	if final := awaitTurn(t, submitClaude(t, rt, id, cwd, "hello", "full-access")); final.Error != "" {
		t.Fatalf("turn %+v", final)
	}
	sess, err := rt.transcripts.Load(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		session.RecordCall(sess.UsagePath(), id, "claude-haiku-5-5", session.Counters{PromptTokens: 1, ListCost: 2, HasCost: true, CostEstimated: true})
	}
	cp := []byte(fmt.Sprintf(`{"threadId":%q,"cost":2,"models":{"claude-haiku-5-5":2}}`, sess.Meta.Harness.ThreadID))
	if err := atomicfile.Write(filepath.Join(sess.Dir, claudeCostFile), cp); err != nil {
		t.Fatal(err)
	}
	view, err := rt.SessionUsage(id, cwd)
	if err != nil || view.SpendUsd() < 1.99 || view.SpendUsd() > 2.1 {
		t.Fatalf("spend=%v err=%v, want about 2", view.SpendUsd(), err)
	}
}
