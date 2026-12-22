package runtime

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ady-JK/paladin/core/internal/codex"
)

// The extensions hub's Codex side: plugins and marketplaces, hooks, MCP
// servers, skills and apps. Each call goes to the shared app-server, which
// needs no thread, and answers with a trimmed view the screen can show whole.

const (
	codexReadTimeout = 30 * time.Second
	// Installing can clone a repository, so it is allowed a long while.
	codexInstallTimeout = 5 * time.Minute
	// The largest logo sent inline with a plugin's detail.
	codexLogoLimit = 256 << 10
)

// CodexPluginView is a plugin as a list row.
type CodexPluginView struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Marketplace      string   `json:"marketplace"`
	DisplayName      string   `json:"displayName"`
	Description      string   `json:"description,omitempty"`
	Developer        string   `json:"developer,omitempty"`
	Category         string   `json:"category,omitempty"`
	Version          string   `json:"version,omitempty"`
	InstalledVersion string   `json:"installedVersion,omitempty"`
	Installed        bool     `json:"installed"`
	Enabled          bool     `json:"enabled"`
	UpdateAvailable  bool     `json:"updateAvailable,omitempty"`
	Installable      bool     `json:"installable"`
	Blocked          string   `json:"blocked,omitempty"` // why it cannot be installed
	SignInOnInstall  bool     `json:"signInOnInstall,omitempty"`
	Source           string   `json:"source,omitempty"`
	Capabilities     []string `json:"capabilities,omitempty"`
	Brand            string   `json:"brand,omitempty"`
	Featured         bool     `json:"featured,omitempty"`
}

// CodexMarketplaceView is a source of plugins.
type CodexMarketplaceView struct {
	Name        string            `json:"name"`
	DisplayName string            `json:"displayName"`
	Path        string            `json:"path,omitempty"`
	Source      string            `json:"source,omitempty"`
	Upgradable  bool              `json:"upgradable"` // a git marketplace can pull
	Removable   bool              `json:"removable"`  // one the user added
	Plugins     []CodexPluginView `json:"plugins"`
}

// CodexPluginsView is everything the Plugins tab lists.
type CodexPluginsView struct {
	Marketplaces []CodexMarketplaceView `json:"marketplaces"`
	Errors       []string               `json:"errors,omitempty"`
}

func pluginView(p codex.Plugin, featured map[string]bool) CodexPluginView {
	v := CodexPluginView{
		ID: p.ID, Name: p.Name, Marketplace: p.Marketplace, DisplayName: p.DisplayName, Description: p.Description,
		Developer: p.Developer, Category: p.Category, Version: p.Version, InstalledVersion: p.InstalledAs,
		Installed: p.Installed, Enabled: p.Enabled, UpdateAvailable: p.UpdateAvailable(), Installable: true,
		SignInOnInstall: p.AuthPolicy == "ON_INSTALL", Source: p.SourceKind, Capabilities: p.Capabilities,
		Brand: p.Brand, Featured: featured[p.ID],
	}
	switch {
	case p.Availability == "DISABLED_BY_ADMIN":
		v.Installable, v.Blocked = false, "Turned off by your administrator"
	case p.DisabledReason == "plan_not_eligible":
		v.Installable, v.Blocked = false, "Not included in your plan"
	case p.DisabledReason == "required_app_unavailable":
		v.Installable, v.Blocked = false, "Needs an app that is not available"
	case p.InstallPolicy == "NOT_AVAILABLE":
		v.Installable, v.Blocked = false, "Not available to install"
	}
	if v.Installed {
		v.Installable = false // installed: the row offers Remove instead
	}
	return v
}

// CodexPlugins lists the plugins of the marketplaces Codex has for cwd.
func (r *AgentRuntime) CodexPlugins(cwd string) (CodexPluginsView, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexReadTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return CodexPluginsView{}, err
	}
	cat, err := client.ListPlugins(ctx, cwd, nil)
	if err != nil {
		return CodexPluginsView{}, err
	}
	featured := map[string]bool{}
	for _, id := range cat.Featured {
		featured[id] = true
	}
	out := CodexPluginsView{Marketplaces: []CodexMarketplaceView{}, Errors: cat.Errors}
	for _, m := range cat.Marketplaces {
		mv := CodexMarketplaceView{
			Name: m.Name, DisplayName: m.DisplayName, Path: m.Path, Source: m.Source,
			Upgradable: m.SourceKind == "git", Removable: m.SourceKind != "", Plugins: []CodexPluginView{},
		}
		for _, p := range m.Plugins {
			mv.Plugins = append(mv.Plugins, pluginView(p, featured))
		}
		out.Marketplaces = append(out.Marketplaces, mv)
	}
	return out, nil
}

// CodexPluginDetailView is one plugin in full.
type CodexPluginDetailView struct {
	CodexPluginView
	LongDescription string             `json:"longDescription,omitempty"`
	Website         string             `json:"website,omitempty"`
	Privacy         string             `json:"privacy,omitempty"`
	Terms           string             `json:"terms,omitempty"`
	DefaultPrompts  []string           `json:"defaultPrompts,omitempty"`
	Skills          []CodexPluginSkill `json:"skills"`
	Hooks           []string           `json:"hooks"`
	MCPServers      []string           `json:"mcpServers"`
	Apps            []string           `json:"apps"`
	Logo            string             `json:"logo,omitempty"` // a data URL
	ShareURL        string             `json:"shareUrl,omitempty"`
}

// CodexPluginSkill is a skill a plugin carries.
type CodexPluginSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// CodexPluginRead returns what a plugin brings: its skills, hooks, MCP servers
// and apps, with its logo when it is a small local image.
func (r *AgentRuntime) CodexPluginRead(marketplacePath, remoteMarketplace, name string) (CodexPluginDetailView, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexReadTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return CodexPluginDetailView{}, err
	}
	d, err := client.ReadPlugin(ctx, marketplacePath, remoteMarketplace, name)
	if err != nil {
		return CodexPluginDetailView{}, err
	}
	out := CodexPluginDetailView{
		CodexPluginView: pluginView(d.Plugin, nil), LongDescription: d.Plugin.LongDescription,
		Website: d.Plugin.Website, Privacy: d.Plugin.Privacy, Terms: d.Plugin.Terms, DefaultPrompts: d.Plugin.DefaultPrompts,
		Skills: []CodexPluginSkill{}, Hooks: nonNil(d.Hooks), MCPServers: nonNil(d.MCPServers), Apps: nonNil(d.Apps),
		Logo: logoDataURL(d.Plugin.Logo), ShareURL: d.ShareURL,
	}
	if out.Description == "" {
		out.Description = d.Description
	}
	if out.LongDescription == "" && d.Description != out.Description {
		out.LongDescription = d.Description
	}
	for _, s := range d.Skills {
		out.Skills = append(out.Skills, CodexPluginSkill{Name: s.Name, Description: s.Description, Enabled: s.Enabled})
	}
	return out, nil
}

// logoDataURL inlines a small local image, so the screen needs no file access.
// Anything else (a URL, a large or missing file) gives no logo, and the screen
// shows the plugin's colour tile.
func logoDataURL(path string) string {
	if path == "" || strings.Contains(path, "://") || !filepath.IsAbs(path) {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > codexLogoLimit {
		return ""
	}
	kind := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if !strings.HasPrefix(kind, "image/") || kind == "image/svg+xml" { // an SVG can carry script
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// CodexInstallView is what an install leaves for the user to do.
type CodexInstallView struct {
	SignInOnInstall bool               `json:"signInOnInstall"`
	AppsToSignIn    []CodexAppToSignIn `json:"appsToSignIn"`
}

// CodexAppToSignIn is an app of a plugin that needs the user to sign in.
type CodexAppToSignIn struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	InstallURL string `json:"installUrl,omitempty"`
}

// CodexPluginInstall installs a plugin.
func (r *AgentRuntime) CodexPluginInstall(marketplacePath, remoteMarketplace, name string) (CodexInstallView, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexInstallTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return CodexInstallView{}, err
	}
	res, err := client.InstallPlugin(ctx, marketplacePath, remoteMarketplace, name)
	if err != nil {
		return CodexInstallView{}, err
	}
	out := CodexInstallView{SignInOnInstall: res.AuthPolicy == "ON_INSTALL", AppsToSignIn: []CodexAppToSignIn{}}
	for _, a := range res.NeedsAuth {
		out.AppsToSignIn = append(out.AppsToSignIn, CodexAppToSignIn{ID: a.ID, Name: a.Name, InstallURL: a.InstallURL})
	}
	return out, nil
}

// codexWrite runs one write against the shared app-server.
func (r *AgentRuntime) codexWrite(timeout time.Duration, do func(context.Context, *codex.Client) error) error {
	ctx, cancel := context.WithTimeout(r.sideCtx, timeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return err
	}
	return do(ctx, client)
}

// CodexPluginUninstall removes a plugin.
func (r *AgentRuntime) CodexPluginUninstall(id string) error {
	return r.codexWrite(codexInstallTimeout, func(ctx context.Context, c *codex.Client) error { return c.UninstallPlugin(ctx, id) })
}

// CodexPluginSetEnabled switches an installed plugin on or off.
func (r *AgentRuntime) CodexPluginSetEnabled(id string, enabled bool) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.SetPluginEnabled(ctx, id, enabled) })
}

// CodexMarketplaceAddView is what adding a marketplace did.
type CodexMarketplaceAddView struct {
	Name         string `json:"name"`
	AlreadyAdded bool   `json:"alreadyAdded"`
}

// CodexMarketplaceAdd adds a marketplace from a git URL, owner/repo or folder.
func (r *AgentRuntime) CodexMarketplaceAdd(source, ref string) (CodexMarketplaceAddView, error) {
	var out CodexMarketplaceAddView
	err := r.codexWrite(codexInstallTimeout, func(ctx context.Context, c *codex.Client) error {
		name, already, err := c.AddMarketplace(ctx, source, ref)
		out = CodexMarketplaceAddView{Name: name, AlreadyAdded: already}
		return err
	})
	return out, err
}

// CodexMarketplaceRemove removes a marketplace.
func (r *AgentRuntime) CodexMarketplaceRemove(name string) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.RemoveMarketplace(ctx, name) })
}

// CodexUpgradeView is the outcome of pulling marketplaces.
type CodexUpgradeView struct {
	Upgraded []string `json:"upgraded"`
	Failed   []string `json:"failed"`
}

// CodexMarketplaceUpgrade pulls one git marketplace, or all of them.
func (r *AgentRuntime) CodexMarketplaceUpgrade(name string) (CodexUpgradeView, error) {
	out := CodexUpgradeView{Upgraded: []string{}, Failed: []string{}}
	err := r.codexWrite(codexInstallTimeout, func(ctx context.Context, c *codex.Client) error {
		up, failed, err := c.UpgradeMarketplaces(ctx, name)
		out.Upgraded, out.Failed = nonNil(up), nonNil(failed)
		return err
	})
	return out, err
}

// CodexHookView is one hook, whatever file it came from.
type CodexHookView struct {
	Key        string `json:"key"`
	Event      string `json:"event"`
	Handler    string `json:"handler"`
	Command    string `json:"command,omitempty"`
	Server     string `json:"server,omitempty"`
	Tool       string `json:"tool,omitempty"`
	Matcher    string `json:"matcher,omitempty"`
	TimeoutSec int64  `json:"timeoutSec,omitempty"`
	Source     string `json:"source"`
	PluginID   string `json:"pluginId,omitempty"`
	SourcePath string `json:"sourcePath,omitempty"`
	Enabled    bool   `json:"enabled"`
	Managed    bool   `json:"managed"`
	Trust      string `json:"trust"`
	Hash       string `json:"hash,omitempty"`
}

// CodexHooksView is the hooks Codex would run in a folder.
type CodexHooksView struct {
	Hooks    []CodexHookView `json:"hooks"`
	Warnings []string        `json:"warnings"`
	Errors   []string        `json:"errors"`
}

// CodexHooks lists the hooks Codex would run in cwd.
func (r *AgentRuntime) CodexHooks(cwd string) (CodexHooksView, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexReadTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return CodexHooksView{}, err
	}
	rep, err := client.ListHooks(ctx, cwd)
	if err != nil {
		return CodexHooksView{}, err
	}
	out := CodexHooksView{Hooks: []CodexHookView{}, Warnings: nonNil(rep.Warnings), Errors: nonNil(rep.Errors)}
	for _, h := range rep.Hooks {
		out.Hooks = append(out.Hooks, CodexHookView{
			Key: h.Key, Event: h.Event, Handler: h.Handler, Command: h.Command, Server: h.Server, Tool: h.Tool,
			Matcher: h.Matcher, TimeoutSec: h.TimeoutSec, Source: h.Source, PluginID: h.PluginID, SourcePath: h.SourcePath,
			Enabled: h.Enabled, Managed: h.Managed, Trust: h.Trust, Hash: h.Hash,
		})
	}
	return out, nil
}

// CodexHookSet switches a hook on or off (enabled is nil to leave it), or
// trusts the content it has now (trustHash, as listed).
func (r *AgentRuntime) CodexHookSet(key string, enabled *bool, trustHash string) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.SetHook(ctx, key, enabled, trustHash) })
}

// CodexMcpView is an MCP server Codex has.
type CodexMcpView struct {
	Name       string `json:"name"`
	Status     string `json:"status,omitempty"`
	Auth       string `json:"auth,omitempty"`
	Tools      int    `json:"tools"`
	Error      string `json:"error,omitempty"`
	PluginID   string `json:"pluginId,omitempty"`
	Transport  string `json:"transport,omitempty"`
	Target     string `json:"target,omitempty"`
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"` // in config.toml, so it can be removed
}

// CodexMcp lists Codex's MCP servers and how each is doing.
func (r *AgentRuntime) CodexMcp(cwd string) ([]CodexMcpView, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexReadTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return nil, err
	}
	servers, err := client.ListMcp(ctx, cwd)
	if err != nil {
		return nil, err
	}
	out := make([]CodexMcpView, 0, len(servers))
	for _, s := range servers {
		out = append(out, CodexMcpView{
			Name: s.Name, Status: s.Status, Auth: s.Auth, Tools: s.Tools, Error: s.ToolsError, PluginID: s.PluginID,
			Transport: s.Transport, Target: s.Target, Enabled: s.Enabled, Configured: s.Transport != "",
		})
	}
	return out, nil
}

// CodexMcpSetEnabled switches a configured MCP server on or off.
func (r *AgentRuntime) CodexMcpSetEnabled(name string, enabled bool) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.SetMcpEnabled(ctx, name, enabled) })
}

// CodexMcpAdd adds a stdio server (command and args) or an HTTP one (url).
func (r *AgentRuntime) CodexMcpAdd(name, command string, args []string, url string) error {
	command, url = strings.TrimSpace(command), strings.TrimSpace(url)
	conf := map[string]any{}
	switch {
	case command != "" && url != "":
		return errors.New("an MCP server has a command or a URL, not both")
	case command != "":
		conf["command"] = command
		if len(args) > 0 {
			conf["args"] = args
		}
	case url != "":
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
			return fmt.Errorf("%q is not a web address", url)
		}
		conf["url"] = url
	default:
		return errors.New("give a command to run or a URL")
	}
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.AddMcp(ctx, name, conf) })
}

// CodexMcpRemove removes a configured MCP server.
func (r *AgentRuntime) CodexMcpRemove(name string) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.RemoveMcp(ctx, name) })
}

// CodexMcpReload makes Codex start its MCP servers again from the config.
func (r *AgentRuntime) CodexMcpReload() error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.ReloadMcp(ctx) })
}

// CodexMcpLogin starts a server's OAuth login and returns where to finish it.
func (r *AgentRuntime) CodexMcpLogin(name string) (string, error) {
	var url string
	err := r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error {
		var err error
		url, err = c.McpLoginURL(ctx, name)
		return err
	})
	return url, err
}

// CodexSkillRow is a skill in the Skills tab, disabled ones included.
type CodexSkillRow struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope,omitempty"`
	Path        string `json:"path,omitempty"`
	PluginID    string `json:"pluginId,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// CodexSkillList lists every skill Codex has for cwd, on or off.
func (r *AgentRuntime) CodexSkillList(cwd string) ([]CodexSkillRow, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexSkillsTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return nil, err
	}
	skills, err := client.ListSkills(ctx, cwd)
	if err != nil {
		return nil, err
	}
	out := make([]CodexSkillRow, 0, len(skills))
	for _, s := range skills {
		out = append(out, CodexSkillRow{Name: s.Name, Title: s.Title, Description: s.Description, Scope: s.Scope,
			Path: s.Path, PluginID: s.PluginID, Enabled: s.Enabled})
	}
	return out, nil
}

// CodexSkillSet switches a skill on or off.
func (r *AgentRuntime) CodexSkillSet(name, path string, enabled bool) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.SetSkillEnabled(ctx, name, path, enabled) })
}

// CodexAppRow is an app (a ChatGPT connector) Codex can call.
type CodexAppRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Callable bool   `json:"callable"`
}

// CodexApps lists the apps installed for the account.
func (r *AgentRuntime) CodexApps() ([]CodexAppRow, error) {
	ctx, cancel := context.WithTimeout(r.sideCtx, codexReadTimeout)
	defer cancel()
	client, err := r.codex.Client(ctx)
	if err != nil {
		return nil, err
	}
	apps, err := client.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CodexAppRow, 0, len(apps))
	for _, a := range apps {
		out = append(out, CodexAppRow{ID: a.ID, Name: a.Name, Enabled: a.Enabled, Callable: a.Callable})
	}
	return out, nil
}

// CodexAppSet switches an app on or off.
func (r *AgentRuntime) CodexAppSet(id string, enabled bool) error {
	return r.codexWrite(codexReadTimeout, func(ctx context.Context, c *codex.Client) error { return c.SetAppEnabled(ctx, id, enabled) })
}
