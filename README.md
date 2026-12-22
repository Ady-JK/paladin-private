# Paladin

Paladin is a desktop coding agent. An Electron app provides the chat, IDE, terminals, browser panes and settings. A Go process, `agent-host`, owns sessions, model requests, tools, permissions and persistence. The two processes exchange one JSON object per line over stdin and stdout. There is no HTTP, SSE or WebSocket between them.

This page maps the whole system and points to the detailed guides:

| Read | For |
| --- | --- |
| [core/README.md](core/README.md) | The Go core: packages, turn lifecycle, tools, providers, storage. |
| [desktop-app/README.md](desktop-app/README.md) | Electron, the renderer, the browser and voice surfaces, desktop build and tests. |
| [desktop-app/PROTOCOL.md](desktop-app/PROTOCOL.md) | The JSONL request, response and event contract. Authoritative. |
| [docs/IPC-BOUNDARIES.md](docs/IPC-BOUNDARIES.md) | Desktop IPC channels, their caller checks and runtime validation. |
| [docs/RESOURCE-LIFETIMES.md](docs/RESOURCE-LIFETIMES.md) | Which component owns each goroutine, process, timer and cleanup path. |
| [docs/AGENT-ADAPTERS.md](docs/AGENT-ADAPTERS.md) | Claude Code and Codex as external agents. |
| [docs/AGENT-BROWSER.md](docs/AGENT-BROWSER.md) | The agent-controlled browser. |
| [docs/adr/](docs/adr/README.md) | Decisions that are not obvious from the code. |
| [AGENTS.md](AGENTS.md) | Working notes for coding agents: conventions and gotchas. |

## Architecture

```mermaid
flowchart LR
  subgraph Desktop["Electron app · desktop-app/"]
    UI["Renderer · src/<br/>TypeScript + DOM"]
    PRE["Preload · electron/preload.ts"]
    MAIN["Main · electron/main.ts<br/>CoreHost, Sidecar, windows"]
    UI -- "window.paladin" --> PRE
    PRE -- "Electron IPC" --> MAIN
    MAIN --- VOICE["Voice utility process"]
    MAIN --- VIEWS["Native views<br/>web tabs, agent browser"]
  end
  MAIN -- "JSON lines over stdio<br/>(local) or ssh -T (remote)" --> HOST
  subgraph Core["Go core · core/"]
    HOST["agent-host<br/>cmd/agent-host"] --> RT["runtime<br/>sessions, turn hub"]
    RT --> LOOP["agent loop<br/>internal/agent"]
    LOOP --> PROV["providers<br/>internal/inference"]
    LOOP --> TOOLS["tools, MCP, LSP, hooks"]
    RT --> DATA[("data directory<br/>sessions, config, memory")]
  end
  PROV -. "HTTP(S)" .-> MODELS["model providers"]
```

The renderer has no Node or OS access. It reaches the host only through `desktop-app/src/core/api.ts`, which calls the preload bridge. Electron main owns the core connection, native views, the voice worker and every operation that needs OS or Electron privileges. The core owns agent decisions, provider requests, tool execution and storage.

Process ownership and trust boundaries:

| Component | Owns | Does not own |
| --- | --- | --- |
| Renderer (`desktop-app/src/`) | Presentation, local UI state, composing requests | Provider keys, tools, files, Node APIs |
| Preload (`desktop-app/electron/preload.ts`) | The narrow `window.paladin` capability set | Business logic |
| Electron main (`desktop-app/electron/`) | Windows, the core connection, native views, voice, OS dialogs | Agent behavior or session data |
| agent-host (`core/cmd/agent-host/`) | JSONL dispatch, scheduling, event output | Rendering or window state |
| Core runtime (`core/internal/runtime/`) | Sessions, turns, approvals, tools, persistence | Electron surfaces |

## Repository layout

| Path | Contents |
| --- | --- |
| `core/` | Go module: `cmd/agent-host` (the sidecar) and `internal/` packages. |
| `desktop-app/` | Electron app: `electron/` (main, preload), `src/` (renderer), `contracts/` (shared type-only declarations), `e2e/` (Playwright), `scripts/`, `voice/` and `voice-worker/`. |
| `docs/` | Reference documents linked above. |
| `AGENTS.md` | Notes for coding agents. |

Generated output such as `core/bin/`, `desktop-app/dist*/` and `desktop-app/release/` is not source.

## Setup

- **Go:** the toolchain version in `core/go.mod`.
- **Node.js and pnpm:** the repository does not pin versions in a version file. Use versions that install `desktop-app/pnpm-lock.yaml` without changing it.
- **Lint tools:** `golangci-lint` and `deadcode` must be in `$(go env GOPATH)/bin`, or passed to `make lint` as `GOLANGCI_LINT=` and `DEADCODE=`.
- **Dependencies:** install from the approved internal package registry configuration. Do not change registry settings to install.

```sh
cd desktop-app && pnpm install
```

## Commands

Run from the repository root.

| Command | Effect |
| --- | --- |
| `make` or `make app-dev` | Prepare voice assets, build the sidecar and Electron code, then start Vite on port 5173 and Electron. |
| `make app` | Run `make clean`, build an optimized static sidecar and package the app into `desktop-app/release/`. |
| `make voice` | Extract the vendored voice runtime and default model. Works offline. |
| `make voice-all` | Also prepare the other registered voice models. Missing files may be downloaded. |
| `make fmt` | Format Go (`golangci-lint fmt`) and desktop sources (Prettier). |
| `make lint` | golangci-lint and `deadcode`, then desktop ESLint, knip and Prettier checks. |
| `make hygiene` | `go mod verify` and an offline scan of tracked files for credential-shaped values. |
| `make test` | Go tests and host build; desktop typecheck, unit tests, build tests, Electron build and Playwright. |
| `make check` | `lint`, then `hygiene`, then `test`, stopping at the first failure. |
| `make clean` | Remove `core/bin`, desktop build outputs and test results. |

Focused commands:

```sh
cd core && go test ./internal/runtime -run TestName -v      # one Go test
cd desktop-app && pnpm exec playwright test e2e/chat.spec.ts  # one spec file
```

## Troubleshooting

- **Port 5173 is in use:** Vite is configured with `strictPort`, so it fails instead of choosing another port. Stop the process that owns the port.
- **`make lint` cannot find `golangci-lint`:** install it into `$(go env GOPATH)/bin` or set `GOLANGCI_LINT`.
- **Provider or live tests skipped or failing:** live tests are opt-in and need real provider configuration. Default test runs use local doubles.
