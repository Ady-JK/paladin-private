package harness

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// A browser card's screenshot is shown only when it is a file Paladin's
// browser saved: another card, a download or a stray image path is not.
func TestBrowserShotOnlyReadsSavedScreenshots(t *testing.T) {
	data, _ := base64.StdEncoding.DecodeString(onePixelPNG)
	dir := t.TempDir()
	shots := filepath.Join(dir, "browser", "screenshots")
	other := filepath.Join(dir, "elsewhere")
	for _, d := range []string{shots, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "shot.png"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result := func(path string) string {
		b, _ := json.Marshal(map[string]any{"path": path, "mime_type": "image/png", "result": map[string]any{}})
		return string(b)
	}
	saved := filepath.Join(shots, "shot.png")
	if img := BrowserShot(CardBrowser, result(saved)); img == nil || img.Path != saved || img.MIMEType != "image/png" {
		t.Fatalf("saved screenshot not read: %+v", img)
	}
	for name, tc := range map[string]struct{ card, result string }{
		"another card":   {"read", result(saved)},
		"outside":        {CardBrowser, result(filepath.Join(other, "shot.png"))},
		"relative":       {CardBrowser, result("browser/screenshots/shot.png")},
		"missing":        {CardBrowser, result(filepath.Join(shots, "gone.png"))},
		"not json":       {CardBrowser, "screenshot saved"},
		"no mime (file)": {CardBrowser, `{"path":"` + saved + `"}`},
	} {
		if img := BrowserShot(tc.card, tc.result); img != nil {
			t.Fatalf("%s: read %+v", name, img)
		}
	}
}
