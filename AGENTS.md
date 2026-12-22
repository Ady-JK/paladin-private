# AGENTS.md

Working notes for coding agents. Architecture lives in [README.md](README.md), [core/README.md](core/README.md) and [desktop-app/README.md](desktop-app/README.md); this file lists the rules a change must follow and the traps that are not obvious from the code.

## Where things are

| Path | Contents |
| --- | --- |
| `core/cmd/agent-host/` | Sidecar entry point, JSONL dispatcher, RPC table (`methods.go`), terminals. |
| `core/internal/` | Go packages (`runtime`, `agent`, `tools`, `permission`, `transcript`, `inference`, `mcp`, `lsp`, …). Each has a `// Package` comment. |
| `desktop-app/electron/` | Electron main and preload, core connection, native views, voice. |
| `desktop-app/src/` | Renderer. `src/core/api.ts` is the bridge seam; `src/features/` holds one module per concern. |
| `desktop-app/contracts/` | Type-only declarations shared across processes. |
| `desktop-app/e2e/` | Playwright specs. `paladin-stub.js` is a fake `window.paladin`. |
| `desktop-app/PROTOCOL.md` | Wire contract. Authoritative for every RPC and event. |
| `docs/` | IPC inventory, resource lifetimes, adapter and browser guides, decision records. |

Build outputs (`core/bin/`, `desktop-app/dist*/`, `desktop-app/release/`) and `voice/wasm/` are generated, never source.

## Commands

The full command table is in the [root README](README.md#commands). Focused runs:

```sh
cd core && go test ./internal/agent -run TestRereadRefusesThirdIdenticalRound -v
cd desktop-app && pnpm exec playwright test e2e/chat.spec.ts
cd desktop-app && pnpm exec playwright test -g "sending a message"
```

Protocol smoke test without the UI:

```sh
cd core && go build -o bin/agent-host ./cmd/agent-host
printf '%s\n' '{"id":1,"method":"ping","params":{}}' | bin/agent-host
```

Headless app checks: `cd desktop-app && ./node_modules/.bin/electron . --smoke-test` (the window pings the sidecar) and `--smoke-browser` (the native browser smoke).

## Rules that must hold

**The RPC contract is co-owned.** `core/cmd/agent-host/methods.go` and `desktop-app/PROTOCOL.md` change together. `TestEveryDocumentedMethodIsRegistered` (`core/cmd/agent-host/main_test.go`) fails when a method is registered but undocumented, or the reverse. A UI-facing call needs: a table entry in `methods.go`, a PROTOCOL.md row, a wrapper in `src/core/api.ts`, then the feature module. Wire JSON uses camelCase.

**stdout is the protocol.** Anything the core writes to stdout corrupts the stream. Use stderr or the logger.

**Renderer rules.**
- Vanilla TypeScript and DOM. No React, Vue, Svelte or router; screens are toggled with `hidden`.
- `src/core/api.ts` is the only module that calls `window.paladin.invoke`.
- Shared mutable state lives in `src/core/state.ts`, mutated directly.
- `live.ts` routes turn events by session. `turnView.ts` drops any event with `seq <= lastSeq`, so a reattach never paints twice.
- Paint streaming deltas in batches (about 50 ms), keep completed Markdown blocks in the DOM, and rewrite only the changing tail.
- History is paged: `attach` returns the newest page, `sessionHistoryPage` loads older pages.

**Browser surfaces.** Websites are tabs in the side pane, not a separate window. The agent browser has no remote-debugging port. Never add `remote-debugging-port`: it would let any local process control the privileged main window. Playwright reaches the agent browser through `electron/cdpBridge.ts` ([ADR 003](docs/adr/003-agent-browser-cdp-bridge.md)).

**Styling.** Tailwind v4 tokens live in `src/styles/base.css`. Every new stylesheet must be imported from `src/styles.css`, and import order defines the cascade.

**Go.**
- Durable writes go through `core/internal/atomicfile`; no production code uses `os.WriteFile` directly.
- Return errors with context (`%w`). Do not log and drop them.
- Each goroutine, process, timer and subscription needs an owner and a shutdown path. See [resource lifetimes](docs/RESOURCE-LIFETIMES.md) before adding one.
- Linters: `make lint` runs golangci-lint with errcheck, errorlint, gocritic, nilerr, unparam, wastedassign and others (`core/.golangci.yml`), plus deadcode. Test files are exempt from some of these.

**TypeScript.**
- `strict`, `noUnusedLocals`, `noUnusedParameters` and `exactOptionalPropertyTypes` apply to the whole desktop app. `noUncheckedIndexedAccess` applies to the Electron build only (`tsconfig.electron.json`).
- ESLint (type-aware) rejects floating promises, misused promises, awaiting non-thenables, `==` and empty `catch` blocks. Prefer `unknown` and narrow it; the e2e specs are the only place `no-explicit-any` is off. Type-only imports use the inline `import { type X }` form.
- Prettier: 120 columns, trailing commas.
- knip treats only `src/styles.css`, `electron/main.ts`, `electron/preload.ts`, `electron/browserPreload.ts` and `e2e/**/*.spec.ts` as entry points. A new entry point must be added to `knip.json`.

**Tests.**
- Go tests are `TestXxx` functions with `t.Fatalf`. The repository uses no `t.Parallel()`; keep new tests serial.
- Playwright specs run the renderer against `e2e/paladin-stub.js` and use the real selectors (`#promptInput`, `#messages`, `#sidebar`). Shared helpers are in `e2e/modes.ts` and `e2e/drawer.ts`.
- Live provider tests are opt-in and need configuration. Do not add tests that call a real provider by default.

**Dependencies.** Install only from the approved internal registry configuration. Do not change registries, proxies, authentication or toolchain configuration.

## Gotchas

- **`PALADIN_DATA_DIR`** moves the whole data directory. Tests and experiments should set it to a temporary path. The default is the OS configuration directory plus `paladin`.
- **`PALADIN_KEYSTORE=memory`** keeps provider keys in memory. Without it, keys go to the OS keychain.
- **`PALADIN_SNAPSHOTS=off`** disables undo snapshots. Snapshots live in a shadow git repository under the data directory; they never touch the workspace's `.git`.
- **`PALADIN_E2E_BROWSER`** picks the Playwright browser. Otherwise Playwright tries `/usr/bin/brave-browser`, its own Chromium, then a cached headless shell.
- **Port 5173 is fixed** (`strictPort` in `desktop-app/vite.config.mts` and the Playwright web server). Vite fails rather than picking another port.
- **Standalone `anthropic` and `google` provider templates** return a not-implemented configuration error. Routing uses the wire formats in `core/internal/inference/`.
- **Permissions are not a sandbox.** Agents run with full access. The guard in `core/internal/permission/` asks once before a short list of destructive or security-sensitive actions. External agents (Claude Code, Codex) run under their own policies.
- **Shell commands run as jobs.** A foreground command that runs past 120 seconds returns a job id and continues in the background. There is no `wait` action. Only `cancel` or the user stops a job; silence does not. A finished command's process group is killed, and Linux children get `Pdeathsig`.
- **Link routing.** Conversation `https:` links open web tabs. Plain `http://localhost` and `127.0.0.1` links open the agent's local browser (`isLocalBrowserURL` in `src/features/chatView.ts`).
- **Commit hygiene.** Never commit `core/bin/`, `core/agent-host`, `desktop-app/{node_modules,dist,dist-electron,release,test-results,playwright-report,.vite}/`, `tmp/` or provider credentials. Packaging for other platforms goes through `make app`, which handles `.exe` naming and `CGO_ENABLED=0`.
