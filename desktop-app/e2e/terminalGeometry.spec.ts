import { expect, test, type Page } from "@playwright/test";

async function mountTerminal(page: Page, zero = false): Promise<void> {
  await page.evaluate(async (zero) => {
    const module = "/src/features/sidePane/terminal.ts";
    const { newTerminalTab, activateTerminal } = await import(module);
    const host = document.createElement("div");
    host.id = "terminalGeometryHost";
    host.style.cssText = `position:fixed;left:160px;top:100px;width:${zero ? 0 : 640}px;height:${zero ? 0 : 320}px;display:flex;flex-direction:column;overflow:hidden`;
    const tab = newTerminalTab("standalone-terminal", "/home/tester/project", "geometry");
    tab.body.hidden = false;
    tab.body.style.minWidth = "0";
    if (zero) (tab.body.querySelector(".terminal-surface") as HTMLElement).style.cssText = "flex:none;width:0;height:0";
    host.append(tab.body);
    document.querySelector("#mainCard")!.append(host);
    (window as any).__geometryTab = tab;
    (window as any).__activateGeometry = () => activateTerminal(tab);
  }, zero);
  await expect.poll(() => page.evaluate(() => !!(window as any).__geometryTab.term)).toBe(true);
}

const geometry = (page: Page): Promise<{ cols: number; rows: number }> =>
  page.evaluate(() => {
    const term = (window as any).__geometryTab.term;
    return { cols: term.cols, rows: term.rows };
  });

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
});

test("a standalone terminal refits its own surface when it grows", async ({ page }) => {
  await mountTerminal(page);
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalStarts?.length ?? 0)).toBe(1);
  const before = await geometry(page);
  await page.locator("#terminalGeometryHost").evaluate((host) => {
    host.style.height = "580px";
  });
  await expect.poll(async () => (await geometry(page)).rows).toBeGreaterThan(before.rows + 8);
  const gap = await page.locator("#terminalGeometryHost .terminal-surface").evaluate((surface) => {
    const rect = surface.getBoundingClientRect();
    const screen = surface.querySelector(".xterm-screen")!.getBoundingClientRect();
    return rect.bottom - screen.bottom;
  });
  expect(gap).toBeLessThan(30);
});

test("a zero-sized terminal waits for a measurable surface before starting the shell", async ({ page }) => {
  await mountTerminal(page, true);
  expect(await page.evaluate(() => (window as any).__e2eTerminalStarts || [])).toHaveLength(0);
  await page.evaluate(() => {
    const host = document.getElementById("terminalGeometryHost")!;
    host.style.width = "640px";
    host.style.height = "320px";
    document.querySelector<HTMLElement>("#terminalGeometryHost .terminal-surface")!.style.cssText = "";
  });
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalStarts?.length ?? 0)).toBe(1);
  const size = await geometry(page);
  expect(size.cols).toBeGreaterThan(40);
  expect(size.rows).toBeGreaterThan(10);
});

test("transient zero geometry never shrinks the emulator or PTY to two columns", async ({ page }) => {
  await mountTerminal(page);
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalStarts?.length ?? 0)).toBe(1);
  const before = await geometry(page);
  await page.evaluate(() => {
    document.querySelector<HTMLElement>("#terminalGeometryHost .terminal-surface")!.style.cssText =
      "flex:none;width:0;height:0";
    (window as any).__activateGeometry();
  });
  await page.evaluate(
    () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
  );
  expect(await geometry(page)).toEqual(before);
  expect(
    await page.evaluate(() =>
      ((window as any).__e2eTerminalResizes || []).some((size: any) => size.cols < 20 || size.rows < 5),
    ),
  ).toBe(false);
});

test("a delayed shell receives the latest fitted size before buffered input", async ({ page }) => {
  await page.evaluate(() => {
    const w = window as any;
    const base = w.__paladinBaseInvoke;
    w.__paladinBaseInvoke = (method: string, args: any) => {
      if (method === "terminalStart")
        return new Promise((resolve) => {
          w.__geometryStart = args;
          w.__finishGeometryStart = () => resolve("geometry-delayed");
        });
      return base(method, args);
    };
  });
  await mountTerminal(page);
  await expect.poll(() => page.evaluate(() => typeof (window as any).__finishGeometryStart)).toBe("function");
  const before = await geometry(page);
  await page.locator("#terminalGeometryHost").evaluate((host) => {
    host.style.width = "860px";
    host.style.height = "500px";
  });
  await page.evaluate(() => (window as any).__activateGeometry());
  await expect.poll(async () => (await geometry(page)).cols).toBeGreaterThan(before.cols);
  const latest = await geometry(page);
  await page.locator("#terminalGeometryHost .xterm-helper-textarea").focus();
  await page.keyboard.type("pwd");
  await page.evaluate(() => (window as any).__finishGeometryStart());
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalResizes?.at(-1))).toMatchObject(latest);
  await expect
    .poll(() => page.evaluate(() => (window as any).__e2eTerminalWrites?.map((row: any) => row.data).join("")))
    .toBe("pwd");
});
