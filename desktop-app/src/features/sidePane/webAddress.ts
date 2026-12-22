// Address interpretation is local. Nothing is sent to a search provider until
// the user submits; explicit unsafe schemes are refused, never searched.
import { loadText, saveText } from "../../core/storage";

const PROVIDER_KEY = "paladin.browser.searchProvider";
export type SearchProvider = "bing" | "google";

export function searchProvider(): SearchProvider {
  return loadText(PROVIDER_KEY) === "google" ? "google" : "bing";
}

export function setSearchProvider(provider: SearchProvider): void {
  saveText(PROVIDER_KEY, provider);
}

function hasScheme(text: string): boolean {
  // URL's scheme grammar also matches a dotted hostname followed by :443.
  const hostPort = /^(?:localhost|[\w-]+(?:\.[\w-]+)+|\[[\da-f:]+\]):\d+(?:[/?#]|$)/i.test(text);
  return !hostPort && /^[a-z][a-z0-9+.-]*:/i.test(text);
}

function normalizeWebUrl(raw: string): string | null {
  const text = raw.trim();
  if (!text || /\s/.test(text)) return null;
  // Refuse credentials and non-HTTPS protocols rather than letting an explicit
  // address become a search query (which could disclose a pasted secret).
  if (hasScheme(text) && !/^https:\/\//i.test(text)) return null;
  try {
    const url = new URL(/^https:\/\//i.test(text) ? text : `https://${text}`);
    return url.protocol === "https:" && !url.username && !url.password ? url.toString() : null;
  } catch {
    return null;
  }
}

export function resolveWebInput(raw: string): string | null {
  // URL parsing strips embedded tabs/newlines. Reject these before deciding
  // whether input is an address so obfuscated schemes cannot become searches.
  if (Array.from(raw).some((char) => char.charCodeAt(0) < 32 || char.charCodeAt(0) === 127)) return null;
  const text = raw.trim();
  if (!text) return null;
  if (hasScheme(text)) return normalizeWebUrl(text);
  // Reject scheme-less userinfo, not an @ in a URL's path or query.
  if (!/\s/.test(text) && text.split(/[/?#]/)[0]?.includes("@")) return null;
  // Dotted hosts, paths, IPv6 and localhost are addresses. Single words are
  // searches; use https://host for a single-label intranet address.
  if (!/\s/.test(text) && (/[./]/.test(text) || text.startsWith("[") || /^localhost(?:[/:]|$)/i.test(text))) {
    return normalizeWebUrl(text);
  }
  const endpoint = searchProvider() === "google" ? "https://www.google.com/search" : "https://www.bing.com/search";
  return `${endpoint}?q=${encodeURIComponent(text)}`;
}
