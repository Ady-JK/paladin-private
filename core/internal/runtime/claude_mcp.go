package runtime

import (
	"context"
	"encoding/json"

	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/google/uuid"
)

// claudeMCPVersion is the MCP version Paladin's browser server answers with
// when the client's initialize names none.
const claudeMCPVersion = "2025-06-18"

// claudeMCPServers is how Claude Code is told about Paladin's in-process MCP
// server: its name, and settings that keep the browser tool in the prompt
// (never deferred behind tool search) and every call in the foreground, since
// a browser action finishes in seconds and the turn is waiting on it.
func claudeMCPServers() ([]string, map[string]any) {
	return []string{claudeBrowserServer}, map[string]any{claudeBrowserServer: map[string]any{"alwaysLoad": true, "disableAutoBackground": true}}
}

// browserMCP answers one MCP JSON-RPC message to Paladin's browser server, the
// same for Claude Code (in-process) and Codex (through the browser bridge). A
// tools/call for the browser is not answered here: call is true and the caller
// runs it in the turn that made it. reply is nil for a notification.
func (r *AgentRuntime) browserMCP(harness string, msg claude.Raw) (reply map[string]any, call bool) {
	id := msg["id"]
	method := msg.Str("method")
	if len(id) == 0 {
		return nil, false
	}
	switch method {
	case "initialize":
		version := msg.Obj("params").Str("protocolVersion")
		if version == "" {
			version = claudeMCPVersion
		}
		return mcpResult(id, map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": claudeBrowserServer, "version": "1"}}), false
	case "tools/list":
		list := []map[string]any{}
		if def, ok := r.browserDefinition(harness); ok {
			list = append(list, map[string]any{"name": "browser", "description": def.Description, "inputSchema": def.Parameters,
				"annotations": map[string]any{"title": "Paladin browser", "readOnlyHint": false, "destructiveHint": false, "openWorldHint": true},
				"_meta":       map[string]any{"anthropic/alwaysLoad": true}})
		}
		return mcpResult(id, map[string]any{"tools": list}), false
	case "tools/call":
		if name := msg.Obj("params").Str("name"); name != "browser" {
			return mcpError(id, -32602, "unknown tool "+name), false
		}
		return nil, true
	case "ping":
		return mcpResult(id, map[string]any{}), false
	default:
		return mcpError(id, -32601, "Paladin's MCP server does not support "+method), false
	}
}

// browserCallArgs reads a tools/call: the tool's arguments and the CLI's id for
// the call, when it sends one.
func browserCallArgs(msg claude.Raw) (args json.RawMessage, callID string) {
	params := msg.Obj("params")
	meta := params.Obj("_meta")
	callID = meta.Str("claudecode/toolUseId")
	if callID == "" {
		callID = meta.Str("callId") // Codex's item id for the call
	}
	if callID == "" {
		callID = uuid.NewString()
	}
	return json.RawMessage(params.JSON("arguments")), callID
}

// mcpReply answers the parts of Paladin's MCP server that need no turn: the
// handshake, the tool list, pings and notifications. ok is false for a
// tools/call, which runs inside the turn that made it.
func (th *claudeThread) mcpReply(req claude.Raw) (any, bool) {
	msg := req.Obj("message")
	if req.Str("server_name") != claudeBrowserServer {
		return map[string]any{"mcp_response": mcpError(msg["id"], -32601, "no MCP server "+req.Str("server_name")+" in Paladin")}, true
	}
	reply, call := th.r.browserMCP(HarnessClaude, msg)
	switch {
	case call:
		return nil, false
	case reply == nil:
		// A notification: the CLI expects an empty result, as for its own servers.
		return map[string]any{"mcp_response": map[string]any{"jsonrpc": "2.0", "id": 0, "result": map[string]any{}}}, true
	default:
		return map[string]any{"mcp_response": reply}, true
	}
}

// mcpCall runs the browser for a tools/call. Paladin's PreToolUse hook has
// already decided the call, the way it decides Claude's own tools.
func (c *claudeRun) mcpCall(ctx context.Context, req claude.Raw) (any, error) {
	msg := req.Obj("message")
	if name := msg.Obj("params").Str("name"); name != "browser" {
		return map[string]any{"mcp_response": mcpError(msg["id"], -32602, "unknown tool "+name)}, nil
	}
	args, callID := browserCallArgs(msg)
	var overrides map[string]bool
	if c.sess.Meta.Tools != nil {
		overrides = c.sess.Meta.Tools.Overrides
	}
	out := c.r.callBrowser(ctx, browserCall{sessionID: c.req.SessionID, workspace: c.req.Cwd, dir: c.sess.Dir, callID: callID, overrides: overrides}, args)
	return map[string]any{"mcp_response": mcpResult(msg["id"], out.mcp())}, nil
}

func mcpResult(id json.RawMessage, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}

func mcpError(id json.RawMessage, code int, message string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}}
}
