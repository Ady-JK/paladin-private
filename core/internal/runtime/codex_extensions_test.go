package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustContain(t *testing.T, log string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(log, w) {
			t.Fatalf("the app-server was never sent %q; it saw:\n%s", w, log)
		}
	}
}

func TestCodexPluginsListsMarketplacesWithTheirState(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	view, err := rt.CodexPlugins("/w")
	if err != nil {
		t.Fatal(err)
	}
	// Asking for no kind would bring the remote catalog: ~80 MB in one reply.
	mustContain(t, fakeLog(t, logPath), "plugin/list kinds=[local]", "plugin/list kinds=[workspace-directory]")
	if strings.Contains(strings.ReplaceAll(fakeLog(t, logPath), "kinds=[local]", ""), "kinds=[]") {
		t.Fatal("plugin/list was asked for no kind at all")
	}
	if len(view.Marketplaces) != 3 || view.Marketplaces[0].DisplayName != "Bundled" || view.Marketplaces[1].Name != "mine" || view.Marketplaces[2].Name != "openai-curated-remote" {
		t.Fatalf("marketplaces %+v", view.Marketplaces)
	}
	remote := view.Marketplaces[2]
	if remote.Path != "" || remote.Upgradable || remote.Removable || len(remote.Plugins) != 1 || remote.Plugins[0].ID != "teams@openai-curated-remote" || !remote.Plugins[0].Installed {
		t.Fatalf("an installed remote plugin must be listed, and its marketplace is not the user's to remove: %+v", remote)
	}
	if len(view.Errors) != 1 || !strings.Contains(view.Errors[0], "bad json") {
		t.Fatalf("a marketplace that failed to load was not reported: %v", view.Errors)
	}
	bundled, mine := view.Marketplaces[0], view.Marketplaces[1]
	if len(bundled.Plugins) != 4 {
		t.Fatalf("a plugin both listed and installed appeared twice, or was lost: %d", len(bundled.Plugins))
	}
	if bundled.Upgradable || bundled.Removable {
		t.Fatalf("a built-in marketplace can be neither upgraded nor removed: %+v", bundled)
	}
	if !mine.Upgradable || !mine.Removable {
		t.Fatalf("a git marketplace the user added can be both: %+v", mine)
	}
	by := map[string]CodexPluginView{}
	for _, p := range bundled.Plugins {
		by[p.Name] = p
	}
	if p := by["chrome"]; !p.Installable || p.Installed || !p.Featured || !p.SignInOnInstall || p.DisplayName != "Chrome" || p.Brand != "#2563EB" {
		t.Fatalf("chrome %+v", p)
	}
	if p := by["docs"]; !p.Installed || !p.Enabled || !p.UpdateAvailable || p.Installable || p.InstalledVersion != "1.0" || p.Version != "2.0" {
		t.Fatalf("docs %+v (installed, one version behind)", p)
	}
	if p := by["locked"]; p.Installable || p.Blocked != "Turned off by your administrator" {
		t.Fatalf("locked %+v", p)
	}
	if p := by["later"]; p.Installable || p.Blocked == "" {
		t.Fatalf("later %+v", p)
	}
}

func TestCodexPluginsKeepsLocalOnesWhenTheWorkspaceCatalogNeedsASignIn(t *testing.T) {
	t.Setenv("PALADIN_FAKE_CODEX_PLUGIN_KIND_ERR", "workspace-directory")
	rt, _, _ := codexRuntime(t, "chat")
	view, err := rt.CodexPlugins("/w")
	if err != nil {
		t.Fatalf("one unreachable catalog failed the whole list: %v", err)
	}
	if len(view.Marketplaces) != 3 {
		t.Fatalf("the local and installed marketplaces are missing: %+v", view.Marketplaces)
	}
	found := false
	for _, e := range view.Errors {
		found = found || (strings.Contains(e, "workspace-directory") && strings.Contains(e, "authentication"))
	}
	if !found {
		t.Fatalf("the sign-in notice is missing: %v", view.Errors)
	}
}

func TestCodexPluginsFailsWhenNoCatalogCanLoad(t *testing.T) {
	t.Setenv("PALADIN_FAKE_CODEX_PLUGIN_KIND_ERR", "local,workspace-directory,installed")
	rt, _, _ := codexRuntime(t, "chat")
	if _, err := rt.CodexPlugins("/w"); err == nil {
		t.Fatal("a list where no source loaded still reported success")
	}
}

func TestCodexPluginsReportsWhenTheInstalledListFailsButKeepsTheRest(t *testing.T) {
	t.Setenv("PALADIN_FAKE_CODEX_PLUGIN_KIND_ERR", "installed")
	rt, _, _ := codexRuntime(t, "chat")
	view, err := rt.CodexPlugins("/w")
	if err != nil || len(view.Marketplaces) != 2 {
		t.Fatalf("view = %+v, %v", view, err)
	}
	found := false
	for _, e := range view.Errors {
		found = found || strings.Contains(e, "installed list failed")
	}
	if !found {
		t.Fatalf("the failure was not reported: %v", view.Errors)
	}
}

func TestCodexPluginsStillListsWhenOnlyTheLocalCatalogFails(t *testing.T) {
	t.Setenv("PALADIN_FAKE_CODEX_PLUGIN_KIND_ERR", "local")
	rt, _, _ := codexRuntime(t, "chat")
	if _, err := rt.CodexPlugins("/w"); err != nil {
		t.Fatalf("a list with one good kind failed: %v", err)
	}
}

func TestCodexPluginReadAndInstallPassTheirTargets(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	d, err := rt.CodexPluginRead("/m/bundled/.agents/plugins/marketplace.json", "", "docs")
	if err != nil {
		t.Fatal(err)
	}
	if d.LongDescription != "A long description" || len(d.Skills) != 1 || d.Skills[0].Name != "docs:read" ||
		len(d.Hooks) != 1 || !strings.Contains(d.Hooks[0], "preToolUse") || len(d.MCPServers) != 1 || len(d.Apps) != 1 || d.Apps[0] != "Drive" {
		t.Fatalf("detail %+v", d)
	}
	if d.Logo != "" {
		t.Fatalf("a missing logo file produced %q", d.Logo)
	}
	inst, err := rt.CodexPluginInstall("/m/bundled/.agents/plugins/marketplace.json", "", "chrome")
	if err != nil {
		t.Fatal(err)
	}
	if !inst.SignInOnInstall || len(inst.AppsToSignIn) != 1 || inst.AppsToSignIn[0].InstallURL != "https://example.com/auth" {
		t.Fatalf("install result %+v", inst)
	}
	if _, err := rt.CodexPluginInstall("", "", ""); err == nil {
		t.Fatal("installing nothing was accepted")
	}
	mustContain(t, fakeLog(t, logPath), "plugin/read docs path=/m/bundled/.agents/plugins/marketplace.json", "plugin/install chrome path=/m/bundled/.agents/plugins/marketplace.json")
}

func TestCodexPluginSwitchesWriteTheRightKeys(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	if err := rt.CodexPluginSetEnabled("docs@bundled", false); err != nil {
		t.Fatal(err)
	}
	// A dot in a plugin's name must not turn into a nested key.
	if err := rt.CodexPluginSetEnabled("foo.bar@mk", true); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexPluginUninstall("docs@bundled"); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexPluginUninstall(""); err == nil {
		t.Fatal("uninstalling nothing was accepted")
	}
	mustContain(t, fakeLog(t, logPath),
		`config/value/write plugins."docs@bundled".enabled false upsert`,
		`config/value/write plugins."foo.bar@mk".enabled true upsert`,
		"plugin/uninstall docs@bundled")
}

func TestCodexMarketplaceAddRemoveUpgrade(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	added, err := rt.CodexMarketplaceAdd(" owner/repo ", "main")
	if err != nil || added.Name != "added" || added.AlreadyAdded {
		t.Fatalf("add = %+v, %v", added, err)
	}
	if _, err := rt.CodexMarketplaceAdd("   ", ""); err == nil {
		t.Fatal("a blank source was accepted")
	}
	up, err := rt.CodexMarketplaceUpgrade("")
	if err != nil || len(up.Upgraded) != 1 || up.Upgraded[0] != "mine" || len(up.Failed) != 1 || !strings.Contains(up.Failed[0], "not a git marketplace") {
		t.Fatalf("upgrade = %+v, %v", up, err)
	}
	if err := rt.CodexMarketplaceRemove("mine"); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexMarketplaceRemove(""); err == nil {
		t.Fatal("removing no marketplace was accepted")
	}
	mustContain(t, fakeLog(t, logPath), "marketplace/add owner/repo ref=main", "marketplace/upgrade ", "marketplace/remove mine")
}

func TestCodexHooksListAndTrust(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	v, err := rt.CodexHooks("/w")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Hooks) != 2 || len(v.Warnings) != 1 || v.Errors == nil {
		t.Fatalf("hooks %+v", v)
	}
	h := v.Hooks[0]
	if h.Key != "k1" || h.Event != "preToolUse" || h.Command != "echo hi" || h.PluginID != "docs@bundled" || h.Trust != "untrusted" || !h.Enabled || h.Hash != "sha256:a/sha256:b" {
		t.Fatalf("hook %+v", h)
	}
	if m := v.Hooks[1]; m.Handler != "mcpTool" || m.Server != "docs" || m.Tool != "notify" || !m.Managed || m.Trust != "managed" {
		t.Fatalf("mcp hook %+v", m)
	}
	off := false
	if err := rt.CodexHookSet("k1", &off, ""); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexHookSet("k1", nil, "sha256:a/sha256:b"); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexHookSet("k1", nil, ""); err == nil {
		t.Fatal("a hook change that changes nothing was accepted")
	}
	mustContain(t, fakeLog(t, logPath),
		`config/value/write hooks.state {"k1":{"enabled":false}} upsert`,
		`config/value/write hooks.state {"k1":{"trusted_hash":"sha256:a/sha256:b"}} upsert`)
}

func TestCodexMcpJoinsStatusWithConfig(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	servers, err := rt.CodexMcp("/w")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]CodexMcpView{}
	for _, s := range servers {
		by[s.Name] = s
	}
	if s := by["local"]; s.Transport != "stdio" || s.Target != "node srv.js --x" || !s.Enabled || !s.Configured {
		t.Fatalf("local (in the config, not yet started) = %+v", s)
	}
	if s := by["docs"]; s.Transport != "http" || s.Enabled || !s.Configured || s.Status != "authenticationRequired" || s.Auth != "notLoggedIn" {
		t.Fatalf("docs (disabled in the config) = %+v", s)
	}
	if s := by["codex_apps"]; s.Configured || s.Tools != 2 || !s.Enabled {
		t.Fatalf("codex_apps (built in) = %+v", s)
	}
	if s := by["bad"]; s.Error != "spawn failed" {
		t.Fatalf("bad = %+v", s)
	}
	if err := rt.CodexMcpSetEnabled("docs", true); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexMcpAdd("my-srv", "npx", []string{"-y", "pkg"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexMcpAdd("web", "", nil, "https://x.example/mcp"); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexMcpRemove("local"); err != nil {
		t.Fatal(err)
	}
	url, err := rt.CodexMcpLogin("docs")
	if err != nil || url != "https://auth.example.com/login?id=1" {
		t.Fatalf("login = %q, %v", url, err)
	}
	mustContain(t, fakeLog(t, logPath),
		`config/value/write mcp_servers."docs".enabled true upsert`,
		`config/value/write mcp_servers."my-srv" {"args":["-y","pkg"],"command":"npx"} replace`,
		`config/value/write mcp_servers."web" {"url":"https://x.example/mcp"} replace`,
		`config/value/write mcp_servers."local" null replace`,
		"config/mcpServer/reload", "mcpServer/oauth/login docs")
}

func TestCodexMcpAddRefusesAmbiguousOrUnsafeInput(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	for name, args := range map[string][3]string{
		"both":       {"x", "npx", "https://a.example"},
		"neither":    {"x", "", ""},
		"not a url":  {"x", "", "ftp://a.example"},
		"no name":    {"", "npx", ""},
		"newline":    {"a\nb", "npx", ""},
		"a dot":      {"my.srv", "npx", ""},
		"a space":    {"my srv", "npx", ""},
		"in use":     {"docs", "npx", ""}, // would merge a command into a URL server
		"too long":   {strings.Repeat("a", 65), "npx", ""},
		"javascript": {"x", "", "javascript:alert(1)"},
	} {
		if err := rt.CodexMcpAdd(args[0], args[1], nil, args[2]); err == nil {
			t.Fatalf("%s: the server was added", name)
		}
	}
	if strings.Contains(fakeLog(t, logPath), "mcp_servers") {
		t.Fatal("a refused server still reached the config")
	}
}

func TestCodexSkillListKeepsDisabledOnesAndSetsBothWays(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	skills, err := rt.CodexSkillList(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || !skills[0].Enabled || skills[1].Name != "off" || skills[1].Enabled {
		t.Fatalf("skills %+v (the tab must show the disabled one too)", skills)
	}
	if err := rt.CodexSkillSet("off", "", true); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexSkillSet("", "/w/.agents/skills/guava/SKILL.md", false); err != nil {
		t.Fatal(err)
	}
	if err := rt.CodexSkillSet("", "", true); err == nil {
		t.Fatal("a skill with no name or path was accepted")
	}
	mustContain(t, fakeLog(t, logPath), "skills/config/write name=off path= enabled=true", "skills/config/write name= path=/w/.agents/skills/guava/SKILL.md enabled=false")
}

func TestCodexAppsAreSortedByNameIgnoringCase(t *testing.T) {
	rt, _, logPath := codexRuntime(t, "chat")
	apps, err := rt.CodexApps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 2 || apps[0].Name != "alpha" || apps[0].Enabled || apps[1].Name != "Zeta" || !apps[1].Callable {
		t.Fatalf("apps %+v", apps)
	}
	if err := rt.CodexAppSet("connector_a", true); err != nil {
		t.Fatal(err)
	}
	mustContain(t, fakeLog(t, logPath), `config/value/write apps."connector_a".enabled true upsert`)
}

func TestLogoDataURLOnlyInlinesSmallLocalImages(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "logo.png")
	if err := os.WriteFile(png, []byte("\x89PNG fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	svg := filepath.Join(dir, "logo.svg")
	if err := os.WriteFile(svg, []byte("<svg onload=alert(1)/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, make([]byte, codexLogoLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	text := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(text, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := logoDataURL(png); !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("a small png was not inlined: %q", got)
	}
	for name, path := range map[string]string{
		"an SVG, which can carry script": svg, "a large file": big, "not an image": text,
		"a URL": "https://example.com/a.png", "a relative path": "logo.png", "nothing": "", "a missing file": filepath.Join(dir, "gone.png"),
	} {
		if got := logoDataURL(path); got != "" {
			t.Fatalf("%s was inlined: %q", name, got)
		}
	}
}
