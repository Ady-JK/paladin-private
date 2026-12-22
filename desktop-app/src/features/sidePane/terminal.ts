import { errorText } from "./utils";
import * as api from "../../core/api";
import { escapeHtml } from "../../core/format";
import { icon } from "../../icons";
import type { TabSet, TerminalTab } from "./types";

type PendingEvents = { data: string[]; exitCode?: number; truncated: boolean };
const pendingTerminalData = new Map<string, PendingEvents>();
// At most 16 Ki UTF-16 code units fit under the host's 64 KiB UTF-8 cap.
const maxPendingInput = 1 << 14;
const minCols = 20;
const minRows = 5;
type Size = { cols: number; rows: number };
type Layout = { request: () => void; focus: () => void; dispose: () => void };
const layouts = new WeakMap<TerminalTab, Layout>();

function pendingEvents(id: string): PendingEvents {
  let pending = pendingTerminalData.get(id);
  if (!pending) {
    if (pendingTerminalData.size >= 32) pendingTerminalData.delete(pendingTerminalData.keys().next().value!);
    pending = { data: [], truncated: false };
    pendingTerminalData.set(id, pending);
  }
  return pending;
}

function terminalExited(tab: TerminalTab, code?: number): void {
  tab.term?.write(`\r\n[terminal exited${code ? `: ${code}` : ""}]\r\n`);
  tab.terminalId = "";
  tab.pendingInput = "";
  tab.inputReady = false;
  tab.closed = true;
}

export function terminalEvent(raw: unknown, set: TabSet): void {
  if (!raw || typeof raw !== "object") return;
  const e = raw as { event?: string; sessionId?: string; terminalId?: string; data?: string; exitCode?: number };
  if (!e.event?.startsWith("terminal/") || !e.terminalId || !e.sessionId) return;
  const tab = set.tabs.find((t): t is TerminalTab => t.kind === "terminal" && t.terminalId === e.terminalId);
  if (e.event === "terminal/data" && e.data) {
    if (!tab) {
      const pending = pendingEvents(e.terminalId);
      if (pending.data.length < 32) pending.data.push(e.data);
      else pending.truncated = true;
      return;
    }
    tab.term?.write(Uint8Array.from(atob(e.data), (char) => char.charCodeAt(0)));
  } else if (e.event === "terminal/exit" && tab) {
    terminalExited(tab, e.exitCode);
  } else if (e.event === "terminal/exit") {
    pendingEvents(e.terminalId).exitCode = e.exitCode ?? 0;
  }
}

export function newTerminalTab(sessionId: string, cwd: string, key: string): TerminalTab {
  const focusOrigin = document.activeElement;
  const body = document.createElement("div");
  body.className = "pane-terminal";
  body.hidden = true;
  body.innerHTML = `<div class="terminal-heading"><span>${icon("terminal", "h-3.5 w-3.5")} Terminal</span><small>${escapeHtml(cwd)}</small></div><div class="terminal-surface" aria-label="Interactive terminal"></div>`;
  const tab: TerminalTab = {
    kind: "terminal",
    key,
    sessionId,
    cwd,
    title: "Terminal",
    body,
    term: null,
    fit: null,
    pendingText: [],
    pendingInput: "",
    inputReady: false,
    terminalId: "",
    starting: null,
    closed: false,
  };
  // xterm measures its cells when opened. Wait for the local terminal font so
  // a late font swap cannot leave the renderer and FitAddon using old metrics.
  void Promise.all([
    import("@xterm/xterm"),
    import("@xterm/addon-fit"),
    document.fonts.load('12px "JetBrains Mono"').catch(() => []),
  ]).then(
    ([{ Terminal }, { FitAddon }]) => {
      if (tab.closed) return;
      const term = new Terminal({
        cursorBlink: true,
        fontFamily: '"JetBrains Mono", ui-monospace, monospace',
        fontSize: 12,
        scrollback: 5000,
        theme: { background: "#17171a", foreground: "#e9e9ed", cursor: "#8faafa" },
      });
      const fit = new FitAddon();
      term.loadAddon(fit);
      tab.term = term;
      tab.fit = fit;
      term.onData((data) => {
        if (tab.terminalId && tab.inputReady)
          void api.terminalWrite(tab.sessionId, tab.terminalId, data).catch((error: unknown) => {
            if (!tab.closed) term.write(`\r\nTerminal input could not be sent: ${errorText(error)}\r\n`);
          });
        else if (!tab.closed && tab.pendingInput.length + data.length <= maxPendingInput) {
          tab.pendingInput += data;
          if (tab.terminalId) activateTerminal(tab); // Retry a failed initial resize without losing input.
        } else if (!tab.closed) term.write("\r\n[Terminal input buffer is full; wait for the shell to start.]\r\n");
      });
      const layout = watchTerminal(tab, focusOrigin);
      layouts.set(tab, layout);
      for (const text of tab.pendingText) term.write(text);
      tab.pendingText = [];
      layout.request();
    },
    (error) => {
      if (!tab.closed)
        body.querySelector<HTMLElement>(".terminal-surface")!.textContent =
          `Terminal could not load: ${errorText(error)}`;
    },
  );
  return tab;
}

function validSize(size: Size | undefined): size is Size {
  return (
    !!size &&
    Number.isFinite(size.cols) &&
    Number.isFinite(size.rows) &&
    size.cols >= minCols &&
    size.rows >= minRows &&
    size.cols <= 1000 &&
    size.rows <= 1000
  );
}

// A terminal owns its surface observer and pending animation frame, wherever
// its body is mounted (standalone pane, IDE dock or split). No fitting happens
// under hidden ancestors or through the zero-width part of a panel animation.
function watchTerminal(tab: TerminalTab, focusOrigin: Element | null): Layout {
  const term = tab.term!;
  const fit = tab.fit!;
  const surface = tab.body.querySelector<HTMLElement>(".terminal-surface")!;
  let disposed = false;
  let frame = 0;
  let wanted: Size | null = null;
  let applied = "";
  let resizing: Promise<void> | null = null;
  let resizeErrorShown = false;
  let focusPending = true;

  const syncSize = (): Promise<void> => {
    if (disposed || tab.closed || !tab.terminalId || !validSize(term)) return Promise.resolve();
    wanted = { cols: term.cols, rows: term.rows };
    if (resizing) return resizing;
    resizing = (async () => {
      while (wanted && !disposed && !tab.closed && tab.terminalId) {
        const size = wanted;
        wanted = null;
        const key = `${size.cols},${size.rows}`;
        if (key === applied) continue;
        try {
          await api.terminalResize(tab.sessionId, tab.terminalId, size.cols, size.rows);
          applied = key;
          resizeErrorShown = false;
        } catch (error) {
          tab.inputReady = false;
          if (!disposed && !tab.closed && !resizeErrorShown) {
            resizeErrorShown = true;
            term.write(`\r\nTerminal resize failed: ${errorText(error)}. Reopen or resize the terminal to retry.\r\n`);
          }
          throw error;
        }
      }
    })().finally(() => {
      resizing = null;
      // Keep waiters attached through a resize arriving during finalization.
      if (wanted && !disposed && !tab.closed) return syncSize();
    });
    return resizing;
  };
  const resizeSubscription = term.onResize(() => {
    void syncSize().catch(() => undefined); // The pump reports failure; input stays queued.
  });

  const layout = (): void => {
    frame = 0;
    if (disposed || !surface.isConnected || tab.body.hidden) return;
    const rect = surface.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0 || getComputedStyle(surface).visibility !== "visible") return;
    if (!term.element) term.open(surface);
    const size = fit.proposeDimensions();
    if (!validSize(size)) return;
    fit.fit();
    // FitAddon does not repaint if the integer grid is unchanged. Redisplay
    // and reparenting still need a full refresh to avoid stale/blank regions.
    term.refresh(0, term.rows - 1);
    if (!tab.starting && !tab.closed) {
      if (!tab.terminalId) startTerminal(tab, syncSize);
      else if (!tab.inputReady) {
        tab.starting = prepareTerminal(tab, syncSize)
          .catch(() => undefined) // Resize errors are reported by the pump; retry on the next activation.
          .finally(() => {
            tab.starting = null;
          });
      }
    }
  };
  const request = (): void => {
    if (!disposed && !frame) frame = requestAnimationFrame(layout);
  };
  const observer = new ResizeObserver(request);
  observer.observe(surface);
  return {
    request,
    focus: () => {
      if (!focusPending || disposed) return;
      focusPending = false;
      const active = document.activeElement;
      const originRemoved = !!focusOrigin && !focusOrigin.isConnected && active === document.body;
      if (active !== focusOrigin && active !== term.textarea && !originRemoved) return;
      if (!tab.body.hidden && surface.getBoundingClientRect().width > 0) term.focus();
    },
    dispose: () => {
      disposed = true;
      wanted = null;
      if (frame) cancelAnimationFrame(frame);
      observer.disconnect();
      resizeSubscription.dispose();
    },
  };
}

function startTerminal(tab: TerminalTab, syncSize: () => Promise<void>): void {
  const term = tab.term!;
  tab.starting = api
    .terminalStart(tab.sessionId, tab.cwd, term.cols, term.rows)
    .then(async (id) => {
      if (tab.closed) {
        pendingTerminalData.delete(id);
        void api.terminalClose(tab.sessionId, id).catch(() => undefined);
        return;
      }
      tab.terminalId = id;
      const pending = pendingTerminalData.get(id);
      for (const chunk of pending?.data ?? []) term.write(Uint8Array.from(atob(chunk), (char) => char.charCodeAt(0)));
      pendingTerminalData.delete(id);
      if (pending?.truncated) term.write("\r\n[Some startup output was omitted.]\r\n");
      if (pending?.exitCode !== undefined) {
        terminalExited(tab, pending.exitCode);
        return;
      }
      await prepareTerminal(tab, syncSize);
    })
    .catch((error) => {
      if (!tab.closed && !tab.terminalId) term.write(`\r\nTerminal could not start: ${errorText(error)}\r\n`);
    })
    .finally(() => {
      tab.starting = null;
    });
}

// The pane can change size while the start RPC is in flight. Sync even if no
// new xterm resize event follows, and keep new input behind the queued prefix.
async function prepareTerminal(tab: TerminalTab, syncSize: () => Promise<void>): Promise<void> {
  const id = tab.terminalId;
  if (!id || tab.closed) return;
  const term = tab.term!;
  await syncSize();
  if (tab.closed || tab.terminalId !== id) return;
  while (tab.pendingInput) {
    const input = tab.pendingInput;
    tab.pendingInput = "";
    try {
      await api.terminalWrite(tab.sessionId, id, input);
    } catch (error) {
      if (!tab.closed) term.write(`\r\nTerminal input could not be sent: ${errorText(error)}\r\n`);
    }
    if (tab.closed || tab.terminalId !== id) return;
  }
  tab.inputReady = true;
  layouts.get(tab)?.focus();
}

export function activateTerminal(tab: TerminalTab): void {
  layouts.get(tab)?.request();
}

// Both tab-close and session deletion retire the layout owner before xterm.
export function disposeTerminal(tab: TerminalTab): void {
  tab.closed = true;
  tab.inputReady = false;
  tab.pendingInput = "";
  layouts.get(tab)?.dispose();
  layouts.delete(tab);
  if (tab.terminalId) void api.terminalClose(tab.sessionId, tab.terminalId).catch(() => undefined);
  tab.term?.dispose();
}
