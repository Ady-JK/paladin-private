import { expect, test } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
});

for (const harness of ["", "codex", "claude"]) {
  for (const hidden of [false, true]) {
    test(`${harness || "Paladin"} commentary followed only by tools stays inspectable ${hidden ? "after background completion" : "live"}`, async ({
      page,
    }) => {
      await page.evaluate(
        async ({ harness, hidden }) => {
          const module = "/src/features/turnView.ts";
          const { TurnView } = await import(module);
          let mounted = !hidden;
          const view = new TurnView({
            sessionId: "work-test",
            harness,
            visible: () => true,
            mounted: () => mounted,
            tool: () => {},
          });
          document.querySelector("#messages")!.replaceChildren(view.wrapper);
          view.apply({ event: "chat/delta", delta: "Checking the files." });
          view.apply({ event: "chat/reasoning", reasoning: "Inspect the code." });
          view.apply({
            event: "chat/tool",
            tool: { id: "read1", name: "read", arguments: '{"path":"main.go"}', result: "read", status: "ok" },
          });
          view.finish({ reply: "Checking the files." });
          mounted = true;
          view.repaint();
          const foldModule = "/src/features/workedFold.ts";
          const { foldWork } = await import(foldModule);
          foldWork(view.wrapper);
        },
        { harness, hidden },
      );
      await expect(page.locator("#messages .work-group")).toHaveCount(1);
      await expect(page.locator("#messages .work-group")).toHaveAttribute("open", "");
      await expect(page.locator("#messages .tool-run")).toBeVisible();
      await expect(page.locator("#messages .worked-fold")).toHaveCount(0);
    });
  }
}

test("late tool updates retain their original group after commentary and replay stays idempotent", async ({ page }) => {
  await page.evaluate(async () => {
    const module = "/src/features/turnView.ts";
    const { TurnView } = await import(module);
    const view = new TurnView({ sessionId: "late-work", visible: () => true, tool: () => {} });
    document.querySelector("#messages")!.replaceChildren(view.wrapper);
    const first = { id: "first", name: "read", arguments: "{}", result: "", status: "running" };
    view.apply({ event: "chat/reasoning", seq: 1, reasoning: "First step." });
    view.apply({ event: "chat/tool", seq: 2, tool: first });
    view.apply({ event: "chat/delta", seq: 3, delta: "Next step." });
    view.apply({ event: "chat/reasoning", seq: 4, reasoning: "Second step." });
    view.apply({ event: "chat/tool", seq: 5, tool: { ...first, id: "second", status: "ok" } });
    view.apply({ event: "chat/tool", seq: 6, tool: { ...first, status: "failed", result: "failed" } });
    view.apply({ event: "chat/reasoning", seq: 4, reasoning: "Duplicate replay." });
    view.apply({ event: "chat/tool", seq: 5, tool: { ...first, id: "second", status: "ok" } });
  });
  const groups = page.locator("#messages .work-group");
  await expect(groups).toHaveCount(2);
  await expect(groups.nth(0).locator(":scope > summary")).toContainText("1 failed");
  await expect(groups.nth(1).locator(":scope > summary")).not.toContainText("failed");
  await expect(page.locator("#messages .think-block")).toHaveCount(2);
  await expect(page.locator("#messages .tool-row")).toHaveCount(2);
});
