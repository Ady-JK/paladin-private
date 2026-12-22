# 005. Claude Code and Codex reach the agent browser through the core

Status: accepted

## Context

Claude Code and Codex sessions should drive the same agent browser as Paladin's
own agent, with the same tabs, guard and limits. The browser lives in Electron,
and [ADR 003](003-agent-browser-cdp-bridge.md) keeps it away from any local
process: there is no remote-debugging port. The obvious route, a localhost HTTP
MCP server, would reopen that hole. The CLIs also differ: Claude Code can host
an MCP server inside its stdio control channel; Codex takes host tools only when
a thread starts (dynamic tools), and otherwise only MCP servers it launches.

## Decision

Only the Go core talks to Electron. Each CLI calls a tool the core hosts, and
the core runs Paladin's own `browser` tool for it:

- Claude Code: an in-process MCP server (`sdkMcpServers`), answered over the
  existing control channel.
- Codex, new threads: a dynamic tool on `thread/start`.
- Codex, forks and threads that started without it: first an MCP server Codex
  launches as `agent-host mcp-browser`, a byte relay to a Unix socket the core
  listens on, in a private (0700) directory, created per process. Each connection
  must open with a token minted for one session, so a relay reaches only that
  session's browser, and a call runs only inside that session's running turn.
  This keeps the thread (a fork stays Codex's own fork).
- Where Codex will not run that server, the session moves to a new thread with
  the dynamic tool, given the conversation with `thread/inject_items`.

## Consequences

- Nothing listens on a network port. A local process of the same user that
  learns a session's token (it is in the relay's environment) could drive that
  session's agent browser while a turn runs: the same browser the agent drives,
  under the same egress guard, never the main window or personal web tabs.
- Codex's managed requirements apply to the relay like any MCP server; an
  organisation that allows only approved servers keeps it disabled, and Paladin
  does not work around that. Paladin learns this from one ephemeral probe thread
  per app-server, then moves such threads instead: their model sees the earlier
  conversation as messages, without raw tool outputs or reasoning, and the Codex
  app shows a new thread.
- Details: [The agent browser](../AGENT-ADAPTERS.md#the-agent-browser), and the
  bridge's lifetime in [resource lifetimes](../RESOURCE-LIFETIMES.md).
