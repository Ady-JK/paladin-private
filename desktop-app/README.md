# Paladin desktop

The desktop app is an Electron shell with a vanilla TypeScript renderer. Electron main owns the operating-system window, the core connection, native web and browser views, and the voice worker. The renderer owns the interactive UI. The Go core, described in [core/README.md](../core/README.md), owns sessions, model requests and tools.

The JSONL and IPC interfaces are documented in [PROTOCOL.md](PROTOCOL.md) and [docs/IPC-BOUNDARIES.md](../docs/IPC-BOUNDARIES.md).

## Processes and trust boundaries

```mermaid
flowchart LR
  subgraph R["Renderer · src/ · no Node, no OS access"]
    UI["features/*.ts"] --> API["core/api.ts<br/>only caller of window.paladin"]
  end
  subgraph P["Preload · electron/preload.ts"]
    BR["window.paladin<br/>named capabilities"]
  end
  subgraph M["Electron main · electron/"]
    TI["trustedIpc.ts<br/>caller check per call"]
    CH["coreHost.ts → sidecar.ts<br/>or remote.ts"]
    WV["WebContentsView<br/>web tabs, agent browser"]
    VO["voice.ts"]
  end
  API --> BR
  BR -- "typed IPC" --> TI
  TI --> CH
  TI --> WV
  TI --> VO
  CH -- "JSON lines<br/>stdio or ssh -T" --> HOST["agent-host"]
  VO -- "utility process" --> VW["voice-worker/worker.mjs"]
```

- **Renderer** (`src/`) must not import Node built-ins, `electron`, or `electron/*`. ESLint enforces this for `src/**` (`eslint.config.mjs`). It calls the core only through `src/core/api.ts`.
- **Preload** (`electron/preload.ts`) exposes named capabilities with `contextBridge`. It uses `ipcRenderer` internally but does not expose it. The window runs with `contextIsolation` on, `nodeIntegration` off and the sandbox on (`electron/main.ts`).
- **Main** (`electron/main.ts`) checks the caller of every IPC handler against the current main window and frame (`electron/trustedIpc.ts`). It runs the core connection, native views and voice, and performs the operations that need OS or Electron privileges.
- **Core** is reached through JSON lines only. Its stdout is reserved for the protocol; diagnostics go to stderr.

`contracts/` holds declaration-only TypeScript shared by these processes, including `desktopBridge.d.ts` (the preload surface), `desktopIpc.d.ts` (channel signatures) and `host.d.ts` (core messages). These files have no runtime imports.

## Source layout

| Path | Contents |
| --- | --- |
| `index.html` | Single window markup and the Content-Security-Policy. |
| `src/main.ts` | Renderer startup: feature initialization, workspace and session load, core connection. |
| `src/core/` | `api.ts` (the bridge seam), `state.ts` (shared mutable state), `dom.ts`, `types.ts`, and helpers such as `turnBuffer.ts`, `sessionActivity.ts` and `storage.ts`. |
| `src/features/` | One module per concern: `chat.ts`, `live.ts`, `turnView.ts`, `sessions.ts`, `sidePane.ts`, `ide.ts`, `settings.ts`, `models.ts`, and others. The `ide/`, `sidePane/`, `sessions/` and `extensions/` folders hold sub-features. `extensions/` is the Extensions hub (rail button, `/plugins`, `/mcp`): one dialog with a tab per kind (plugins, MCP servers, hooks, skills, apps, tools) and a Codex / Paladin switch. Codex's side calls its app-server through the `codex*` RPCs; Paladin's side hosts the MCP, hooks and tools panes. |
| `src/adapters/` | Agent-specific UI: the shared question card and one folder per external agent (`claude/`, `codex/`). See [agent adapters](../docs/AGENT-ADAPTERS.md). |
| `src/styles.css`, `src/styles/` | Tailwind v4 entry, theme tokens and feature sheets. Import order in `styles.css` sets the cascade. |
| `electron/` | Main and preload, core connection (`sidecar.ts`, `sidecarProtocol.ts`, `coreHost.ts`, `remote.ts`), native views (`browser*.ts`, `main.ts`), voice (`voice*.ts`), and IPC helpers (`trustedIpc.ts`, `ipcArgs.ts`, `hostEvent*.ts`). |
| `voice-worker/` | The speech worker run in a utility process. See its [README](voice-worker/README.md). |
| `e2e/` | Playwright specs. Most drive the renderer through `e2e/paladin-stub.js`, a fake `window.paladin`. Native specs run the real Electron app. |
| `scripts/` | Build helpers (Playwright bundling, voice assets, pnpm link repair), Node unit tests and the browser smoke. |
| `contracts/` | Shared type-only declarations, described above. |

Renderer state is presentation state. A sidecar restart or session reattach must obtain authoritative turn and history data from the core.

## Renderer

`src/main.ts` initializes the features and connects to the core. `chat.ts` handles composer input, slash commands, file tags and attachments before submitting a turn.

Events flow from the core through main and preload to `live.ts`, which routes each event by session:

- Each session's turn data is kept in `turnView.ts` even when hidden. Hidden sessions compact incoming updates without building rows, then catch up when shown.
- Sequence numbers from the core make a reattached snapshot and live events safe to combine: an event already in the snapshot is ignored.
- Streaming output is painted at most about every 50 ms. Completed Markdown blocks keep their DOM; only the unfinished tail is parsed again.
- On open, `attach` supplies a page of history plus the live turn and queue. Older history is loaded page by page with `sessionHistoryPage`.

The IDE, changes and terminals are optional surfaces. The IDE module loads on demand. Overlays such as settings, model choice and context controls are renderer DOM.

### Side pane and native views

Web tabs and the agent browser are Electron `WebContentsView`s. Native views draw above HTML, so a menu or drawer cannot be layered over them with CSS. When an overlay intersects a native view, `sidePane.ts` shows a still image and hides the live view, then restores it when the overlap ends. Helpers: `sidePane/nativeCover.ts` (overlap and still image) and `sidePane/followSurface.ts` (keeping a native view on a moving panel).

## Browser surfaces

- **Web tabs** open `https:` sites in the side pane or full-window Browser mode. Plus creates a focused new tab with your saved-site shortcuts. The address bar searches with Bing by default, with a remembered Google option; nothing is sent while typing. Single words are searches; use `https://host` for a single-label intranet address. Tabs show page favicons and loading state, and Reload becomes Stop while loading. Cmd/Ctrl+L, T and W focus the address, open a tab and close it, including from a native page. Tabs share the persistent partition `persist:paladin-sites`, so logins survive restarts. Open tabs are not restored after a restart; saved sites and the search preference are.
- **The agent browser** is driven by the core's `browser` tool. Each owning session gets a partition named `paladin-browser-<owner>`. It has no `persist:` prefix, so its storage is in memory. Its egress guard checks each resolved address (`electron/browserEgress.ts`). It does not share the web tabs' partition.
- **Playwright** connects to the agent browser through `electron/cdpBridge.ts`. The app does not open a Chromium remote-debugging port, so local processes cannot reach the main window through one. See [ADR 003](../docs/adr/003-agent-browser-cdp-bridge.md).
- Browser tabs and the agent-browser contract are in `contracts/browser.d.ts`. Requests for one session run in order; different sessions run independently. `docs/AGENT-BROWSER.md` describes the tool actions.

## Core connection

`electron/coreHost.ts` owns the selected connection and the active sidecar. Switching connections probes the candidate host, saves the selection, then stops the old host.

- **Local:** `sidecar.ts` spawns the built `agent-host` binary with piped stdio, matches responses to pending calls, applies request deadlines and restarts a crashed host with backoff. `sidecarProtocol.ts` decodes each line without owning processes or calls.
- **Remote:** `remote.ts` runs the configured absolute binary path with `ssh -T`, batch authentication and strict host-key checking. There is no separate HTTP server. The remote host uses its own data directory and workspace.

A desktop connection is one client talking to one core. Browser and voice capabilities stay on the desktop.

## Voice

The renderer captures microphone audio and sends mono float32 chunks through preload and IPC. `electron/voice.ts` manages a utility process running `voice-worker/worker.mjs`, which loads the Moonshine WebAssembly runtime and the selected local model. Recognized text returns through IPC to the composer. The worker stops after five minutes without use. Transcription makes no model-provider request.

Voice assets are prepared by `scripts/voice-assets.mjs` (see the root README for `make voice`). Models placed under the data directory's `voice/models/` are also discovered.

## Packaging and build

- `pnpm build:renderer` runs Vite. Asset paths are relative so the packaged `file:` page loads.
- `pnpm build:electron` compiles `electron/` with `tsconfig.electron.json` to `dist-electron/`, then copies the Playwright client into `dist-electron/vendor/` for the agent browser. Electron supplies Chromium, so no separate browser download is needed.
- `pnpm build` (used by `make app`) also runs electron-builder with `electron-builder.json`. It packages `dist/`, `dist-electron/`, the sidecar from `core/bin/` and the voice worker, WASM runtime and models into `release/`.
- The development server uses Vite on fixed port 5173 with `strictPort`. The Playwright web server uses the same port.

## Tests

| Command | Covers |
| --- | --- |
| `pnpm typecheck` | Renderer, Electron and E2E TypeScript. |
| `pnpm lint` | ESLint (type-aware), knip (unused code and exports) and Prettier. |
| `pnpm test:unit` | Node tests for preload routing, IPC authorization, host event queues, shared channel types and renderer import rules. |
| `pnpm test:build` | Build helpers (Playwright bundling, pnpm link repair). |
| `pnpm exec playwright test` | The Playwright suite. Use `-g "name"` or a spec path to run part of it. |
| `pnpm test:browser` | The isolated native browser smoke. It rebuilds Electron. |
| `electron . --smoke-test` / `--smoke-browser` | Headless app checks used by the packaged smoke flows. |

`PALADIN_E2E_BROWSER` selects the Chromium used by Playwright. When unset, Playwright uses `/usr/bin/brave-browser` if present, then its own Chromium, then the newest cached headless shell. Live provider tests are opt-in and need a running core and real configuration.

For knip, the entry points are `src/styles.css`, `electron/main.ts`, `electron/preload.ts`, `electron/browserPreload.ts` and `e2e/**/*.spec.ts` (`knip.json`). A new entry point must be listed there.
