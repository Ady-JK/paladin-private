// Fetch page-declared raster icons using the guest's session. The renderer's
// CSP remains local-only: it receives bounded data URLs, not remote requests.
const MAX_ICON_BYTES = 64 * 1024;
const IMAGE_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/webp",
  "image/gif",
  "image/x-icon",
  "image/vnd.microsoft.icon",
]);

export async function readSiteIcon(
  fetcher: (url: string, init: RequestInit) => Promise<Response>,
  url: string,
  signal: AbortSignal,
): Promise<string> {
  const parsed = new URL(url);
  if (parsed.protocol !== "https:" || parsed.username || parsed.password) return "";
  const response = await fetcher(url, {
    signal,
    redirect: "error",
    credentials: "omit",
    referrerPolicy: "no-referrer",
  });
  const mime = response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase() ?? "";
  if (
    !response.ok ||
    !response.body ||
    !IMAGE_TYPES.has(mime) ||
    Number(response.headers.get("content-length")) > MAX_ICON_BYTES
  ) {
    await response.body?.cancel();
    return "";
  }
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let length = 0;
  try {
    while (true) {
      const part = await reader.read();
      if (part.done) break;
      length += part.value.byteLength;
      if (length > MAX_ICON_BYTES) {
        await reader.cancel();
        return "";
      }
      chunks.push(part.value);
    }
  } finally {
    reader.releaseLock();
  }
  return length ? `data:${mime};base64,${Buffer.concat(chunks).toString("base64")}` : "";
}
