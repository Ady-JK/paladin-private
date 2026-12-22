package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveExtensionsAgainstTheRealCodex drives the real `codex app-server`
// through every extension flow. It is opt-in (PALADIN_LIVE_CODEX=1) and
// hermetic: Codex runs with a throwaway CODEX_HOME and a marketplace this test
// writes, so nothing reaches the network or the user's own config.
func TestLiveExtensionsAgainstTheRealCodex(t *testing.T) {
	if os.Getenv("PALADIN_LIVE_CODEX") != "1" {
		t.Skip("set PALADIN_LIVE_CODEX=1 to run against the installed codex")
	}
	bin, err := FindBinary()
	if err != nil {
		t.Skip("codex is not installed: " + err.Error())
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	market := filepath.Join(t.TempDir(), "market")
	plugin := filepath.Join(market, "plugins", "demo")
	for path, body := range map[string]string{
		filepath.Join(market, ".agents", "plugins", "marketplace.json"): `{"name":"testmarket","interface":{"displayName":"Test Market"},"plugins":[{"name":"demo","source":{"source":"local","path":"./plugins/demo"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"},"category":"Productivity"}]}`,
		filepath.Join(plugin, ".codex-plugin", "plugin.json"):           `{"name":"demo","version":"1.0.0","description":"Demo plugin","skills":"./skills/","mcpServers":"./.mcp.json","hooks":"./hooks/hooks.json","interface":{"displayName":"Demo Plugin","shortDescription":"A demo","developerName":"Me","category":"Productivity"}}`,
		filepath.Join(plugin, "skills", "hello", "SKILL.md"):            "---\nname: hello\ndescription: Say hello\n---\nSay hello.\n",
		filepath.Join(plugin, ".mcp.json"):                              `{"mcpServers":{"demo-srv":{"command":"echo","args":["hi"]}}}`,
		filepath.Join(plugin, "hooks", "hooks.json"):                    `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo hooked"}]}]}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, err := Start(ctx, bin)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cwd := t.TempDir()

	name, already, err := c.AddMarketplace(ctx, market, "")
	if err != nil || name != "testmarket" || already {
		t.Fatalf("AddMarketplace = %q, %v, %v", name, already, err)
	}
	cat, err := c.ListPlugins(ctx, cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	var mk Marketplace
	for _, m := range cat.Marketplaces {
		if m.Name == "testmarket" {
			mk = m
		}
	}
	if len(mk.Plugins) != 1 || mk.Plugins[0].DisplayName != "Demo Plugin" || mk.Plugins[0].Installed || mk.SourceKind != "local" {
		t.Fatalf("marketplace after add = %+v", mk)
	}
	if _, err := c.InstallPlugin(ctx, mk.Path, "", "demo"); err != nil {
		t.Fatal(err)
	}
	d, err := c.ReadPlugin(ctx, mk.Path, "", "demo")
	if err != nil || len(d.Skills) != 1 || d.Skills[0].Name != "demo:hello" || len(d.MCPServers) != 1 || len(d.Hooks) != 1 {
		t.Fatalf("ReadPlugin = %+v, %v", d, err)
	}

	// The plugin's hook starts untrusted; trusting it and switching it off are separate writes.
	rep, err := c.ListHooks(ctx, cwd)
	if err != nil || len(rep.Hooks) != 1 || rep.Hooks[0].Trust != "untrusted" || rep.Hooks[0].PluginID != "demo@testmarket" {
		t.Fatalf("ListHooks = %+v, %v", rep, err)
	}
	key, hash := rep.Hooks[0].Key, rep.Hooks[0].Hash
	off := false
	if err := c.SetHook(ctx, key, &off, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SetHook(ctx, key, nil, hash); err != nil {
		t.Fatal(err)
	}
	rep, _ = c.ListHooks(ctx, cwd)
	if rep.Hooks[0].Trust != "trusted" || rep.Hooks[0].Enabled {
		t.Fatalf("after trust and disable: %+v", rep.Hooks[0])
	}

	// A plugin id with a dot must switch that plugin, not a nested key.
	if err := c.SetPluginEnabled(ctx, "demo@testmarket", false); err != nil {
		t.Fatal(err)
	}
	cat, _ = c.ListPlugins(ctx, cwd, nil)
	for _, m := range cat.Marketplaces {
		for _, p := range m.Plugins {
			if p.ID == "demo@testmarket" && (!p.Installed || p.Enabled) {
				t.Fatalf("plugin after disable = %+v", p)
			}
		}
	}
	if err := c.SetPluginEnabled(ctx, "odd.name@mk", true); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := os.ReadFile(filepath.Join(home, "config.toml")); !strings.Contains(string(cfg), `[plugins."odd.name@mk"]`) {
		t.Fatalf("a dotted plugin id was not written as one key:\n%s", cfg)
	}

	// A disabled plugin brings no MCP server, so switch it back on first.
	if err := c.SetPluginEnabled(ctx, "demo@testmarket", true); err != nil {
		t.Fatal(err)
	}
	if err := c.ReloadMcp(ctx); err != nil {
		t.Fatal(err)
	}

	// MCP: the plugin's server shows up tagged with its plugin; a configured one can be added, switched and removed.
	if err := c.AddMcp(ctx, "my-server", map[string]any{"command": "echo", "args": []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.AddMcp(ctx, "my-server", map[string]any{"url": "https://x.example"}); err == nil {
		t.Fatal("a server was added over an existing one")
	}
	if err := c.SetMcpEnabled(ctx, "my-server", false); err != nil {
		t.Fatal(err)
	}
	servers, err := c.ListMcp(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]McpEntry{}
	for _, s := range servers {
		seen[s.Name] = s
	}
	if s := seen["demo-srv"]; s.PluginID != "demo@testmarket" {
		t.Fatalf("the plugin's MCP server = %+v", s)
	}
	if s := seen["my-server"]; s.Enabled || s.Transport != "stdio" || s.Target != "echo x" {
		t.Fatalf("the configured MCP server = %+v", s)
	}
	if err := c.RemoveMcp(ctx, "my-server"); err != nil {
		t.Fatal(err)
	}

	// Skills: switch the plugin's skill off, and see it listed as off.
	if err := c.SetSkillEnabled(ctx, "demo:hello", "", false); err != nil {
		t.Fatal(err)
	}
	skills, err := c.ListSkills(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range skills {
		if s.Name == "demo:hello" {
			found = true
			if s.Enabled || s.PluginID != "demo@testmarket" {
				t.Fatalf("skill after disable = %+v", s)
			}
		}
	}
	if !found {
		t.Fatal("the plugin's skill is not listed")
	}

	// A local marketplace is not a git one, so upgrading it is refused rather than ignored.
	if _, _, err := c.UpgradeMarketplaces(ctx, "testmarket"); err == nil {
		t.Fatal("a local marketplace was upgraded")
	}
	if err := c.UninstallPlugin(ctx, "demo@testmarket"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveMarketplace(ctx, "testmarket"); err != nil {
		t.Fatal(err)
	}
}
