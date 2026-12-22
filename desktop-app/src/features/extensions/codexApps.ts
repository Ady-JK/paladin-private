// codexApps.ts is the hub's Apps tab: the ChatGPT connectors (Teams, SharePoint,
// Outlook and the like) installed for the signed-in account, with a switch for
// whether Codex may call each. Apps are Codex's alone, so the tab only exists
// in Codex scope.

import * as api from "../../core/api";
import { $ } from "../../core/dom";
import { escapeHtml } from "../../core/format";
import type { CodexApp } from "../../core/types";
import { toast } from "../../ui/toast";
import { codexProblem, emptyHtml, errText, setTabCount, switchHtml, withFocus } from "./parts";

let apps: CodexApp[] | null = null;
let query = "";
let loading = 0;
let wired = false;
const busy = new Set<string>();

const host = (): HTMLElement => $("#extAppsCodex");

function row(a: CodexApp): string {
  const working = busy.has(a.id);
  const note = !a.callable ? `<span class="mcp-badge is-muted">Not available right now</span>` : "";
  return (
    `<li class="ext-skill${a.enabled ? "" : " is-off"}${working ? " is-busy" : ""}" data-row="${escapeHtml(a.id)}">` +
    `<div class="ext-skill-main"><span class="ext-skill-name">${escapeHtml(a.name)}</span>${note}</div>` +
    switchHtml(
      `data-app-toggle="${escapeHtml(a.id)}"`,
      a.enabled,
      `${a.enabled ? "Turn off" : "Turn on"} ${a.name}`,
      working,
    ) +
    `</li>`
  );
}

function paint(): void {
  withFocus(host(), draw);
}

function draw(): void {
  if (!apps) return;
  const el = host();
  if (!el.querySelector(".ext-skill-search")) {
    el.innerHTML =
      `<div class="ext-toolbar"><input class="ext-search ext-skill-search" type="search" placeholder="Search apps" aria-label="Search apps" value="${escapeHtml(query)}"></div>` +
      `<div class="mem-blurb">Apps are connectors from your ChatGPT account. Turn one off to stop Codex from calling it.</div><div class="ext-app-list" aria-live="polite"></div>`;
  }
  const q = query.trim().toLowerCase();
  const shown = apps.filter((a) => !q || a.name.toLowerCase().includes(q));
  el.querySelector<HTMLElement>(".ext-app-list")!.innerHTML = shown.length
    ? `<ul class="ext-skills">${shown.map(row).join("")}</ul>`
    : emptyHtml(q ? `Nothing matches “${query}”.` : "No apps are installed for this account.");
}

export async function loadCodexApps(): Promise<void> {
  wire();
  const mine = ++loading;
  if (!apps) host().innerHTML = emptyHtml("Loading apps…");
  try {
    const next = await api.codexApps();
    if (mine !== loading) return;
    apps = next;
    setTabCount("apps", apps.length);
    host().innerHTML = "";
    paint();
  } catch (error) {
    if (mine !== loading) return;
    host().innerHTML = emptyHtml(codexProblem(error), "error");
  }
}

function wire(): void {
  if (wired) return;
  wired = true;
  const el = host();
  el.addEventListener("input", (event) => {
    const t = event.target as HTMLInputElement;
    if (t.classList.contains("ext-skill-search")) {
      query = t.value;
      paint();
    }
  });
  el.addEventListener("click", (event) => {
    const id = (event.target as HTMLElement).closest<HTMLElement>("[data-app-toggle]")?.dataset.appToggle;
    const app = apps?.find((a) => a.id === id);
    if (!app) return;
    void (async () => {
      if (busy.has(app.id)) return;
      busy.add(app.id);
      paint();
      try {
        await api.codexAppSet(app.id, !app.enabled);
        app.enabled = !app.enabled;
      } catch (error) {
        toast(`Could not switch ${app.name}: ${errText(error)}`, "error");
      } finally {
        busy.delete(app.id);
        paint();
      }
    })();
  });
}
