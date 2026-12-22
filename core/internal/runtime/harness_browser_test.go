package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ady-JK/paladin/core/internal/agent"
	"github.com/Ady-JK/paladin/core/internal/browserbridge"
	"github.com/Ady-JK/paladin/core/internal/codex"
	"github.com/Ady-JK/paladin/core/internal/session"
	"github.com/Ady-JK/paladin/core/internal/tools"
	"github.com/Ady-JK/paladin/core/internal/transcript"
)

// onePixelPNG is a valid PNG, as the desktop browser returns for a screenshot.
const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// fakeDesktopBrowser answers the core's browser requests the way the desktop
// app does, and records them.
type fakeDesktopBrowser struct {
	mu   sync.Mutex
	reqs []tools.BrowserRequest
}

func (f *fakeDesktopBrowser) attach(rt *AgentRuntime) {
	rt.SetBrowserSink(func(req tools.BrowserRequest) {
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()
		reply := tools.BrowserReply{ID: req.ID, OK: true, Result: json.RawMessage(`{"url":"http://127.0.0.1:9/","title":"Fixture"}`)}
		if req.Action == "screenshot" {
			reply.ImageBase64 = onePixelPNG
		}
		go rt.BrowserReply(reply)
	})
}

func (f *fakeDesktopBrowser) requests() []tools.BrowserRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tools.BrowserRequest(nil), f.reqs...)
}

// browserCard is the last browser card a turn showed.
func browserCard(evs []TurnEvent) *agent.ToolActivity {
	var card *agent.ToolActivity
	for _, ev := range evs {
		if ev.Tool != nil && ev.Tool.Name == "browser" {
			card = ev.Tool
		}
	}
	return card
}

// browserRow is the stored browser tool row of a session.
func browserRow(t *testing.T, rt *AgentRuntime, id, cwd string) session.HistoryMessage {
	t.Helper()
	hist, err := rt.SessionHistory(id, cwd)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range hist {
		if m.Role == "tool" && m.Name != nil && *m.Name == "browser" {
			return m
		}
	}
	t.Fatalf("no browser row in %+v", hist)
	return session.HistoryMessage{}
}

// Claude Code reaches Paladin's agent browser through the in-process MCP
// server Paladin registers in initialize: the CLI lists the tool, Paladin's
// hook decides the call, and the call drives this session's browser.
func TestClaudeDrivesPaladinBrowser(t *testing.T) {
	rt, log := claudeRuntime(t)
	browser := &fakeDesktopBrowser{}
	browser.attach(rt)
	id, cwd := openClaude(t, rt)
	final := awaitTurn(t, submitClaude(t, rt, id, cwd, "browser-test", "full-access"))
	if final.Error != "" || !strings.HasPrefix(final.Reply, "listed=true image=true error=false text=") {
		t.Fatalf("final=%+v", final)
	}
	reqs := browser.requests()
	if len(reqs) != 1 || reqs[0].SessionID != id || reqs[0].Action != "screenshot" {
		t.Fatalf("browser requests %+v", reqs)
	}
	card := browserCard(log.all())
	if card == nil || card.Status != session.ToolOK || !strings.Contains(card.Result, `"mime_type":"image/png"`) {
		t.Fatalf("browser card %+v", card)
	}
	if !json.Valid([]byte(card.Result)) || strings.Contains(card.Result, `"output"`) {
		t.Fatalf("the card should keep the browser's own result, got %s", card.Result)
	}
	row := browserRow(t, rt, id, cwd)
	if row.Image == nil || row.Image.MIMEType != "image/png" {
		t.Fatalf("the browser row should carry its screenshot: %+v", row)
	}
}

// Codex reaches it through a dynamic tool registered on thread/start; the call
// returns the browser's text and the screenshot as an image item.
func TestCodexDrivesPaladinBrowser(t *testing.T) {
	rt, log, fake := codexRuntime(t, "browser")
	browser := &fakeDesktopBrowser{}
	browser.attach(rt)
	id, cwd := openCodex(t, rt)
	final := awaitTurn(t, submitCodex(t, rt, id, cwd, "look at the page"))
	if final.Error != "" || !strings.HasPrefix(final.Reply, "browsed {") {
		t.Fatalf("final=%+v\n%s", final, fakeLog(t, fake))
	}
	logged := fakeLog(t, fake)
	if !strings.Contains(logged, "dynamicTools=function:paladin_browser:object") || !strings.Contains(logged, "browser success=true items=inputText,inputImage") {
		t.Fatalf("fake codex log:\n%s", logged)
	}
	reqs := browser.requests()
	if len(reqs) != 1 || reqs[0].SessionID != id || reqs[0].Action != "screenshot" {
		t.Fatalf("browser requests %+v", reqs)
	}
	card := browserCard(log.all())
	if card == nil || card.Status != session.ToolOK || !strings.Contains(card.Result, `"mime_type":"image/png"`) {
		t.Fatalf("browser card %+v", card)
	}
	row := browserRow(t, rt, id, cwd)
	if row.Image == nil || row.Image.MIMEType != "image/png" {
		t.Fatalf("the browser row should carry its screenshot: %+v", row)
	}
}

// The browser follows the session's rules for Codex as for Paladin's agent:
// a session that switched the tool off gets a refusal, and the desktop
// browser is never asked.
func TestCodexBrowserHonoursTheToolSwitch(t *testing.T) {
	rt, _, fake := codexRuntime(t, "browser")
	browser := &fakeDesktopBrowser{}
	browser.attach(rt)
	id, cwd := openCodex(t, rt)
	off := false
	if _, err := rt.ToolsSet("session", cwd, id, []string{"browser"}, &off); err != nil {
		t.Fatal(err)
	}
	final := awaitTurn(t, submitCodex(t, rt, id, cwd, "look at the page"))
	if final.Error != "" || !strings.Contains(final.Reply, "switched the browser tool off") {
		t.Fatalf("final=%+v\n%s", final, fakeLog(t, fake))
	}
	if !strings.Contains(fakeLog(t, fake), "browser success=false items=inputText") {
		t.Fatalf("fake codex log:\n%s", fakeLog(t, fake))
	}
	if reqs := browser.requests(); len(reqs) != 0 {
		t.Fatalf("a switched-off browser was driven: %+v", reqs)
	}
}

// With the real Codex, every kind of thread ends up with Paladin's browser: a
// new thread records its dynamic tool; a fork and a thread from before the
// browser keep their thread through Paladin's MCP server where Codex runs it,
// and otherwise (an organisation's policy allows only approved MCP servers)
// move to a new thread that has the tool and the conversation so far.
// Opt-in; one short gpt-6-luna turn.
func TestLiveCodexBrowserReachesForksAndOldThreads(t *testing.T) {
	if os.Getenv("PALADIN_CODEX_LIVE") != "1" {
		t.Skip("opt-in: needs the installed, signed-in Codex CLI")
	}
	host := filepath.Join(t.TempDir(), "agent-host")
	if b, err := exec.Command("go", "build", "-o", host, "../../cmd/agent-host").CombinedOutput(); err != nil {
		t.Fatalf("build agent-host: %v: %s", err, b)
	}
	was := bridgeExecutable
	bridgeExecutable = func() (string, error) { return host, nil }
	t.Cleanup(func() { bridgeExecutable = was })
	rt, _ := testRuntime(t)
	rt.SetTurnSink(func(TurnEvent) {})
	t.Cleanup(func() { rt.ShutdownTurns(5 * time.Second) })
	cwd := t.TempDir()
	opened, err := rt.OpenSessionWith("", cwd, OpenOpts{Harness: HarnessCodex, Model: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	provider, model := HarnessCodex, "gpt-6-luna"
	_, done, err := rt.SubmitTurn(agent.Request{SessionID: opened.SessionID, Cwd: cwd, Message: "Reply with exactly OK. Do not use any tool.", Provider: &provider, Model: &model}, SubmitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case final := <-done:
		if final.Error != "" {
			t.Fatalf("first turn: %+v", final)
		}
	case <-time.After(3 * time.Minute):
		t.Fatal("the first turn did not finish")
	}
	source, _ := rt.transcripts.Load(cwd, opened.SessionID)
	if got := source.Meta.Harness.Tools; len(got) != 1 || got[0] != "paladin_browser" {
		t.Fatalf("a new thread should record its dynamic tool, got %v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	params := codex.ThreadParams{Cwd: cwd, Model: model, ApprovalPolicy: "never", Sandbox: "read-only", DynamicTools: rt.codexDynamicTools()}
	client, err := rt.codex.Client(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runs := rt.codexBridgeRuns(ctx, client)
	t.Logf("Codex runs Paladin's MCP server here: %v", runs)
	// hasBrowser checks a thread: the dynamic tool on record, or the MCP server.
	hasBrowser := func(what string, sess transcript.Session, th *codexThread) {
		t.Helper()
		if slices.Contains(sess.Meta.Harness.Tools, "paladin_browser") {
			if runs {
				t.Fatalf("%s moved although Codex runs the MCP server: %+v", what, sess.Meta.Harness)
			}
			return
		}
		if !runs {
			t.Fatalf("%s has no browser: %+v", what, sess.Meta.Harness)
		}
		servers, err := th.client.McpServers(ctx, th.threadID)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range servers {
			if s.Name == "paladin" {
				return
			}
		}
		t.Fatalf("%s: no paladin server in %+v", what, servers)
	}

	fork, err := rt.ForkSession(opened.SessionID, cwd)
	if err != nil {
		t.Fatal(err)
	}
	forked, _ := rt.transcripts.Load(cwd, fork.SessionID)
	th, _, err := rt.codexThreadFor(ctx, &forked, cwd, params, true)
	if err != nil {
		t.Fatal(err)
	}
	hasBrowser("the fork", forked, th)

	// The source as an old thread: no recorded tool, resumed by a new app-server.
	rt.forgetCodexThread(opened.SessionID)
	rt.codex.Close()
	if err := rt.transcripts.UpdateMeta(cwd, opened.SessionID, func(m *transcript.Meta) error { m.Harness.Tools = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	old, _ := rt.transcripts.Load(cwd, opened.SessionID)
	if th, _, err = rt.codexThreadFor(ctx, &old, cwd, params, true); err != nil {
		t.Fatal(err)
	}
	hasBrowser("the old thread", old, th)
}

// A Codex thread without the dynamic tool drives the browser through the bridge:
// the relay Codex launches speaks MCP to the core, and a call runs inside the
// session's running turn. With no turn running it is refused.
func TestCodexBridgeDrivesTheSessionsBrowser(t *testing.T) {
	rt, log, _ := codexRuntime(t, "hang")
	browser := &fakeDesktopBrowser{}
	browser.attach(rt)
	id, cwd := openCodex(t, rt)
	b, err := rt.browserBridge()
	if err != nil {
		t.Fatal(err)
	}
	relay := func(lines ...string) []string {
		t.Helper()
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		go func() { _ = browserbridge.Relay(inR, outW, b.Path(), b.Token(id)) }()
		defer inW.Close()
		read := bufio.NewReader(outR)
		var replies []string
		for _, line := range lines {
			if _, err := io.WriteString(inW, line+"\n"); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(line, `"id"`) {
				continue // a notification has no reply
			}
			reply, err := read.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			replies = append(replies, reply)
		}
		return replies
	}
	call := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"browser","arguments":{"action":"screenshot"},"_meta":{"callId":"call-9"}}}`
	if got := relay(call); !strings.Contains(got[0], "no Codex turn is running") {
		t.Fatalf("a call outside a turn: %s", got[0])
	}

	done := submitCodex(t, rt, id, cwd, "sleep")
	log.waitFor(t, "turn running", func(evs []TurnEvent) bool { return countEvents(evs, "chat/tool") >= 1 })
	got := relay(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, call)
	if !strings.Contains(got[0], `"name":"paladin"`) || !strings.Contains(got[1], `"name":"browser"`) {
		t.Fatalf("handshake %s", got)
	}
	if !strings.Contains(got[2], `"isError":false`) || !strings.Contains(got[2], `"type":"image"`) || !strings.Contains(got[2], `"id":3`) {
		t.Fatalf("call reply %s", got[2])
	}
	if reqs := browser.requests(); len(reqs) != 1 || reqs[0].SessionID != id || reqs[0].Action != "screenshot" {
		t.Fatalf("browser requests %+v", reqs)
	}
	if !rt.StopIn(id, cwd) {
		t.Fatal("stop found nothing to stop")
	}
	awaitTurn(t, done)
}
