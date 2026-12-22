# Agent adapters

Paladin can run a session on an external coding agent instead of its own loop. Today
those are the OpenAI Codex and Claude Code CLIs. An **adapter**
translates what the agent does into the things Paladin's UI already draws (tool cards,
questions, notices), so every agent shares the app, its colours and its cards.

```
core/internal/harness/                 the contract: Card, Question, Answer, Adapter
core/internal/harness/codexadapter/    Codex → Paladin: pure translation, no I/O
core/internal/codex/                   Codex's app-server protocol client (process, JSON-RPC)
core/internal/runtime/harness.go       shared CLI selection, session creation/view and turn dispatch
core/internal/runtime/codex*.go        turn plumbing: scheduling, persistence, approvals
desktop-app/src/adapters/              shared agent UI (the question card) + one folder per agent
desktop-app/src/adapters/codex/        what is Codex-specific in the interface
```

## What an adapter owns, and what it does not

The adapter is **pure**. It reads the agent's JSON and returns what the conversation
should show; it does not start processes, write the transcript or touch the UI.

`runtime/harness.go` owns the entry points shared by Codex and Claude: locating
the selected CLI, creating plain or worktree sessions, returning their session
view and dispatching a turn to its stored harness. The agent-specific runtime
files own streaming and turn processing, using their protocol client packages.
These entry points preserve the same runtime APIs and persisted harness names.
Adapter selection, asynchronous question replies and stored-history annotation
also live there. The two adapters are stateless values selected by their exact
stored names; an empty or unknown name has no adapter. There is no mutable
registration map. Annotation leaves supplied rows unchanged and can reuse the
input slice when no changes are needed.

`runtime/session_sync.go` owns shared linked-history dispatch and background
refresh delivery. `session_open_sync.go` owns per-session coalescing and the
bounded deletion wait. Agent-specific reconciliation stays in
`codex_sync.go` and `claude_sync.go`; the latter also projects Claude's saved
entries for imports. These modules use the existing transcript store and
persistence gates without adding another adapter interface.

`runtime/claude_catalog.go` keeps CLI-discovered sign-in, models, folder
commands, cache policy and warm-up scheduling together. Turn projection and
session import/discovery use that existing API. Metadata reads retain their
runtime-derived 45-second contexts and independent CLI cleanup. The private
owner in `claude_warmup.go` registers scheduled warm-up callers before launch,
seals admission and joins them after runtime cancellation. Stale-cache refresh
workers retain their separate lifetime; see the resource map.

| Adapter (`harness/<agent>adapter`) | Runtime (`runtime/<agent>*.go`) |
|---|---|
| item → card (`Card`, `Outcome`, `PatchCards`) | the turn loop, steering, stopping |
| a question's card and the reply the agent reads (`QuestionReply`) | persisting rows, the transcript journal |
| settling a card from the conversation (`Annotate`) | approvals and the permission gate |
| what a background command's lifecycle looks like | following a command after its turn |

To add an agent: write `harness/<agent>adapter` implementing `harness.Adapter`, add
its stateless selector case in `runtime/harness.go`, write the runtime plumbing for its
protocol, and add `desktop-app/src/adapters/<agent>/` for anything only it needs (a
model list, a skill menu). The question card, the shell card and the diff cards are
already drawn for any agent.

## Shared vocabulary

| Card name | Drawn as | Result |
|---|---|---|
| `agent_question` | a collapsible form pinned above the selected conversation's composer until answered; returns collapsed to its transcript position after answering | `{status:"pending"}`, then `{status:"answered",answers:[{question,answer}]}` |
| `shell` | the terminal card | `{status:"running",output}` + `background:true` in its arguments while it runs after its turn, then `{status,exit_code,output}`; `unknown` when its outcome cannot be known |
| `write`, `edit`, `delete`, `apply_patch` | the file and diff cards | what the change did |
| `browser` | the browser card, with a screenshot shown under it | Paladin's browser result, unchanged: the page's JSON, or `{path,mime_type,size,result}` for a screenshot, whose row also carries the image |
| `mcp__<server>__<tool>`, `web_search`, `view_image`, `image_generation`, `codex_<tool>` | the generic card | the call's result |

`answerQuestion` (RPC) sends an answer: the adapter writes it in the agent's own reply
format and the core steers it into the running turn, or starts a turn with it. Whether a
card reads pending or answered is derived from the conversation each time the history is
read, so it holds across session switches, restarts and imported threads.

`session/refresh` (event, no turn) tells a client that something settled while no turn was
running, so a session on screen reads its history again.

## The agent browser

Claude Code and Codex sessions drive the same agent browser as Paladin's own agent: the
session's tabs in the side pane, its empty profile, the egress guard, uploads, downloads,
dialogs, handoff and the rest of the actions in [AGENT-BROWSER.md](AGENT-BROWSER.md). Each
CLI calls a tool that the Go core hosts on the protocol channel it already has with that CLI.
The core runs Paladin's `browser` tool for the call and sends `browser/request` to Electron.
Neither CLI talks to Electron, and nothing listens on a network port.

| | Claude Code | Codex |
|---|---|---|
| How the tool is offered | an in-process MCP server, `paladin`, named in `initialize` (`sdkMcpServers`) | a dynamic tool, `paladin_browser`, on `thread/start` (`dynamicTools`, experimental API) |
| Name the model sees | `mcp__paladin__browser` (always loaded, never deferred behind tool search, never moved to the background) | `paladin_browser` (Codex reserves the `browser` namespace for its own tools) |
| How a call arrives | `mcp_message` control requests carrying MCP JSON-RPC: `initialize`, `tools/list`, `tools/call` | the `item/tool/call` server request |
| What decides it | Paladin's PreToolUse hook, as for Claude's own tools | `permission.Gate`, as for Paladin's agent |
| What it returns | an MCP result: the text and the screenshot as an `image` block | `contentItems`: `inputText` and the screenshot as an `inputImage` data URL |

The MCP server's replies (`initialize`, `tools/list`, `ping`) come from one function,
`browserMCP` (`runtime/claude_mcp.go`), shared with the Codex relay below. Both CLIs share
`callBrowser` (`runtime/harness_browser.go`). It binds the call to the session the
CLI belongs to, so a CLI cannot reach another chat's tabs. It refuses the call when the user
has switched the `browser` tool off, and plan mode refuses it, as for Paladin's agent. The
definition is Paladin's own (`browserDefinition`), with the advice about Paladin's other tools
reworded for the CLI. The MCP handshake is answered by the thread (`claudeThread.mcpReply`,
`runtime/claude_mcp.go`) even before any turn, so a CLI starting up never adopts a turn just to
list tools. A `tools/call` runs in the turn that made it (`claudeRun.mcpCall`), so stopping the
turn stops the call. Codex's call runs in its turn too (`codexRun.dynamicTool`,
`runtime/codex_browser.go`).

Both adapters map the call onto the `browser` card (`claudeadapter.BrowserTool`,
`codexadapter.BrowserTool`). The card keeps the browser's own JSON result, and
`harness.BrowserShot` puts a saved screenshot on the tool row, live and when history is
re-imported from the CLI's files.

### Which Codex threads have it

Codex stores dynamic tools with the thread and brings them back on `thread/resume`, but only
`thread/start` takes them, and `thread/fork` starts a thread with none. So Paladin offers the
browser to a Codex thread in this order:

| Thread | First choice | Backup, where Codex will not run Paladin's MCP server |
|---|---|---|
| New (Paladin starts it) | the dynamic tool. `transcript.Harness.Tools` records `paladin_browser`, so later resumes need nothing more. | none needed |
| Started before Paladin offered the browser, or in another client (imported) | the browser bridge on the same thread: resuming it passes `config` with an MCP server `paladin` | the session moves to a new thread with the dynamic tool, given the conversation so far (`seedCodexThread`) |
| A fork | Codex's own fork, which keeps the raw tool outputs and reasoning, with the bridge | a new thread with the dynamic tool, given the conversation so far |
| The thread an undo let go | a new thread with the dynamic tool, given the conversation so far | the first message carries the conversation |

**The bridge.** Codex launches `agent-host mcp-browser`, a byte relay
(`internal/browserbridge`) to a Unix socket the core owns in a private directory, with a
per-session token. The core answers MCP with `browserMCP` and runs a `tools/call` inside the
session's running turn (`codexThread.activeRun`), so it stops with the turn; with no turn
running the call is refused.

**Whether Codex runs it.** Codex applies its managed requirements to MCP servers: an
organisation that allows only approved servers leaves `paladin` disabled. Once per
app-server, `codexBridgeRuns` (`runtime/codex_browser.go`) starts an ephemeral thread (Codex
does not keep it) with the server and reads its state from `mcpServerStatus/list`.
`disabled`, `failed`, `cancelled` or a missing server means no, and Paladin takes the backup
instead of trying to get around the policy. A dynamic tool is not an MCP server, so new
threads and the backups are unaffected. An undo (`codexRewind`) and a turn Codex started by
itself never move a thread.

**Seeding** (`runtime/codex_seed.go`). `thread/inject_items` gives the new thread the
conversation as user and assistant messages (`codexSeedItems`); the user's own message stays as
typed, and injected items are not turns, so sync shows nothing twice. `Harness.Seeded` counts
the session's turns from before the thread, and sync keeps them first, as they are, instead of
reordering them behind the thread's own turns. The model gets the earlier text but not the raw
tool outputs or reasoning (it is told so, and to look again if it needs them); a long
conversation keeps its newest part (`codexPriorContextMax`). An undo into turns from before
the thread cannot revert Codex's thread, so `codexRewind` lets it go and the next message starts
a new seeded thread.

Claude Code gets its server each time Paladin starts the CLI, so resumed and forked Claude
sessions always have the browser.

Tests with the fake CLIs: `TestClaudeDrivesPaladinBrowser`, `TestCodexDrivesPaladinBrowser`,
`TestCodexBrowserHonoursTheToolSwitch` and `TestCodexBridgeDrivesTheSessionsBrowser`
(`runtime/harness_browser_test.go`); `TestForkedCodexSessionForksNativelyWhenCodexRunsTheBridge`,
`TestForkedCodexSessionStartsASeededThreadWhenCodexWillNotRunTheBridge`,
`TestOldCodexThreadMovesWhenCodexWillNotRunTheBridge`, `TestSeededCodexForkKeepsItsCopiedTurnsFirst`
and `TestCodexThreadWithTheBrowserResumesWithoutTheBridge` (`runtime/codex_test.go`), with
`PALADIN_FAKE_CODEX_MCP=disabled` standing in for an organisation's policy; and the relay itself
in `internal/browserbridge`. `TestLiveCodexBrowserReachesForksAndOldThreads`
(`PALADIN_CODEX_LIVE=1`) checks each kind of thread against the installed Codex, whichever way
its policy goes. The live browser check runs the full task through the real CLIs and the real
Electron browser; `codex-fork` runs it in a forked chat and `codex-old` in a thread made
without Paladin and then imported, and both must also remember a word from before:

```sh
cd core && go build -o bin/agent-host ./cmd/agent-host
cd ../desktop-app
PALADIN_BROWSER_LIVE_TEST=1 PALADIN_BROWSER_LIVE_HARNESS=claude,codex,codex-fork,codex-old pnpm test:browser
```

## Claude Code

`core/internal/claude` starts the installed `claude` CLI directly from Go with
`-p --verbose --input-format stream-json --output-format stream-json`, partial
messages, and a stdio permission host. No Node or TypeScript Agent SDK is required.
Each active session keeps one process; stdin stays open between turns. Control
requests are dispatched independently of output so a permission wait cannot block
interrupts. Writes, framing, shutdown and descendant cleanup are bounded.

`harness/claudeadapter` reconciles partial events with complete assistant blocks
using frame UUIDs and API block indices. Text, thinking, shell/file/MCP tools,
questions, compaction and tasks use the existing cards. Claude's native
TaskCreate/TaskUpdate also feed Paladin's activity list. A result ends a response,
not necessarily the process: background continuations are adopted by the turn hub
and background task cards settle even between user turns.

Claude's `/goal` is a Stop hook inside the CLI: while the condition is unmet the CLI
re-prompts the model within the same turn, with no `result` between rounds. Each round is
its own API message, so `Projection.beginRound` (`claudeadapter/adapter.go`) writes a
paragraph break between them. If a round ends without a tool call, the count in
`IdleRounds` grows, and a tool call or a user steer resets it. At `claudeMaxIdleRounds`
(2) finished tool-less rounds, `claudeRun.stallIfIdleLocked` (`runtime/claude.go`) posts a
notice and sends the CLI an `interrupt`. The turn then ends normally and the goal stays
set. This is what stops a model that is waiting on the user from repeating itself
forever. `TestClaudeGoalLoopStopsWhenItMakesNoProgress` covers it.

The CLI owns authentication, models, skills/plugins/MCP configuration and native
approval policy. Outside plan mode, Paladin automatically approves tools that pass
Paladin's guard (which asks once before catastrophic actions). A fail-closed PreToolUse host hook
applies the guard, and plan mode's restrictions, to model tool calls. Claude's
own configured hooks and startup customizations retain native CLI behavior, so choose
trusted folders; this integration does not add an OS sandbox. Hooks that cannot register safely
cause startup to fail instead of silently dropping the host gate.

Saved sessions are discovered from Claude's project transcript directories without
inference and linked into the normal sidebar. Native IDs survive app restarts;
forks and rewinds branch from the retained assistant checkpoint without modifying
the original conversation. Invisible attachment/progress entries must remain in
the parentUuid chain even though they are not rendered. Claude's on-disk format is
internal, so changes to it need fixture and live-protocol verification.

Token usage is counted once per API message rather than once per streamed block;
the context gauge uses the last request, and spend is the CLI's estimated API value,
not a charge. Output tokens come from the stream's closing `message_delta`: the complete
`assistant` events carry only the count from when each block was cut.
The CLI's `total_cost_usd` is cumulative and survives `--resume`, so each result's spend is
that total minus the previous one. `claude-cost.json` keeps the previous total per
conversation (`threadId`); a restarted host reads it back (`readClaudeCost`, used in
`claudeThreadFor`). Starting from zero would bill the whole history again on every restart.
Resuming, and reading a session's usage while no turn runs (`repairClaudeSpend`), also lowers
any model's ledger spend that exceeds the CLI's own figure for it (`session.CapModelSpend`),
which repairs sessions billed that way before. CLI budget flags are startup-only: changed budgets apply on the next
user turn, with bounded turns restarted using the remaining session allowance.

Hermetic tests use `PALADIN_CLAUDE_BIN`. Billed protocol/runtime tests require
`PALADIN_CLAUDE_LIVE=1` and always select `claude-haiku-5-5`. The real renderer test
uses `PALADIN_CLAUDE_REAL_HOST` pointing at a freshly built agent-host, with isolated
Paladin data and a small spend cap. The transport was validated against Claude Code
2.1.326 and Haiku 5.5.

## Linked Codex history

At renderer startup, `startCodexDiscovery` schedules a single background worker.
Each scan first checks whether the Codex CLI is available; absent installations
are skipped without starting a process. A later scan picks up a newly installed
CLI. It lists all pages of active saved user threads, creates their linked metadata
first, then hydrates histories one at a time, yielding that work while a foreground
turn runs. A `sessions/changed` event refreshes the sidebar without selecting a
session or changing the composer. Scans repeat every minute and stop at shutdown.
Deleted Paladin links are recorded in `codex-hidden.json` so discovery does not
recreate them; an explicit `importCodexThread` RPC restores a hidden link. Saved
threads appear directly in the sessions sidebar; there is no separate resume picker.
Original creation dates and workspaces are retained, including history whose old
workspace folder was deleted. Discovery never recreates those workspace folders.

A Paladin Codex session retains the original Codex thread ID. Opening it, importing
it again, and starting its next turn reconcile the saved conversation with Codex's
`thread/turns/list` history. The renderer also calls `syncSession` every three seconds
for the visible idle Codex session and when the app regains focus. These reads start
no inference and do not resume or acquire the external client's thread.

`runtime/codex_sync.go` reconciles turns by Codex ID under the session persistence
gate, preserving local attachments and turn statistics. A small `codex-sync.json`
checkpoint keeps source fingerprints across restarts, so an external rewind removes
acknowledged turns while a local turn still waiting to flush stays intact. A latest-turn
probe avoids fetching the whole conversation when nothing changes; a periodic full
check also catches updates to earlier turns, such as a background command finishing.
Paladin's running turns keep ownership of their transcript and live event stream.

Saved Codex history reuses the live item handlers to build transcript rows.
`runtime/codex_events.go` owns that runtime projection: message completion,
reasoning boundaries, tool activity and transcript rows. It uses the pure
`codexadapter` for card translation. Turn startup, stream cancellation,
steering and approval requests remain in `runtime/codex.go`; extracting the
handlers does not create another event queue or lifetime owner.
Its `codexRun` receives a discard function for UI events; live runs receive a
blocking send to their existing output channel. Session stamping remains in
`send`, before either delivery path. Replay collects rows directly, without an
event-drain worker or completion handshake.

## Codex: what is translated

Audited against the app-server schema the installed CLI generates
(`codex app-server generate-json-schema --experimental`, 0.169) and `tmp/codex`.

### Items (`ThreadItem`)

| Item | Paladin |
|---|---|
| `agentMessage` | assistant text, streamed from `item/agentMessage/delta` |
| `agentMessage` with `delivery:"async"` and `questions` | an `agent_question` card; **not** also text |
| `reasoning` | the thinking block (summaries, which every turn requests) |
| `plan` | text; `turn/plan/updated` becomes the todo list |
| `commandExecution` | `shell` card with its output; a command still running when its turn ends is background work (below) |
| `fileChange` | one `write` card per new file, one `edit` per hunk; `apply_patch` when no hunks can be read |
| `mcpToolCall`, `dynamicToolCall` | a card named for the call, with its result or error; `paladin_browser`, and the `paladin` MCP server's `browser`, are the `browser` card (see The agent browser) |
| `webSearch` | `web_search` (query, or the action's URL or pattern) |
| `collabAgentToolCall`, `subAgentActivity` | `codex_<tool>` / `codex_subagent`: prompt, model, each agent's state |
| `imageView`, `imageGeneration` | `view_image`, `image_generation` (prompt, saved path, failure) |
| `enteredReviewMode`, `exitedReviewMode` | a notice |
| `contextCompaction` | a durable horizontal "Context compacted" divider, live and in history; no invented summary or token counts |
| `userMessage`, `hookPrompt`, `functionCallOutput`, `sleep` | none: Paladin owns the user rows; the rest are internal |

### Goals and the change list

With a goal set, Codex starts turns by itself (`Resume: true` on the `TurnInfo`; the renderer
shows them with no user row). `recordTurnSnapshot` only runs for turns the user typed, so
these turns have no snapshot of their own. Their edits extend the newest typed turn instead:
while one runs, `SessionChanges` and `SessionDiff` end that turn at the folder as it is now
(`Hub.runningResume`), and when it ends `extendTurnSnapshot` (`runtime/undo_retention.go`)
moves that turn's `After` forward. The turn's card, its `+x -y` and its undo then cover the
goal's work. The renderer does the same for the floating "files changed" marker
(`runningIsContinuation` in `features/live.ts`, used by `refreshChanges`). The same applies to
any wake turn on a Paladin session. `TestCodexGoalTurnEditsJoinTheTurnThatSetTheGoal` and
`e2e/changes-codex.spec.ts` cover it.

### Folding thinking and tool calls

All harnesses—Paladin (including Copilot and other providers), Codex and Claude Code—use
one shared `WorkGroup` (`features/workGroup.ts`) for each uninterrupted stretch of reasoning
and tool calls. The live renderer (`turnView.ts`) and stored history (`sessions/history.ts`)
apply the same grouping without a harness/provider gate. Text, deliverables, approvals and
questions end a stretch and stay outside it. Adapters translate harness events into shared
chat events; they do not choose a different work layout. Completed turns additionally fold
commentary and work under `Worked for …`; stopped, failed and tools-only turns remain
inspectable. `core/harness.ts` resolves the owning session only for genuine capabilities
such as Codex-generated images, including in background sessions and side panes.

### Claude Code history: compaction, local commands, injected prompts

Claude Code's own transcript is the source of a linked session's history, and
`claudeTurns` (`runtime/claude_sync.go`) is what turns it into Paladin's rows.

- **Compaction.** A `compact_boundary` entry has a null `parentUuid` and names the entry
  before it in `logicalParentUuid`; `claude.Conversation` follows that link, so the history
  from before a compaction stays scrollable. The summary is the next entry
  (`isCompactSummary`). It is not a user message: it becomes the body of the one divider
  the boundary draws, with the intro sentence, the `<system-reminder>` wrapper and the
  closing instructions to the model removed (`claudeadapter.CompactSummary`), and the
  tools line turned into Markdown. Live, the boundary announces the compaction (`chat/compact`
  phase `done`) and the summary follows as phase `summary`, which fills in the same divider.
- **Local commands.** `/model`, `/goal` and the like are logged as `<command-name>` entries,
  their output as `<local-command-stdout>` entries or system `local_command` entries, and a
  caveat as an `isMeta` entry. None is shown. `/compact` is the exception: its command line
  stays as the user row, placed before the divider it caused.
- **Injected prompts.** Background-task notifications (`origin.kind`, `promptSource:
  "system"`) and `[Request interrupted by user]` markers are not typed by the user and are
  not user rows.
- **Re-import.** Snapshots are keyed by user-row index, which a re-import changes.
  `remapTurnSnapshots` (`runtime/turn_remap.go`) moves each one to its turn by the harness's
  turn id, and finds one that no longer sits on a user row by when it was taken, against the
  time Claude Code logged each prompt. `claudeProjectionVersion` is part of the sync
  checkpoint, so sessions imported by an older projection are imported again.

### Turn numbers after a compaction

A turn's snapshot is keyed by the history length when it started. A compaction, or a
rebuild of the history from the harness's own log, can make history shorter, so the next
turn is numbered below snapshots recorded earlier. `liveTurnSnapshots`
(`runtime/undo_retention.go`) lets the newest entry win and drops older ones numbered at or
above it, because they point past the end of the conversation. Without that, the oldest
orphan sorted last and the running turn's floating bar showed an earlier turn's
`+x -y`. `TestShortenedHistoryDropsSnapshotsPastItsEnd` covers it.

### Background commands

`item/started` for a command carries a `processId` and `source: "unifiedExecStartup"`.
When the turn ends first, the item stays `inProgress` and **completes later with the old
turn's id while no turn runs** (recorded against Codex 0.169, `gpt-6-luna`). Paladin:

1. closes the card as `running`, `background:true` rather than failed;
2. keeps following the command on the thread: between turns, and during later turns,
   whose messages about an earlier turn it would otherwise drop;
3. on `item/completed` rewrites the stored row with the real outcome and publishes
   `session/refresh`;
4. after a restart nothing follows the process, so opening a Codex session reads Codex's own
   record and settles such rows (and rows an older Paladin closed as `unknown` or
   `interrupted`); one Codex cannot vouch for reads `unknown`, never `running`.

### Questions

Codex's `request_user_input_async` emits the agent message above and returns
`{"accepted":true}` at once; the reply arrives as a user message
`<send_user_message_question_reply>[{answer,question,questionItemId}]</…>` with
`questionItemId = ["request_user_input_async","<card id>",<index>]`.
(The older blocking `item/tool/requestUserInput` request is the `ask` wizard.)

### Notifications

| Handled | Why |
|---|---|
| `turn/started`, `turn/completed`, `item/*`, `item/agentMessage/delta`, `item/plan/delta`, `item/reasoning/*`, `item/commandExecution/outputDelta` | the turn |
| `turn/plan/updated` | the todo list |
| `thread/tokenUsage/updated` | the context meter and the ledger |
| `warning`, `guardianWarning`, `configWarning`, `deprecationNotice`, `model/rerouted`, `mcpServer/startupStatus/updated`, `hook/completed` | notices |
| `error` | the turn's failure |

| Not handled, by design | Why |
|---|---|
| `turn/diff/updated`, `item/fileChange/outputDelta`, `item/fileChange/patchUpdated` | the finished `fileChange` item already gives every hunk as an edit card |
| `item/commandExecution/terminalInteraction` | stdin the model writes to a background terminal; nothing to show |
| `item/mcpToolCall/progress`, `item/autoApprovalReview/*`, `serverRequest/resolved` | progress detail with no card of its own |
| `thread/status/changed`, `thread/queue/changed`, `thread/*` housekeeping, `account/*`, `app/list/updated`, `fs/changed`, `thread/realtime/*`, `windows*` | not part of a conversation |

### Server requests

Handled: `item/commandExecution/requestApproval`, `item/fileChange/requestApproval`,
`item/permissions/requestApproval` (approval cards), `item/tool/requestUserInput` and
`mcpServer/elicitation/request` (the question wizard), `item/tool/call` for
`paladin_browser` (the agent browser). Refused so Codex does not wait: `item/tool/call` for
any other tool, `currentTime/read`,
`attestation/generate`, `account/chatgptAuthTokens/refresh`, the legacy
`applyPatchApproval` and `execCommandApproval`.

## Manual verification record

Not part of the automated suite. A manual run against Codex 0.169 and `gpt-6-luna` through the real agent-host: an async question as a
pending card with the turn carrying on; a background command closing as running and
settling 20 s later with `exit 0` and its output; an answer sent after the turn (a new
turn that Codex read) and during it (a steer Codex acted on mid-turn); both across an
agent-host restart; both imported into a fresh data directory.
