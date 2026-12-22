# Resource lifetimes

Who starts, stops and waits for long-lived work in the Go core and Electron main: goroutines, child processes, timers, subscriptions, file handles and database pools. Read this before adding one. It names the owner and the completion path; the source files are the authority, and new background work should be added here when its owner is not obvious from the code.

## Rules the code follows

- **Every long-lived goroutine has an owner.** The owner either joins it on shutdown or the table below says why it is not joined.
- **A bounded wait lets shutdown return. It does not prove the worker exited.** Several shutdown paths stop waiting after a deadline and log that work is still running. Those waits are deliberate; do not turn them into unbounded joins without a reason.
- **Turns outlive the request that started them.** A turn runs under the runtime's context, not the short request context that submitted it.
- **A callback may call `Close`.** Never join the watcher that delivers the callback, or the callback waits for itself.
- **Runtime shutdown cancels the runtime context (`sideCtx`) first.** Work admitted before cancellation finishes or observes cancellation. Work admitted after it is refused.

## Core: turns, requests and output

| Resource | Owner and completion | Cancellation and waiting |
| --- | --- | --- |
| Provider stream (`core/internal/agent/provider_stream.go`) | One `providerStream` per model round. Its worker publishes one buffered result and closes the chunk channel. | The caller cancels the stream context when it returns. The provider must honour the turn context or its done channel. |
| Concurrent tool calls (`agent/toolcalls.go`) | `execBatch` owns a wait group and result slots. Parallel-safe runs are capped at eight calls; exclusive calls are barriers. | Every launched call finishes before `execBatch` returns. Calls receive the turn context through `ToolCtx`. |
| Turn hub (`runtime/hub.go`) | Each active turn has its own context. `drive` closes the chunk channel and joins the forwarder before the turn finishes. | `StopSession` cancels a session's turns. `Shutdown` cancels and waits up to its deadline. |
| Hub completion callbacks | One drainer processes the completion queue in order and signals when it is empty. | `SettleDone` and shutdown bound the wait. A callback must return; the wait does not interrupt it. |
| Turn-event delivery (`runtime/hub_events.go`) | `eventWriter` owns one transient drain goroutine per drain. Critical events are kept; dropped stream data triggers a resync request. | `flush` is bounded, including for a blocked sink. The sink is not cancelled. Sink panics are recovered. |
| Request pools and stop helpers (`cmd/agent-host/dispatcher.go`) | The dispatcher owns the normal and long pool workers and admitted session-stop helpers in one completion group. A stop registers under the same lock that seals shutdown. | On EOF, `close` seals admission and waits up to its grace period for running requests and stop helpers. Repeated `close` returns at once. A timeout does not cancel admitted work. |
| JSONL output and notice outbox (`cmd/agent-host/protocol_output.go`, `outbox.go`) | `main` creates one `protocolOutput` on stdout. Its mutex keeps frames whole. The outbox runs one drainer while notices are queued. | Direct writes apply backpressure. The notice flush at EOF has no timeout, so a blocked writer blocks exit. The signal path does not flush notices. |

## Host terminals and shell jobs

| Resource | Owner and completion | Cancellation and waiting |
| --- | --- | --- |
| Terminal hub (`cmd/agent-host/terminal.go`) | One hub owns the entries, per-session starting counts and the close generation. Capacity is 32 terminals in total and 8 per session, counting launches in progress. | A launch that completes after close-all is retired. Failed launches release their slot. |
| Terminal input (`terminal_input.go`) | Each terminal owns one input queue with at most one drainer while work is queued. The limit is 1 MiB of pending bytes. | The drainer exits when the queue is empty or after a write error, which drops pending input. The reader closes the PTY, which releases a blocked write. |
| Terminal output and reaping (`terminal_output.go`) | One reader goroutine sends base64 chunks to the sink, closes the PTY after reading ends, calls `cmd.Wait`, removes the hub entry and publishes exit. | Close and close-all signal the process group without joining the reader. A blocked sink can delay PTY close and reaping. |
| Shell job table (`core/internal/tools/shell.go`, `shell_jobs.go`) | `ShellTool` owns its jobs and receives its process tracker when it is built. Each spawn registers the root PID before returning. One worker owns `cmd.Wait`, signals leftover group members, untracks the job and finalizes it. | A foreground command that is still running after 120 s is handed to the background. Cancel signals the owned group. On Linux, children carry `Pdeathsig`. |
| Shell completion and monitoring (`runtime/jobs.go`, `job_watch.go`) | `jobBook` serializes each job's observer transitions through a keyed gate, including record I/O. Each notifying job has one monitor, with a stopped ticker. | The monitor samples logs every 30 s and reports progress, stalls (10 min) and stuck jobs (30 min) without killing anything. Finalization can be delayed by a blocked observer or filesystem operation. |

## Host connection and lifecycle

Shutdown order is fixed: on EOF the host stops turns (20 s), closes the dispatcher (10 s) and flushes notices. On SIGTERM or SIGINT it closes terminals, stops turns (10 s) and exits without a notice flush.

The search index is released only at the end of the EOF path, after the dispatcher reports that every admitted request finished (`dispatcher.close` returns `true`). `main` then calls `ReleaseSessionIndex`. After a timed-out drain, nothing is closed and process exit releases the pool. The signal path does not release the index.

## Providers, hooks, MCP and LSP

| Resource | Owner and completion | Cancellation and waiting |
| --- | --- | --- |
| Hook processes (`core/internal/hooks/run.go`) | Each `Engine.Run` owns its handler workers and joins them before merging results in configuration order. | Each handler gets a deadline from the caller. `exec.CommandContext` cancels the process group. `WaitDelay` bounds cleanup of inherited pipes. |
| MCP manager (`core/internal/mcp/manager.go`) | Configuration replacement and removal register their cleanup under the manager mutex before the old entry is dropped. Restart and tool-list refresh register the same way. | `Close` seals registration, cancels the manager and waits for registered removals, restarts, connection setup and refresh work. Status callbacks are not joined, so a callback can call `Close`. |
| MCP stdio (`mcp/stdio.go`) | The client owns one process. A waiter observes exit, then closes stdin and kills the group within the existing grace periods. | Readers and their callbacks are not joined. A stderr callback may close the transport. Close does not guarantee that detached descendants are reaped. |
| MCP replies (`mcp/client_rpc.go`) | Each pending call has a one-slot reply channel. Dispatch releases the pending-map lock before delivering. A duplicate reply is ignored when the slot is full. | Cancellation and client retirement remove the pending entry. |
| LSP manager (`core/internal/lsp/manager.go`) | Each stop registers under the manager mutex. A replaced server stays owned until its cleanup finishes. The manager owns one idle reaper (one-minute ticker) with a completion signal. | `Close` joins stops, initialization and transport workers, then the reaper. A write waits for admission under the caller's context. |

## Codex

| Resource | Owner and completion | Cancellation and waiting |
| --- | --- | --- |
| Discovery (`runtime/codex_discovery.go`) | One `codexDiscovery` owns the once-guard, the worker and its pacing. | Shutdown cancels `sideCtx` under the lifecycle mutex and joins the worker. A late start sees the cancellation and adds no work. |
| Client process and reader (`core/internal/codex/client.go`) | `Start` launches one stdout reader and one waiter, which owns `cmd.Wait`. Retirement detaches pending calls and subscriptions, then closes `Done`. | `Done` can come before process reaping. The process gets a two-second `WaitDelay`. `Close` retires and signals the process without joining the workers. |
| Stdin writes | Writes are serialized. Each write has one worker and a buffered result. | The default 20 s timeout retires the client. The caller's context does not interrupt a blocked write or the wait for the write lock. |
| Manager startup (`codex/manager.go`) | One startup token serializes process acquisition. A startup publishes its client only if `Close` has not advanced the generation. | A caller queued behind startup can leave on cancellation without cancelling the initializer. A client that finishes after `Close` is retired and the caller gets `ErrClosed`. |
| Thread watcher (`runtime/codex_thread.go`) | Each live thread has one `watch` goroutine, with a `watched` channel that closes when it returns. | `ShutdownTurns` closes the subscriptions, then the clients, then waits up to three seconds in total for the watchers, logging any that are still running. The adoption helper is not joined: it waits on a hub turn that shutdown has already finished. |
| Open-session sync (`runtime/session_open_sync.go`) | Pending refreshes are held in a map. Admission checks the runtime context under the map lock. One worker per session removes its entry before closing its completion channel. | Deleting a session waits up to 20 s for the refresh active at lookup; a timeout does not cancel that refresh. Codex reads take a 15 s timeout from `sideCtx`. The persistence step rechecks runtime cancellation under the undo lock. |
| Metadata reads (`codex.go`, `codex_skills.go`, `codex_import.go`) | Status and model reads use 45 s, skills 30 s and thread lists 60 s, derived from the runtime metadata context. | Cancelling a read releases the caller without closing the shared client. |
| Browser bridge (`core/internal/browserbridge`, `runtime/codex_browser.go`) | Started on first use by the runtime, which owns it (`AgentRuntime.bridge`). One accept goroutine and one goroutine per relay connection, all in the bridge's wait group. A relayed call runs inside the session's turn: `codexThread.activeRun` counts it, and the turn's `release` cancels it and waits for it. | `ShutdownTurns` closes it after the Codex clients: it closes the listener and every connection, cancels the handlers' context, joins them and removes the socket directory. A connection that sends no token within 10 s is dropped. The relay processes (`agent-host mcp-browser`) belong to Codex and exit when either side closes. |
| Command-card repair (`codex_repair.go`) | Scheduled at most once per linked session per process, when its history is read. | Runtime cancellation releases an in-flight read. Shutdown does not join repair workers explicitly. |

## Claude Code

| Resource | Owner and completion | Cancellation and waiting |
| --- | --- | --- |
| Discovery (`runtime/claude_sessions.go`) | One discovery worker, with a one-minute ticker stopped on exit. The first scan runs immediately. | Shutdown cancels `sideCtx` and waits for the worker. Cancellation is checked between imports; a filesystem call must return before the worker can exit. |
| Client process and reader (`core/internal/claude/client.go`, `client_read.go`) | `Start` creates the maps, subscription and an independent lifetime, then launches one stdout reader. The reader calls `cmd.Wait` and closes `Done` after process reaping. | The startup context bounds initialization only; the client outlives it. `Close` cancels the lifetime, closes stdin, waits two seconds, then sends terminate and kill. A stdout holder outside the owned group can delay the reader. |
| Control calls and callbacks (`client_rpc.go`) | Each outbound call has a buffered reply channel. Each inbound control request has its own context and callback worker. | Call context or `Done` releases waiting callers. Callback workers are not joined by `Close` and must honour their contexts. |
| Thread watcher and adoption (`runtime/claude_thread.go`, `claude_thread_turns.go`) | Each live thread has one `watch` goroutine, with a `watched` channel. Release cancels and joins that run's callbacks before waking the watcher. | Shutdown closes the clients, then waits up to three seconds in total, in parallel, for the watchers. The adoption helper is not joined; a failed or cancelled adoption closes the CLI and releases waiting controls. |
| Sign-in status (`claude/auth.go`) | One-shot command. Unix runs it in its own process group; Windows terminates the single process. | Cancellation signals the group on Unix. Output drain is bounded to two seconds. Detached descendants are not guaranteed to be reaped. |
| Catalog cache and warm-ups (`runtime/claude_catalog.go`, `claude_warmup.go`, `stalecache.go`) | The status and command caches are refreshed by one goroutine at a time, admitted through the same `claudeWarmups` owner as scheduled warm-ups. | Shutdown cancels and joins admitted warm-ups and refreshes. A refused refresh serves the old value and starts no load. Direct (non-refresh) metadata requests are outside the join. |

## Electron and the renderer

| Resource | Owner and completion | Cancellation and waiting |
| --- | --- | --- |
| `CoreHost` (`electron/coreHost.ts`) | Owns the selected connection, the active sidecar, an optional candidate and a serialized switch queue. Main starts the initial host, except in browser-only smoke mode. | Close seals admission, then stops the active host and any candidate and drains queued switches. Reentrant close calls share one completion. A failed candidate stop keeps its reference until a later switch retires it. |
| Sidecar (`electron/sidecar.ts`) | Owns the child process, pending calls, request deadlines and restart backoff. Each stop owns a temporary exit listener and a hard-kill timer. | A failed spawn emits no exit, so stop also finishes on the spawn error. Stdout is checked against the current child, so output from a retired child cannot settle current calls. |
| Browser request queue (`electron/browserRequests.ts`) | One queue per browser manager. It keeps a promise tail per session, so actions for one session run in order while other sessions run in parallel. | Page or manager close does not cancel queued work. An action that never settles keeps its session's lane. |
| Browser reply binding (`electron/hostEventDelivery.ts`) | Each browser request captures the sidecar's `bindCurrentProcess()` before dispatch. | A reply cannot reach a replacement connection or restarted child, even if the request id is reused. |
| Browser toolbar IPC (`electron/browserUiIpc.ts`) | One registration per app process owns the request-id sequence. | Caller checks run per call against the current window. Window close does not cancel pending handlers. |
| Agent-browser prompts and picker (`electron/browserPrompt.ts`, `browserPicker.ts`) | Each guest's prompt listener resolves the page's current activity when a prompt arrives. The picker owns its overlay nodes and listeners and removes them before resolving. | Closing a page closes its activity first. The picker has no overall timeout beyond its setup wait. |
| Voice (`electron/voice.ts`) | One utility process for the app. Starts are serialized. A 30 s pending-load timer and a five-minute warm-model idle timer are owned by the manager. | Unload and dispose detach the child before killing it. A message from a retired child cannot settle a current load or stop its stream. Dispose requests termination without waiting for exit. |
| Terminal layout (`desktop-app/src/features/sidePane/terminal.ts`) | Each terminal owns a surface `ResizeObserver`, one coalesced animation frame and a serialized, latest-size PTY resize loop. Font loading precedes cell measurement; startup input stays buffered until size synchronization and ordered draining finish. | `disposeTerminal` disconnects the observer, cancels the frame and retires the terminal from both tab-close and session-deletion paths. Late startup replies close their shell; deferred callbacks check closure/identity before touching input or display. |
| Transcript follow (`desktop-app/src/features/transcriptFollow.ts`) | One controller per page. It registers no DOM listener, observer or timer; the page owns frame scheduling. | Pending wheel or touch intent is committed once per animation frame. Explicit pin or unpin clears pending intent. |

## Known limits

These are current behaviours that a change must not assume away:

- **Bounded waits can expire** on `Close`, `ShutdownTurns`, the EOF request drain and the notice flush. The process can exit while a worker is still running; the log line is the only signal.
- **Shutdown does not cancel an index user**: the index is released only after a completed drain, and a timed-out drain leaves it to process exit.
- **Descendants that leave their process group** (a detached child, an inherited pipe) are not reaped by group signalling, and a stdout holder outside the owned group can delay a reader.
- **Platform differences:** Linux children carry `Pdeathsig`; Windows terminates single processes for Claude sign-in. Terminal job-control groups are not covered on every platform.
- **Browser queues** are not cancelled by page close. A never-settling action retains its lane.
- **Voice tests** use a controlled worker and synthetic audio. They do not test microphone capture or recognition accuracy.
- **Codex stdin:** a caller's context cannot interrupt a blocked write; the transport timeout does.
