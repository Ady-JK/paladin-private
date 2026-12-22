package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Ady-JK/paladin/core/internal/harness"
	"github.com/Ady-JK/paladin/core/internal/media"
	"github.com/Ady-JK/paladin/core/internal/permission"
	"github.com/Ady-JK/paladin/core/internal/tools"
	"github.com/Ady-JK/paladin/core/internal/toolset"
)

// Claude Code and Codex drive Paladin's agent browser through the core. Each
// CLI calls a tool Paladin hosts on the protocol channel it already has with
// the CLI: an in-process MCP server for Claude Code, a dynamic tool for Codex.
// The core then runs the browser tool Paladin's own agent uses, with the same
// session's tabs, guard and limits. Neither CLI talks to the desktop app.
//
// claudeBrowserServer is the MCP server the CLIs see (harness.BrowserServer):
// Claude Code's tool is mcp__paladin__browser (claudeadapter.BrowserTool), and
// Codex's dynamic tool is codexadapter.BrowserTool.
const claudeBrowserServer = harness.BrowserServer

// browserCall is one CLI call: whose browser it drives and under which rules.
type browserCall struct {
	sessionID, workspace, dir, callID string
	// overrides are the session's own tool switches.
	overrides map[string]bool
	// gate, when set, decides the call first. Claude Code's calls are decided
	// by Paladin's PreToolUse hook before they arrive, so they pass none.
	gate   *permission.Gate
	notify func(permission.Approval)
}

// browserResult is a finished call in the form both CLIs return: the text
// Paladin's own agent would see, and the screenshot when there is one.
type browserResult struct {
	text   string
	image  *media.Image
	failed bool
}

// browserDefinition is the browser tool as a CLI sees it: Paladin's own
// definition, with the advice about Paladin's other tools put in the CLI's terms.
func (r *AgentRuntime) browserDefinition(harness string) (tools.ToolDefinition, bool) {
	if r.browser == nil {
		return tools.ToolDefinition{}, false
	}
	def := r.browser.Definition()
	fetch := "Use WebFetch instead to just read a page's text."
	if harness == HarnessCodex {
		fetch = "To just read a page's text, fetching it is lighter."
	}
	desc := strings.Replace(def.Description, "Use web_fetch instead to just read a page's text.", fetch, 1)
	desc = strings.Replace(desc, "a path that read can open later", "a path you can open later", 1)
	def.Description = "This is Paladin's browser pane, which the user sees beside the chat. " + desc
	return def, true
}

// callBrowser runs one browser call for a CLI session.
func (r *AgentRuntime) callBrowser(ctx context.Context, call browserCall, args json.RawMessage) browserResult {
	if r.browser == nil {
		return browserFailure(tools.ArgsError("browser: the desktop browser is unavailable"))
	}
	if !toolset.Enabled("browser", r.globalToolSwitches(), call.overrides) {
		return browserFailure(tools.ArgsError("browser: the user has switched the browser tool off"))
	}
	if len(strings.TrimSpace(string(args))) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	if call.gate != nil {
		notify := call.notify
		if notify == nil {
			notify = func(permission.Approval) {}
		}
		if auth := call.gate.Authorize(ctx, call.callID, "browser", args, notify); !auth.Run {
			return browserResult{text: auth.Content, failed: true}
		}
	}
	out, err := r.browser.CallRich(args, &tools.ToolCtx{Workspace: call.workspace, SessionDir: call.dir, Cancel: ctx,
		SessionID: call.sessionID, CallID: call.callID, Web: r.loadSettings().Web.options()})
	if err != nil {
		return browserFailure(err)
	}
	return browserResult{text: out.Content, image: out.Image}
}

// browserFailure is a failed call's text, shaped like Paladin's own results.
func browserFailure(err error) browserResult {
	var te *tools.ToolError
	if errors.As(err, &te) {
		return browserResult{text: te.ResultContent(), failed: true}
	}
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return browserResult{text: string(b), failed: true}
}

// imageData is the screenshot as its MIME type and base64 bytes, or empty when
// the file changed or went away since the call saved it.
func (b browserResult) imageData() (mime, data string) {
	if b.image == nil {
		return "", ""
	}
	url, err := b.image.DataURL()
	if err != nil {
		return "", ""
	}
	head, data, ok := strings.Cut(url, ";base64,")
	if !ok {
		return "", ""
	}
	return strings.TrimPrefix(head, "data:"), data
}

// mcp is the result as an MCP tools/call result.
func (b browserResult) mcp() map[string]any {
	content := []map[string]any{{"type": "text", "text": b.text}}
	if mime, data := b.imageData(); data != "" {
		content = append(content, map[string]any{"type": "image", "data": data, "mimeType": mime})
	}
	return map[string]any{"content": content, "isError": b.failed}
}

// codex is the result as a Codex dynamic tool response.
func (b browserResult) codex() map[string]any {
	items := []map[string]any{{"type": "inputText", "text": b.text}}
	if mime, data := b.imageData(); data != "" {
		items = append(items, map[string]any{"type": "inputImage", "imageUrl": "data:" + mime + ";base64," + data})
	}
	return map[string]any{"contentItems": items, "success": !b.failed}
}
