// Browser mode's horizontal page strip; icons come from the page itself, never
// a third-party favicon service (opening a blank tab must not make requests).
import { escapeHtml, escapeAttr } from "../../core/format";
import { icon } from "../../icons";

export type BrowserPage = {
  key: string;
  title: string;
  url: string;
  active: boolean;
  loading?: boolean;
  favicon?: string;
};

const host = (url: string): string => {
  try {
    return new URL(url).host || url;
  } catch {
    return url;
  }
};

export function stripHtml(pages: BrowserPage[]): string {
  return pages
    .map((page) => {
      const title = page.title || host(page.url) || "New tab";
      const favicon =
        page.favicon &&
        /^data:image\/(?:png|jpeg|webp|gif|x-icon|vnd\.microsoft\.icon);base64,[A-Za-z0-9+/=]+$/.test(page.favicon)
          ? page.favicon
          : "";
      const image = favicon ? `<img src="${escapeAttr(favicon)}" alt="" referrerpolicy="no-referrer" />` : "";
      return (
        `<div class="browser-tab${page.active ? " is-active" : ""}${page.loading ? " is-loading" : ""}" data-page="${escapeAttr(page.key)}" role="tab" tabindex="${page.active ? 0 : -1}" aria-selected="${page.active}" title="${escapeAttr(page.url || title)}">` +
        `<span class="browser-site-icon" aria-hidden="true">${page.loading ? '<span class="browser-tab-spinner"></span>' : icon("globe", "h-4 w-4") + image}</span>` +
        `<span class="browser-tab-title">${escapeHtml(title)}</span>` +
        `<button type="button" class="browser-tab-close" data-page-close="${escapeAttr(page.key)}" aria-label="Close ${escapeAttr(title)}">${icon("xmark", "h-3 w-3")}</button></div>`
      );
    })
    .join("");
}
