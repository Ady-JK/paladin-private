import { test, expect } from "@playwright/test";
import { showSidebar } from "./drawer";

// The floating "files changed" marker follows every turn that edits files, in a
// Codex session as in any other, whichever tool reports the edit.
for (const tool of [
  { name: "write", args: '{"path":"core/a.go"}', control: true },
  { name: "write", args: '{"path":"core/a.go"}' },
  { name: "edit", args: '{"path":"core/a.go"}' },
  { name: "apply_patch", args: '{"path":"core/a.go"}' },
  { name: "delete", args: '{"path":"core/a.go"}' },
  { name: "shell", args: '{"command":"touch core/a.go"}' },
]) {
  test(`a running ${tool.control ? "Paladin" : "Codex"} turn shows the floating summary after ${tool.name}`, async ({
    page,
  }) => {
    await page.addInitScript({ path: "e2e/paladin-stub.js" });
    await page.addInitScript(() => {
      const w = window as any;
      w.__e2eChanges = {
        available: true,
        turns: [{ turn: 0, files: [{ path: "core/a.go", status: "created" }] }],
        files: [{ path: "core/a.go", status: "created" }],
      };
      w.__e2eRunTurn = (_params: unknown, handlers: unknown) =>
        new Promise(() => {
          w.__changeHandlers = handlers;
        });
    });
    await page.goto("/");
    await expect(page.locator("#promptInput")).toBeVisible();
    await showSidebar(page);
    await page.click("#newSessionBtn");
    await page.click(tool.control ? "#sessionStartBtn" : "#sessionStartCodexBtn");
    await page.fill("#promptInput", "edit a file");
    await page.click("#sendBtn");
    await page.waitForFunction(() => Boolean((window as any).__changeHandlers));
    await page.evaluate(
      (t) =>
        (window as any).__changeHandlers.onTool({
          id: "t1",
          name: t.name,
          arguments: t.args,
          result: "{}",
          status: "ok",
        }),
      tool,
    );
    await expect(page.locator("#liveChanges")).toContainText("1 file");
  });
}

// Codex works on a goal by itself, in turns nobody typed. Such a turn has no
// user row, so its edits show against the turn before it.
test("a goal's own turn shows the floating summary for the files it edits", async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.addInitScript(() => {
    (window as any).__e2eChanges = {
      available: true,
      turns: [{ turn: 0, files: [{ path: "core/a.go", status: "created", added: 3, removed: 0 }] }],
      files: [{ path: "core/a.go", status: "created", added: 3, removed: 0 }],
    };
    // The first turn is persisted at row 0, which is also the newest change turn:
    // a turn counted by its own row would find nothing left to attach to.
    (window as any).__e2eRunTurn = () => Promise.resolve({ reply: "Goal set.", index: 0 });
  });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
  await page.fill("#promptInput", "set a goal");
  await page.click("#sendBtn");
  await expect(page.locator("#messages [data-turn-index]")).toHaveCount(1);
  await page.evaluate(() => {
    const hub = (window as any).__e2eHub;
    const turn = { turnId: "goal-1", sessionId: "sess-notify-1", message: "", state: "running", resume: true };
    hub.emit({ event: "turn/start", sessionId: "sess-notify-1", turnId: "goal-1", turn });
    hub.emit({
      event: "chat/tool",
      sessionId: "sess-notify-1",
      turnId: "goal-1",
      tool: { id: "g1", name: "write", arguments: '{"path":"core/a.go"}', result: "{}", status: "ok" },
    });
  });
  await expect(page.locator("#liveChanges")).toContainText("1 file");
  await expect(page.locator("#liveChanges")).toContainText("+3");
});
