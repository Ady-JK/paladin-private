package harness

import (
	"encoding/json"
	"path/filepath"

	"github.com/Ady-JK/paladin/core/internal/media"
)

// CardBrowser is Paladin's agent browser, which the core hosts for an agent
// under a name of the agent's own.
const CardBrowser = "browser"

// BrowserServer is the MCP server through which an agent reaches the browser
// when it takes it as MCP (Claude Code always, Codex for a thread without the
// dynamic tool). Its one tool is "browser".
const BrowserServer = "paladin"

// BrowserShot is the screenshot a finished browser card saved in the session,
// so its row shows the picture as Paladin's own browser rows do. It is nil for
// any other card or result, and for a file that is no longer an image.
func BrowserShot(name, result string) *media.Image {
	if name != CardBrowser {
		return nil
	}
	var out struct {
		Path string `json:"path"`
		MIME string `json:"mime_type"`
	}
	if json.Unmarshal([]byte(result), &out) != nil || out.Path == "" || out.MIME == "" || !filepath.IsAbs(out.Path) {
		return nil
	}
	dir := filepath.Dir(out.Path)
	if filepath.Base(dir) != "screenshots" || filepath.Base(filepath.Dir(dir)) != "browser" {
		return nil
	}
	img, err := media.Read(out.Path)
	if err != nil {
		return nil
	}
	return img
}
