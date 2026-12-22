package claudeadapter

import (
	"strings"
	"testing"

	"github.com/Ady-JK/paladin/core/internal/claude"
)

func frame(s string) claude.Raw { return claude.Decode([]byte(s)) }
func TestStreamingReconcilesCompleteMessages(t *testing.T) {
	p := NewProjection()
	p.Apply(frame(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1"}}}`))
	p.Apply(frame(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello "}}}`))
	p.Apply(frame(`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"text","text":"hello world"}]}}`))
	p.Apply(frame(`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"text","text":"hello world"}]}}`))
	p.Flush(nil)
	if p.Reply.String() != "hello world" || len(p.Records) != 1 {
		t.Fatalf("duplicate reply=%q rows=%d", p.Reply.String(), len(p.Records))
	}
}
func TestThinkingToolsAndSnapshots(t *testing.T) {
	p := NewProjection()
	p.Apply(frame(`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"thinking","thinking":"consider this"},{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/tmp/a","old_string":"old","new_string":"new"}}]}}`))
	snap := p.Snapshot()
	if len(snap) != 1 || snap[0].Reasoning != "consider this" || snap[0].ToolCalls == nil {
		t.Fatalf("incomplete crash snapshot %v", snap)
	}
	chunks := p.Apply(frame(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"edited"}]}}`))
	if len(chunks) != 1 || chunks[0].Tool == nil || chunks[0].Tool.Name != "edit" {
		t.Fatalf("tool not mapped: %v", chunks)
	}
	if len(p.Records) != 2 || len(p.Tools) != 0 {
		t.Fatalf("tool rows=%d pending=%d", len(p.Records), len(p.Tools))
	}
}
func TestAssistantBlocksShareAnAPIMessageID(t *testing.T) {
	p := NewProjection()
	p.Apply(frame(`{"type":"assistant","uuid":"thinking","apiBlockIndex":0,"message":{"id":"m","content":[{"type":"thinking","thinking":"consider"}]}}`))
	p.Apply(frame(`{"type":"assistant","uuid":"answer","apiBlockIndex":1,"message":{"id":"m","content":[{"type":"text","text":"answer"}]}}`))
	p.Flush(nil)
	if p.Reply.String() != "answer" || len(p.Records) != 1 || p.Records[0].Reasoning != "consider" {
		t.Fatalf("blocks lost: %#v", p.Records)
	}
}

func TestChildTextDoesNotMixIntoAnswer(t *testing.T) {
	p := NewProjection()
	p.Apply(frame(`{"type":"assistant","parent_tool_use_id":"child","message":{"id":"child1","content":[{"type":"text","text":"child answer"},{"type":"tool_use","id":"t","name":"Read","input":{"file_path":"/tmp/a"}}]}}`))
	if p.Reply.Len() != 0 || p.Tools["t"].Name != "read" {
		t.Fatal("child text contaminated parent or lost tool")
	}
}
func TestToolMappings(t *testing.T) {
	for _, tc := range []struct{ native, card string }{{"Read", "read"}, {"Write", "write"}, {"Edit", "edit"}, {"Bash", "shell"}, {"AskUserQuestion", "ask"}, {"mcp__test__read", "mcp__test__read"}} {
		card := Tool("id", tc.native, frame(`{"file_path":"/tmp/a","command":"echo ok"}`))
		if card.Name != tc.card || !strings.HasPrefix(card.Args, "{") {
			t.Fatalf("%s => %#v", tc.native, card)
		}
	}
}

// A background task is drawn as its own claude_task card, so its lifecycle
// events must not also repeat the task's command as a notice row.
func TestTaskEventsAddNoNoticeRows(t *testing.T) {
	p := NewProjection()
	for _, raw := range []string{
		`{"type":"system","subtype":"task_started","task_id":"t","description":"npm test --silent","task_type":"local_bash"}`,
		`{"type":"system","subtype":"task_progress","task_id":"t","description":"npm test --silent"}`,
		`{"type":"system","subtype":"task_updated","task_id":"t","description":"npm test --silent","patch":{"status":"completed"}}`,
		`{"type":"system","subtype":"task_notification","task_id":"t","summary":"npm test --silent finished"}`,
	} {
		if chunks := p.Apply(frame(raw)); len(chunks) != 0 {
			t.Fatalf("%s produced %d chunks, want none", raw, len(chunks))
		}
	}
	chunks := p.Apply(frame(`{"type":"system","subtype":"permission_denied","description":"Bash was denied"}`))
	if len(chunks) != 1 || chunks[0].Notice == nil {
		t.Fatalf("a denied permission must still surface: %v", chunks)
	}
}

// A /goal Stop hook makes the CLI re-prompt the model inside one turn. Each round
// is its own API message, and their text must not run together.
func TestStreamedRoundsAreSeparated(t *testing.T) {
	p := NewProjection()
	for _, id := range []string{"m1", "m2"} {
		p.Apply(frame(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"` + id + `"}}}`))
		p.Apply(frame(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Still waiting."}}}`))
		p.Apply(frame(`{"type":"assistant","uuid":"u-` + id + `","message":{"id":"` + id + `","content":[{"type":"text","text":"Still waiting."}]}}`))
	}
	if got := p.Reply.String(); got != "Still waiting.\n\nStill waiting." {
		t.Fatalf("rounds ran together: %q", got)
	}
}

func TestIdleRoundsCountMessagesWithoutToolCalls(t *testing.T) {
	p := NewProjection()
	start := func(id string) {
		p.Apply(frame(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"` + id + `"}}}`))
	}
	start("m1")
	if p.IdleRounds() != 0 {
		t.Fatalf("first message counted: %d", p.IdleRounds())
	}
	start("m2")
	start("m3")
	if p.IdleRounds() != 2 {
		t.Fatalf("two text-only rounds should count 2, got %d", p.IdleRounds())
	}
	// A round that works resets the count when the next one starts.
	p.Apply(frame(`{"type":"assistant","uuid":"a3","message":{"id":"m3","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/tmp/a"}}]}}`))
	start("m4")
	if p.IdleRounds() != 0 {
		t.Fatalf("a tool call should reset the count, got %d", p.IdleRounds())
	}
	start("m5")
	p.ResetIdle()
	if p.IdleRounds() != 0 {
		t.Fatalf("ResetIdle left %d", p.IdleRounds())
	}
}

func TestChildMessagesDoNotCountAsRounds(t *testing.T) {
	p := NewProjection()
	p.Apply(frame(`{"type":"assistant","parent_tool_use_id":"c","uuid":"c1","message":{"id":"x1","content":[{"type":"text","text":"a"}]}}`))
	p.Apply(frame(`{"type":"assistant","parent_tool_use_id":"c","uuid":"c2","message":{"id":"x2","content":[{"type":"text","text":"b"}]}}`))
	p.Apply(frame(`{"type":"assistant","parent_tool_use_id":"c","uuid":"c3","message":{"id":"x3","content":[{"type":"text","text":"c"}]}}`))
	if p.IdleRounds() != 0 {
		t.Fatalf("subagent messages counted: %d", p.IdleRounds())
	}
}

// Paladin's browser, which the core hosts for Claude Code as an MCP tool, is
// the browser card. Its card keeps the browser's own JSON even though the CLI
// adds a note of its own after the screenshot.
func TestBrowserToolKeepsTheBrowserResult(t *testing.T) {
	p := NewProjection()
	p.Apply(frame(`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"tool_use","id":"b1","name":"mcp__paladin__browser","input":{"action":"screenshot"}}]}}`))
	chunks := p.Apply(frame(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b1","content":[` +
		`{"type":"text","text":"{\"mime_type\":\"image/png\",\"path\":\"/s/browser/screenshots/shot.png\",\"result\":{}}"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},` +
		`{"type":"text","text":"[Image: source: /tmp/blob.png, original 10x10]"}]}]}}`))
	if len(chunks) != 1 || chunks[0].Tool == nil || chunks[0].Tool.Name != "browser" {
		t.Fatalf("chunks %+v", chunks)
	}
	if got := chunks[0].Tool.Result; got != `{"mime_type":"image/png","path":"/s/browser/screenshots/shot.png","result":{}}` {
		t.Fatalf("result %s", got)
	}
	if card := Tool("b2", BrowserTool, claude.Raw{}); card.Name != "browser" {
		t.Fatalf("card %+v", card)
	}
}
