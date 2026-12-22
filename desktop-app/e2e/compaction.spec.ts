import { test, expect } from "@playwright/test";
import { showSidebar } from "./drawer";

const SUMMARY =
  "**Summary**\n\n1. Primary Request and Intent:\n   - Update the docs.\n2. Key Technical Concepts:\n   - Go sidecar.";

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
});

// Claude Code announces a compaction, then writes its summary: both belong to
// one divider, and neither is a message of the user's.
test("a compaction that announces itself before its summary shows one divider with the summary", async ({ page }) => {
  await page.fill("#promptInput", "hello");
  await page.click("#sendBtn");
  await expect(page.locator("#messages")).toContainText("Stub reply to: hello");
  await page.evaluate(() => {
    (window as any).__e2eRunTurn = async (_params: unknown, handlers: any) => {
      handlers.onCompact({ phase: "done", reason: "auto", tokensBefore: 900000, tokensAfter: 9000 });
      await new Promise((resolve) => setTimeout(resolve, 100));
      handlers.onCompact({
        phase: "summary",
        reason: "auto",
        tokensBefore: 900000,
        tokensAfter: 9000,
        summary: "**Summary**\n\n1. Primary Request and Intent:\n   - Update the docs.",
      });
      return { reply: "" };
    };
  });
  await page.fill("#promptInput", "keep going");
  await page.click("#sendBtn");
  const divider = page.locator('#messages [data-notice="compaction"]');
  await expect(divider).toHaveCount(1);
  await expect(divider.locator(".chat-divider-summary li").first()).toContainText("Primary Request and Intent");
  await expect(page.locator("#messages .bubble-user")).toHaveCount(2);
});

test("a stored compaction shows its summary as formatted text, once", async ({ page }) => {
  await page.addInitScript((summary) => {
    const w = window as any;
    w.__e2eExtraSessions = [
      {
        sessionId: "sess-claude-c",
        cwd: "/home/tester/project",
        title: "Compacted",
        provider: "claude",
        harness: "claude",
        messageCount: 5,
      },
    ];
    w.__e2eOpenExtra = { "sess-claude-c": { provider: "claude", model: "m", harness: "claude" } };
    w.__e2eHistories = {
      "sess-claude-c": [
        { role: "user", content: "first question", createdAt: 1, index: 0 },
        { role: "assistant", content: "first answer", createdAt: 1, index: 1 },
        { role: "user", content: "/compact", createdAt: 2, index: 2 },
        {
          role: "system",
          kind: "compaction",
          content: summary,
          compaction: { reason: "manual", tokensBefore: 311220, tokensAfter: 9000 },
          createdAt: 2,
          index: 3,
        },
        { role: "user", content: "second question", createdAt: 3, index: 4 },
      ],
    };
  }, SUMMARY);
  await page.reload();
  await showSidebar(page);
  await page.locator('#sessionList [data-session="sess-claude-c"]').first().click();
  const divider = page.locator('#messages [data-notice="compaction"]');
  await expect(divider).toHaveCount(1);
  await expect(divider.locator(".chat-divider-label")).toContainText("Context compacted");
  await expect(divider.locator(".chat-divider-summary li").first()).toContainText("Primary Request and Intent");
  await expect(divider.locator(".chat-divider-summary")).not.toContainText("system-reminder");
  // The compaction is a divider, not a second user message.
  await expect(page.locator("#messages .bubble-user")).toHaveText(["first question", "/compact", "second question"]);
});
