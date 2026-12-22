// hub.ts is the Extensions hub: one full-size dialog with a tab for each kind
// of extension (plugins, MCP servers, hooks, skills, apps, tools) and a switch
// between Codex's own and Paladin's own. It opens from the rail, from /plugins
// and /mcp, and from the Settings entries that used to hold these panes.
//
// The Plugins tab is Codex's and shows in both scopes (Paladin's own agent has
// no plugins). The other tabs follow the scope: in Codex scope they ask Codex's
// app-server, in Paladin scope they are the panes Paladin already had.

import { extensionsBtnEl, extensionsModalEl } from "../../core/dom";
import { state } from "../../core/state";
import { closeModal, openModal } from "../../ui/anim";
import { loadHooks } from "../hooks";
import { loadMcp } from "../mcp";
import { loadTools } from "../toolSwitches";
import { loadCodexApps } from "./codexApps";
import { loadCodexHooks } from "./codexHooks";
import { loadCodexMcp } from "./codexMcp";
import { loadCodexPlugins, closePluginDetail, pluginDetailOpen } from "./codexPlugins";
import { loadCodexSkills, loadPaladinSkills } from "./skills";

export type ExtTab = "plugins" | "mcp" | "hooks" | "skills" | "apps" | "tools";
export type ExtScope = "codex" | "paladin";

// Which scopes each tab exists in. Apps are ChatGPT connectors Codex calls;
// tools are the switches on Paladin's own agent. Neither has a counterpart.
const TABS: Record<ExtTab, ExtScope[]> = {
  plugins: ["codex", "paladin"],
  mcp: ["codex", "paladin"],
  hooks: ["codex", "paladin"],
  skills: ["codex", "paladin"],
  apps: ["codex"],
  tools: ["paladin"],
};
const ORDER: ExtTab[] = ["plugins", "mcp", "hooks", "skills", "apps", "tools"];

const SUBTITLE: Record<ExtScope, string> = {
  codex: "What Codex sessions use: plugins, MCP servers, hooks, skills and apps.",
  paladin: "What Paladin's own agent uses: MCP servers, hooks, skills and tools.",
};

let tab: ExtTab = "plugins";
let scope: ExtScope = "codex";

// The scope a bare open starts in: the running session's agent.
function defaultScope(): ExtScope {
  return state.harness === "codex" ? "codex" : "paladin";
}

const tabButtons = (): HTMLButtonElement[] =>
  Array.from(extensionsModalEl.querySelectorAll<HTMLButtonElement>("#extTabs [data-ext-tab]"));

function visibleTabs(): ExtTab[] {
  return ORDER.filter((t) => TABS[t].includes(scope));
}

function show(el: HTMLElement | null, on: boolean): void {
  if (el) el.hidden = !on;
}

function paint(): void {
  extensionsModalEl.querySelector<HTMLElement>("#extSubtitle")!.textContent = SUBTITLE[scope];
  for (const button of Array.from(
    extensionsModalEl.querySelectorAll<HTMLButtonElement>("#extScope [data-ext-scope]"),
  )) {
    button.setAttribute("aria-checked", String(button.dataset.extScope === scope));
  }
  for (const button of tabButtons()) {
    const id = button.dataset.extTab as ExtTab;
    const here = TABS[id].includes(scope);
    button.hidden = !here;
    button.setAttribute("aria-selected", String(here && id === tab));
    button.tabIndex = here && id === tab ? 0 : -1;
  }
  const pane = (id: string): HTMLElement | null => extensionsModalEl.querySelector<HTMLElement>(`#${id}`);
  show(pane("extPanePlugins"), tab === "plugins");
  show(pane("extPaneMcp"), tab === "mcp");
  show(pane("extPaneHooks"), tab === "hooks");
  show(pane("extPaneSkills"), tab === "skills");
  show(pane("extPaneApps"), tab === "apps");
  show(pane("extPaneTools"), tab === "tools");
  for (const kind of ["Mcp", "Hooks", "Skills"]) {
    show(pane(`ext${kind}Codex`), scope === "codex");
    show(pane(`ext${kind}Paladin`), scope === "paladin");
  }
}

// load asks the active tab to fetch and draw itself for the current scope.
function load(): void {
  switch (tab) {
    case "plugins":
      void loadCodexPlugins(scope);
      break;
    case "mcp":
      void (scope === "codex" ? loadCodexMcp() : loadMcp());
      break;
    case "hooks":
      void (scope === "codex" ? loadCodexHooks() : loadHooks());
      break;
    case "skills":
      void (scope === "codex" ? loadCodexSkills() : loadPaladinSkills());
      break;
    case "apps":
      void loadCodexApps();
      break;
    case "tools":
      void loadTools();
      break;
  }
}

function select(next: ExtTab): void {
  if (!TABS[next].includes(scope)) return;
  tab = next;
  closePluginDetail();
  paint();
  load();
}

function setScope(next: ExtScope): void {
  if (next === scope) return;
  scope = next;
  if (!TABS[tab].includes(scope)) tab = "plugins";
  closePluginDetail();
  paint();
  load();
}

// openExtensions shows the hub on a tab and scope; either may be left out.
export function openExtensions(opts: { tab?: ExtTab; scope?: ExtScope } = {}): void {
  scope = opts.scope ?? defaultScope();
  tab = opts.tab && TABS[opts.tab].includes(scope) ? opts.tab : "plugins";
  openModal(extensionsModalEl);
  paint();
  load();
}

function closeExtensions(): void {
  closePluginDetail();
  closeModal(extensionsModalEl);
}

export function initExtensions(): void {
  extensionsBtnEl.addEventListener("click", () => openExtensions());
  extensionsModalEl.querySelector("#extensionsCloseBtn")!.addEventListener("click", closeExtensions);
  // A click on the dimmed backdrop, not on the card, closes it.
  extensionsModalEl.addEventListener("mousedown", (event) => {
    if (event.target === extensionsModalEl) closeExtensions();
  });
  // Escape is heard on the document, not only inside the dialog: focus moves
  // into it a moment after it opens, and Escape must work from the first frame.
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || event.defaultPrevented || extensionsModalEl.classList.contains("hidden")) return;
    // Another dialog (a confirmation, Settings) on top of the hub owns Escape.
    if (document.querySelector(".modal-overlay:not(.hidden):not(#extensionsModal)")) return;
    event.stopPropagation();
    // The detail panel is the innermost layer: Escape closes it before the hub.
    if (pluginDetailOpen()) closePluginDetail();
    else closeExtensions();
  });
  extensionsModalEl.querySelector("#extScope")!.addEventListener("click", (event) => {
    const next = (event.target as HTMLElement).closest<HTMLElement>("[data-ext-scope]")?.dataset.extScope;
    if (next === "codex" || next === "paladin") setScope(next);
  });
  const tabs = extensionsModalEl.querySelector<HTMLElement>("#extTabs")!;
  tabs.addEventListener("click", (event) => {
    const next = (event.target as HTMLElement).closest<HTMLElement>("[data-ext-tab]")?.dataset.extTab;
    if (next) select(next as ExtTab);
  });
  // Arrow keys move along the tabs, as in any tab list.
  tabs.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowRight" && event.key !== "ArrowLeft" && event.key !== "Home" && event.key !== "End") return;
    const order = visibleTabs();
    const at = order.indexOf(tab);
    const to =
      event.key === "Home"
        ? 0
        : event.key === "End"
          ? order.length - 1
          : (at + (event.key === "ArrowRight" ? 1 : -1) + order.length) % order.length;
    event.preventDefault();
    select(order[to]);
    tabButtons()
      .find((b) => b.dataset.extTab === order[to])
      ?.focus();
  });
}
