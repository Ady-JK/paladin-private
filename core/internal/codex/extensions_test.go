package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestConfigKeyQuotesEveryName(t *testing.T) {
	cases := []struct{ head, name, want string }{
		{"plugins", "documents@openai-primary-runtime", `plugins."documents@openai-primary-runtime"`},
		// An unquoted dot would address plugins.foo.bar@mk, a different key.
		{"plugins", "foo.bar@mk", `plugins."foo.bar@mk"`},
		{"mcp_servers", "my server", `mcp_servers."my server"`},
		{"mcp_servers", `we"ird`, `mcp_servers."we\"ird"`},
		{"mcp_servers", `back\slash`, `mcp_servers."back\\slash"`},
	}
	for _, c := range cases {
		got, err := configKey(c.head, c.name)
		if err != nil || got != c.want {
			t.Fatalf("configKey(%q, %q) = %q, %v; want %q", c.head, c.name, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "a\nb", "a\x00b"} {
		if _, err := configKey("plugins", bad); err == nil {
			t.Fatalf("configKey accepted %q", bad)
		}
	}
}

func TestPluginFromReadsTheFieldsAScreenShows(t *testing.T) {
	var raw Raw
	err := json.Unmarshal([]byte(`{
		"id":"chrome@openai-bundled","name":"chrome","version":"2.0","localVersion":"1.0",
		"installed":true,"enabled":false,"installPolicy":"AVAILABLE","authPolicy":"ON_INSTALL",
		"availability":"AVAILABLE","source":{"type":"local","path":"/x"},"keywords":["browser"],
		"interface":{"displayName":"Chrome","shortDescription":"Control Chrome","developerName":"OpenAI",
		"category":"Productivity","capabilities":["Read"],"logo":"/x/logo.png","defaultPrompt":["do a thing"]}}`), &raw)
	if err != nil {
		t.Fatal(err)
	}
	p := pluginFrom("openai-bundled", raw)
	if p.DisplayName != "Chrome" || p.Description != "Control Chrome" || p.Developer != "OpenAI" || p.Logo != "/x/logo.png" ||
		p.Marketplace != "openai-bundled" || p.SourceKind != "local" || !p.Installed || p.Enabled ||
		len(p.Capabilities) != 1 || len(p.Keywords) != 1 || len(p.DefaultPrompts) != 1 {
		t.Fatalf("plugin = %+v", p)
	}
	if !p.UpdateAvailable() {
		t.Fatal("an installed 1.0 with 2.0 on offer is not reported as updatable")
	}
}

func TestPluginWithoutInterfaceFallsBackToItsName(t *testing.T) {
	p := pluginFrom("m", Raw{"id": json.RawMessage(`"x@m"`), "name": json.RawMessage(`"x"`)})
	if p.DisplayName != "x" {
		t.Fatalf("display name = %q", p.DisplayName)
	}
	if p.UpdateAvailable() {
		t.Fatal("an uninstalled plugin cannot be updated")
	}
}

func TestUpdateAvailableNeedsBothVersionsToDiffer(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Plugin
		want bool
	}{
		{"same", Plugin{Installed: true, Version: "1", InstalledAs: "1"}, false},
		{"marketplace has none", Plugin{Installed: true, InstalledAs: "1"}, false},
		{"installed unknown", Plugin{Installed: true, Version: "2"}, false},
		{"newer", Plugin{Installed: true, Version: "2", InstalledAs: "1"}, true},
		{"not installed", Plugin{Version: "2", InstalledAs: "1"}, false},
	} {
		if got := c.p.UpdateAvailable(); got != c.want {
			t.Fatalf("%s: UpdateAvailable = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestExtensionCallsRefuseEmptyTargetsWithoutTalkingToCodex(t *testing.T) {
	// A nil client would panic on any call, so these must return first.
	var c *Client
	ctx := context.Background()
	if err := c.UninstallPlugin(ctx, ""); err == nil || !strings.Contains(err.Error(), "no id") {
		t.Fatalf("UninstallPlugin: %v", err)
	}
	if _, _, err := c.AddMarketplace(ctx, "  ", ""); err == nil {
		t.Fatal("AddMarketplace accepted a blank source")
	}
	if err := c.SetHook(ctx, "k", nil, ""); err == nil {
		t.Fatal("SetHook accepted a call that changes nothing")
	}
	if err := c.SetSkillEnabled(ctx, "", "", true); err == nil {
		t.Fatal("SetSkillEnabled accepted no skill")
	}
}
