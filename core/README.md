# Paladin Go core

The core is the agent runtime. Its executable, `cmd/agent-host`, reads one JSON request per line on stdin and writes one response or event per line on stdout. Electron starts it locally as a sidecar; an SSH connection starts the same binary on a remote machine. There is no HTTP server.

The wire contract is [desktop-app/PROTOCOL.md](../desktop-app/PROTOCOL.md). A test fails when a method is registered in `cmd/agent-host/methods.go` but undocumented there, or documented but not registered, so change both together.

## Components

```mermaid
flowchart TB
  IN["stdin: JSON requests"] --> DISP["cmd/agent-host<br/>dispatcher, methods.go"]
  DISP -->|"control: inline"| RT
  DISP -->|"read, session, global, long"| RT["internal/runtime<br/>AgentRuntime"]
  RT --> HUB["turn hub<br/>queue, concurrency, events"]
  HUB --> AG["internal/agent<br/>model and tool loop"]
  AG --> INF["internal/inference<br/>provider wire formats"]
  AG --> PERM["internal/permission<br/>guard and gate"]
  PERM --> TOOLS["internal/tools<br/>built-in tools"]
  RT --> EXT["internal/mcp · lsp · hooks<br/>skills · commands · instructions"]
  RT --> EXA["internal/claude · codex<br/>external agent clients"]
  RT --> STORE["internal/transcript · session<br/>sessionindex · memory · snapshot"]
  HUB -->|"stdout: events"| OUT["stdout: JSON lines"]
```

| Package | Responsibility | Must not |
| --- | --- | --- |
| `cmd/agent-host` | Startup, stdin/stdout framing, dispatch classes, RPC table, terminals, shutdown order. | Hold session or agent logic. |
| `internal/runtime` | Composition root: sessions, turn hub, approvals, subagents, undo, jobs, external-agent orchestration. | Format wire messages or render UI. |
| `internal/agent` | The per-turn loop: model rounds, tool execution, retries, compaction, guards. | Own sessions, scheduling or persistence layout. |
| `internal/inference` | Provider request/response formats, streaming, usage and pricing. | Decide what a turn does. |
| `internal/tools` | Built-in tool implementations and their argument handling. | Decide whether a call is allowed. |
| `internal/permission` | Risk checks and approval cards for tool calls. | Sandbox execution. Nothing here is an OS sandbox. |
| `internal/transcript`, `session` | Session files, turn journal, history views, usage. | Make model calls. |
| `internal/config`, `memory`, `instructions`, `skills`, `commands`, `custom`, `prompt` | Settings, provider definitions, memory, instruction and prompt text, extension points. | Run turns. |
| `internal/claude`, `internal/codex`, `internal/harness` | Clients for external coding-agent CLIs and the harness contract they implement. See [agent adapters](../docs/AGENT-ADAPTERS.md). | Render chats or store Paladin sessions. |
| `internal/mcp`, `internal/lsp`, `internal/hooks` | MCP servers, language servers and lifecycle hooks as external processes or endpoints. | Own the agent loop. |

Each package's doc comment (`// Package …`) states its contract in more detail.

## Requests and execution classes

`cmd/agent-host/dispatcher.go` decides where each request runs. The class is declared once in the RPC table:

| Class | Where it runs | Examples |
| --- | --- | --- |
| `runInline` | On the request loop. Quick, non-blocking control calls only. | `ping`, `turns`, `cancelTurn`, `killJob` |
| `runRead` | Worker pool, no ordering guarantee. | `listSessions`, `sessionHistoryPage` |
| `runSession` | Worker pool, one at a time per `sessionId`, in request order. | `submitChat`, `renameSession` |
| `runGlobal` | Worker pool, one at a time, host-wide order. | `setDefaultProvider`, `permissionsSet` |
| `runLong` | Separate small pool, so model and network calls cannot starve reads. | `suggestPrompt`, `sideQuestion` |

Shutdown order is fixed and bounded. On stdin EOF the host stops turns (20 s), closes the dispatcher (10 s) and flushes notices. On SIGTERM or SIGINT it closes terminals, stops turns (10 s) and exits.

## Turn lifecycle

```mermaid
sequenceDiagram
  participant UI as Renderer (via main)
  participant D as Dispatcher
  participant H as Turn hub
  participant A as Agent loop
  participant T as Tools / permission gate
  participant S as Transcript
  UI->>D: submitChat
  D->>H: queue turn for session
  H-->>UI: turn id, running or queued
  H->>A: start when session idle and a slot is free
  loop model rounds
    A->>A: stream model round
    A-->>H: text, reasoning, usage events (sequenced)
    A->>T: tool calls
    T-->>H: approval request if needed
    UI->>D: answerApproval
    T-->>A: tool results
  end
  A->>S: checkpoint and persist
  H-->>UI: turn/done
```

- **Concurrency:** one active turn per session. Other sessions run in parallel, up to `maxConcurrentTurns` (default 4, capped at 16 in `internal/runtime/turns.go`).
- **Events:** the hub stamps each event with a global sequence number. `attach` returns the newest history page, the live turn, queued turns, buffered events and the current sequence, so a client can skip events it already has.
- **Steering and cancellation:** `steerChat` adds input to a running turn. `cancelTurn` cancels one turn by id; `stopChat` stops a session's running turn (`runtime/turns.go`).
- **Turn limit:** a productive turn has no round cap. Guards stop loops: repeated identical reads (`agent/reread.go`), repeated denials (`agent/denial.go`) and unproductive compaction (`agent/compact.go`).

## Agent loop, context and compaction

`internal/agent` assembles each round from the budget, pending notices, steering input and the context check. A round either calls tools, answers, or fails in a recoverable way (retry or compaction). Compatible independent tool calls can run concurrently; conflicting calls keep their order (`agent/toolcalls.go`).

Context compaction (`internal/agent/compact.go`):

- Automatic compaction runs when the prompt reaches 90% of the session's input window (`compactThresholdPct`). The window is taken from the catalog, or assumed when unknown.
- A provider-reported context overflow also compacts reactively. `/compact` requests it explicitly.
- After three unproductive compactions in a row, an overflow fails the turn instead of looping.
- The transcript keeps a compaction marker. Records written by older versions may lack their before and after estimates.

## Tools, permissions and external processes

- **Registry:** `internal/tools` implements built-in tools (files, search, shell, planning, browser, web, memory, visual). `internal/toolset` decides which tools a turn sees, from settings, session acceptance and plan mode. MCP tools join the same registry.
- **Permission gate:** `internal/permission` evaluates each call. Agents run with full access. The guard asks once, with *once* or *deny*, before a short list of catastrophic or security-damaging actions (wipe-style deletes, exposing ports, credential theft or persistence). Older `read-only` and `auto` values are accepted and treated as full access.
- **Shell jobs:** `shell` runs `run`, `status` or `cancel`. A foreground command that is still running after 120 s returns a job id. Output streams to the session's `tmp/` folder. The runtime samples job logs every 30 s (`internal/runtime/job_watch.go`) and reports progress, stalls (10 min) and stuck jobs (30 min) as notices. Only `cancel`, or the user, stops a job; silence never does. There is no `wait` action.
- **Process cleanup:** a finished command's process group is killed. On Linux, child processes are started with `Pdeathsig=SIGKILL`, so they end with the host.
- **MCP, LSP and hooks** run as child processes or endpoints owned by their manager. `internal/mcp` owns configured server lifetimes, `internal/lsp` owns language servers for diagnostics, and `internal/hooks` runs lifecycle commands. Hooks that live in a workspace require explicit trust.

## Providers and models

`internal/config` stores provider definitions and model metadata. Keys go to the OS keychain unless `PALADIN_KEYSTORE=memory` is set. `internal/inference` turns a provider definition into requests:

- OpenAI-compatible endpoints (for example a LiteLLM proxy) are configured with a base URL, a key and a model. Paladin does not run the proxy.
- Routing selects a wire format from provider metadata: chat completions, Responses, Anthropic Messages or Google. The standalone `anthropic` and `google` provider templates currently return a configuration error saying the dialect is not implemented.
- GitHub Copilot and OpenCode Go have provider-specific catalogs and routing in `copilot_*.go` and `opencode.go`. Read those files for the current wire details rather than relying on a summary here.
- Usage is recorded per call. Provider-reported cost, catalog pricing and estimates are kept distinct, and a session budget is only as complete as the recorded cost.

## Storage

The data directory is `PALADIN_DATA_DIR` when set, otherwise `paladin` under the OS configuration directory (`internal/config/config.go`).

```text
<data>/
  config/              providers.json, models.json, settings.json, memory.json,
                       hooks.json, mcp.json, AGENTS.md, SYSTEM_PROMPT.md, custom/
  sessions/<encoded workspace>/<session id>/
    meta.json          session identity and settings
    messages.jsonl     persisted messages and compaction records
    messages.index.json   derived page index (rebuilt when missing or stale)
    usage.json         usage ledger
    active-turn.*      recovery journal, present only while a turn is in flight
    attachments/       copied user attachments
    tool-output/       output spilled from long tool results
    tmp/               shell job logs
    browser/screenshots/, browser/downloads/
    side-chats/<id>/   side conversations
  memory/              USER.md, MEMORY.md, projects/<key>/ (user, global, project)
  snapshots/           shadow git repositories for undo
  logs/                host and error logs (may contain raw diagnostics)
```

Invariants:

- **Atomic writes:** structured files are written through `internal/atomicfile`, so a crash leaves the old or new content, never a torn file.
- **Crash recovery:** a turn interrupted by a crash is recovered from its journal. A tool whose result was not saved is not silently run again.
- **Page index:** `messages.index.json` lets history pages seek to turns. It is rejected when the transcript's file identity, length or modification time changes, and it is rebuilt from `messages.jsonl`.
- **Logs:** error logs can include raw provider and command output. Treat them as sensitive.

## Undo and snapshots

`internal/runtime/undo.go` and `internal/snapshot/` keep workspace state in a shadow git repository under `snapshots/`, never in the user's `.git`.

- Each user turn records a start snapshot. A completed turn that can change files records an end snapshot. Read-only turns record no end snapshot.
- Reverting restores the workspace to a turn's start snapshot. A separate recovery snapshot keeps the state from before the most recent revert.
- `PALADIN_SNAPSHOTS=off` disables undo snapshots.
- Per-turn change summaries are best effort: simultaneous edits by other processes can be attributed to the running turn.

## Environment variables

| Variable | Purpose |
| --- | --- |
| `PALADIN_DATA_DIR` | Relocate the data directory. Use a temporary path for isolated runs. |
| `PALADIN_KEYSTORE=memory` | Keep provider keys in memory instead of the OS keychain. |
| `PALADIN_SNAPSHOTS=off` | Disable undo snapshots. |
| `PALADIN_CLAUDE_BIN`, `PALADIN_CODEX_BIN` | Use a specific external agent CLI binary (`internal/claude/binary.go`, `internal/codex/binary.go`). |

Tests set further `PALADIN_*` variables for fixtures and opt-in live checks; grep the `_test.go` files for those.

## Working on the core

Run from `core/`:

```sh
go test ./...                                   # full suite
go test ./internal/agent -run TestRereadRefusesThirdIdenticalRound -v   # one test
go build -o bin/agent-host ./cmd/agent-host     # local host binary
```

Lint and dead-code checks run from the repository root with `make lint`. Live provider tests are opt-in: they need explicit configuration and can incur provider usage. Unit tests use local doubles. For integration tests, use a temporary `PALADIN_DATA_DIR` and `PALADIN_KEYSTORE=memory`.
