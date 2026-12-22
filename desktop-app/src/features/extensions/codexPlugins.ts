// codexPlugins.ts is the Extensions hub's Plugins tab: Codex's plugins and the
// marketplaces they come from. List what is installed, what is featured and
// everything on offer; install, update, remove and switch plugins; look inside
// one before installing it; add, upgrade and remove marketplaces. Everything
// goes through Codex's own app-server, so what happens here is what
// `codex plugin` would do.

import * as api from "../../core/api";
import { $ } from "../../core/dom";
import { escapeHtml } from "../../core/format";
import type { CodexMarketplace, CodexPlugin, CodexPluginDetail, CodexPluginList } from "../../core/types";
import { icon } from "../../icons";
import { toast } from "../../ui/toast";
import type { ExtScope } from "./hub";
import {
  codexProblem,
  emptyHtml,
  errText,
  hubCwd,
  safeUrl,
  setTabCount,
  switchHtml,
  tileHtml,
  withFocus,
} from "./parts";

type Filter = "installed" | "featured" | "all";

let list: CodexPluginList | null = null;
let loadedCwd = "";
let loading = 0;
let filter: Filter = "installed";
let query = "";
let marketsOpen = false;
let scopeNow: ExtScope = "codex";
let wired = false;
// pendingRemove is the plugin (or marketplace) whose row is asking "Remove?",
// so one stray click on a trash icon cannot uninstall anything.
let pendingRemove = "";
const busy = new Set<string>();
// note is a message the last action left, such as an app to sign in to.
let note: { text: string; links: { label: string; url: string }[] } | null = null;
let detail: { plugin: CodexPlugin; data: CodexPluginDetail | null; error: string } | null = null;
let addDraft = { source: "", ref: "", busy: false };

const host = (): HTMLElement => $("#extPanePlugins");

const FILTER_LABEL: Record<Filter, string> = { installed: "Installed", featured: "Featured", all: "All" };

const allPlugins = (): CodexPlugin[] => (list?.marketplaces ?? []).flatMap((m) => m.plugins);
const marketOf = (p: CodexPlugin): CodexMarketplace | undefined =>
  list?.marketplaces.find((m) => m.name === p.marketplace);

// targetOf names a plugin to Codex: by its marketplace file when it has one,
// by the marketplace's name when the marketplace is remote.
function targetOf(p: CodexPlugin): { marketplacePath?: string; remoteMarketplace?: string; name: string } {
  const path = marketOf(p)?.path;
  return path ? { marketplacePath: path, name: p.name } : { remoteMarketplace: p.marketplace, name: p.name };
}

// pluginDetailOpen and closePluginDetail let the hub treat the detail panel as
// its innermost layer.
export const pluginDetailOpen = (): boolean => detail !== null;
export function closePluginDetail(): void {
  if (!detail) return;
  detail = null;
  paintDetail();
}

function matches(p: CodexPlugin): boolean {
  if (filter === "installed" && !p.installed) return false;
  if (filter === "featured" && !p.featured) return false;
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [p.displayName, p.name, p.description, p.developer, p.category, p.marketplace]
    .filter(Boolean)
    .some((field) => field!.toLowerCase().includes(q));
}

function shown(): CodexPlugin[] {
  return allPlugins()
    .filter(matches)
    .sort(
      (a, b) =>
        Number(b.installed) - Number(a.installed) ||
        Number(b.updateAvailable ?? false) - Number(a.updateAvailable ?? false) ||
        a.displayName.localeCompare(b.displayName),
    );
}

// ---- loading ----

export async function loadCodexPlugins(scope: ExtScope): Promise<void> {
  wire();
  scopeNow = scope;
  const mine = ++loading;
  const cwd = hubCwd();
  if (!list || cwd !== loadedCwd) {
    // First time, or another folder: nothing to show yet.
    host().innerHTML = emptyHtml("Loading plugins…");
  } else {
    paintAll();
  }
  try {
    const next = await api.codexPlugins(cwd);
    if (mine !== loading) return;
    list = next;
    loadedCwd = cwd;
    paintAll();
  } catch (error) {
    if (mine !== loading) return;
    if (!list) host().innerHTML = emptyHtml(codexProblem(error), "error");
    else toast(`Could not refresh plugins: ${errText(error)}`, "error");
  }
}

// refresh reloads the list after a change without blanking the screen.
async function refresh(): Promise<void> {
  const mine = ++loading;
  try {
    const next = await api.codexPlugins(hubCwd());
    if (mine !== loading) return;
    list = next;
    if (detail) {
      const fresh = allPlugins().find((p) => p.id === detail!.plugin.id);
      if (fresh) detail.plugin = fresh;
    }
    paintAll();
  } catch (error) {
    if (mine === loading) toast(`Could not refresh plugins: ${errText(error)}`, "error");
  }
}

// ---- painting ----

function catalogNotes(): string {
  const errors = list?.errors ?? [];
  if (!errors.length) return "";
  const friendly = errors.map((e) =>
    /authentication required|sign in|login/i.test(e)
      ? "Sign in to ChatGPT in Codex (run codex login) to see your workspace's plugins."
      : e,
  );
  const unique = [...new Set(friendly)];
  return `<div class="ext-note is-warn" role="status">${unique.map(escapeHtml).join("<br>")}</div>`;
}

function skeleton(): string {
  const scopeBanner =
    scopeNow === "paladin"
      ? `<div class="ext-note" role="note">Plugins are Codex's. Paladin's own agent doesn't use them, so they apply to Codex sessions only.</div>`
      : "";
  return (
    scopeBanner +
    `<div class="ext-toolbar">` +
    `<input id="extPluginSearch" class="ext-search" type="search" placeholder="Search plugins" aria-label="Search plugins" value="${escapeHtml(query)}">` +
    `<div class="ext-chips" role="group" aria-label="Show">${(["installed", "featured", "all"] as Filter[])
      .map((f) => `<button type="button" class="ext-chip" data-plugin-filter="${f}"></button>`)
      .join("")}</div>` +
    `<button type="button" class="mcp-btn" data-plugin-markets aria-expanded="${marketsOpen}">${icon("layers", "h-3.5 w-3.5")}Marketplaces</button>` +
    `<button type="button" class="mcp-icon-btn" data-plugin-refresh title="Refresh" aria-label="Refresh plugins">${icon("repeat", "h-3.5 w-3.5")}</button>` +
    `</div>` +
    `<div id="extPluginNotes"></div>` +
    `<div id="extPluginMarkets"></div>` +
    `<div id="extPluginResults" aria-live="polite"></div>`
  );
}

function paintAll(): void {
  withFocus(host(), drawAll);
}

function drawAll(): void {
  const root = host();
  // The toolbar is drawn once and kept, so typing in the search box never
  // loses focus; only the parts below it change.
  if (!root.querySelector("#extPluginSearch") || root.dataset.scope !== scopeNow) {
    root.innerHTML = skeleton();
    root.dataset.scope = scopeNow;
  }
  paintNotes();
  paintMarkets();
  paintResults();
  paintDetail();
}

function paintNotes(): void {
  const el = host().querySelector<HTMLElement>("#extPluginNotes");
  if (!el) return;
  let html = catalogNotes();
  if (note) {
    const links = note.links
      .map(
        (l) =>
          `<button type="button" class="mcp-btn" data-plugin-link="${escapeHtml(l.url)}">${escapeHtml(l.label)}</button>`,
      )
      .join(" ");
    html +=
      `<div class="ext-note is-ok" role="status"><span>${escapeHtml(note.text)}</span>${links}` +
      `<button type="button" class="mcp-icon-btn" data-plugin-dismiss aria-label="Dismiss">${icon("xmark", "h-3.5 w-3.5")}</button></div>`;
  }
  el.innerHTML = html;
}

function paintResults(): void {
  const el = host().querySelector<HTMLElement>("#extPluginResults");
  if (!el) return;
  const all = allPlugins();
  setTabCount("plugins", all.filter((p) => p.installed).length);
  const counts: Record<Filter, number> = {
    installed: all.filter((p) => p.installed).length,
    featured: all.filter((p) => p.featured).length,
    all: all.length,
  };
  for (const chip of Array.from(host().querySelectorAll<HTMLButtonElement>("[data-plugin-filter]"))) {
    const f = chip.dataset.pluginFilter as Filter;
    chip.textContent = `${FILTER_LABEL[f]} ${counts[f]}`;
    chip.classList.toggle("is-on", f === filter);
    chip.setAttribute("aria-pressed", String(f === filter));
  }
  const rows = shown();
  if (!rows.length) {
    el.innerHTML = emptyHtml(
      query
        ? `Nothing matches “${query}”.`
        : filter === "installed"
          ? "No plugins installed yet. Look through Featured or All, or add a marketplace."
          : filter === "featured"
            ? "No featured plugins right now. Try All."
            : "No plugins in these marketplaces.",
    );
    return;
  }
  el.innerHTML = `<ul class="ext-grid">${rows.map(card).join("")}</ul>`;
}

function badges(p: CodexPlugin): string {
  const out: string[] = [];
  if (p.updateAvailable) out.push(`<span class="mcp-badge is-update">Update available</span>`);
  if (p.featured) out.push(`<span class="mcp-badge">Featured</span>`);
  if (p.category) out.push(`<span class="mcp-badge is-muted">${escapeHtml(p.category)}</span>`);
  if (!p.installed && p.signInOnInstall) out.push(`<span class="mcp-badge is-muted">Needs sign-in</span>`);
  return out.join("");
}

function actions(p: CodexPlugin, inDetail: boolean): string {
  const working = busy.has(p.id);
  const name = escapeHtml(p.displayName);
  const dis = working ? ' aria-disabled="true"' : "";
  if (!p.installed) {
    const label = working ? "Installing…" : "Install";
    const blocked = !p.installable
      ? `<span class="ext-blocked">${escapeHtml(p.blocked ?? "Not available")}</span>`
      : "";
    return (
      blocked +
      `<button type="button" class="mcp-btn is-primary" data-plugin-install="${escapeHtml(p.id)}"${p.installable ? dis : " disabled"} aria-label="Install ${name}">${label}</button>`
    );
  }
  const confirming = pendingRemove === p.id;
  const remove = confirming
    ? `<span class="mcp-remove-confirm"><button type="button" class="mcp-btn" data-plugin-remove-cancel>Cancel</button>` +
      `<button type="button" class="mcp-btn is-danger" data-plugin-remove="${escapeHtml(p.id)}"${dis}>Remove</button></span>`
    : `<button type="button" class="mcp-icon-btn mcp-trash" data-plugin-remove-ask="${escapeHtml(p.id)}" title="Remove ${name}" aria-label="Remove ${name}"${dis}>${icon("trash", "h-3.5 w-3.5")}</button>`;
  const update = p.updateAvailable
    ? `<button type="button" class="mcp-btn is-primary" data-plugin-install="${escapeHtml(p.id)}"${dis}>${working ? "Updating…" : "Update"}</button>`
    : "";
  const state = `<span class="ext-state${p.enabled ? " is-on" : ""}">${p.enabled ? "Enabled" : "Off"}</span>`;
  const toggle = switchHtml(
    `data-plugin-toggle="${escapeHtml(p.id)}"`,
    p.enabled,
    `${p.enabled ? "Turn off" : "Turn on"} ${p.displayName}`,
    working,
  );
  return `${inDetail ? "" : state}${update}${remove}${toggle}`;
}

function card(p: CodexPlugin): string {
  const meta = [
    p.developer,
    p.installed && p.installedVersion ? `v${p.installedVersion}` : p.version ? `v${p.version}` : "",
    p.marketplace,
  ]
    .filter(Boolean)
    .map((m) => escapeHtml(m!))
    .join(" · ");
  return (
    `<li class="ext-card${busy.has(p.id) ? " is-busy" : ""}" data-plugin="${escapeHtml(p.id)}" data-row="${escapeHtml(p.id)}">` +
    `<div class="ext-card-head">${tileHtml(p.displayName, p.brand)}` +
    `<div class="ext-card-title"><button type="button" class="ext-card-name" data-plugin-open="${escapeHtml(p.id)}">${escapeHtml(p.displayName)}</button>` +
    `<div class="ext-card-meta">${meta}</div></div></div>` +
    `<p class="ext-card-desc">${escapeHtml(p.description ?? "")}</p>` +
    `<div class="ext-card-badges">${badges(p)}</div>` +
    `<div class="ext-card-actions">${actions(p, false)}</div>` +
    `</li>`
  );
}

// ---- marketplaces ----

function marketRow(m: CodexMarketplace): string {
  const confirming = pendingRemove === `market:${m.name}`;
  const upgrade = m.upgradable
    ? `<button type="button" class="mcp-btn" data-market-upgrade="${escapeHtml(m.name)}"${busy.has(`market:${m.name}`) ? ' aria-disabled="true"' : ""}>${busy.has(`market:${m.name}`) ? "Upgrading…" : "Upgrade"}</button>`
    : "";
  const remove = !m.removable
    ? ""
    : confirming
      ? `<span class="mcp-remove-confirm"><button type="button" class="mcp-btn" data-plugin-remove-cancel>Cancel</button>` +
        `<button type="button" class="mcp-btn is-danger" data-market-remove="${escapeHtml(m.name)}">Remove</button></span>`
      : `<button type="button" class="mcp-icon-btn mcp-trash" data-market-remove-ask="${escapeHtml(m.name)}" title="Remove ${escapeHtml(m.displayName)}" aria-label="Remove marketplace ${escapeHtml(m.displayName)}">${icon("trash", "h-3.5 w-3.5")}</button>`;
  const where = m.source
    ? ` · <span class="ext-market-src" title="${escapeHtml(m.source)}">${escapeHtml(m.source)}</span>`
    : "";
  return (
    `<li class="ext-market"><div class="ext-market-main"><strong>${escapeHtml(m.displayName)}</strong>` +
    `<span class="ext-market-meta">${m.plugins.length} ${m.plugins.length === 1 ? "plugin" : "plugins"}${where}</span></div>` +
    `<div class="ext-market-actions">${upgrade}${remove}</div></li>`
  );
}

function paintMarkets(): void {
  withFocus(host(), drawMarkets);
}

function drawMarkets(): void {
  const el = host().querySelector<HTMLElement>("#extPluginMarkets");
  if (!el) return;
  host().querySelector("[data-plugin-markets]")?.setAttribute("aria-expanded", String(marketsOpen));
  if (!marketsOpen) {
    el.innerHTML = "";
    return;
  }
  const markets = list?.marketplaces ?? [];
  const anyGit = markets.some((m) => m.upgradable);
  el.innerHTML =
    `<div class="ext-markets"><div class="mem-title">Marketplaces</div>` +
    `<div class="mem-blurb">A marketplace is a catalog of plugins. Add one from a Git URL, an <code>owner/repo</code> on GitHub, or a folder on this machine.</div>` +
    `<ul class="ext-market-list">${markets.map(marketRow).join("")}</ul>` +
    `<form class="ext-market-add" data-market-add>` +
    `<input name="source" class="ext-search" placeholder="owner/repo, a Git URL or a folder" aria-label="Marketplace source" value="${escapeHtml(addDraft.source)}" autocomplete="off" spellcheck="false">` +
    `<input name="ref" class="ext-search ext-ref" placeholder="Branch or tag (optional)" aria-label="Branch or tag" value="${escapeHtml(addDraft.ref)}" autocomplete="off" spellcheck="false">` +
    `<button type="submit" class="mcp-btn is-primary"${addDraft.busy ? " disabled" : ""}>${addDraft.busy ? "Adding…" : "Add marketplace"}</button>` +
    `<button type="button" class="mcp-btn" data-market-upgrade-all${!anyGit ? " disabled" : busy.has("market:*") ? ' aria-disabled="true"' : ""}>${busy.has("market:*") ? "Upgrading…" : "Upgrade all"}</button>` +
    `</form></div>`;
}

// ---- detail ----

function paintDetail(): void {
  withFocus($("#extPluginDetail"), drawDetail);
}

function drawDetail(): void {
  const el = $("#extPluginDetail");
  if (!el) return;
  if (!detail) {
    el.hidden = true;
    el.innerHTML = "";
    return;
  }
  const p = detail.plugin;
  const d = detail.data;
  const links = d
    ? (
        [
          ["Website", safeUrl(d.website)],
          ["Privacy policy", safeUrl(d.privacy)],
          ["Terms", safeUrl(d.terms)],
        ] as const
      )
        .filter(([, url]) => url)
        .map(
          ([label, url]) =>
            `<button type="button" class="ext-link" data-plugin-link="${escapeHtml(url)}">${label}${icon("external", "h-3 w-3")}</button>`,
        )
        .join("")
    : "";
  const list = (title: string, items: string[]): string =>
    items.length
      ? `<div class="ext-detail-sec"><h4>${title}</h4><ul>${items.map((i) => `<li>${i}</li>`).join("")}</ul></div>`
      : "";
  const brings = d
    ? list(
        "Skills",
        d.skills.map(
          (s) =>
            `<code>${escapeHtml(s.name)}</code>${s.description ? ` <span>${escapeHtml(s.description)}</span>` : ""}`,
        ),
      ) +
      list(
        "MCP servers",
        d.mcpServers.map((s) => `<code>${escapeHtml(s)}</code>`),
      ) +
      list(
        "Hooks",
        d.hooks.map((h) => escapeHtml(h)),
      ) +
      list(
        "Apps",
        d.apps.map((a) => escapeHtml(a)),
      ) +
      list(
        "Try asking",
        (d.defaultPrompts ?? []).map((t) => escapeHtml(t)),
      )
    : detail.error
      ? emptyHtml(detail.error, "error")
      : emptyHtml("Loading what it includes…");
  el.hidden = false;
  el.innerHTML =
    `<div class="ext-detail-head">${tileHtml(p.displayName, p.brand, d?.logo)}` +
    `<div class="ext-card-title"><h3>${escapeHtml(p.displayName)}</h3>` +
    `<div class="ext-card-meta">${[
      p.developer,
      p.installedVersion ? `v${p.installedVersion}` : p.version ? `v${p.version}` : "",
      p.marketplace,
    ]
      .filter(Boolean)
      .map((m) => escapeHtml(m!))
      .join(" · ")}</div></div>` +
    `<button type="button" class="mcp-icon-btn" data-plugin-detail-close aria-label="Close details">${icon("xmark", "h-3.5 w-3.5")}</button></div>` +
    `<div class="ext-card-badges">${badges(p)}</div>` +
    `<p class="ext-detail-desc">${escapeHtml(d?.longDescription || d?.description || p.description || "")}</p>` +
    `<div class="ext-detail-actions">${actions(p, true)}</div>` +
    (links ? `<div class="ext-links">${links}</div>` : "") +
    brings;
}

async function openDetail(p: CodexPlugin): Promise<void> {
  detail = { plugin: p, data: null, error: "" };
  paintDetail();
  const mine = detail;
  try {
    const data = await api.codexPluginRead(targetOf(p));
    if (detail !== mine) return;
    detail.data = data;
  } catch (error) {
    if (detail !== mine) return;
    detail.error = `Couldn't read this plugin: ${errText(error)}`;
  }
  paintDetail();
}

// ---- actions ----

async function run(id: string, what: string, work: () => Promise<void>): Promise<void> {
  if (busy.has(id)) return;
  busy.add(id);
  paintAll();
  try {
    await work();
  } catch (error) {
    toast(`Could not ${what}: ${errText(error)}`, "error");
  } finally {
    busy.delete(id);
    paintAll();
  }
}

const find = (id: string): CodexPlugin | undefined => allPlugins().find((p) => p.id === id);

async function install(p: CodexPlugin): Promise<void> {
  const updating = p.installed;
  await run(p.id, `${updating ? "update" : "install"} ${p.displayName}`, async () => {
    const result = await api.codexPluginInstall(targetOf(p));
    const apps = result.appsToSignIn;
    note = {
      text: apps.length
        ? `${p.displayName} ${updating ? "updated" : "installed"}. Sign in to ${apps.map((a) => a.name).join(", ")} to finish setting it up.`
        : `${p.displayName} ${updating ? "updated" : "installed"}. Codex sessions already running may need to be restarted to use it.`,
      links: apps
        .filter((a) => safeUrl(a.installUrl))
        .map((a) => ({ label: `Sign in to ${a.name}`, url: a.installUrl! })),
    };
    await refresh();
  });
}

async function uninstall(p: CodexPlugin): Promise<void> {
  pendingRemove = "";
  await run(p.id, `remove ${p.displayName}`, async () => {
    await api.codexPluginUninstall(p.id);
    toast(`${p.displayName} removed`);
    await refresh();
  });
}

async function toggle(p: CodexPlugin): Promise<void> {
  const next = !p.enabled;
  await run(p.id, `turn ${p.displayName} ${next ? "on" : "off"}`, async () => {
    await api.codexPluginSetEnabled(p.id, next);
    p.enabled = next;
  });
}

async function addMarketplace(): Promise<void> {
  if (addDraft.busy) return;
  const source = addDraft.source.trim();
  if (!source) {
    toast("Enter a Git URL, an owner/repo or a folder", "error");
    return;
  }
  addDraft.busy = true;
  paintMarkets();
  try {
    const ref = addDraft.ref.trim();
    const result = await api.codexMarketplaceAdd(source, ref || undefined);
    toast(result.alreadyAdded ? `${result.name} was already added` : `Added ${result.name}`);
    addDraft = { source: "", ref: "", busy: false };
    await refresh();
  } catch (error) {
    addDraft.busy = false;
    paintMarkets();
    toast(`Could not add the marketplace: ${errText(error)}`, "error");
  }
}

async function upgradeMarkets(name?: string): Promise<void> {
  const key = `market:${name ?? "*"}`;
  busy.add(key);
  paintMarkets();
  try {
    const result = await api.codexMarketplaceUpgrade(name);
    if (result.failed.length) toast(`Could not upgrade: ${result.failed.join("; ")}`, "error");
    else toast(result.upgraded.length ? `Upgraded ${result.upgraded.join(", ")}` : "Everything is up to date");
    await refresh();
  } catch (error) {
    toast(`Could not upgrade: ${errText(error)}`, "error");
  } finally {
    busy.delete(key);
    paintMarkets();
  }
}

async function removeMarketplace(name: string): Promise<void> {
  pendingRemove = "";
  try {
    await api.codexMarketplaceRemove(name);
    toast(`Removed ${name}`);
    await refresh();
  } catch (error) {
    toast(`Could not remove ${name}: ${errText(error)}`, "error");
    paintMarkets();
  }
}

// ---- events ----

function onClick(event: MouseEvent): void {
  const t = event.target as HTMLElement;
  const attr = (name: string): string | undefined =>
    t.closest<HTMLElement>(`[${name}]`)?.getAttribute(name) ?? undefined;
  const filterTo = attr("data-plugin-filter");
  if (filterTo) {
    filter = filterTo as Filter;
    paintResults();
    return;
  }
  if (t.closest("[data-plugin-refresh]")) return void refresh();
  if (t.closest("[data-plugin-markets]")) {
    marketsOpen = !marketsOpen;
    paintMarkets();
    return;
  }
  if (t.closest("[data-plugin-dismiss]")) {
    note = null;
    paintNotes();
    return;
  }
  const link = attr("data-plugin-link");
  if (link !== undefined) {
    if (safeUrl(link)) void api.openExternalPage(link);
    return;
  }
  if (t.closest("[data-plugin-detail-close]")) return closePluginDetail();
  const open = attr("data-plugin-open");
  if (open) {
    const p = find(open);
    if (p) void openDetail(p);
    return;
  }
  const inst = attr("data-plugin-install");
  if (inst) {
    const p = find(inst);
    if (p) void install(p);
    return;
  }
  const ask = attr("data-plugin-remove-ask");
  if (ask) {
    pendingRemove = ask;
    paintAll();
    return;
  }
  const askMarket = attr("data-market-remove-ask");
  if (askMarket) {
    pendingRemove = `market:${askMarket}`;
    paintMarkets();
    return;
  }
  if (t.closest("[data-plugin-remove-cancel]")) {
    pendingRemove = "";
    paintAll();
    return;
  }
  const rem = attr("data-plugin-remove");
  if (rem) {
    const p = find(rem);
    if (p) void uninstall(p);
    return;
  }
  const remMarket = attr("data-market-remove");
  if (remMarket) return void removeMarketplace(remMarket);
  const up = attr("data-market-upgrade");
  if (up) return void upgradeMarkets(up);
  if (t.closest("[data-market-upgrade-all]")) return void upgradeMarkets();
  const tog = attr("data-plugin-toggle");
  if (tog) {
    const p = find(tog);
    if (p) void toggle(p);
  }
}

function wire(): void {
  if (wired) return;
  wired = true;
  const root = host();
  root.addEventListener("click", onClick);
  // The detail panel sits beside the pane, not inside it, and has the same buttons.
  $("#extPluginDetail").addEventListener("click", onClick);
  root.addEventListener("input", (event) => {
    const t = event.target as HTMLInputElement;
    if (t.id === "extPluginSearch") {
      query = t.value;
      paintResults();
    } else if (t.name === "source") addDraft.source = t.value;
    else if (t.name === "ref") addDraft.ref = t.value;
  });
  root.addEventListener("submit", (event) => {
    event.preventDefault();
    if ((event.target as HTMLElement).closest("[data-market-add]")) void addMarketplace();
  });
}
