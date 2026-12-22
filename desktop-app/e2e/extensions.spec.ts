// extensions.spec.ts covers the Extensions hub: its tabs and the Codex / Paladin
// switch, /plugins in Paladin and Codex sessions, and every Codex tab (plugins
// and marketplaces, MCP servers, hooks, skills, apps) against the stub's
// in-memory Codex.
import { test, expect, type Page } from "@playwright/test";
import { showSidebar } from "./drawer";

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "e2e/paladin-stub.js" });
  await page.goto("/");
  await expect(page.locator("#promptInput")).toBeVisible();
});

const hub = (page: Page) => page.locator("#extensionsModal");

async function openHub(page: Page, scope?: "codex" | "paladin"): Promise<void> {
  await page.click("#extensionsBtn");
  await expect(hub(page)).toBeVisible();
  if (scope) await page.click(`#extScope [data-ext-scope="${scope}"]`);
}

async function calls(page: Page, cmd: string): Promise<{ cmd: string; args: any }[]> {
  return page.evaluate((c) => ((window as any).__e2eExtCalls || []).filter((x: any) => x.cmd === c), cmd);
}

async function startCodexSession(page: Page): Promise<void> {
  await showSidebar(page);
  await page.click("#newSessionBtn");
  await page.click("#sessionStartCodexBtn");
  await expect(page.locator("body")).toHaveClass(/harness-codex/);
}

const card = (page: Page, id: string) => page.locator(`.ext-card[data-plugin="${id}"]`);

test("the rail button opens the hub on Plugins, and the tabs follow the scope", async ({ page }) => {
  await openHub(page);
  await expect(page.locator("#extTitle")).toHaveText("Extensions");
  // No Codex session is open, so it starts as Paladin's.
  await expect(page.locator('#extScope [data-ext-scope="paladin"]')).toHaveAttribute("aria-checked", "true");
  await expect(page.locator("#extTabPlugins")).toHaveAttribute("aria-selected", "true");
  for (const tab of ["Plugins", "Mcp", "Hooks", "Skills", "Tools"])
    await expect(page.locator(`#extTab${tab}`)).toBeVisible();
  await expect(page.locator("#extTabApps")).toBeHidden();
  await page.click('#extScope [data-ext-scope="codex"]');
  await expect(page.locator("#extTabApps")).toBeVisible();
  await expect(page.locator("#extTabTools")).toBeHidden();
  // A tab that does not exist in the new scope falls back to Plugins.
  await page.click("#extScope [data-ext-scope='paladin']");
  await page.click("#extTabTools");
  await expect(page.locator("#extPaneTools")).toBeVisible();
  await page.click('#extScope [data-ext-scope="codex"]');
  await expect(page.locator("#extTabPlugins")).toHaveAttribute("aria-selected", "true");
  await expect(page.locator("#extPaneTools")).toBeHidden();
});

test("the hub closes from its button, Escape and the backdrop", async ({ page }) => {
  await openHub(page);
  await page.click("#extensionsCloseBtn");
  await expect(hub(page)).toBeHidden();
  await openHub(page);
  await page.keyboard.press("Escape");
  await expect(hub(page)).toBeHidden();
  await openHub(page);
  await page.mouse.click(4, 4);
  await expect(hub(page)).toBeHidden();
});

test("arrow keys move along the tabs", async ({ page }) => {
  await openHub(page, "codex");
  await page.locator("#extTabPlugins").focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.locator("#extTabMcp")).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("End");
  await expect(page.locator("#extTabApps")).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("ArrowRight");
  await expect(page.locator("#extTabPlugins")).toHaveAttribute("aria-selected", "true");
});

test("/plugins in a Paladin session opens the hub on Plugins", async ({ page }) => {
  await page.fill("#promptInput", "/plugins");
  await page.keyboard.press("Enter");
  await expect(hub(page)).toBeVisible();
  await expect(page.locator("#extTabPlugins")).toHaveAttribute("aria-selected", "true");
  // It ran here: nothing was sent to the agent.
  expect(await page.evaluate(() => (window as any).__e2eSubmits || [])).toHaveLength(0);
  await expect(page.locator("#extPanePlugins .ext-note").first()).toContainText("Plugins are Codex's");
});

test("/plugins in a Codex session opens Codex's plugin manager instead of reaching Codex", async ({ page }) => {
  await startCodexSession(page);
  await page.fill("#promptInput", "/plugins");
  await page.keyboard.press("Enter");
  await expect(hub(page)).toBeVisible();
  await expect(page.locator('#extScope [data-ext-scope="codex"]')).toHaveAttribute("aria-checked", "true");
  await expect(page.locator("#extTabPlugins")).toHaveAttribute("aria-selected", "true");
  await expect(card(page, "docs@bundled")).toBeVisible();
  expect(await page.evaluate(() => (window as any).__e2eSubmits || [])).toHaveLength(0);
  // The Paladin-only banner is not shown for Codex's own.
  await expect(page.locator("#extPanePlugins .ext-note", { hasText: "Plugins are Codex's" })).toHaveCount(0);
});

test("/plugins is offered in the slash menu of both agents", async ({ page }) => {
  await page.fill("#promptInput", "/plug");
  await expect(page.locator("#slashPopup")).toContainText("Plugins & extensions");
  await page.fill("#promptInput", "");
  await startCodexSession(page);
  await page.fill("#promptInput", "/plug");
  await expect(page.locator("#slashPopup")).toContainText("Plugins & extensions");
});

test("Plugins lists what is installed first, with its update and counts on the filters", async ({ page }) => {
  await openHub(page, "codex");
  await expect(card(page, "docs@bundled")).toBeVisible();
  await expect(card(page, "docs@bundled")).toContainText("Update available");
  await expect(card(page, "docs@bundled")).toContainText("Enabled");
  await expect(card(page, "chrome@bundled")).toHaveCount(0);
  await expect(page.locator('[data-plugin-filter="installed"]')).toHaveText("Installed 2");
  await expect(page.locator('[data-plugin-filter="featured"]')).toHaveText("Featured 1");
  await expect(page.locator('[data-plugin-filter="all"]')).toHaveText("All 5");
  await expect(page.locator("#extTabPlugins .ext-count")).toHaveText("2");
  await page.click('[data-plugin-filter="featured"]');
  await expect(card(page, "chrome@bundled")).toBeVisible();
  await expect(page.locator(".ext-card")).toHaveCount(1);
  await page.click('[data-plugin-filter="all"]');
  await expect(page.locator(".ext-card")).toHaveCount(5);
});

test("search narrows the list without losing focus, and says when nothing matches", async ({ page }) => {
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  await page.locator("#extPluginSearch").focus();
  await page.keyboard.type("chro");
  await expect(page.locator(".ext-card")).toHaveCount(1);
  await expect(page.locator("#extPluginSearch")).toBeFocused();
  await page.fill("#extPluginSearch", "zzz");
  await expect(page.locator("#extPluginResults")).toContainText("Nothing matches");
  // It matches the developer and category too, not only the name.
  await page.fill("#extPluginSearch", "acme");
  await expect(page.locator(".ext-card")).toHaveCount(5);
  await page.fill("#extPluginSearch", "productivity");
  await expect(page.locator(".ext-card")).toHaveCount(5);
});

test("a plugin that cannot be installed says why and offers no Install", async ({ page }) => {
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  const locked = card(page, "locked@bundled");
  await expect(locked).toContainText("Turned off by your administrator");
  await expect(locked.locator("[data-plugin-install]")).toBeDisabled();
});

test("installing a plugin passes its marketplace, then shows it installed with a restart hint", async ({ page }) => {
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  await card(page, "chrome@bundled").locator("[data-plugin-install]").click();
  await expect(card(page, "chrome@bundled")).toContainText("Enabled");
  const [install] = await calls(page, "codexPluginInstall");
  expect(install.args).toEqual({ marketplacePath: "/m/bundled/.agents/plugins/marketplace.json", name: "chrome" });
  await expect(page.locator("#extPluginNotes")).toContainText("Chrome installed");
  await expect(page.locator("#extPluginNotes")).toContainText("may need to be restarted");
  await expect(page.locator('[data-plugin-filter="installed"]')).toHaveText("Installed 3");
});

test("installing shows busy state, blocks a second click and sends one request", async ({ page }) => {
  await page.evaluate(() => ((window as any).__e2eExtDelay = 400));
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  const button = card(page, "chrome@bundled").locator("[data-plugin-install]");
  await button.click();
  await expect(card(page, "chrome@bundled").locator("[data-plugin-install]")).toHaveText("Installing…");
  await expect(card(page, "chrome@bundled").locator("[data-plugin-install]")).toBeDisabled();
  await expect(card(page, "chrome@bundled")).toContainText("Enabled");
  expect(await calls(page, "codexPluginInstall")).toHaveLength(1);
});

test("a failed install says so, leaves the plugin uninstalled and can be tried again", async ({ page }) => {
  await page.evaluate(() => ((window as any).__e2eExtFail = { codexPluginInstall: "network down" }));
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  await card(page, "chrome@bundled").locator("[data-plugin-install]").click();
  await expect(page.locator("#toast")).toContainText("Could not install Chrome: network down");
  const again = card(page, "chrome@bundled").locator("[data-plugin-install]");
  await expect(again).toBeEnabled();
  await expect(again).toHaveText("Install");
  await page.evaluate(() => ((window as any).__e2eExtFail = {}));
  await again.click();
  await expect(card(page, "chrome@bundled")).toContainText("Enabled");
});

test("an app that needs signing in is offered as a link, and only web addresses are", async ({ page }) => {
  await page.evaluate(() => {
    (window as any).__e2eExtSignIn = [
      { id: "a1", name: "Drive", installUrl: "https://example.com/auth" },
      { id: "a2", name: "Evil", installUrl: "javascript:alert(1)" },
    ];
  });
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  await card(page, "chrome@bundled").locator("[data-plugin-install]").click();
  await expect(page.locator("#extPluginNotes")).toContainText("Sign in to Drive, Evil");
  await expect(page.locator("#extPluginNotes [data-plugin-link]")).toHaveCount(1);
  await page.click("#extPluginNotes [data-plugin-link]");
  expect(await page.evaluate(() => (window as any).__e2eOpened)).toEqual(["https://example.com/auth"]);
  await page.click("[data-plugin-dismiss]");
  await expect(page.locator("#extPluginNotes")).toBeEmpty();
});

test("updating reinstalls from the same marketplace", async ({ page }) => {
  await openHub(page, "codex");
  await card(page, "docs@bundled").getByRole("button", { name: "Update" }).click();
  await expect(card(page, "docs@bundled")).not.toContainText("Update available");
  const [install] = await calls(page, "codexPluginInstall");
  expect(install.args.name).toBe("docs");
  await expect(page.locator("#extPluginNotes")).toContainText("Docs updated");
});

test("removing a plugin asks first and can be cancelled", async ({ page }) => {
  await openHub(page, "codex");
  await card(page, "docs@bundled").locator("[data-plugin-remove-ask]").click();
  await expect(card(page, "docs@bundled")).toContainText("Cancel");
  await card(page, "docs@bundled").locator("[data-plugin-remove-cancel]").click();
  expect(await calls(page, "codexPluginUninstall")).toHaveLength(0);
  await card(page, "docs@bundled").locator("[data-plugin-remove-ask]").click();
  await card(page, "docs@bundled").locator("[data-plugin-remove]").click();
  await expect(card(page, "docs@bundled")).toHaveCount(0);
  expect((await calls(page, "codexPluginUninstall"))[0].args).toEqual({ pluginId: "docs@bundled" });
  await expect(page.locator("#toast")).toContainText("Docs removed");
});

test("the switch turns an installed plugin off and on", async ({ page }) => {
  await openHub(page, "codex");
  const toggle = card(page, "docs@bundled").locator("[data-plugin-toggle]");
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-checked", "false");
  await expect(card(page, "docs@bundled")).toContainText("Off");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  expect((await calls(page, "codexPluginSetEnabled")).map((c) => c.args.enabled)).toEqual([false, true]);
});

test("details show what a plugin brings, offer only safe links, and close with Escape before the hub", async ({
  page,
}) => {
  await openHub(page, "codex");
  await card(page, "docs@bundled").locator("[data-plugin-open]").click();
  const detail = page.locator("#extPluginDetail");
  await expect(detail).toBeVisible();
  await expect(detail).toContainText("Docs, in long form");
  await expect(detail).toContainText("docs:read");
  await expect(detail).toContainText("docs-srv");
  await expect(detail).toContainText("preToolUse");
  await expect(detail).toContainText("Drive");
  await expect(detail).toContainText("Try it out");
  // Its privacy link is a javascript: URL, so it is not offered.
  await expect(detail.getByRole("button", { name: "Website" })).toBeVisible();
  await expect(detail.getByRole("button", { name: "Privacy policy" })).toHaveCount(0);
  await detail.getByRole("button", { name: "Website" }).click();
  expect(await page.evaluate(() => (window as any).__e2eOpened)).toEqual(["https://example.com/site"]);
  expect((await calls(page, "codexPluginRead"))[0].args).toEqual({
    marketplacePath: "/m/bundled/.agents/plugins/marketplace.json",
    name: "docs",
  });
  await page.keyboard.press("Escape");
  await expect(detail).toBeHidden();
  await expect(hub(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(hub(page)).toBeHidden();
});

test("a plugin can be installed from its details panel", async ({ page }) => {
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  await card(page, "chrome@bundled").locator("[data-plugin-open]").click();
  await page.locator("#extPluginDetail [data-plugin-install]").click();
  await expect(page.locator("#extPluginDetail [data-plugin-toggle]")).toBeVisible();
  await expect(card(page, "chrome@bundled")).toContainText("Enabled");
});

test("marketplaces: add one, upgrade it, and remove it after confirming", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("[data-plugin-markets]");
  const markets = page.locator("#extPluginMarkets");
  await expect(markets).toContainText("Bundled");
  await expect(markets).toContainText("My marketplace");
  // A built-in marketplace can be neither upgraded nor removed.
  await expect(markets.locator(".ext-market", { hasText: "Bundled" }).locator("button")).toHaveCount(0);
  await markets.locator('[name="source"]').fill("acme/plugins");
  await markets.locator('[name="ref"]').fill("main");
  await markets.getByRole("button", { name: "Add marketplace" }).click();
  await expect(markets).toContainText("plugins");
  expect((await calls(page, "codexMarketplaceAdd"))[0].args).toEqual({ source: "acme/plugins", ref: "main" });
  await expect(page.locator("#toast")).toContainText("Added plugins");
  const row = markets.locator(".ext-market", { hasText: "My marketplace" });
  await row.locator("[data-market-upgrade]").click();
  await expect(page.locator("#toast")).toContainText("Upgraded mine");
  await row.locator("[data-market-remove-ask]").click();
  await row.locator("[data-market-remove]").click();
  await expect(markets).not.toContainText("My marketplace");
  expect((await calls(page, "codexMarketplaceRemove"))[0].args).toEqual({ name: "mine" });
  await markets.getByRole("button", { name: "Upgrade all" }).click();
  await expect(page.locator("#toast")).toContainText("Upgraded");
});

test("adding a marketplace needs a source", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("[data-plugin-markets]");
  await page.locator('#extPluginMarkets [name="source"]').press("Enter");
  await expect(page.locator("#toast")).toContainText("Enter a Git URL");
  expect(await calls(page, "codexMarketplaceAdd")).toHaveLength(0);
});

test("a catalog that needs a ChatGPT sign-in is explained without hiding the plugins", async ({ page }) => {
  await page.evaluate(() => {
    (window as any).__e2eExtErrors = ["workspace-directory: chatgpt authentication required for remote plugin catalog"];
  });
  await openHub(page, "codex");
  await expect(page.locator("#extPluginNotes")).toContainText("Sign in to ChatGPT in Codex");
  await expect(card(page, "docs@bundled")).toBeVisible();
});

test("when Codex cannot be reached the tab says what to do", async ({ page }) => {
  await page.evaluate(() => ((window as any).__e2eExtFail = { codexPlugins: "codex executable file not found" }));
  await openHub(page, "codex");
  await expect(page.locator("#extPanePlugins")).toContainText("isn't installed");
});

test("MCP: Codex's servers show their state, and a plugin's or built-in one is not removable", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabMcp");
  const list = page.locator("#extMcpCodex");
  await expect(list.locator(".mcp-server")).toHaveCount(5);
  await expect(list.locator('.mcp-server[data-state="ready"]').first()).toContainText("Ready · 3 tools");
  await expect(list.locator('.mcp-server[data-state="failed"]')).toContainText("spawn failed");
  await expect(list.locator(".mcp-server", { hasText: "docs-srv" })).toContainText("Plugin docs");
  await expect(
    list.locator(".mcp-server", { hasText: "docs-srv" }).locator("[data-cmcp-remove-ask], [data-cmcp-toggle]"),
  ).toHaveCount(0);
  await expect(list.locator(".mcp-server", { hasText: "codex_apps" })).toContainText("Built in");
  await expect(page.locator("#extTabMcp .ext-count")).toHaveText("5");
});

test("MCP: signing in opens the address Codex gives", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabMcp");
  await page.locator("#extMcpCodex [data-cmcp-login='docs']").click();
  await expect
    .poll(() => page.evaluate(() => (window as any).__e2eOpened))
    .toEqual(["https://auth.example.com/login?id=1"]);
  await expect(page.locator("#toast")).toContainText("Finish signing in");
});

test("MCP: adding a server splits the command line, or takes a URL, and refuses bad input", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabMcp");
  const add = async (name: string, target: string) => {
    await page.click("[data-cmcp-add-open]");
    await page.fill('#extMcpCodex [name="name"]', name);
    await page.fill('#extMcpCodex [name="target"]', target);
    await page.locator("#extMcpCodex [data-cmcp-add] button[type=submit]").click();
  };
  await add("files", 'npx -y "@acme/files server" --root /tmp');
  await expect(page.locator("#extMcpCodex .mcp-server", { hasText: "files" })).toBeVisible();
  expect((await calls(page, "codexMcpAdd"))[0].args).toEqual({
    name: "files",
    command: "npx",
    args: ["-y", "@acme/files server", "--root", "/tmp"],
  });
  await add("web", "https://x.example/mcp");
  expect((await calls(page, "codexMcpAdd"))[1].args).toEqual({ name: "web", url: "https://x.example/mcp" });
  // Missing pieces and a duplicate name are refused with a reason, in place.
  await page.click("[data-cmcp-add-open]");
  await page.locator("#extMcpCodex [data-cmcp-add] button[type=submit]").click();
  await expect(page.locator("#extMcpCodex")).toContainText("Give the server a name");
  await page.fill('#extMcpCodex [name="name"]', "files");
  await page.fill('#extMcpCodex [name="target"]', "node x.js");
  await page.locator("#extMcpCodex [data-cmcp-add] button[type=submit]").click();
  await expect(page.locator("#extMcpCodex .mcp-editor-error")).toContainText("already exists");
});

test("MCP: a configured server can be switched, removed after confirming, and all can be reloaded", async ({
  page,
}) => {
  await openHub(page, "codex");
  await page.click("#extTabMcp");
  const local = page.locator("#extMcpCodex .mcp-server", { hasText: "local" });
  await local.locator("[data-cmcp-toggle]").click();
  await expect(page.locator("#extMcpCodex .mcp-server", { hasText: "local" })).toHaveAttribute(
    "data-state",
    "disabled",
  );
  expect((await calls(page, "codexMcpSetEnabled"))[0].args).toEqual({ name: "local", enabled: false });
  await local.locator("[data-cmcp-remove-ask]").click();
  await local.locator("[data-cmcp-remove-cancel]").click();
  expect(await calls(page, "codexMcpRemove")).toHaveLength(0);
  await local.locator("[data-cmcp-remove-ask]").click();
  await local.locator("[data-cmcp-remove]").click();
  await expect(page.locator("#extMcpCodex .mcp-server", { hasText: "local" })).toHaveCount(0);
  await page.click("[data-cmcp-reload]");
  await expect(page.locator("#toast")).toContainText("reloaded");
});

test("Hooks: a new hook needs approval, a managed one cannot be changed", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabHooks");
  const hooks = page.locator("#extHooksCodex");
  await expect(hooks.locator(".ext-hook")).toHaveCount(3);
  const pending = hooks.locator(".ext-hook", { hasText: "echo hooked" });
  await expect(pending).toContainText("Needs your approval");
  await expect(pending).toContainText("Plugin docs");
  await expect(pending).toContainText("Pre tool use");
  await expect(pending).toContainText("matches Bash");
  const managed = hooks.locator(".ext-hook", { hasText: "audit.sh" });
  await expect(managed).toContainText("Managed by your organisation");
  await expect(managed.locator("[data-chook-toggle]")).toHaveCount(0);
  await pending.getByRole("button", { name: "Approve" }).click();
  await expect(pending).not.toContainText("Needs your approval");
  expect((await calls(page, "codexHookSet"))[0].args).toEqual({ key: "k1", trustHash: "sha256:a/sha256:b" });
  await hooks.locator(".ext-hook", { hasText: "notify.sh" }).locator("[data-chook-toggle]").click();
  await expect(hooks.locator(".ext-hook", { hasText: "notify.sh" })).toHaveClass(/is-off/);
  expect((await calls(page, "codexHookSet"))[1].args).toEqual({ key: "k2", enabled: false });
});

test("Skills: Codex's skills are grouped by where they come from, and a switch uses the exact skill", async ({
  page,
}) => {
  await openHub(page, "codex");
  await page.click("#extTabSkills");
  const skills = page.locator("#extSkillsCodex");
  await expect(skills.locator(".ext-group")).toHaveText(["Built in", "Plugin docs", "This project"]);
  await expect(skills.locator(".ext-skill.is-off")).toContainText("create-plan");
  await skills.locator(".ext-skill", { hasText: "create-plan" }).locator("[data-skill-toggle]").click();
  await expect(skills.locator(".ext-skill.is-off")).toHaveCount(0);
  expect((await calls(page, "codexSkillSet"))[0].args).toEqual({ path: "/s/create-plan/SKILL.md", enabled: true });
  await skills.locator(".ext-skill-search").fill("guava");
  await expect(skills.locator(".ext-skill")).toHaveCount(1);
});

test("Skills: Paladin's own skills list with a working switch", async ({ page }) => {
  await openHub(page, "paladin");
  await page.click("#extTabSkills");
  const skills = page.locator("#extSkillsPaladin");
  await expect(skills.locator(".ext-skill")).toContainText("debugging");
  await skills.locator("[data-skill-toggle]").click();
  await expect(skills.locator(".ext-skill.is-off")).toHaveCount(1);
});

test("Apps: connectors are listed by name and switched on and off", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabApps");
  const apps = page.locator("#extAppsCodex .ext-skill");
  await expect(apps).toHaveText([/Microsoft SharePoint/, /Microsoft Teams/]);
  await expect(page.locator("#extAppsCodex .ext-skill.is-off")).toContainText("SharePoint");
  await apps.nth(0).locator("[data-app-toggle]").click();
  await expect(page.locator("#extAppsCodex .ext-skill.is-off")).toHaveCount(0);
  expect((await calls(page, "codexAppSet"))[0].args).toEqual({ id: "connector_a", enabled: true });
  await page.fill("#extAppsCodex .ext-skill-search", "teams");
  await expect(apps).toHaveCount(1);
});

test("Paladin scope keeps the MCP, Hooks and Tools panes Paladin already had", async ({ page }) => {
  await openHub(page, "paladin");
  await page.click("#extTabMcp");
  await expect(page.locator("#extMcpPaladin")).toBeVisible();
  await expect(page.locator("#extMcpCodex")).toBeHidden();
  await expect(page.locator("#mcpBody")).toContainText(/MCP|server/i);
  await page.click("#extTabHooks");
  await expect(page.locator("#extHooksPaladin")).toBeVisible();
  await expect(page.locator("#hooksBody")).toContainText(/hook/i);
  await page.click("#extTabTools");
  await expect(page.locator("#toolsBody")).toBeVisible();
  expect(await calls(page, "codexMcp")).toHaveLength(0);
});

test("Settings keeps MCP, Hooks and Tools as links that open the hub on that tab", async ({ page }) => {
  for (const [nav, tab] of [
    ["settingsNavMcp", "Mcp"],
    ["settingsNavHooks", "Hooks"],
    ["settingsNavTools", "Tools"],
  ] as const) {
    await page.click("#settingsBtn");
    await expect(page.locator("#settingsModal")).toBeVisible();
    await page.click(`#${nav}`);
    await expect(page.locator("#settingsModal")).toBeHidden();
    await expect(hub(page)).toBeVisible();
    await expect(page.locator(`#extTab${tab}`)).toHaveAttribute("aria-selected", "true");
    await expect(page.locator('#extScope [data-ext-scope="paladin"]')).toHaveAttribute("aria-checked", "true");
    await page.click("#extensionsCloseBtn");
    await expect(hub(page)).toBeHidden();
  }
});

test("/mcp in a Paladin session opens the hub on the MCP tab", async ({ page }) => {
  await page.fill("#promptInput", "/mcp");
  await page.keyboard.press("Enter");
  await expect(hub(page)).toBeVisible();
  await expect(page.locator("#extTabMcp")).toHaveAttribute("aria-selected", "true");
});

test("the three Settings links stay in the sidebar next to the other sections", async ({ page }) => {
  await page.click("#settingsBtn");
  for (const nav of ["settingsNavMcp", "settingsNavHooks", "settingsNavTools"])
    await expect(page.locator(`#${nav}`)).toBeVisible();
  // They are links, so the Settings panes for them no longer exist.
  for (const pane of ["settingsPaneMcp", "settingsPaneHooks", "settingsPaneTools"])
    await expect(page.locator(`#${pane}`)).toHaveCount(0);
});

test("a plugin installed from a remote marketplace is listed, and is addressed by marketplace name", async ({
  page,
}) => {
  await openHub(page, "codex");
  await expect(card(page, "teams@openai-curated-remote")).toContainText("Enabled");
  await card(page, "teams@openai-curated-remote").locator("[data-plugin-open]").click();
  await expect(page.locator("#extPluginDetail")).toContainText("Teams");
  expect((await calls(page, "codexPluginRead"))[0].args).toEqual({
    remoteMarketplace: "openai-curated-remote",
    name: "teams",
  });
  // It can be switched off and removed like any other.
  await page.keyboard.press("Escape");
  await card(page, "teams@openai-curated-remote").locator("[data-plugin-toggle]").click();
  await expect(card(page, "teams@openai-curated-remote")).toContainText("Off");
  expect((await calls(page, "codexPluginSetEnabled"))[0].args).toEqual({
    pluginId: "teams@openai-curated-remote",
    enabled: false,
  });
  // Its marketplace is not the user's to upgrade or remove.
  await page.click("[data-plugin-markets]");
  await expect(
    page.locator("#extPluginMarkets .ext-market", { hasText: "OpenAI Curated Remote" }).locator("button"),
  ).toHaveCount(0);
});

test("keyboard focus stays on the control after an action redraws the tab", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabMcp");
  const toggle = page.locator('#extMcpCodex [data-cmcp-toggle="local"]');
  await toggle.focus();
  await page.keyboard.press("Enter");
  await expect(page.locator("#extMcpCodex .mcp-server", { hasText: "local" })).toHaveAttribute(
    "data-state",
    "disabled",
  );
  await expect(page.locator('#extMcpCodex [data-cmcp-toggle="local"]')).toBeFocused();
  // Escape still works from there, because focus never left the dialog.
  await page.keyboard.press("Escape");
  await expect(hub(page)).toBeHidden();
});

test("after installing, focus moves to the plugin's own next control instead of the page", async ({ page }) => {
  await openHub(page, "codex");
  await page.click('[data-plugin-filter="all"]');
  await card(page, "chrome@bundled").locator("[data-plugin-install]").focus();
  await page.keyboard.press("Enter");
  await expect(card(page, "chrome@bundled")).toContainText("Enabled");
  await expect(card(page, "chrome@bundled").locator("button:focus")).toHaveCount(1);
});

test("Escape does not close the hub from underneath another dialog", async ({ page }) => {
  await openHub(page, "codex");
  await page.evaluate(() => {
    const confirm = document.getElementById("confirmModal")!;
    confirm.classList.remove("hidden");
    confirm.classList.add("flex");
  });
  await page.keyboard.press("Escape");
  await expect(hub(page)).toBeVisible();
});

test("MCP: a name with a dot or space is refused before it reaches Codex", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabMcp");
  await page.click("[data-cmcp-add-open]");
  await page.fill('#extMcpCodex [name="name"]', "my.server");
  await page.fill('#extMcpCodex [name="target"]', "node x.js");
  await page.locator("#extMcpCodex [data-cmcp-add] button[type=submit]").click();
  await expect(page.locator("#extMcpCodex .mcp-editor-error")).toContainText("letters, digits");
  expect(await calls(page, "codexMcpAdd")).toHaveLength(0);
});

test("Hooks: a hook Codex gave no approval hash for offers no Approve button", async ({ page }) => {
  await openHub(page, "codex");
  await page.click("#extTabHooks");
  await expect(page.locator("#extHooksCodex .ext-hook")).toHaveCount(3);
  await page.evaluate(() => {
    (window as any).__e2eExt.hooks[0].hash = "";
  });
  await page.click("#extTabSkills");
  await page.click("#extTabHooks");
  const pending = page.locator("#extHooksCodex .ext-hook", { hasText: "echo hooked" });
  await expect(pending).toContainText("Needs approval in Codex");
  await expect(pending.getByRole("button", { name: /Approve/ })).toHaveCount(0);
});
