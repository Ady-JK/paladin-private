import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { test } from "node:test";
import ts from "typescript";

const source = await readFile(new URL("../electron/siteIcon.ts", import.meta.url), "utf8");
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
});
const { readSiteIcon } = await import(`data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`);
const signal = () => new AbortController().signal;

test("raster favicon bytes become an inline image with private fetch options", async () => {
  const requests = [];
  const image = await readSiteIcon(
    async (url, options) => {
      requests.push({ url, options });
      return new Response(new Uint8Array([1, 2, 3]), { headers: { "content-type": "image/png" } });
    },
    "https://chatgpt.com/favicon.ico",
    signal(),
  );
  assert.equal(image, "data:image/png;base64,AQID");
  assert.equal(requests[0].options.redirect, "error");
  assert.equal(requests[0].options.credentials, "omit");
  assert.equal(requests[0].options.referrerPolicy, "no-referrer");
});

test("unsafe icon URLs are refused without fetching", async () => {
  for (const url of [
    "http://chatgpt.com/icon",
    "file:///etc/hosts",
    "data:image/png;base64,AQID",
    "https://user:password@chatgpt.com/icon",
  ]) {
    const result = await readSiteIcon(
      () => {
        throw new Error("must not fetch");
      },
      url,
      signal(),
    );
    assert.equal(result, "");
  }
});

test("SVG, HTML, oversized and failed responses never reach the renderer", async () => {
  for (const response of [
    new Response("<svg/>", { headers: { "content-type": "image/svg+xml" } }),
    new Response("<html/>", { headers: { "content-type": "text/html" } }),
    new Response("x", { headers: { "content-type": "image/png", "content-length": "65537" } }),
    new Response("x", { status: 404, headers: { "content-type": "image/png" } }),
    new Response(new Uint8Array(65537), { headers: { "content-type": "image/png" } }),
    new Response("", { headers: { "content-type": "image/png" } }),
  ]) {
    assert.equal(await readSiteIcon(async () => response, "https://chatgpt.com/icon", signal()), "");
  }
});

test("streaming favicon limits count all chunks and cancel oversized bodies", async () => {
  let cancelled = false;
  const body = new ReadableStream({
    start(controller) {
      controller.enqueue(new Uint8Array(32768));
      controller.enqueue(new Uint8Array(32769));
    },
    cancel() {
      cancelled = true;
    },
  });
  assert.equal(
    await readSiteIcon(
      async () => new Response(body, { headers: { "content-type": "image/png" } }),
      "https://chatgpt.com/icon",
      signal(),
    ),
    "",
  );
  assert.equal(cancelled, true);
});

test("the view-owned abort signal is passed to the icon request", async () => {
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(
    readSiteIcon(
      async (_url, options) => {
        options.signal.throwIfAborted();
      },
      "https://chatgpt.com/icon",
      controller.signal,
    ),
    { name: "AbortError" },
  );
});
