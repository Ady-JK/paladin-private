// Opt-in real agent-host -> model -> browser integration. Uses only an isolated
// fixture workspace and Paladin data directory, and inherits the proxy key
// without logging it.
//
// PALADIN_BROWSER_LIVE_HARNESS picks who drives the browser, comma-separated:
// "litellm" (Paladin's own agent through the LiteLLM proxy, the default),
// "claude" (the Claude Code CLI, Haiku 5.5), "codex" (the Codex CLI, GPT-6
// Luna), "codex-fork" (a forked Codex chat, which must still have the browser
// and the conversation from before the fork) and "codex-old" (a Codex thread
// made without Paladin, as by another Codex client or before Paladin offered
// the browser, then imported). The CLIs reach the
// browser only through the core, the way the app runs them; they use the CLIs'
// own sign-ins.
import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { mkdtemp, mkdir, writeFile, readFile } from "node:fs/promises";
import { createInterface } from "node:readline";
import os from "node:os";
import path from "node:path";
import type { BrowserManager, BrowserRequest } from "./browser";

type LiveHarness = "litellm" | "claude" | "codex" | "codex-fork" | "codex-old";

type LiveDriver = {
  name: string;
  // harness opens a Claude Code or Codex session; absent is Paladin's agent.
  harness?: "claude" | "codex";
  provider: string;
  model: string;
  // tool is the browser tool's name as this agent sees it.
  tool: string;
  // fork runs the task in a fork of a chat that already said something.
  fork?: boolean;
  // old runs it in a Codex thread made without Paladin, then imported.
  old?: boolean;
};

const DRIVERS: Record<LiveHarness, LiveDriver> = {
  litellm: { name: "LiteLLM Haiku", provider: "litellm", model: "claude-haiku-4-5-20251001", tool: "browser" },
  claude: {
    name: "Claude Code Haiku 5.5",
    harness: "claude",
    provider: "claude",
    model: "claude-haiku-5-5",
    tool: "mcp__paladin__browser",
  },
  codex: {
    name: "Codex GPT-6 Luna",
    harness: "codex",
    provider: "codex",
    model: "gpt-6-luna",
    tool: "paladin_browser",
  },
  "codex-fork": {
    name: "Codex GPT-6 Luna (forked chat)",
    harness: "codex",
    provider: "codex",
    model: "gpt-6-luna",
    tool: "paladin_browser",
    fork: true,
  },
  "codex-old": {
    name: "Codex GPT-6 Luna (thread made without Paladin)",
    harness: "codex",
    provider: "codex",
    model: "gpt-6-luna",
    tool: "paladin_browser or mcp__paladin__browser",
    old: true,
  },
};

// FORK_WORD is said before a fork; the fork must still know it.
const FORK_WORD = "TEALFORK";

// codexThreadWithoutPaladin makes a Codex thread the way another Codex client
// would, with no Paladin tools, in which the user asked Codex to remember word.
async function codexThreadWithoutPaladin(cwd: string, word: string, model: string): Promise<string> {
  const bin =
    process.env.PALADIN_CODEX_BIN ??
    [
      "/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex",
      "/Applications/Codex.app/Contents/Resources/codex-cli/bin/codex",
    ].find((candidate) => existsSync(candidate)) ??
    "codex";
  const codex = spawn(bin, ["app-server"], { stdio: ["pipe", "pipe", "ignore"] });
  const lines = createInterface({ input: codex.stdout });
  const waiting = new Map<number, (message: { result?: Record<string, unknown>; error?: unknown }) => void>();
  let completed: () => void = () => {};
  const turnDone = new Promise<void>((resolve) => {
    completed = resolve;
  });
  lines.on("line", (line) => {
    const message = JSON.parse(line) as {
      id?: number;
      method?: string;
      result?: Record<string, unknown>;
      error?: unknown;
    };
    if (message.method === "turn/completed") completed();
    else if (message.id !== undefined && !message.method) waiting.get(message.id)?.(message);
  });
  let next = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const call = (method: string, params: unknown): Promise<Record<string, unknown>> => {
    const id = ++next;
    return new Promise((resolve, reject) => {
      waiting.set(id, (message) =>
        message.error
          ? reject(new Error(`codex ${method}: ${JSON.stringify(message.error)}`))
          : resolve(message.result ?? {}),
      );
      codex.stdin.write(JSON.stringify({ id, method, params }) + "\n");
    });
  };
  try {
    await call("initialize", { clientInfo: { name: "paladin-live-check", version: "1" } });
    codex.stdin.write(JSON.stringify({ method: "initialized" }) + "\n");
    const started = await call("thread/start", { cwd, model, approvalPolicy: "on-request", sandbox: "read-only" });
    const threadId = String((started.thread as { id?: string } | undefined)?.id ?? "");
    if (!threadId) throw new Error("codex started no thread");
    await call("turn/start", {
      threadId,
      model,
      input: [{ type: "text", text: `Remember the word ${word} for later. Reply with exactly OK and use no tools.` }],
    });
    await Promise.race([
      turnDone,
      new Promise<never>((_resolve, reject) => {
        timer = setTimeout(() => reject(new Error("codex turn timed out")), 180000);
      }),
    ]);
    return threadId;
  } finally {
    if (timer) clearTimeout(timer);
    lines.close();
    codex.kill();
  }
}

export async function browserLiveCheck(browsers: BrowserManager, url: string): Promise<void> {
  const picked = (process.env.PALADIN_BROWSER_LIVE_HARNESS ?? "litellm")
    .split(",")
    .map((name) => name.trim())
    .filter(Boolean);
  for (const name of picked) {
    if (!(name in DRIVERS)) throw new Error(`Unknown PALADIN_BROWSER_LIVE_HARNESS entry ${name}`);
    await liveRun(browsers, url, DRIVERS[name as LiveHarness]);
  }
}

async function liveRun(browsers: BrowserManager, url: string, driver: LiveDriver): Promise<void> {
  const key = process.env.LITELLM_MASTER_KEY ?? "";
  if (!driver.harness && !key) throw new Error("LITELLM_MASTER_KEY is required for the browser live check");
  const root = await mkdtemp(path.join(os.tmpdir(), "paladin-browser-live-"));
  const workspace = path.join(root, "workspace");
  await mkdir(workspace);
  const upload = path.join(workspace, "fixture.txt");
  await writeFile(upload, "upload fixture");
  const child = spawn(path.resolve(__dirname, "../../core/bin/agent-host"), [], {
    env: {
      ...process.env,
      PALADIN_DATA_DIR: path.join(root, "data"),
      PALADIN_KEYSTORE: "memory",
      PALADIN_SNAPSHOTS: "off",
    },
    stdio: ["pipe", "pipe", "ignore"],
  });
  const pending = new Map<number, { resolve: (value: unknown) => void; reject: (error: Error) => void }>();
  let next = 0;
  const actions: string[] = [];
  const sessions = new Set<string>();
  let downloaded = "";
  let shots = 0;
  type Turn = { error?: string; reply?: string };
  let finish: (turn: Turn) => void = () => {};
  const nextTurn = (): Promise<Turn> =>
    new Promise<Turn>((resolve) => {
      finish = resolve;
    });
  const rpc = (method: string, params: unknown): Promise<unknown> => {
    const id = ++next;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      child.stdin.write(JSON.stringify({ id, method, params }) + "\n");
    });
  };
  const lines = createInterface({ input: child.stdout });
  lines.on("line", (line) => {
    const message = JSON.parse(line) as {
      id?: number;
      ok?: boolean;
      result?: unknown;
      error?: string;
      event?: string;
      turn?: { error?: string; reply?: string };
      tool?: { name: string; arguments: string; result: string; status: string };
    };
    if (message.event === "browser/request") {
      const request = message as unknown as BrowserRequest;
      actions.push(request.action);
      sessions.add(request.sessionId);
      void browsers
        .execute(request)
        .then((reply) => rpc("browserReply", reply))
        .catch(() => child.kill());
    } else if (message.event === "chat/tool" && message.tool?.name === "browser" && message.tool.status === "ok") {
      try {
        const action = JSON.parse(message.tool.arguments).action;
        if (action === "download") downloaded = String(JSON.parse(message.tool.result).path ?? "");
        if (action === "screenshot" && JSON.parse(message.tool.result).mime_type) shots++;
      } catch {
        /* a streamed partial result */
      }
    } else if (message.event === "turn/done" && message.turn) finish(message.turn);
    else if (message.id) {
      const waiter = pending.get(message.id);
      if (!waiter) return;
      pending.delete(message.id);
      if (message.ok) waiter.resolve(message.result);
      else waiter.reject(new Error("Live sidecar RPC failed: " + String(message.error ?? "unknown")));
    }
  });
  child.once("exit", () => {
    for (const waiter of pending.values()) waiter.reject(new Error("Live sidecar exited"));
  });
  const redact = (text: string): string => (key ? text.split(key).join("[redacted]") : text);
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    if (!driver.harness) {
      await rpc("updateProvider", {
        name: "litellm",
        apiUrl: "http://localhost:4000/v1",
        apiType: "openai",
        apiKey: key,
      });
      await rpc("setDefaultProvider", { name: "litellm" });
      await rpc("refreshProviders", { name: "litellm" });
    }
    let session = (await rpc("openSession", {
      cwd: workspace,
      ...(driver.harness ? { harness: driver.harness, model: driver.model } : {}),
    })) as { sessionId: string };
    let ending = "Finish with exactly BROWSER_LIVE_OK.";
    let chatCwd = workspace;
    if (driver.old) {
      const threadId = await codexThreadWithoutPaladin(workspace, FORK_WORD, driver.model);
      const imported = (await rpc("importCodexThread", { threadId, cwd: workspace })) as {
        sessionId: string;
        cwd?: string;
      };
      // Codex keeps the folder's real path (/private/var for /var on macOS); the session lives there.
      session = imported;
      chatCwd = imported.cwd ?? workspace;
      ending = "Finish with exactly BROWSER_LIVE_OK followed by the word I asked you to remember earlier.";
    }
    if (driver.fork) {
      const said = nextTurn();
      await rpc("submitChat", {
        sessionId: session.sessionId,
        cwd: workspace,
        provider: driver.provider,
        model: driver.model,
        message: `Remember the word ${FORK_WORD} for later. Reply with exactly OK and use no tools.`,
      });
      const first = await said;
      if (first.error) throw new Error(`${driver.name}: the turn before the fork failed: ${first.error.slice(0, 600)}`);
      session = (await rpc("forkSession", { sessionId: session.sessionId, cwd: workspace })) as { sessionId: string };
      ending = "Finish with exactly BROWSER_LIVE_OK followed by the word I asked you to remember earlier.";
    }
    const done = nextTurn();
    await rpc("submitChat", {
      sessionId: session.sessionId,
      cwd: chatCwd,
      provider: driver.provider,
      model: driver.model,
      message: `Use only the ${driver.tool} tool for this integration test; it drives Paladin's browser pane. Open ${url}. Inspect frames and fill the textbox named Frame name in #content-frame with LiteLLM Browser; check Accept in that iframe. Upload ${upload} into #upload, then verify the text in #upload-result. Click #download, inspect downloads until completed, and use download to save its bytes. Capture a screenshot and inspect diagnostics. Do not use shell, edit or any other tool. Do not click Prompt or Open popup. Keep this tab open. ${ending}`,
    });
    const turn = await Promise.race([
      done,
      new Promise<never>((_resolve, reject) => {
        timer = setTimeout(() => reject(new Error(`${driver.name}: live browser test exceeded five minutes`)), 300000);
      }),
    ]);
    if (turn.error || !turn.reply?.includes("BROWSER_LIVE_OK"))
      throw new Error(
        `${driver.name}: live browser task did not complete: ${redact(turn.error ?? "unexpected final reply: " + (turn.reply ?? "")).slice(0, 1200)}; actions=${actions.join(",")}`,
      );
    if ((driver.fork || driver.old) && !turn.reply.includes(FORK_WORD))
      throw new Error(`${driver.name}: the chat forgot the conversation before it: ${turn.reply.slice(0, 400)}`);
    for (const action of ["open", "frames", "fill", "check", "upload", "download", "screenshot", "diagnostics"])
      if (!actions.includes(action)) throw new Error(`${driver.name}: the live agent did not exercise ${action}`);
    if (sessions.size !== 1 || !sessions.has(session.sessionId))
      throw new Error(`${driver.name}: browser calls reached sessions ${[...sessions].join(",")}`);
    if (shots === 0) throw new Error(`${driver.name}: no screenshot card carried a saved image`);
    const frame = await browsers.execute({
      event: "browser/request",
      id: "verify-live-frame",
      sessionId: session.sessionId,
      action: "snapshot",
      framePath: ["#content-frame"],
    });
    if (
      !frame.ok ||
      !JSON.stringify(frame.result).includes("LiteLLM Browser") ||
      !JSON.stringify(frame.result).includes("checked")
    )
      throw new Error(`${driver.name}: the live agent's iframe work was not present in the page`);
    if (
      !downloaded.startsWith(path.join(root, "data") + path.sep) ||
      (await readFile(downloaded, "utf8")) !== "download fixture"
    )
      throw new Error(`${driver.name}: the live download did not persist the expected bytes in the session`);
    console.log(
      `[browser smoke] LIVE PASS: ${driver.name}, ${actions.length} browser calls, iframe/form/upload/download/screenshot/diagnostics verified`,
    );
  } finally {
    if (timer) clearTimeout(timer);
    lines.close();
    child.stdin.end();
    const kill = setTimeout(() => child.kill("SIGKILL"), 5000);
    kill.unref();
    child.once("exit", () => clearTimeout(kill));
  }
}
