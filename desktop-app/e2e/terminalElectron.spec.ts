import { _electron as electron, expect, test, type ElectronApplication } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { startNativeCatalog } from "./nativeCatalog";
import { type PaladinBridge } from "../contracts/desktopBridge";

test("a real PTY follows the terminal surface without corrupting its grid", async ({ browserName }, testInfo) => {
  test.skip(browserName !== "chromium", "Electron uses Chromium.");
  test.setTimeout(60_000);
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "paladin-terminal-geometry-"));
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
        HOME: root,
        ZDOTDIR: root,
        SHELL: process.platform === "darwin" ? "/bin/zsh" : "/bin/sh",
        ELECTRON_START_URL: "http://localhost:5173",
      },
    });
    const page = await app.firstWindow();
    await expect(page.locator("#promptInput")).toBeVisible();
    await page.evaluate(async (cwd) => {
      const module = "/src/features/sidePane/terminal.ts";
      const { newTerminalTab, terminalEvent, disposeTerminal } = await import(module);
      const tab = newTerminalTab("terminal-proof", cwd, "terminal-proof");
      const host = document.createElement("section");
      host.id = "nativeTerminalProof";
      host.style.cssText =
        "position:fixed;inset:100px auto auto 180px;width:640px;height:320px;display:flex;flex-direction:column;background:#17171a;z-index:10";
      tab.body.hidden = false;
      host.append(tab.body);
      document.querySelector("#mainCard")!.append(host);
      const native = (window as unknown as { paladin: PaladinBridge }).paladin;
      const detach = native.onEvent!((event) => terminalEvent(event, { tabs: [tab], active: tab.key }));
      (window as any).__nativeTerminal = tab;
      (window as any).__disposeNativeTerminal = () => {
        detach();
        disposeTerminal(tab);
      };
    }, root);
    await expect.poll(() => page.evaluate(() => (window as any).__nativeTerminal.inputReady)).toBe(true);
    const id = await page.evaluate(() => (window as any).__nativeTerminal.terminalId);
    for (const [width, height] of [
      [640, 320],
      [880, 580],
      [420, 260],
      [740, 460],
    ]) {
      await page.locator("#nativeTerminalProof").evaluate(
        (host, [width, height]) => {
          host.style.width = `${width}px`;
          host.style.height = `${height}px`;
        },
        [width, height],
      );
      // Layout is deliberately coalesced into the next animation frame. Wait
      // for the renderer to fill its new surface before comparing PTY sizes.
      await expect
        .poll(() =>
          page.locator("#nativeTerminalProof .terminal-surface").evaluate((surface) => {
            const gap =
              surface.getBoundingClientRect().bottom -
              surface.querySelector(".xterm-screen")!.getBoundingClientRect().bottom;
            return gap >= 10 && gap < 30;
          }),
        )
        .toBe(true);
      const expected = await page.evaluate(() => {
        const term = (window as any).__nativeTerminal.term;
        return { rows: term.rows, cols: term.cols };
      });
      await expect
        .poll(
          async () =>
            page.evaluate(async () => {
              const tab = (window as any).__nativeTerminal;
              const native = (window as unknown as { paladin: PaladinBridge }).paladin;
              await native.invoke("terminalWrite", {
                sessionId: tab.sessionId,
                terminalId: tab.terminalId,
                data: "printf '\\r\\n__PTYSIZE__ '; stty size\r",
              });
              const buffer = tab.term.buffer.active;
              const lines = Array.from(
                { length: buffer.length },
                (_, i) => buffer.getLine(i)?.translateToString(true) ?? "",
              ).join("\n");
              const sizes = [...lines.matchAll(/__PTYSIZE__ (\d+) (\d+)/g)];
              const last = sizes.at(-1);
              return { rows: last ? Number(last[1]) : 0, cols: last ? Number(last[2]) : 0 };
            }),
          { timeout: 10000 },
        )
        .toEqual(expected);
      const gap = await page
        .locator("#nativeTerminalProof .terminal-surface")
        .evaluate(
          (surface) =>
            surface.getBoundingClientRect().bottom -
            surface.querySelector(".xterm-screen")!.getBoundingClientRect().bottom,
        );
      expect(gap).toBeLessThan(30);
      expect(gap).toBeGreaterThanOrEqual(10);
    }
    await page.locator("#nativeTerminalProof").evaluate((host) => {
      host.style.display = "none";
    });
    await page.evaluate(
      () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
    );
    await page.locator("#nativeTerminalProof").evaluate((host) => {
      host.style.display = "flex";
    });
    await expect(page.locator("#nativeTerminalProof .xterm-screen")).toBeVisible();
    expect(await page.evaluate(() => (window as any).__nativeTerminal.terminalId)).toBe(id);
    await page.screenshot({ path: testInfo.outputPath("terminal-refitted.png"), animations: "disabled" });
    await page.evaluate(() => (window as any).__disposeNativeTerminal());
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
