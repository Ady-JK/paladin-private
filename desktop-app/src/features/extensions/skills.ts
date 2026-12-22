// skills.ts is the hub's Skills tab. In Codex scope it lists every skill Codex
// has for this folder (the user's, the project's, built in and a plugin's) with
// a switch on each. In Paladin scope it lists Paladin's own skills the same
// way; editing a skill's text stays in Settings → Customize.

import * as api from "../../core/api";
import { $ } from "../../core/dom";
import { escapeHtml } from "../../core/format";
import type { CodexSkillRow, CustomItem } from "../../core/types";
import { toast } from "../../ui/toast";
import { codexProblem, emptyHtml, errText, hubCwd, ownerLabel, setTabCount, switchHtml, withFocus } from "./parts";

type Row = {
  key: string;
  name: string;
  title: string;
  description: string;
  group: string;
  enabled: boolean;
};

const codexHost = (): HTMLElement => $("#extSkillsCodex");
const paladinHost = (): HTMLElement => $("#extSkillsPaladin");

// Both scopes share this view; each keeps its own rows, query and wiring.
class SkillList {
  rows: Row[] | null = null;
  query = "";
  loading = 0;
  wired = false;
  busy = new Set<string>();

  constructor(
    private readonly host: () => HTMLElement,
    private readonly blurb: string,
    private readonly set: (row: Row, enabled: boolean) => Promise<void>,
  ) {}

  paint(): void {
    withFocus(this.host(), () => this.draw());
  }

  private draw(): void {
    if (!this.rows) return;
    const el = this.host();
    // The search box is drawn once; typing only repaints the list under it.
    if (!el.querySelector(".ext-skill-search")) {
      el.innerHTML =
        `<div class="ext-toolbar"><input class="ext-search ext-skill-search" type="search" placeholder="Search skills" aria-label="Search skills" value="${escapeHtml(this.query)}"></div>` +
        `<div class="mem-blurb">${escapeHtml(this.blurb)}</div><div class="ext-skill-list" aria-live="polite"></div>`;
    }
    const q = this.query.trim().toLowerCase();
    const shown = this.rows.filter(
      (r) => !q || [r.name, r.title, r.description, r.group].some((f) => f.toLowerCase().includes(q)),
    );
    const groups = new Map<string, Row[]>();
    for (const r of shown) groups.set(r.group, [...(groups.get(r.group) ?? []), r]);
    const html = shown.length
      ? [...groups]
          .sort(([a], [b]) => a.localeCompare(b))
          .map(
            ([group, rows]) =>
              `<div class="ext-group">${escapeHtml(group)}</div><ul class="ext-skills">${rows.map((r) => this.row(r)).join("")}</ul>`,
          )
          .join("")
      : emptyHtml(q ? `Nothing matches “${this.query}”.` : "No skills found.");
    el.querySelector<HTMLElement>(".ext-skill-list")!.innerHTML = html;
  }

  private row(r: Row): string {
    const working = this.busy.has(r.key);
    return (
      `<li class="ext-skill${r.enabled ? "" : " is-off"}${working ? " is-busy" : ""}" data-row="${escapeHtml(r.key)}">` +
      `<div class="ext-skill-main"><span class="ext-skill-name">${escapeHtml(r.title || r.name)}</span>` +
      (r.title && r.title !== r.name ? `<code class="ext-skill-id">${escapeHtml(r.name)}</code>` : "") +
      (r.description ? `<p class="ext-skill-desc">${escapeHtml(r.description)}</p>` : "") +
      `</div>${switchHtml(`data-skill-toggle="${escapeHtml(r.key)}"`, r.enabled, `${r.enabled ? "Turn off" : "Turn on"} ${r.name}`, working)}</li>`
    );
  }

  wire(): void {
    if (this.wired) return;
    this.wired = true;
    const el = this.host();
    el.addEventListener("input", (event) => {
      const t = event.target as HTMLInputElement;
      if (t.classList.contains("ext-skill-search")) {
        this.query = t.value;
        this.paint();
      }
    });
    el.addEventListener("click", (event) => {
      const key = (event.target as HTMLElement).closest<HTMLElement>("[data-skill-toggle]")?.dataset.skillToggle;
      const row = this.rows?.find((r) => r.key === key);
      if (row) void this.toggle(row);
    });
  }

  async toggle(row: Row): Promise<void> {
    if (this.busy.has(row.key)) return;
    this.busy.add(row.key);
    this.paint();
    try {
      await this.set(row, !row.enabled);
      row.enabled = !row.enabled;
    } catch (error) {
      toast(`Could not switch ${row.name}: ${errText(error)}`, "error");
    } finally {
      this.busy.delete(row.key);
      this.paint();
    }
  }
}

function codexGroup(s: CodexSkillRow): string {
  if (s.pluginId) return ownerLabel(s.pluginId, "Plugin");
  switch (s.scope) {
    case "user":
      return "Yours";
    case "repo":
      return "This project";
    case "system":
      return "Built in";
    case "admin":
      return "Your organisation";
    default:
      return "Other";
  }
}

const codex = new SkillList(
  codexHost,
  "Skills Codex can use. A skill that is off is not offered to Codex.",
  async (row, enabled) => {
    // A path names one skill exactly; a name can be shared by two scopes.
    const path = row.key.startsWith("path:") ? row.key.slice(5) : "";
    await api.codexSkillSet(path ? { path } : { name: row.name }, enabled);
  },
);

const paladin = new SkillList(
  paladinHost,
  "Skills Paladin's own agent can use. Edit a skill's text in Settings → Customize.",
  async (row, enabled) => {
    await api.skillEnabledSet(row.name, enabled);
  },
);

let codexCwd = "";

export async function loadCodexSkills(): Promise<void> {
  codex.wire();
  const mine = ++codex.loading;
  const cwd = hubCwd();
  // Skills differ by folder: do not show the last folder's while loading.
  if (cwd !== codexCwd) codex.rows = null;
  if (!codex.rows) codexHost().innerHTML = emptyHtml("Loading skills…");
  try {
    const skills = await api.codexSkillList(cwd);
    if (mine !== codex.loading) return;
    codexCwd = cwd;
    codex.rows = skills.map((s) => ({
      key: s.path ? `path:${s.path}` : `name:${s.name}`,
      name: s.name,
      title: s.title ?? "",
      description: s.description ?? "",
      group: codexGroup(s),
      enabled: s.enabled,
    }));
    setTabCount("skills", codex.rows.length);
    codexHost().innerHTML = "";
    codex.paint();
  } catch (error) {
    if (mine !== codex.loading) return;
    codexHost().innerHTML = emptyHtml(codexProblem(error), "error");
  }
}

export async function loadPaladinSkills(): Promise<void> {
  paladin.wire();
  const mine = ++paladin.loading;
  if (!paladin.rows) paladinHost().innerHTML = emptyHtml("Loading skills…");
  try {
    const items = (await api.customList()).filter((i: CustomItem) => i.kind === "skill");
    if (mine !== paladin.loading) return;
    paladin.rows = items.map((i) => ({
      key: i.id,
      name: i.id.replace(/^skill\./, ""),
      title: i.title,
      description: i.description,
      group: i.group || "Skills",
      enabled: i.enabled !== false,
    }));
    setTabCount("skills", paladin.rows.length);
    paladinHost().innerHTML = "";
    paladin.paint();
  } catch (error) {
    if (mine !== paladin.loading) return;
    paladinHost().innerHTML = emptyHtml(`Couldn't load skills: ${errText(error)}`, "error");
  }
}
