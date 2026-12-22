package codex

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// This file is the extensions side of the app-server: plugins and their
// marketplaces, hooks, MCP servers, skills and apps, plus the config writes
// that switch them on and off. Everything here works without a thread, so the
// shared app-server answers it. Payloads are read through Raw because they
// are versioned and carry far more than the app shows.

// The marketplace kinds plugin/list is asked for. Asking for no kind at all
// also returns the remote catalog, which holds tens of thousands of plugins in
// one reply of about 80 MB: more than a line the client will read, and far more
// than any screen shows. So a kind is always named.
var defaultPluginKinds = []string{"local", "workspace-directory"}

// pluginCallTimeout bounds each call a plugin list makes, so one catalog that
// hangs (the workspace one is on OpenAI's servers) is reported as unreachable
// instead of using up the time the others needed.
const pluginCallTimeout = 12 * time.Second

// serverName is what a new MCP server may be called: Codex derives tool names
// from it, so it stays to letters, digits, - and _.
var serverName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Plugin is one plugin a marketplace offers, trimmed to what a screen shows.
type Plugin struct {
	ID              string
	Name            string
	Marketplace     string
	DisplayName     string
	Description     string
	LongDescription string
	Developer       string
	Category        string
	Version         string // what the marketplace offers
	InstalledAs     string // the version installed, when there is one
	Installed       bool
	Enabled         bool
	InstallPolicy   string // AVAILABLE, NOT_AVAILABLE or INSTALLED_BY_DEFAULT
	AuthPolicy      string // ON_INSTALL or ON_USE
	Availability    string // AVAILABLE or DISABLED_BY_ADMIN
	DisabledReason  string
	SourceKind      string // local, git, package or remote
	RemoteID        string
	Capabilities    []string
	Keywords        []string
	Brand           string // its colour, like #2563EB
	Logo            string // a path or a URL
	Website         string
	Privacy         string
	Terms           string
	DefaultPrompts  []string
}

// UpdateAvailable reports an installed plugin whose marketplace now offers a
// different version than the one installed.
func (p Plugin) UpdateAvailable() bool {
	return p.Installed && p.Version != "" && p.InstalledAs != "" && p.Version != p.InstalledAs
}

// Marketplace is a source of plugins.
type Marketplace struct {
	Name        string
	DisplayName string
	Path        string // its marketplace.json; empty for a remote one
	SourceKind  string // git or local, from the config; empty when it is built in
	Source      string
	Plugins     []Plugin
}

// PluginCatalog is every marketplace asked for, with what failed to load.
type PluginCatalog struct {
	Marketplaces []Marketplace
	Featured     []string
	Errors       []string
}

func pluginFrom(market string, r Raw) Plugin {
	iface := r.Obj("interface")
	src := r.Obj("source")
	p := Plugin{
		ID: r.Str("id"), Name: r.Str("name"), Marketplace: market,
		DisplayName: iface.Str("displayName"), Description: iface.Str("shortDescription"),
		LongDescription: iface.Str("longDescription"), Developer: iface.Str("developerName"),
		Category: iface.Str("category"), Version: r.Str("version"), InstalledAs: r.Str("localVersion"),
		Installed: boolOf(r["installed"]), Enabled: boolOf(r["enabled"]),
		InstallPolicy: r.Str("installPolicy"), AuthPolicy: r.Str("authPolicy"),
		Availability: r.Str("availability"), DisabledReason: r.Str("disabledReason"),
		SourceKind: src.Str("type"), RemoteID: r.Str("remotePluginId"),
		Capabilities: iface.Strings("capabilities"), Keywords: r.Strings("keywords"),
		Brand: iface.Str("brandColor"), Website: iface.Str("websiteUrl"), Privacy: iface.Str("privacyPolicyUrl"), Terms: iface.Str("termsOfServiceUrl"),
		DefaultPrompts: iface.Strings("defaultPrompt"),
	}
	if p.DisplayName == "" {
		p.DisplayName = p.Name
	}
	for _, key := range []string{"logo", "composerIcon", "logoUrl", "composerIconUrl"} {
		if v := iface.Str(key); v != "" {
			p.Logo = v
			break
		}
	}
	return p
}

// ConfigRead returns the effective config for cwd.
func (c *Client) ConfigRead(ctx context.Context, cwd string) (Raw, error) {
	var res struct {
		Config Raw `json:"config"`
	}
	params := map[string]any{"includeLayers": false}
	if cwd != "" {
		params["cwd"] = cwd
	}
	if err := c.Call(ctx, "config/read", params, &res); err != nil {
		return nil, err
	}
	if res.Config == nil {
		return Raw{}, nil
	}
	return res.Config, nil
}

// ConfigWrite sets one key of the user's config.toml. A nil value with the
// replace strategy removes it.
func (c *Client) ConfigWrite(ctx context.Context, keyPath string, value any, strategy string) error {
	if keyPath == "" {
		return errors.New("codex config: no key")
	}
	if strategy != "replace" {
		strategy = "upsert"
	}
	return c.Call(ctx, "config/value/write", map[string]any{"keyPath": keyPath, "value": value, "mergeStrategy": strategy}, nil)
}

// ListPlugins lists the plugins of the given marketplace kinds for cwd (the
// local and workspace ones when none is given). Each kind is asked for on its
// own: the workspace catalog lives on OpenAI's servers and needs a ChatGPT
// sign-in, and one kind that cannot be reached must not hide the local ones.
// Such a kind is reported in Errors; the call fails only when none could load.
func (c *Client) ListPlugins(ctx context.Context, cwd string, kinds []string) (PluginCatalog, error) {
	if len(kinds) == 0 {
		kinds = defaultPluginKinds
	}
	var out PluginCatalog
	call := func(method string, params, result any) error {
		cctx, cancel := context.WithTimeout(ctx, pluginCallTimeout)
		defer cancel()
		return c.Call(cctx, method, params, result)
	}
	seen, seenErr := map[string]bool{}, map[string]bool{}
	var lastErr error
	loaded := 0
	for _, kind := range kinds {
		params := map[string]any{"marketplaceKinds": []string{kind}}
		if cwd != "" {
			params["cwds"] = []string{cwd}
		}
		var res struct {
			Marketplaces []Raw    `json:"marketplaces"`
			Featured     []string `json:"featuredPluginIds"`
			LoadErrors   []Raw    `json:"marketplaceLoadErrors"`
		}
		if err := call("plugin/list", params, &res); err != nil {
			if ctx.Err() != nil {
				return PluginCatalog{}, ctx.Err()
			}
			lastErr = err
			out.Errors = append(out.Errors, kind+": "+err.Error())
			continue
		}
		loaded++
		out.Featured = append(out.Featured, res.Featured...)
		for _, m := range res.Marketplaces {
			name := m.Str("name")
			if seen[name] {
				continue
			}
			seen[name] = true
			mk := Marketplace{Name: name, DisplayName: m.Obj("interface").Str("displayName"), Path: m.Str("path")}
			if mk.DisplayName == "" {
				mk.DisplayName = mk.Name
			}
			for _, p := range m.List("plugins") {
				mk.Plugins = append(mk.Plugins, pluginFrom(mk.Name, p))
			}
			out.Marketplaces = append(out.Marketplaces, mk)
		}
		for _, e := range res.LoadErrors {
			msg := strings.TrimSpace(e.Str("marketplacePath") + ": " + e.Str("message"))
			if !seenErr[msg] {
				seenErr[msg] = true
				out.Errors = append(out.Errors, msg)
			}
		}
	}
	// What is installed comes from its own, small call. The remote catalogs are
	// not listed (the public one is tens of thousands of entries in a single
	// 80 MB reply, nearly all turned off by an administrator), but a plugin
	// installed from one must still be seen, switched and removed here.
	var installed struct {
		Marketplaces []Raw `json:"marketplaces"`
	}
	instParams := map[string]any{}
	if cwd != "" {
		instParams["cwds"] = []string{cwd}
	}
	if err := call("plugin/installed", instParams, &installed); err != nil {
		if ctx.Err() != nil {
			return PluginCatalog{}, ctx.Err()
		}
		lastErr = err
		out.Errors = append(out.Errors, "installed: "+err.Error())
	} else {
		loaded++
		for _, m := range installed.Marketplaces {
			name := m.Str("name")
			at := -1
			for i := range out.Marketplaces {
				if out.Marketplaces[i].Name == name {
					at = i
				}
			}
			if at < 0 {
				out.Marketplaces = append(out.Marketplaces, Marketplace{Name: name, DisplayName: firstNonBlank(m.Obj("interface").Str("displayName"), name), Path: m.Str("path")})
				at = len(out.Marketplaces) - 1
			}
			have := map[string]bool{}
			for _, p := range out.Marketplaces[at].Plugins {
				have[p.ID] = true
			}
			for _, raw := range m.List("plugins") {
				if p := pluginFrom(name, raw); !have[p.ID] {
					out.Marketplaces[at].Plugins = append(out.Marketplaces[at].Plugins, p)
				}
			}
		}
	}
	if loaded == 0 && lastErr != nil {
		return PluginCatalog{}, lastErr
	}
	// A marketplace added from git can be upgraded; a local one cannot.
	if cfg, err := c.ConfigRead(ctx, cwd); err == nil {
		configured := cfg.Obj("marketplaces")
		for i := range out.Marketplaces {
			entry := configured.Obj(out.Marketplaces[i].Name)
			out.Marketplaces[i].SourceKind = entry.Str("source_type")
			out.Marketplaces[i].Source = entry.Str("source")
		}
	}
	sort.SliceStable(out.Marketplaces, func(i, j int) bool {
		return strings.ToLower(out.Marketplaces[i].DisplayName) < strings.ToLower(out.Marketplaces[j].DisplayName)
	})
	return out, nil
}

// PluginDetail is what installing a plugin brings.
type PluginDetail struct {
	Plugin      Plugin
	Description string
	Skills      []PluginSkill
	Hooks       []string // "<event> · <key>"
	MCPServers  []string
	Apps        []string
	ShareURL    string
}

// PluginSkill is a skill a plugin carries.
type PluginSkill struct {
	Name        string
	Description string
	Enabled     bool
}

// ReadPlugin returns the contents of one plugin.
func (c *Client) ReadPlugin(ctx context.Context, marketplacePath, remoteMarketplace, name string) (PluginDetail, error) {
	if name == "" {
		return PluginDetail{}, errors.New("codex plugin: no name")
	}
	params := map[string]any{"pluginName": name}
	if marketplacePath != "" {
		params["marketplacePath"] = marketplacePath
	}
	if remoteMarketplace != "" {
		params["remoteMarketplaceName"] = remoteMarketplace
	}
	var res struct {
		Plugin Raw `json:"plugin"`
	}
	if err := c.Call(ctx, "plugin/read", params, &res); err != nil {
		return PluginDetail{}, err
	}
	d := PluginDetail{
		Plugin:      pluginFrom(res.Plugin.Str("marketplaceName"), res.Plugin.Obj("summary")),
		Description: res.Plugin.Str("description"),
		MCPServers:  res.Plugin.Strings("mcpServers"),
		ShareURL:    res.Plugin.Str("shareUrl"),
	}
	for _, s := range res.Plugin.List("skills") {
		d.Skills = append(d.Skills, PluginSkill{Name: s.Str("name"), Description: s.Str("description"), Enabled: !s.Has("enabled") || boolOf(s["enabled"])})
	}
	for _, h := range res.Plugin.List("hooks") {
		d.Hooks = append(d.Hooks, strings.TrimSpace(h.Str("eventName")+" · "+h.Str("key")))
	}
	for _, a := range res.Plugin.List("apps") {
		d.Apps = append(d.Apps, a.Str("name"))
	}
	return d, nil
}

// InstallResult is what installing a plugin leaves to do.
type InstallResult struct {
	AuthPolicy string
	NeedsAuth  []PluginApp // apps the plugin uses that still need signing in
}

// PluginApp is an app a plugin brings.
type PluginApp struct {
	ID         string
	Name       string
	InstallURL string
}

// InstallPlugin installs a plugin from a marketplace.
func (c *Client) InstallPlugin(ctx context.Context, marketplacePath, remoteMarketplace, name string) (InstallResult, error) {
	if name == "" {
		return InstallResult{}, errors.New("codex plugin: no name")
	}
	params := map[string]any{"pluginName": name}
	if marketplacePath != "" {
		params["marketplacePath"] = marketplacePath
	}
	if remoteMarketplace != "" {
		params["remoteMarketplaceName"] = remoteMarketplace
	}
	var res Raw
	if err := c.Call(ctx, "plugin/install", params, &res); err != nil {
		return InstallResult{}, err
	}
	out := InstallResult{AuthPolicy: res.Str("authPolicy")}
	for _, a := range res.List("appsNeedingAuth") {
		out.NeedsAuth = append(out.NeedsAuth, PluginApp{ID: a.Str("id"), Name: a.Str("name"), InstallURL: a.Str("installUrl")})
	}
	return out, nil
}

// UninstallPlugin removes a plugin and its cache.
func (c *Client) UninstallPlugin(ctx context.Context, pluginID string) error {
	if pluginID == "" {
		return errors.New("codex plugin: no id")
	}
	return c.Call(ctx, "plugin/uninstall", map[string]any{"pluginId": pluginID}, nil)
}

// SetPluginEnabled switches an installed plugin on or off.
func (c *Client) SetPluginEnabled(ctx context.Context, pluginID string, enabled bool) error {
	key, err := configKey("plugins", pluginID)
	if err != nil {
		return fmt.Errorf("codex plugin: %w", err)
	}
	return c.ConfigWrite(ctx, key+".enabled", enabled, "upsert")
}

// AddMarketplace adds a marketplace from a git URL, owner/repo or a folder.
func (c *Client) AddMarketplace(ctx context.Context, source, ref string) (name string, already bool, err error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", false, errors.New("codex marketplace: no source")
	}
	params := map[string]any{"source": source}
	if ref = strings.TrimSpace(ref); ref != "" {
		params["refName"] = ref
	}
	var res Raw
	if err := c.Call(ctx, "marketplace/add", params, &res); err != nil {
		return "", false, err
	}
	return res.Str("marketplaceName"), boolOf(res["alreadyAdded"]), nil
}

// RemoveMarketplace drops a marketplace.
func (c *Client) RemoveMarketplace(ctx context.Context, name string) error {
	if name == "" {
		return errors.New("codex marketplace: no name")
	}
	return c.Call(ctx, "marketplace/remove", map[string]any{"marketplaceName": name}, nil)
}

// UpgradeMarketplaces pulls the latest of one git marketplace, or of all of
// them. It returns the marketplaces that were refreshed and what failed.
func (c *Client) UpgradeMarketplaces(ctx context.Context, name string) (upgraded []string, failures []string, err error) {
	params := map[string]any{}
	if name != "" {
		params["marketplaceName"] = name
	}
	var res Raw
	if err := c.Call(ctx, "marketplace/upgrade", params, &res); err != nil {
		return nil, nil, err
	}
	upgraded = res.Strings("selectedMarketplaces")
	for _, e := range res.List("errors") {
		failures = append(failures, e.Str("marketplaceName")+": "+e.Str("message"))
	}
	return upgraded, failures, nil
}

// Hook is one hook Codex would run, from any source.
type Hook struct {
	Key           string
	Event         string
	Handler       string // command, mcpTool, prompt or agent
	Command       string // for a command hook
	Server, Tool  string // for an MCP tool hook
	Matcher       string
	TimeoutSec    int64
	StatusMessage string
	Source        string // user, project, plugin, system, …
	PluginID      string
	SourcePath    string
	Enabled       bool
	Managed       bool
	Trust         string // trusted, untrusted, modified or managed
	Hash          string // what to trust to approve its current content
}

// HooksReport is every hook for a folder, with what Codex could not read.
type HooksReport struct {
	Hooks    []Hook
	Warnings []string
	Errors   []string
}

// ListHooks lists the hooks Codex would run in cwd.
func (c *Client) ListHooks(ctx context.Context, cwd string) (HooksReport, error) {
	params := map[string]any{}
	if cwd != "" {
		params["cwds"] = []string{cwd}
	}
	var res struct {
		Data []Raw `json:"data"`
	}
	if err := c.Call(ctx, "hooks/list", params, &res); err != nil {
		return HooksReport{}, err
	}
	var out HooksReport
	for _, entry := range res.Data {
		out.Warnings = append(out.Warnings, entry.Strings("warnings")...)
		for _, e := range entry.List("errors") {
			out.Errors = append(out.Errors, strings.TrimSpace(e.Str("path")+": "+e.Str("message")))
		}
		for _, h := range entry.List("hooks") {
			out.Hooks = append(out.Hooks, Hook{
				Key: h.Str("key"), Event: h.Str("eventName"), Handler: h.Str("handlerType"), Command: h.Str("command"),
				Server: h.Str("server"), Tool: h.Str("tool"), Matcher: h.Str("matcher"), TimeoutSec: h.Int("timeoutSec"),
				StatusMessage: h.Str("statusMessage"), Source: h.Str("source"), PluginID: h.Str("pluginId"),
				SourcePath: h.Str("sourcePath"), Enabled: boolOf(h["enabled"]), Managed: boolOf(h["isManaged"]),
				Trust: h.Str("trustStatus"), Hash: h.Str("currentHash"),
			})
		}
	}
	return out, nil
}

// SetHook switches a hook on or off, or trusts its current content. Either
// may be nil to leave it as it is.
func (c *Client) SetHook(ctx context.Context, key string, enabled *bool, trustHash string) error {
	if key == "" {
		return errors.New("codex hook: no key")
	}
	state := map[string]any{}
	if enabled != nil {
		state["enabled"] = *enabled
	}
	if trustHash != "" {
		state["trusted_hash"] = trustHash
	}
	if len(state) == 0 {
		return errors.New("codex hook: nothing to change")
	}
	return c.ConfigWrite(ctx, "hooks.state", map[string]any{key: state}, "upsert")
}

// McpEntry is an MCP server Codex has, from its config or from a plugin.
type McpEntry struct {
	Name       string
	Status     string // connected, starting, failed, …; empty when it has not started
	Auth       string // oAuth, bearerToken, notLoggedIn, unsupported, …
	Tools      int
	ToolsError string
	PluginID   string // set when a plugin brought it
	Transport  string // stdio or http
	Target     string // the command line or the URL
	Enabled    bool
}

// ListMcp lists the MCP servers Codex has for cwd and how each is doing.
func (c *Client) ListMcp(ctx context.Context, cwd string) ([]McpEntry, error) {
	var out []McpEntry
	index := map[string]int{}
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{"detail": "toolsAndAuthOnly"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var res struct {
			Data       []Raw   `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := c.Call(ctx, "mcpServerStatus/list", params, &res); err != nil {
			return nil, err
		}
		for _, s := range res.Data {
			index[s.Str("name")] = len(out)
			out = append(out, McpEntry{Name: s.Str("name"), Status: s.Str("runtimeStatus"), Auth: s.Str("authStatus"),
				Tools: len(Decode(s["tools"])), ToolsError: s.Str("toolsError"), PluginID: s.Str("pluginId"), Enabled: true})
		}
		if res.NextCursor == nil || *res.NextCursor == "" {
			break
		}
		cursor = *res.NextCursor
	}
	// The config says how each configured server is launched and whether it is
	// switched off; a disabled server may not be in the status list at all.
	if cfg, err := c.ConfigRead(ctx, cwd); err == nil {
		servers := cfg.Obj("mcp_servers")
		names := make([]string, 0, len(servers))
		for name := range servers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			conf := servers.Obj(name)
			i, ok := index[name]
			if !ok {
				i = len(out)
				index[name] = i
				out = append(out, McpEntry{Name: name})
			}
			e := &out[i]
			e.Enabled = !conf.Has("enabled") || boolOf(conf["enabled"])
			switch {
			case conf.Str("url") != "":
				e.Transport, e.Target = "http", conf.Str("url")
			case conf.Str("command") != "":
				e.Transport = "stdio"
				e.Target = strings.TrimSpace(conf.Str("command") + " " + strings.Join(conf.Strings("args"), " "))
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SetMcpEnabled switches a configured MCP server on or off and reloads them.
func (c *Client) SetMcpEnabled(ctx context.Context, name string, enabled bool) error {
	key, err := configKey("mcp_servers", name)
	if err != nil {
		return fmt.Errorf("codex mcp: %w", err)
	}
	if err := c.ConfigWrite(ctx, key+".enabled", enabled, "upsert"); err != nil {
		return err
	}
	return c.ReloadMcp(ctx)
}

// AddMcp adds a server to the config. conf is its launch config: command and
// args for a stdio server, url for an HTTP one. A name already in use is
// refused: merging into it would leave one server with both a command and a URL.
func (c *Client) AddMcp(ctx context.Context, name string, conf map[string]any) error {
	if !serverName.MatchString(name) {
		return fmt.Errorf("codex mcp: %q is not a valid name (letters, digits, - and _, up to 64)", name)
	}
	if len(conf) == 0 {
		return errors.New("codex mcp: no command or url")
	}
	key, err := configKey("mcp_servers", name)
	if err != nil {
		return fmt.Errorf("codex mcp: %w", err)
	}
	cfg, err := c.ConfigRead(ctx, "")
	if err != nil {
		return fmt.Errorf("codex mcp: read config: %w", err)
	}
	if _, taken := cfg.Obj("mcp_servers")[name]; taken {
		return fmt.Errorf("codex mcp: a server named %q already exists", name)
	}
	if err := c.ConfigWrite(ctx, key, conf, "replace"); err != nil {
		return err
	}
	return c.ReloadMcp(ctx)
}

// RemoveMcp deletes a configured server.
func (c *Client) RemoveMcp(ctx context.Context, name string) error {
	key, err := configKey("mcp_servers", name)
	if err != nil {
		return fmt.Errorf("codex mcp: %w", err)
	}
	if err := c.ConfigWrite(ctx, key, nil, "replace"); err != nil {
		return err
	}
	return c.ReloadMcp(ctx)
}

// ReloadMcp makes Codex re-read its MCP servers from the config.
func (c *Client) ReloadMcp(ctx context.Context) error {
	return c.Call(ctx, "config/mcpServer/reload", map[string]any{}, nil)
}

// McpLoginURL starts an OAuth login for a server and returns the address the
// user finishes it at.
func (c *Client) McpLoginURL(ctx context.Context, name string) (string, error) {
	if name == "" {
		return "", errors.New("codex mcp: no name")
	}
	var res Raw
	if err := c.Call(ctx, "mcpServer/oauth/login", map[string]any{"name": name}, &res); err != nil {
		return "", err
	}
	return res.Str("authorizationUrl"), nil
}

// SetSkillEnabled switches a skill on or off, by name or by its SKILL.md path.
func (c *Client) SetSkillEnabled(ctx context.Context, name, path string, enabled bool) error {
	if name == "" && path == "" {
		return errors.New("codex skill: no name")
	}
	params := map[string]any{"enabled": enabled}
	if path != "" {
		params["path"] = path
	} else {
		params["name"] = name
	}
	return c.Call(ctx, "skills/config/write", params, nil)
}

// App is a ChatGPT connector Codex can call.
type App struct {
	ID       string
	Name     string
	Enabled  bool
	Callable bool
}

// ListApps lists the apps installed for this account.
func (c *Client) ListApps(ctx context.Context) ([]App, error) {
	var res struct {
		Apps []Raw `json:"apps"`
	}
	if err := c.Call(ctx, "app/installed", map[string]any{}, &res); err != nil {
		return nil, err
	}
	out := make([]App, 0, len(res.Apps))
	for _, a := range res.Apps {
		name := a.Str("runtimeName")
		if name == "" {
			name = a.Str("name")
		}
		out = append(out, App{ID: a.Str("id"), Name: name, Enabled: !a.Has("enabled") || boolOf(a["enabled"]), Callable: boolOf(a["callable"])})
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// SetAppEnabled switches an app on or off.
func (c *Client) SetAppEnabled(ctx context.Context, id string, enabled bool) error {
	key, err := configKey("apps", id)
	if err != nil {
		return fmt.Errorf("codex app: %w", err)
	}
	return c.ConfigWrite(ctx, key+".enabled", enabled, "upsert")
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// configKey builds a dotted config key from fixed words and names the user or
// a marketplace chose. Each name is quoted: an unquoted name with a dot in it
// (a plugin called foo.bar@market) would address a different key altogether.
func configKey(head string, names ...string) (string, error) {
	var b strings.Builder
	b.WriteString(head)
	for _, n := range names {
		if n == "" {
			return "", errors.New("no name")
		}
		for _, r := range n {
			if r < ' ' || r == 0x7f {
				return "", fmt.Errorf("%q is not a valid name", n)
			}
		}
		b.WriteString(`."` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(n) + `"`)
	}
	return b.String(), nil
}
