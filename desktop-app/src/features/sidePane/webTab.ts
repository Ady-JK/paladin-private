import * as api from "../../core/api";
import { bridge } from "../../core/bridge";
import { state } from "../../core/state";
import { escapeAttr, escapeHtml } from "../../core/format";
import { icon } from "../../icons";
import { searchProvider, setSearchProvider } from "./webAddress";
import { errorText } from "./utils";
import type { WebTab } from "./types";

export function webHost(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

export function setWebStatus(tab: WebTab, text: string): void {
  const status = tab.body.querySelector<HTMLElement>(".web-status");
  if (status) status.textContent = text;
}

export function paintWebShortcuts(root: ParentNode = document): void {
  for (const list of Array.from(root.querySelectorAll<HTMLElement>(".web-shortcuts"))) {
    list.innerHTML =
      state.customSites
        .map(
          (
            site,
          ) => `<button type="button" class="web-shortcut" data-shortcut-url="${escapeAttr(site.url)}" title="${escapeAttr(site.url)}">
          <span class="web-shortcut-icon">${escapeHtml(Array.from(site.name)[0] ?? "◉")}</span>
          <span class="web-shortcut-name">${escapeHtml(site.name)}</span></button>`,
        )
        .join("") +
      `<button type="button" class="web-shortcut" data-add-shortcut><span class="web-shortcut-icon is-add">${icon("plus", "h-5 w-5")}</span><span class="web-shortcut-name">Add shortcut</span></button>`;
  }
  for (const button of Array.from(root.querySelectorAll<HTMLButtonElement>(".web-save"))) {
    const saved = state.customSites.some((site) => site.url === button.dataset.url);
    button.setAttribute("aria-pressed", String(saved));
    button.title = saved ? "Site saved" : "Save site";
  }
}

export function updateWebToolbar(tab: WebTab): void {
  tab.body.classList.toggle("is-new-tab", !tab.url);
  tab.body.classList.toggle("is-loading", tab.loading);
  const reload = tab.body.querySelector<HTMLButtonElement>(".web-reload")!;
  const label = tab.loading ? "Stop loading" : "Reload";
  reload.title = label;
  reload.setAttribute("aria-label", label);
  reload.innerHTML = icon(tab.loading ? "xmark" : "repeat", "h-4 w-4");
  const save = tab.body.querySelector<HTMLButtonElement>(".web-save")!;
  save.disabled = !tab.url;
  save.dataset.url = tab.url;
  tab.body.querySelector<HTMLButtonElement>(".web-external")!.disabled = !tab.url;
  const saved = state.customSites.some((site) => site.url === tab.url);
  save.setAttribute("aria-pressed", String(saved));
  save.title = saved ? "Site saved" : "Save site";
}

function refreshProviders(): void {
  const provider = searchProvider();
  for (const select of Array.from(document.querySelectorAll<HTMLSelectElement>(".web-provider")))
    select.value = provider;
  for (const input of Array.from(document.querySelectorAll<HTMLInputElement>(".web-url"))) {
    input.placeholder = `Search ${provider === "google" ? "Google" : "Bing"} or enter an address`;
  }
}

export function newWebTab(
  sessionId: string,
  url: string,
  title: string,
  key: string,
  navigate: (tab: WebTab, url: string) => void,
): WebTab {
  const body = document.createElement("div");
  body.className = "pane-web";
  body.innerHTML = `<form class="web-toolbar">
    <button class="web-back" type="button" title="Back" aria-label="Back" disabled>${icon("chevron-left", "h-4 w-4")}</button>
    <button class="web-forward" type="button" title="Forward" aria-label="Forward" disabled>${icon("chevron-right", "h-4 w-4")}</button>
    <button class="web-reload" type="button" title="Reload" aria-label="Reload">${icon("repeat", "h-4 w-4")}</button>
    <div class="web-address"><span class="web-address-icon" aria-hidden="true">${icon("search", "h-4 w-4")}</span>
      <input class="web-url" type="text" inputmode="search" spellcheck="false" autocomplete="off" autocapitalize="off" aria-label="Search or enter an address" />
      <select class="web-provider" aria-label="Search engine"><option value="bing">Bing</option><option value="google">Google</option></select>
    </div>
    <button class="web-save" type="button" aria-label="Save site" aria-pressed="false" title="Save site"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" width="18" height="18" aria-hidden="true"><path d="m12 3 2.8 5.7 6.3.9-4.5 4.4 1 6.2-5.6-3-5.6 3 1-6.2L3 9.6l6.2-.9Z"/></svg></button>
    <button class="web-menu-trigger" type="button" aria-label="Saved sites and browser actions" aria-haspopup="menu" title="Saved sites and browser actions"><span aria-hidden="true">⋯</span></button>
    <button class="web-external" type="button" title="Open in the system browser" aria-label="Open in the system browser">${icon("external", "h-4 w-4")}</button>
  </form>
  <div class="web-loading-track" aria-hidden="true"></div>
  <p class="web-status" role="status" aria-live="polite"></p>
  <div class="web-new-tab"><p class="web-new-eyebrow">Paladin browser</p><h2>Where to?</h2><p class="web-new-hint">Search or enter an address in the bar above.</p><div class="web-shortcuts" aria-label="Saved sites"></div></div>
  <div class="web-surface" aria-label="Website"></div>`;
  const tab: WebTab = {
    kind: "web",
    key,
    sessionId,
    viewName: `web:${key}`,
    title: title || (url ? webHost(url) : "New tab"),
    url,
    body,
    loading: !!url,
    favicon: "",
  };
  const input = body.querySelector<HTMLInputElement>(".web-url")!;
  input.value = url;
  const provider = body.querySelector<HTMLSelectElement>(".web-provider")!;
  provider.value = searchProvider();
  input.placeholder = `Search ${provider.value === "google" ? "Google" : "Bing"} or enter an address`;
  provider.addEventListener("change", () => {
    setSearchProvider(provider.value === "google" ? "google" : "bing");
    refreshProviders();
    input.focus();
  });
  input.addEventListener("focus", () => input.select());
  input.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
      input.value = tab.url;
      input.blur();
    }
  });
  body.querySelector<HTMLFormElement>(".web-toolbar")!.addEventListener("submit", (event) => {
    event.preventDefault();
    navigate(tab, input.value);
  });
  body.querySelector<HTMLButtonElement>(".web-back")!.addEventListener("click", () => {
    if (!tab.url) return;
    void bridge()
      .views?.back(tab.viewName)
      .catch((error: unknown) => setWebStatus(tab, errorText(error)));
  });
  body.querySelector<HTMLButtonElement>(".web-forward")!.addEventListener("click", () => {
    if (!tab.url) return;
    void bridge()
      .views?.forward(tab.viewName)
      .catch((error: unknown) => setWebStatus(tab, errorText(error)));
  });
  body.querySelector<HTMLButtonElement>(".web-reload")!.addEventListener("click", () => {
    if (!tab.url) {
      input.focus();
      return;
    }
    const request = tab.loading ? bridge().views?.stop(tab.viewName) : api.reloadExternalPage(tab.viewName);
    void request?.catch((error: unknown) => setWebStatus(tab, errorText(error)));
  });
  body.querySelector<HTMLButtonElement>(".web-external")!.addEventListener("click", () => {
    if (tab.url) void api.openExternalPage(tab.url).catch((error) => setWebStatus(tab, errorText(error)));
  });
  body.addEventListener("click", (event) => {
    const target = event.target as HTMLElement;
    const shortcut = target.closest<HTMLElement>("[data-shortcut-url]");
    if (shortcut?.dataset.shortcutUrl) navigate(tab, shortcut.dataset.shortcutUrl);
    if (target.closest("[data-add-shortcut]")) window.dispatchEvent(new Event("paladin:add-site"));
    const menu = target.closest<HTMLElement>(".web-menu-trigger");
    if (menu) window.dispatchEvent(new CustomEvent("paladin:browser-menu", { detail: menu }));
    if (target.closest(".web-save") && tab.url) {
      window.dispatchEvent(new CustomEvent("paladin:save-site", { detail: { name: tab.title, url: tab.url } }));
    }
  });
  paintWebShortcuts(body);
  updateWebToolbar(tab);
  return tab;
}
