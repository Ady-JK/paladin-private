import { expect, test, type Page } from "@playwright/test";

const modifier = process.platform === "darwin" ? "Meta" : "Control";
const address = (page: Page) => page.locator("#browserBody .web-url");
const tabs = (page: Page) => page.locator("#browserTabs .browser-tab");
const ensures = (page: Page): Promise<any[]> => page.evaluate(() => (window as any).__e2eViewEnsures || []);

async function viewState(page: Page, state: Record<string, unknown> = {}): Promise<void> {
  const [last] = (await ensures(page)).slice(-1);
  await page.evaluate((value) => (window as any).__e2eViewStateCb(value), {
    name: last?.name ?? "web:t1",
    url: "https://chatgpt.com/",
    title: "ChatGPT",
    canGoBack: false,
    canGoForward: false,
    loading: false,
    favicon: "",
    error: "",
    ...state,
  });
}

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
  await page.click("#modeBrowserBtn");
  await expect(page.locator("#browserBody .web-new-tab")).toBeVisible();
});

test("Browser mode starts on a focused new tab, without any native page request", async ({ page }) => {
  await expect(tabs(page)).toHaveCount(1);
  await expect(tabs(page)).toContainText("New tab");
  await expect(address(page)).toBeFocused();
  await expect(address(page)).toHaveAttribute("placeholder", "Search Bing or enter an address");
  await expect(page.locator("#browserBody .web-new-tab h2")).toHaveText("Where to?");
  await expect(page.locator("#browserBody .web-shortcut")).toHaveCount(5);
  expect(await ensures(page)).toHaveLength(0);
  await expect(page.locator("#webMenu")).toBeHidden();
});

test("plus immediately opens another tab and keyboard new/close/address shortcuts work", async ({ page }) => {
  await page.click("#browserNewTab");
  await expect(tabs(page)).toHaveCount(2);
  await expect(address(page)).toBeFocused();
  await expect(page.locator("#webMenu")).toBeHidden();
  await page.keyboard.press(`${modifier}+t`);
  await expect(tabs(page)).toHaveCount(3);
  await page.keyboard.press(`${modifier}+w`);
  await expect(tabs(page)).toHaveCount(2);
  await page.keyboard.press(`${modifier}+l`);
  await expect(address(page)).toBeFocused();
});

for (const query of ["weather", "how to centre a div", "a & b + c? #hello", "日本語 search"]) {
  test(`Bing search submits exactly the encoded query: ${query}`, async ({ page }) => {
    await address(page).fill(query);
    expect(await ensures(page)).toHaveLength(0); // No live search suggestions.
    await address(page).press("Enter");
    await expect
      .poll(async () => (await ensures(page)).at(-1)?.url)
      .toBe(`https://www.bing.com/search?q=${encodeURIComponent(query)}`);
    await expect(page.locator("#browserBody .web-new-tab")).toBeHidden();
  });
}

test("Google preference persists and is shared by other tabs without navigating", async ({ page }) => {
  await page.selectOption("#browserBody .web-provider", "google");
  await expect(address(page)).toHaveAttribute("placeholder", "Search Google or enter an address");
  expect(await ensures(page)).toHaveLength(0);
  await page.click("#browserNewTab");
  await expect(page.locator("#browserBody .web-provider")).toHaveValue("google");
  await page.reload();
  await expect(page.locator("#browserView")).toBeVisible();
  await expect(page.locator("#browserBody .web-provider")).toHaveValue("google");
  await address(page).fill("browser design");
  await address(page).press("Enter");
  await expect
    .poll(async () => (await ensures(page)).at(-1)?.url)
    .toBe("https://www.google.com/search?q=browser%20design");
});

for (const input of [
  "chatgpt.com",
  "https://chatgpt.com/",
  "https://intranet/",
  "chatgpt.com:8443/path",
  "localhost:8443",
  "[::1]",
  "[::1]:8443",
  "https://chatgpt.com/?q=me@example.com",
  "chatgpt.com/@name",
]) {
  test(`an address is opened, not searched: ${input}`, async ({ page }) => {
    await address(page).fill(input);
    await address(page).press("Enter");
    await expect
      .poll(async () => (await ensures(page)).at(-1)?.url)
      .toBe(new URL(input.startsWith("https://") ? input : `https://${input}`).toString());
  });
}

for (const input of [
  "javascript:alert(1)",
  "http://chatgpt.com",
  "file:///etc/hosts",
  "data:text/html,hi",
  "user@intranet",
  "java\tscript:alert(1)",
  "https://user:password@chatgpt.com/",
  "",
]) {
  test(`unsafe or empty input is refused locally: ${input || "empty"}`, async ({ page }) => {
    await address(page).fill(input);
    await address(page).press("Enter");
    await expect(page.locator("#browserBody .web-status")).toContainText("secure https address");
    expect(await ensures(page)).toHaveLength(0);
  });
}

test("saved-site shortcuts navigate in the same tab, and removing one updates all new tabs", async ({ page }) => {
  await page.locator('#browserBody [data-shortcut-url="https://chatgpt.com/"]').click();
  await expect.poll(async () => (await ensures(page)).at(-1)?.url).toBe("https://chatgpt.com/");
  await expect(tabs(page)).toHaveCount(1);
  await page.click("#browserNewTab");
  await page.click("#browserBody .web-menu-trigger");
  await expect(page.locator("#webMenu")).toBeVisible();
  await page.locator('[data-web-del="https://chatgpt.com/"]').click();
  await page.keyboard.press("Escape");
  await expect(page.locator('#browserBody [data-shortcut-url="https://chatgpt.com/"]')).toHaveCount(0);
});

test("adding a shortcut uses the existing saved-sites dialog", async ({ page }) => {
  await page.locator("#browserBody [data-add-shortcut]").click();
  await expect(page.locator("#siteModal")).toBeVisible();
  await page.fill("#siteName", "ChatGPT docs");
  await page.fill("#siteUrl", "https://chatgpt.com/docs");
  await page.click("#siteAddBtn");
  await expect.poll(async () => (await ensures(page)).at(-1)?.url).toBe("https://chatgpt.com/docs");
  await page.click("#browserNewTab");
  await expect(page.locator('#browserBody [data-shortcut-url="https://chatgpt.com/docs"]')).toBeVisible();
});

test("loading shows a spinner and Stop, completed loads show the page favicon and Reload", async ({ page }) => {
  await address(page).fill("chatgpt.com");
  await address(page).press("Enter");
  await expect.poll(async () => (await ensures(page)).length).toBeGreaterThan(0);
  await expect(tabs(page).locator(".browser-tab-spinner")).toBeVisible();
  await expect(page.locator("#browserBody .web-reload")).toHaveAttribute("aria-label", "Stop loading");
  await page.click("#browserBody .web-reload");
  await expect.poll(() => page.evaluate(() => (window as any).__e2eViewStops)).toEqual(["web:t1"]);
  await viewState(page, {
    favicon:
      "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
  });
  await expect(tabs(page).locator(".browser-tab-spinner")).toHaveCount(0);
  await expect(tabs(page).locator("img")).toHaveAttribute(
    "src",
    "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
  );
  await expect(page.locator("#browserBody .web-reload")).toHaveAttribute("aria-label", "Reload");
  await expect(page.locator("#browserBody .web-status")).toBeHidden();
  await page.click("#browserBody .web-reload");
  await expect.poll(() => page.evaluate(() => (window as any).__e2eViewReloads)).toEqual(["web:t1"]);
});

test("page events preserve an address draft and native address shortcuts select the whole URL", async ({ page }) => {
  await address(page).fill("chatgpt.com");
  await address(page).press("Enter");
  await expect.poll(async () => (await ensures(page)).length).toBeGreaterThan(0);
  await address(page).fill("unfinished search");
  await viewState(page, { url: "https://chatgpt.com/c/123" });
  await expect(address(page)).toHaveValue("unfinished search");
  await address(page).press("Escape");
  await expect(address(page)).toHaveValue("https://chatgpt.com/c/123");
  await page.evaluate(() => (window as any).__e2eViewShortcut({ name: "web:t1", action: "address" }));
  await expect(address(page)).toBeFocused();
  expect(await address(page).evaluate((el: HTMLInputElement) => el.selectionEnd! - el.selectionStart!)).toBe(
    "https://chatgpt.com/c/123".length,
  );
});

test("load errors are visible, and unsafe favicon URLs are never inserted", async ({ page }) => {
  await address(page).fill("chatgpt.com");
  await address(page).press("Enter");
  await expect.poll(async () => (await ensures(page)).length).toBeGreaterThan(0);
  await viewState(page, { error: "Could not load this page: ERR_NAME_NOT_RESOLVED", favicon: "javascript:alert(1)" });
  await expect(page.locator("#browserBody .web-status")).toContainText("ERR_NAME_NOT_RESOLVED");
  await expect(tabs(page).locator("img")).toHaveCount(0);
});

test("the star prefills Save site and highlights a saved page", async ({ page }) => {
  await address(page).fill("https://chatgpt.com/docs");
  await address(page).press("Enter");
  await expect.poll(async () => (await ensures(page)).length).toBeGreaterThan(0);
  await viewState(page, { url: "https://chatgpt.com/docs", title: "Documentation" });
  await page.click("#browserBody .web-save");
  await expect(page.locator("#siteName")).toHaveValue("Documentation");
  await expect(page.locator("#siteUrl")).toHaveValue("https://chatgpt.com/docs");
  await page.click("#siteAddBtn");
  await expect(page.locator("#browserBody .web-save")).toHaveAttribute("aria-pressed", "true");
});

test("browser tabs are keyboard navigable and closing the last one leaves a usable new tab", async ({ page }) => {
  await page.click("#browserNewTab");
  await tabs(page).nth(1).focus();
  await page.keyboard.press("ArrowLeft");
  await expect(tabs(page).nth(0)).toHaveAttribute("aria-selected", "true");
  await expect(tabs(page).nth(0)).toBeFocused();
  await page.keyboard.press(`${modifier}+w`);
  await page.keyboard.press(`${modifier}+w`);
  await expect(tabs(page)).toHaveCount(1);
  await expect(address(page)).toBeFocused();
});

test("native shortcuts follow the selected IDE page rather than the side pane's active tab", async ({ page }) => {
  await address(page).fill("https://chatgpt.com/");
  await address(page).press("Enter");
  await page.click("#browserNewTab");
  await address(page).fill("https://chatgpt.com/c/second");
  await address(page).press("Enter");
  await page.click("#browserToAgentBtn");
  await page.click("#ideModeBtn");
  await expect(page.locator("#ideBrowserArea .pane-web:not([hidden])")).toBeVisible();
  await page.locator("#ideBrowserTabs .ide-tab-select").first().click();
  await expect.poll(() => page.evaluate(() => (window as any).__e2eViewShown)).toBe("web:t1");
  await page.evaluate(() => (window as any).__e2eViewShortcut({ name: "web:t1", action: "address" }));
  await expect(page.locator("#ideBrowserArea .pane-web:not([hidden]) .web-url")).toBeFocused();
});

for (const theme of ["dark", "light"]) {
  test(`the ${theme} new-tab layout matches the approved hierarchy`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.evaluate((value) => {
      document.documentElement.classList.remove("dark", "light");
      document.documentElement.classList.add(value);
    }, theme);
    const toolbar = (await page.locator("#browserBody .web-toolbar").boundingBox())!;
    const strip = (await page.locator(".browser-bar").boundingBox())!;
    expect(toolbar.y).toBeGreaterThanOrEqual(strip.y + strip.height - 1);
    const input = (await address(page).boundingBox())!;
    expect(input.width).toBeGreaterThan(500);
    await page.screenshot({ path: testInfo.outputPath(`new-tab-${theme}.png`), animations: "disabled" });
  });
}
