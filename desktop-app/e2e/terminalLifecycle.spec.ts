import { expect, test } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
});

test("typing during initial size synchronization cannot overtake buffered input", async ({ page }) => {
  await page.evaluate(() => {
    const w = window as any;
    const base = w.__paladinBaseInvoke;
    w.__paladinBaseInvoke = (method: string, args: any) => {
      if (method === "terminalStart")
        return new Promise((resolve) => {
          w.__releaseStart = () => resolve("starting-terminal");
        });
      if (method === "terminalResize")
        return new Promise((resolve) => {
          w.__releaseResize = () => resolve(true);
        });
      return base(method, args);
    };
  });
  await page.click("#ideTerminalToggle");
  await expect(page.locator(".pane-terminal .xterm")).toBeVisible();
  await page.locator(".xterm-helper-textarea").focus();
  await page.keyboard.type("first ");
  await expect.poll(() => page.evaluate(() => typeof (window as any).__releaseStart)).toBe("function");
  await page.evaluate(() => (window as any).__releaseStart());
  await expect.poll(() => page.evaluate(() => typeof (window as any).__releaseResize)).toBe("function");
  await page.keyboard.type("second");
  expect(await page.evaluate(() => (window as any).__e2eTerminalWrites || [])).toHaveLength(0);
  await page.evaluate(() => (window as any).__releaseResize());
  await expect
    .poll(() => page.evaluate(() => ((window as any).__e2eTerminalWrites || []).map((row: any) => row.data).join("")))
    .toBe("first second");
});

test("the initial terminal waits for its local font before measuring or spawning", async ({ page }) => {
  await page.evaluate(() => {
    const w = window as any;
    const load = document.fonts.load.bind(document.fonts);
    document.fonts.load = (font: string, text?: string) => {
      if (!font.includes("JetBrains")) return load(font, text);
      return new Promise<FontFace[]>((resolve) => {
        w.__releaseTerminalFont = () => {
          void load(font, text).then(resolve);
        };
      });
    };
  });
  await page.click("#ideTerminalToggle");
  await expect.poll(() => page.evaluate(() => typeof (window as any).__releaseTerminalFont)).toBe("function");
  expect(await page.evaluate(() => (window as any).__e2eTerminalStarts || [])).toHaveLength(0);
  await page.evaluate(() => (window as any).__releaseTerminalFont());
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalStarts?.length ?? 0)).toBe(1);
});

test("a standalone pane refits on window resize and survives mode switches without tiny PTY sizes", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1200, height: 600 });
  await page.click("#ideTerminalToggle");
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalStarts?.length ?? 0)).toBe(1);
  await page.setViewportSize({ width: 1400, height: 950 });
  const surface = page.locator("#sidePane .terminal-surface");
  await expect
    .poll(() =>
      surface.evaluate(
        (el) => el.getBoundingClientRect().bottom - el.querySelector(".xterm-screen")!.getBoundingClientRect().bottom,
      ),
    )
    .toBeLessThan(30);
  await page.click("#modeBrowserBtn");
  await expect(page.locator("#browserView")).toBeVisible();
  await page.click("#browserToAgentBtn");
  await page.locator("#paneTabs .pane-tab").filter({ hasText: "Terminal" }).locator(".pane-tab-pick").click();
  await expect(surface.locator(".xterm-screen")).toBeVisible();
  expect(await page.evaluate(() => (window as any).__e2eTerminalStarts.length)).toBe(1);
  expect(
    await page.evaluate(() =>
      ((window as any).__e2eTerminalResizes || []).every((size: any) => size.cols >= 20 && size.rows >= 5),
    ),
  ).toBe(true);
});

test("failed initial resize retains input and recovers without spawning another shell", async ({ page }) => {
  await page.evaluate(() => {
    const w = window as any;
    w.__rejectTerminalSize = true;
    const base = w.__paladinBaseInvoke;
    w.__paladinBaseInvoke = (method: string, args: unknown) =>
      method === "terminalResize" && w.__rejectTerminalSize
        ? Promise.reject(new Error("resize offline"))
        : base(method, args);
  });
  await page.click("#ideTerminalToggle");
  await expect(page.locator(".xterm-rows")).toContainText("Terminal resize failed");
  await page.locator(".xterm-helper-textarea").focus();
  await page.keyboard.type("buffered");
  expect(await page.evaluate(() => (window as any).__e2eTerminalWrites || [])).toHaveLength(0);
  await page.evaluate(() => {
    (window as any).__rejectTerminalSize = false;
  });
  await page.click("#ideTerminalToggle");
  await expect
    .poll(() => page.evaluate(() => ((window as any).__e2eTerminalWrites || []).map((row: any) => row.data).join("")))
    .toBe("buffered");
  expect(await page.evaluate(() => (window as any).__e2eTerminalStarts)).toHaveLength(1);
});

test("late terminal startup does not steal focus after the user returns to the composer", async ({ page }) => {
  await page.evaluate(() => {
    const w = window as any;
    const base = w.__paladinBaseInvoke;
    w.__paladinBaseInvoke = (method: string, args: unknown) =>
      method === "terminalStart"
        ? new Promise((resolve) => {
            w.__releaseFocusedTerminal = () => resolve("focus-terminal");
          })
        : base(method, args);
  });
  await page.click("#ideTerminalToggle");
  await expect.poll(() => page.evaluate(() => typeof (window as any).__releaseFocusedTerminal)).toBe("function");
  await page.locator("#promptInput").focus();
  await page.evaluate(() => (window as any).__releaseFocusedTerminal());
  await expect.poll(() => page.evaluate(() => (window as any).__e2eTerminalResizes?.length ?? 0)).toBeGreaterThan(0);
  await page.evaluate(
    () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
  );
  await expect(page.locator("#promptInput")).toBeFocused();
});

test("closing a terminal cancels pending layout and disconnects its observer", async ({ page }) => {
  await page.evaluate(async () => {
    const module = "/src/features/sidePane/terminal.ts";
    const { newTerminalTab, activateTerminal, disposeTerminal } = await import(module);
    const tab = newTerminalTab("dispose-test", "/home/tester/project", "dispose-test");
    const host = document.createElement("section");
    host.id = "disposeTerminalHost";
    host.style.cssText =
      "position:fixed;left:160px;top:100px;width:640px;height:320px;display:flex;flex-direction:column";
    tab.body.hidden = false;
    host.append(tab.body);
    document.querySelector("#mainCard")!.append(host);
    (window as any).__disposableTerminal = tab;
    (window as any).__closeTerminalFixture = () => {
      activateTerminal(tab);
      disposeTerminal(tab);
    };
  });
  await expect.poll(() => page.evaluate(() => (window as any).__disposableTerminal.inputReady)).toBe(true);
  await page.evaluate(() => {
    const w = window as any;
    w.__unexpectedRefresh = 0;
    const term = w.__disposableTerminal.term;
    const refresh = term.refresh.bind(term);
    term.refresh = (...args: any[]) => {
      w.__unexpectedRefresh++;
      refresh(...args);
    };
    w.__closeTerminalFixture();
    document.getElementById("disposeTerminalHost")!.style.height = "500px";
  });
  await page.evaluate(
    () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
  );
  expect(await page.evaluate(() => (window as any).__unexpectedRefresh)).toBe(0);
  expect(await page.evaluate(() => (window as any).__e2eTerminalCloses)).toHaveLength(1);
});
