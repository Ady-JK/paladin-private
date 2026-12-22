// Specs inspecting tool/reasoning internals explicitly open the shared live
// group as well as a completed turn's outer "Worked for …" disclosure.
import { expect, type Page } from "@playwright/test";

export async function openWork(page: Page): Promise<void> {
  await expect(page.locator("details.worked-fold, details.work-group").first()).toBeAttached();
  await page.evaluate(() => {
    for (const fold of Array.from(
      document.querySelectorAll<HTMLDetailsElement>("details.worked-fold, details.work-group"),
    )) {
      fold.open = true;
    }
  });
}
