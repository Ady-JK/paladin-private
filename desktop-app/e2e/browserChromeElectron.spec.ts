// Real native-view checks, not renderer stubs. The guest session serves a tiny
// chatgpt.com fixture in-process, so no search provider or public site is called.
import { _electron as electron, expect, test, type ElectronApplication } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { startNativeCatalog } from "./nativeCatalog";

test("native browser reports loading, retains requested URLs, stops and forwards shortcuts", async ({
  browserName,
}, testInfo) => {
  test.skip(browserName !== "chromium", "Electron uses Chromium.");
  test.setTimeout(60_000);
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "paladin-browser-chrome-"));
  let app: ElectronApplication | undefined;
  let closeCatalog: (() => Promise<void>) | undefined;
  try {
    closeCatalog = await startNativeCatalog(path.join(root, "data"));
    app = await electron.launch({
      args: [".", `--user-data-dir=${path.join(root, "profile")}`, "--disable-gpu"],
      cwd: path.resolve(__dirname, ".."),
      env: {
        ...process.env,
        PALADIN_DATA_DIR: path.join(root, "data"),
        PALADIN_KEYSTORE: "memory",
        ELECTRON_START_URL: "http://localhost:5173",
      },
    });
    await app.evaluate(({ session }) => {
      const fixture =
        '<!doctype html><title>ChatGPT fixture</title><link rel="icon" href="https://chatgpt.com/favicon.png"><body style="background:#202023;color:#ddd;font:18px system-ui;padding:40px">Native browser fixture</body>';
      const hooks = globalThis as unknown as { finishBrowserFixture?: () => void };
      session.fromPartition("persist:paladin-sites").protocol.handle("https", (request) => {
        if (new URL(request.url).hostname !== "chatgpt.com") return new Response("Not a fixture", { status: 404 });
        if (request.url.endsWith("favicon.png"))
          return new Response(
            Buffer.from(
              "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
              "base64",
            ),
            { headers: { "content-type": "image/png" } },
          );
        if (request.url.endsWith("/slow"))
          return new Promise<Response>((resolve) => {
            hooks.finishBrowserFixture = () =>
              resolve(new Response(fixture, { headers: { "content-type": "text/html" } }));
          });
        return new Response(fixture, { headers: { "content-type": "text/html" } });
      });
    });
    const page = await app.firstWindow();
    await expect(page.locator("#modeBrowserBtn")).toBeVisible();
    await page.click("#modeBrowserBtn");
    const address = page.locator("#browserBody .web-url");
    await expect(address).toBeFocused();
    await address.fill("https://chatgpt.com/");
    await address.press("Enter");
    await expect(page.locator("#browserTabs .browser-tab-title")).toHaveText("ChatGPT fixture");
    await expect(page.locator("#browserBody .web-reload")).toHaveAttribute("aria-label", "Reload");
    await expect(page.locator("#browserTabs img")).toHaveAttribute("src", /^data:image\/png;base64,/);
    // The favicon must load under the unchanged renderer CSP, not just exist in markup.
    await expect
      .poll(() => page.locator("#browserTabs img").evaluate((image: HTMLImageElement) => image.naturalWidth))
      .toBeGreaterThan(0);

    await address.fill("https://chatgpt.com/slow");
    await address.press("Enter");
    await expect(page.locator("#browserTabs .browser-tab-spinner")).toBeVisible();
    await expect(page.locator("#browserBody .web-reload")).toHaveAttribute("aria-label", "Stop loading");
    await expect(address).toHaveValue("https://chatgpt.com/slow");
    await page.click("#browserBody .web-reload");
    await expect(page.locator("#browserBody .web-reload")).toHaveAttribute("aria-label", "Reload");
    await app.evaluate(() => (globalThis as unknown as { finishBrowserFixture?: () => void }).finishBrowserFixture?.());

    await app.evaluate(({ BrowserWindow }) => {
      const view = BrowserWindow.getAllWindows()[0].contentView.children.at(-1) as Electron.WebContentsView;
      view.webContents.focus();
      view.webContents.sendInputEvent({
        type: "keyDown",
        keyCode: "L",
        modifiers: [process.platform === "darwin" ? "meta" : "control"],
      });
    });
    await expect(address).toBeFocused();
    await page.screenshot({ path: testInfo.outputPath("native-browser.png") });
  } finally {
    try {
      await app?.close();
    } finally {
      try {
        await closeCatalog?.();
      } finally {
        fs.rmSync(root, { recursive: true, force: true });
      }
    }
  }
});
