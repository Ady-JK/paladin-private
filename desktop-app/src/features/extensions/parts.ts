// parts.ts holds the small pieces every Extensions tab shares: the switch and
// tile markup, error text, and the count on a tab. It imports nothing from the
// hub, so the tab modules and the hub can both use it without a cycle.

import { escapeHtml } from "../../core/format";
import { state } from "../../core/state";

// The folder the hub asks about: the open session's, or none.
export const hubCwd = (): string => state.cwd || "";

// errText is the message of a failed call without the "Error: " the transport adds.
export function errText(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  return text.replace(/^Error:\s*/, "");
}

// emptyHtml is a quiet one-line state: loading, nothing here, or a failure.
export function emptyHtml(message: string, tone: "plain" | "error" = "plain"): string {
  return `<div class="mem-empty${tone === "error" ? " mem-error" : ""}">${escapeHtml(message)}</div>`;
}

// codexProblem explains why Codex could not answer, with what to do about it.
export function codexProblem(error: unknown): string {
  const text = errText(error);
  if (/not found|no such file|not installed|executable/i.test(text)) {
    return `Codex isn't installed, or Paladin can't find it. Install the Codex CLI, then reopen this. (${text})`;
  }
  if (/auth|sign|login|log in/i.test(text)) {
    return `Codex needs you to sign in. Run codex login, then reopen this. (${text})`;
  }
  return `Couldn't reach Codex: ${text}`;
}

// switchHtml is the on/off switch used across the hub (the MCP pane's look).
// A busy switch is aria-disabled, not disabled: it keeps keyboard focus through
// the redraws, and handlers ignore a press while its work is running.
export function switchHtml(attr: string, on: boolean, label: string, busy = false): string {
  return (
    `<button type="button" class="mcp-switch" role="switch" ${attr} aria-checked="${on}" ` +
    `aria-label="${escapeHtml(label)}" title="${escapeHtml(label)}"${busy ? ' aria-disabled="true"' : ""}><span></span></button>`
  );
}

// tileHtml is a plugin's square mark: its colour with its first letter. The
// list never loads images, so a catalog of any size costs nothing to draw.
export function tileHtml(name: string, brand?: string, logo?: string): string {
  const color = /^#[0-9a-f]{3,8}$/i.test(brand ?? "") ? brand! : "";
  if (logo?.startsWith("data:image/")) {
    return `<span class="ext-tile has-logo" aria-hidden="true"><img alt="" src="${escapeHtml(logo)}"></span>`;
  }
  const letter = escapeHtml((name.trim()[0] ?? "?").toUpperCase());
  return `<span class="ext-tile" aria-hidden="true"${color ? ` style="background:${color}"` : ""}>${letter}</span>`;
}

// withFocus repaints a region and puts keyboard focus back where it was. The
// tabs redraw with innerHTML after every action, which would otherwise drop
// focus to the page body: Escape and Tab then stop working inside the dialog,
// and a screen reader loses its place. The control is found again by its first
// data attribute, id or name; one that is gone (an Install button that became a
// switch) hands focus to the first button of the same list row, found by its
// data-row key.
export function withFocus(root: HTMLElement, repaint: () => void): void {
  const active = document.activeElement;
  let selector = "";
  let rowKey = "";
  let rowIndex = -1;
  let range: [number | null, number | null] | null = null;
  if (active instanceof HTMLElement && root.contains(active)) {
    const data = Array.from(active.attributes).find((a) => a.name.startsWith("data-"));
    if (data) selector = `[${data.name}="${CSS.escape(data.value)}"]`;
    else if (active.id) selector = `#${CSS.escape(active.id)}`;
    else if ((active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement) && active.name) {
      selector = `[name="${CSS.escape(active.name)}"]`;
    }
    const li = active.closest("li");
    if (li) {
      rowKey = li.getAttribute("data-row") ?? "";
      rowIndex = Array.from(root.querySelectorAll("li")).indexOf(li);
    }
    if (active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement) {
      range = [active.selectionStart, active.selectionEnd];
    }
  }
  repaint();
  if (!selector && rowIndex < 0) return;
  let next = selector ? root.querySelector<HTMLElement>(selector) : null;
  if (!next && rowIndex >= 0) {
    // Rows move when the list is sorted again (an installed plugin rises), so a
    // row is found by its key, and by position only when it has none.
    const li = rowKey
      ? root.querySelector(`li[data-row="${CSS.escape(rowKey)}"]`)
      : root.querySelectorAll("li")[rowIndex];
    next = li?.querySelector<HTMLElement>("button:not([disabled])") ?? null;
  }
  if (!next || next === document.activeElement) return;
  next.focus({ preventScroll: true });
  if (range && range[0] !== null && next instanceof HTMLInputElement)
    next.setSelectionRange(range[0], range[1] ?? range[0]);
}

// setTabCount puts a count after a tab's label, or removes it.
export function setTabCount(tab: string, count: number | null): void {
  const button = document.querySelector<HTMLElement>(`#extTabs [data-ext-tab="${tab}"]`);
  if (!button) return;
  let badge = button.querySelector<HTMLElement>(".ext-count");
  if (count === null) {
    badge?.remove();
    return;
  }
  if (!badge) {
    badge = document.createElement("span");
    badge.className = "ext-count";
    button.append(badge);
  }
  badge.textContent = String(count);
}

// safeUrl keeps only web addresses: a link read from a plugin's manifest must
// never become a javascript: or file: link.
export function safeUrl(url: string | undefined): string {
  if (!url) return "";
  try {
    const parsed = new URL(url);
    return parsed.protocol === "https:" || parsed.protocol === "http:" ? parsed.href : "";
  } catch {
    return "";
  }
}

// ownerOf names who brought a skill, hook or server: a plugin, or where it lives.
export function ownerLabel(pluginId: string | undefined, fallback: string): string {
  return pluginId ? `Plugin ${pluginId.split("@")[0]}` : fallback;
}
