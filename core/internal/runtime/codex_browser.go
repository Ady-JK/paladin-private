package runtime

import (
	"context"
	"encoding/json"
	"log"
	"os"

	"github.com/Ady-JK/paladin/core/internal/agent"
	"github.com/Ady-JK/paladin/core/internal/browserbridge"
	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/Ady-JK/paladin/core/internal/codex"
	"github.com/Ady-JK/paladin/core/internal/harness/codexadapter"
	"github.com/Ady-JK/paladin/core/internal/permission"
)

// Codex gets Paladin's agent browser one of three ways. A thread Paladin starts
// gets a dynamic tool (paladin_browser), which Codex keeps with the thread.
// Codex takes dynamic tools only when a thread starts, so a thread that has
// none (started before Paladin offered the browser, in another client, or a
// fork) is first given an MCP server: Codex launches `agent-host mcp-browser`,
// which relays MCP to the core's browser bridge, and the core answers it with
// the same code as Claude Code's in-process server. That keeps the thread as it
// is. Where Codex will not run the server (an organisation's policy allows only
// approved MCP servers), the session moves to a new thread with the dynamic
// tool, given the conversation so far (codex_seed.go). Either way the core runs
// the call; Codex never talks to the desktop app.

// codexDynamicTools are the tools Paladin runs for a new Codex thread: its
// agent browser, under a name Codex does not reserve.
func (r *AgentRuntime) codexDynamicTools() []map[string]any {
	def, ok := r.browserDefinition(HarnessCodex)
	if !ok {
		return nil
	}
	return []map[string]any{{"type": "function", "name": codexadapter.BrowserTool, "description": def.Description, "inputSchema": def.Parameters}}
}

// dynamicToolNames are the names of the tools a thread was started with.
func dynamicToolNames(specs []map[string]any) []string {
	var names []string
	for _, spec := range specs {
		if name, _ := spec["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// bridgeExecutable is the program Codex launches as the relay: this agent-host.
var bridgeExecutable = os.Executable

// codexBridgeConfig is the config that gives a resumed or forked Codex thread
// Paladin's browser as the MCP server "paladin". Codex asks no approval of its
// own for it: Paladin's gate decides each call, as for the dynamic tool. It is
// nil when the bridge cannot start, and the thread runs without the browser.
func (r *AgentRuntime) codexBridgeConfig(sessionID string) map[string]any {
	if r.browser == nil {
		return nil
	}
	b, err := r.browserBridge()
	if err != nil {
		log.Printf("codex: no browser for session %s: %v", sessionID, err)
		return nil
	}
	exe, err := bridgeExecutable()
	if err != nil {
		log.Printf("codex: no browser for session %s: %v", sessionID, err)
		return nil
	}
	return map[string]any{"mcp_servers." + claudeBrowserServer: map[string]any{
		"command": exe, "args": []string{browserbridge.Command},
		"env":                         map[string]string{browserbridge.SocketEnv: b.Path(), browserbridge.TokenEnv: b.Token(sessionID)},
		"default_tools_approval_mode": "approve", "startup_timeout_sec": 20, "tool_timeout_sec": 180,
	}}
}

// codexBridgeRuns reports whether this app-server runs Paladin's MCP server
// for a thread: once per app-server, Paladin starts a thread Codex does not
// keep, with the server, and reads its state. Codex disables a server its
// managed requirements do not allow; one it starts, or will start when the
// model first needs it, runs.
func (r *AgentRuntime) codexBridgeRuns(ctx context.Context, client *codex.Client) bool {
	r.probeMu.Lock()
	defer r.probeMu.Unlock()
	if r.probedClient == client {
		return r.probedRuns
	}
	runs := r.probeCodexBridge(ctx, client)
	if ctx.Err() == nil {
		r.probedClient, r.probedRuns = client, runs
	}
	return runs
}

func (r *AgentRuntime) probeCodexBridge(ctx context.Context, client *codex.Client) bool {
	config := r.codexBridgeConfig("codex-probe")
	if config == nil {
		return false
	}
	choice, _ := client.Requirements().Choose(codex.PresetReadOnly)
	thread, err := client.StartThread(ctx, codex.ThreadParams{Cwd: os.TempDir(), ApprovalPolicy: choice.Approval, Sandbox: choice.Sandbox, Config: config, Ephemeral: true})
	if err != nil {
		log.Printf("codex: probing Paladin's MCP server: %v", err)
		return false
	}
	servers, err := client.McpServers(ctx, thread)
	if err != nil {
		log.Printf("codex: probing Paladin's MCP server: %v", err)
		return false
	}
	for _, s := range servers {
		if s.Name != claudeBrowserServer {
			continue
		}
		switch s.Status {
		case "disabled", "failed", "cancelled", "authenticationRequired":
			log.Printf("codex: Paladin's MCP server is %s here; threads without the browser tool move to new threads instead", s.Status)
			return false
		}
		return true
	}
	return false
}

// browserBridge starts the bridge on first use.
func (r *AgentRuntime) browserBridge() (*browserbridge.Bridge, error) {
	r.bridgeMu.Lock()
	defer r.bridgeMu.Unlock()
	if r.bridge != nil {
		return r.bridge, nil
	}
	b, err := browserbridge.Start(r.bridgeMessage)
	if err != nil {
		return nil, err
	}
	r.bridge = b
	return b, nil
}

func (r *AgentRuntime) closeBrowserBridge() {
	r.bridgeMu.Lock()
	b := r.bridge
	r.bridge = nil
	r.bridgeMu.Unlock()
	if b != nil {
		b.Close()
	}
}

// bridgeMessage answers one MCP message a Codex relay sent for a session.
func (r *AgentRuntime) bridgeMessage(ctx context.Context, sessionID string, line []byte) []byte {
	msg := claude.Decode(line)
	reply, call := r.browserMCP(HarnessCodex, msg)
	if call {
		args, callID := browserCallArgs(msg)
		reply = mcpResult(msg["id"], r.codexBridgeCall(ctx, sessionID, callID, args).mcp())
	}
	if reply == nil {
		return nil
	}
	out, err := json.Marshal(reply)
	if err != nil {
		return nil
	}
	return out
}

// codexBridgeCall runs a relayed call inside the session's running turn, under
// the same rules as the dynamic tool; with no turn running it is refused.
func (r *AgentRuntime) codexBridgeCall(ctx context.Context, sessionID, callID string, args json.RawMessage) browserResult {
	th := r.codexThread(sessionID)
	if th == nil {
		return browserResult{text: `{"error":"browser: no Codex turn is running for this session"}`, failed: true}
	}
	run, runCtx, done, ok := th.activeRun()
	if !ok {
		return browserResult{text: `{"error":"browser: no Codex turn is running for this session"}`, failed: true}
	}
	defer done()
	callCtx, cancel := context.WithCancel(runCtx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	return run.callBrowser(callCtx, callID, args)
}

// callBrowser runs one browser call for this turn: Paladin's gate first, with
// any approval card shown in the turn.
func (c *codexRun) callBrowser(ctx context.Context, callID string, args json.RawMessage) browserResult {
	gate := &permission.Gate{Workspace: c.workspace, SessionID: c.sessionID, Broker: c.r.broker, Plan: c.plan}
	return c.r.callBrowser(ctx, browserCall{sessionID: c.sessionID, workspace: c.workspace, dir: c.dir, callID: callID, overrides: c.toolOverrides,
		gate: gate, notify: func(a permission.Approval) { c.send(agent.ChatChunk{Approval: &a}) }}, args)
}

// dynamicTool answers Codex's call to a tool Paladin hosts. It runs in the
// turn, so stopping the turn stops it.
func (c *codexRun) dynamicTool(m codex.Inbound, p codex.Raw) error {
	if p.Str("tool") != codexadapter.BrowserTool || p.Has("namespace") {
		return c.client.Respond(m.RequestID, browserResult{text: `{"error":"Paladin has no tool ` + p.Str("tool") + `"}`, failed: true}.codex())
	}
	callID := p.Str("callId")
	if callID == "" {
		callID = string(m.RequestID)
	}
	return c.client.Respond(m.RequestID, c.callBrowser(c.ctx, callID, json.RawMessage(p.JSON("arguments"))).codex())
}
