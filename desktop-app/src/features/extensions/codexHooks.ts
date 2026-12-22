// codexHooks.ts is the hub's Hooks tab for Codex: every hook Codex would run in
// this folder, wherever it came from (the user's config, the project, a
// plugin, an administrator). A hook runs a command on its own, so one that is
// new or changed stays off until the user has seen what it runs and approves it.

import * as api from "../../core/api";
import { $ } from "../../core/dom";
import { escapeHtml } from "../../core/format";
import type { CodexHook, CodexHooksReport } from "../../core/types";
import { toast } from "../../ui/toast";
import { codexProblem, emptyHtml, errText, hubCwd, ownerLabel, setTabCount, switchHtml, withFocus } from "./parts";

let report: CodexHooksReport | null = null;
let loading = 0;
let loadedCwd = "";
let wired = false;
const busy = new Set<string>();

const host = (): HTMLElement => $("#extHooksCodex");

// eventLabel turns preToolUse into "Pre tool use".
function eventLabel(event: string): string {
  const words = event.replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function sourceLabel(h: CodexHook): string {
  switch (h.source) {
    case "plugin":
      return ownerLabel(h.pluginId, "Plugin");
    case "user":
      return "Your config";
    case "project":
      return "This project";
    case "system":
      return "Built in";
    case "mdm":
    case "cloudRequirements":
    case "cloudManagedConfig":
    case "legacyManagedConfigFile":
    case "legacyManagedConfigMdm":
      return "Your organisation";
    default:
      return h.source || "Unknown";
  }
}

function what(h: CodexHook): string {
  if (h.handler === "command") return `<code class="ext-code">${escapeHtml(h.command ?? "")}</code>`;
  if (h.handler === "mcpTool")
    return `Calls <code class="ext-code">${escapeHtml(`${h.server ?? ""}.${h.tool ?? ""}`)}</code>`;
  return escapeHtml(
    h.handler === "prompt" ? "Asks the model a question" : h.handler === "agent" ? "Runs an agent" : h.handler,
  );
}

function trustCell(h: CodexHook): string {
  const key = escapeHtml(h.key);
  const working = busy.has(h.key);
  if (h.trust === "managed" || h.managed) return `<span class="mcp-badge is-muted">Managed by your organisation</span>`;
  if ((h.trust === "untrusted" || h.trust === "modified") && !h.hash) {
    return `<span class="mcp-badge is-warn">Needs approval in Codex</span>`;
  }
  if (h.trust === "untrusted" || h.trust === "modified") {
    const label = h.trust === "modified" ? "Changed since you approved it" : "Needs your approval";
    return (
      `<span class="mcp-badge is-warn">${label}</span>` +
      `<button type="button" class="mcp-btn is-primary" data-chook-trust="${key}"${working ? ' aria-disabled="true"' : ""} title="Allow Codex to run this hook as shown">${working ? "Approving…" : h.trust === "modified" ? "Approve again" : "Approve"}</button>`
    );
  }
  return "";
}

function row(h: CodexHook): string {
  const working = busy.has(h.key);
  const locked = h.managed || h.trust === "managed";
  const meta = [sourceLabel(h), h.matcher ? `matches ${h.matcher}` : "", h.timeoutSec ? `${h.timeoutSec}s limit` : ""]
    .filter(Boolean)
    .map((m) => escapeHtml(m))
    .join(" · ");
  return (
    `<li class="ext-hook${h.enabled ? "" : " is-off"}${working ? " is-busy" : ""}" data-row="${escapeHtml(h.key)}">` +
    `<div class="ext-hook-main"><div class="ext-hook-top"><span class="mcp-badge">${escapeHtml(eventLabel(h.event))}</span>` +
    `<span class="ext-hook-meta" title="${escapeHtml(h.sourcePath ?? "")}">${meta}</span></div>` +
    `<div class="ext-hook-what">${what(h)}</div></div>` +
    `<div class="ext-hook-actions">${trustCell(h)}` +
    (locked
      ? ""
      : switchHtml(
          `data-chook-toggle="${escapeHtml(h.key)}"`,
          h.enabled,
          `${h.enabled ? "Turn off" : "Turn on"} this hook`,
          working,
        )) +
    `</div></li>`
  );
}

function paint(): void {
  withFocus(host(), draw);
}

function draw(): void {
  if (!report) return;
  setTabCount("hooks", report.hooks.length);
  const notes = [...report.errors.map((e) => ["is-error", e]), ...report.warnings.map((w) => ["is-warn", w])]
    .map(([tone, text]) => `<div class="ext-note ${tone}" role="status">${escapeHtml(text ?? "")}</div>`)
    .join("");
  const sorted = [...report.hooks].sort(
    (a, b) => a.source.localeCompare(b.source) || a.event.localeCompare(b.event) || a.key.localeCompare(b.key),
  );
  host().innerHTML =
    `<div class="ext-toolbar"><div class="mem-title ext-grow">Codex hooks</div></div>` +
    `<div class="mem-blurb">Hooks run a command at set points in a turn. They come from your Codex config, this project, plugins and your organisation. A new or changed hook stays off until you approve it.</div>` +
    notes +
    (sorted.length ? `<ul class="ext-hooks">${sorted.map(row).join("")}</ul>` : emptyHtml("No hooks for this folder."));
}

export async function loadCodexHooks(): Promise<void> {
  wire();
  const mine = ++loading;
  const cwd = hubCwd();
  // Hooks differ by folder: do not show the last folder's while loading.
  if (cwd !== loadedCwd) report = null;
  if (!report) host().innerHTML = emptyHtml("Loading hooks…");
  try {
    const next = await api.codexHooks(cwd);
    if (mine !== loading) return;
    report = next;
    loadedCwd = cwd;
    paint();
  } catch (error) {
    if (mine !== loading) return;
    host().innerHTML = emptyHtml(codexProblem(error), "error");
  }
}

async function change(key: string, what: string, change: { enabled?: boolean; trustHash?: string }): Promise<void> {
  if (busy.has(key)) return;
  busy.add(key);
  paint();
  try {
    await api.codexHookSet(key, change);
  } catch (error) {
    toast(`Could not ${what}: ${errText(error)}`, "error");
    busy.delete(key);
    paint();
    return;
  }
  if (change.trustHash) toast("Hook approved");
  // Reading the list again is a separate step; a newer load must win.
  const mine = ++loading;
  try {
    const next = await api.codexHooks(hubCwd());
    if (mine === loading) report = next;
  } catch (error) {
    toast(`Done, but could not refresh the list: ${errText(error)}`, "error");
  }
  busy.delete(key);
  paint();
}

function wire(): void {
  if (wired) return;
  wired = true;
  host().addEventListener("click", (event) => {
    const t = event.target as HTMLElement;
    const trust = t.closest<HTMLElement>("[data-chook-trust]")?.dataset.chookTrust;
    if (trust) {
      const h = report?.hooks.find((x) => x.key === trust);
      if (h?.hash) void change(trust, "approve the hook", { trustHash: h.hash });
      return;
    }
    const tog = t.closest<HTMLElement>("[data-chook-toggle]")?.dataset.chookToggle;
    if (tog) {
      const h = report?.hooks.find((x) => x.key === tog);
      if (h) void change(tog, `turn the hook ${h.enabled ? "off" : "on"}`, { enabled: !h.enabled });
    }
  });
}
