// codexMcp.ts is the hub's MCP tab for Codex: the MCP servers Codex has, from
// its own config and from plugins, how each is doing, and the controls to sign
// in to one, switch one off, add one or remove one. It looks like Paladin's own
// MCP pane on purpose: it is the same job for a different agent.

import * as api from "../../core/api";
import { $ } from "../../core/dom";
import { escapeHtml } from "../../core/format";
import type { CodexMcpServer } from "../../core/types";
import { icon } from "../../icons";
import { toast } from "../../ui/toast";
import {
  codexProblem,
  emptyHtml,
  errText,
  hubCwd,
  ownerLabel,
  safeUrl,
  setTabCount,
  switchHtml,
  withFocus,
} from "./parts";

let servers: CodexMcpServer[] | null = null;
let loading = 0;
let loadedCwd = "";
let wired = false;
const busy = new Set<string>();
let pendingRemove = "";
let adding = false;
let draft = { name: "", target: "", busy: false, error: "" };

const host = (): HTMLElement => $("#extMcpCodex");

// stateOf maps Codex's runtime status onto the look of an MCP card.
function stateOf(s: CodexMcpServer): { key: string; label: string } {
  if (!s.enabled) return { key: "disabled", label: "Disabled" };
  switch (s.status) {
    case "connected":
      return { key: "ready", label: `Ready · ${s.tools} ${s.tools === 1 ? "tool" : "tools"}` };
    case "starting":
      return { key: "starting", label: "Starting…" };
    case "failed":
      return { key: "failed", label: "Failed" };
    case "authenticationRequired":
      return { key: "untrusted", label: "Needs sign-in" };
    case "disabled":
      return { key: "disabled", label: "Disabled" };
    default:
      return s.error
        ? { key: "failed", label: "Failed" }
        : { key: "stopped", label: s.tools ? `Idle · ${s.tools} tools` : "Idle · starts on first use" };
  }
}

// splitCommand splits a command line into words, keeping quoted text together.
function splitCommand(line: string): string[] {
  const words: string[] = [];
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g;
  for (let m = re.exec(line); m; m = re.exec(line)) words.push(m[1] ?? m[2] ?? m[3] ?? "");
  return words;
}

function needsLogin(s: CodexMcpServer): boolean {
  return s.enabled && (s.status === "authenticationRequired" || s.auth === "notLoggedIn");
}

function row(s: CodexMcpServer): string {
  const st = stateOf(s);
  const working = busy.has(s.name);
  const dis = working ? ' aria-disabled="true"' : "";
  const name = escapeHtml(s.name);
  const meta = [s.transport, s.target]
    .filter(Boolean)
    .map((m) => escapeHtml(m!))
    .join(" · ");
  const owner = s.pluginId
    ? `<span class="mcp-badge is-muted">${escapeHtml(ownerLabel(s.pluginId, ""))}</span>`
    : !s.configured
      ? `<span class="mcp-badge is-muted">Built in</span>`
      : "";
  const login = needsLogin(s)
    ? `<button type="button" class="mcp-btn is-primary" data-cmcp-login="${name}"${dis}>Sign in</button>`
    : "";
  const remove = !s.configured
    ? ""
    : pendingRemove === s.name
      ? `<span class="mcp-remove-confirm"><button type="button" class="mcp-btn" data-cmcp-remove-cancel>Cancel</button>` +
        `<button type="button" class="mcp-btn is-danger" data-cmcp-remove="${name}"${dis}>Delete</button></span>`
      : `<button type="button" class="mcp-icon-btn mcp-trash" data-cmcp-remove-ask="${name}" title="Remove ${name} from Codex's config" aria-label="Remove ${name}"${dis}>${icon("trash", "h-3.5 w-3.5")}</button>`;
  // A server a plugin brings is switched with its plugin, not here.
  const toggle = s.configured
    ? switchHtml(`data-cmcp-toggle="${name}"`, s.enabled, `${s.enabled ? "Disable" : "Enable"} ${s.name}`, working)
    : "";
  return (
    `<li class="mcp-server${working ? " is-busy" : ""}" data-state="${st.key}" data-row="${name}">` +
    `<div class="mcp-server-head"><span class="mcp-dot" aria-hidden="true"></span>` +
    `<span class="mcp-name">${name}</span>` +
    (meta ? `<span class="mcp-meta" title="${meta}">${meta}</span>` : "") +
    `<span class="mcp-state">${escapeHtml(st.label)}</span>${owner}` +
    `<span class="mcp-actions">${login}${remove}${toggle}</span></div>` +
    (s.error ? `<div class="mcp-error">${escapeHtml(s.error)}</div>` : "") +
    `</li>`
  );
}

function addForm(): string {
  if (!adding) return "";
  return (
    `<form class="mcp-editor ext-add" data-cmcp-add>` +
    `<div class="mcp-paste-title">${icon("sl-plug", "h-3.5 w-3.5")}Add an MCP server to Codex</div>` +
    `<div class="ext-add-row"><input name="name" class="ext-search" placeholder="Name, e.g. docs" aria-label="Server name" value="${escapeHtml(draft.name)}" autocomplete="off" spellcheck="false">` +
    `<input name="target" class="ext-search ext-grow" placeholder="A command, e.g. npx -y @acme/mcp, or an https:// URL" aria-label="Command or URL" value="${escapeHtml(draft.target)}" autocomplete="off" spellcheck="false"></div>` +
    (draft.error ? `<div class="mcp-editor-error">${escapeHtml(draft.error)}</div>` : "") +
    `<div class="mcp-editor-actions"><span class="mcp-editor-hint">It is written to Codex's own config, so Codex sessions everywhere see it.</span>` +
    `<button type="button" class="mcp-btn" data-cmcp-add-cancel>Cancel</button>` +
    `<button type="submit" class="mcp-btn is-primary"${draft.busy ? " disabled" : ""}>${draft.busy ? "Adding…" : "Add"}</button></div></form>`
  );
}

function paint(): void {
  withFocus(host(), draw);
}

function draw(): void {
  const root = host();
  if (!servers) return;
  setTabCount("mcp", servers.length);
  const list = servers.length
    ? `<ul class="mcp-list">${servers.map(row).join("")}</ul>`
    : emptyHtml("Codex has no MCP servers. Add one, or install a plugin that brings its own.");
  root.innerHTML =
    `<div class="ext-toolbar"><div class="mem-title ext-grow">Codex MCP servers</div>` +
    `<button type="button" class="mcp-btn is-primary" data-cmcp-add-open>Add server</button>` +
    `<button type="button" class="mcp-btn" data-cmcp-reload>${icon("repeat", "h-3.5 w-3.5")}Reload all</button></div>` +
    addForm() +
    list;
}

export async function loadCodexMcp(): Promise<void> {
  wire();
  const mine = ++loading;
  const cwd = hubCwd();
  // Another folder has its own servers: do not show the last one's while loading.
  if (cwd !== loadedCwd) servers = null;
  if (!servers) host().innerHTML = emptyHtml("Loading MCP servers…");
  try {
    const next = await api.codexMcp(cwd);
    if (mine !== loading) return;
    servers = next;
    loadedCwd = cwd;
    paint();
  } catch (error) {
    if (mine !== loading) return;
    host().innerHTML = emptyHtml(codexProblem(error), "error");
  }
}

async function act(name: string, what: string, work: () => Promise<void>): Promise<void> {
  if (busy.has(name)) return;
  busy.add(name);
  paint();
  try {
    await work();
  } catch (error) {
    toast(`Could not ${what}: ${errText(error)}`, "error");
    busy.delete(name);
    paint();
    return;
  }
  // The change is made; reading the list again is a separate step, and a
  // newer load must not be overwritten by this older answer.
  const mine = ++loading;
  try {
    const next = await api.codexMcp(hubCwd());
    if (mine === loading) servers = next;
  } catch (error) {
    toast(`Done, but could not refresh the list: ${errText(error)}`, "error");
  }
  busy.delete(name);
  paint();
}

async function submitAdd(): Promise<void> {
  if (draft.busy) return;
  const name = draft.name.trim();
  const target = draft.target.trim();
  if (!name || !target) {
    draft.error = "Give the server a name and a command or URL.";
    paint();
    return;
  }
  if (!/^[A-Za-z0-9_-]{1,64}$/.test(name)) {
    draft.error = "A name can use letters, digits, - and _ (up to 64).";
    paint();
    return;
  }
  const server: { name: string; command?: string; args?: string[]; url?: string } = { name };
  if (/^https?:\/\//i.test(target)) {
    if (!safeUrl(target)) {
      draft.error = "That isn't a valid web address.";
      paint();
      return;
    }
    server.url = target;
  } else {
    const [command, ...args] = splitCommand(target);
    if (!command) {
      draft.error = "Give a command to run.";
      paint();
      return;
    }
    server.command = command;
    if (args.length) server.args = args;
  }
  draft.busy = true;
  draft.error = "";
  paint();
  try {
    await api.codexMcpAdd(server);
    adding = false;
    draft = { name: "", target: "", busy: false, error: "" };
    toast(`Added ${name}`);
    servers = await api.codexMcp(hubCwd());
  } catch (error) {
    draft.busy = false;
    draft.error = errText(error);
  }
  paint();
}

function onClick(event: MouseEvent): void {
  const t = event.target as HTMLElement;
  const attr = (n: string): string | undefined => t.closest<HTMLElement>(`[${n}]`)?.getAttribute(n) ?? undefined;
  if (t.closest("[data-cmcp-add-open]")) {
    adding = true;
    paint();
    host().querySelector<HTMLInputElement>('[name="name"]')?.focus();
    return;
  }
  if (t.closest("[data-cmcp-add-cancel]")) {
    adding = false;
    draft = { name: "", target: "", busy: false, error: "" };
    paint();
    return;
  }
  if (t.closest("[data-cmcp-reload]")) {
    void act("*", "reload MCP servers", async () => {
      await api.codexMcpReload();
      toast("Codex reloaded its MCP servers");
    });
    return;
  }
  const login = attr("data-cmcp-login");
  if (login) {
    void act(login, `sign in to ${login}`, async () => {
      const { url } = await api.codexMcpLogin(login);
      if (!safeUrl(url)) throw new Error("Codex gave no sign-in address");
      await api.openExternalPage(url);
      toast("Finish signing in in your browser, then reload the servers");
    });
    return;
  }
  const ask = attr("data-cmcp-remove-ask");
  if (ask) {
    pendingRemove = ask;
    paint();
    return;
  }
  if (t.closest("[data-cmcp-remove-cancel]")) {
    pendingRemove = "";
    paint();
    return;
  }
  const rem = attr("data-cmcp-remove");
  if (rem) {
    pendingRemove = "";
    void act(rem, `remove ${rem}`, () => api.codexMcpRemove(rem));
    return;
  }
  const tog = attr("data-cmcp-toggle");
  if (tog) {
    const s = servers?.find((x) => x.name === tog);
    if (s) void act(tog, `${s.enabled ? "disable" : "enable"} ${tog}`, () => api.codexMcpSetEnabled(tog, !s.enabled));
  }
}

function wire(): void {
  if (wired) return;
  wired = true;
  const root = host();
  root.addEventListener("click", onClick);
  root.addEventListener("input", (event) => {
    const t = event.target as HTMLInputElement;
    if (t.name === "name") draft.name = t.value;
    else if (t.name === "target") draft.target = t.value;
  });
  root.addEventListener("submit", (event) => {
    event.preventDefault();
    void submitAdd();
  });
}
