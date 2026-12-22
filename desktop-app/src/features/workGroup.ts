import type { ToolInfo } from "../core/types";
import { icon } from "../icons";

// Every harness uses one disclosure for an uninterrupted stretch of reasoning
// and tool calls. Text, deliverables and user interaction end the stretch.
// Adapters translate events; they do not choose a different work layout.
export class WorkGroup {
  readonly el = document.createElement("details");
  readonly body = document.createElement("div");
  private readonly label = document.createElement("span");
  private readonly failure = document.createElement("span");
  private readonly tools = new Map<string, ToolInfo>();
  private thoughts = 0;
  private thinking = false;

  constructor() {
    this.el.className = "work-group";
    const summary = document.createElement("summary");
    summary.innerHTML = icon("tl-tools", "h-4 w-4");
    this.label.className = "work-group-label";
    this.failure.className = "tool-fail";
    const caret = document.createElement("span");
    caret.className = "work-group-caret";
    caret.innerHTML = icon("chevron-right", "h-3 w-3");
    summary.append(this.label, this.failure, caret);
    this.body.className = "work-group-body";
    this.el.append(summary, this.body);
    this.paint();
  }

  thought(streaming = false): void {
    this.thoughts++;
    this.thinking = streaming;
    this.paint();
  }

  endThought(): void {
    this.thinking = false;
    this.paint();
  }

  update(tool: ToolInfo): void {
    this.tools.set(tool.id, tool);
    this.paint();
  }

  private paint(): void {
    const tools = [...this.tools.values()];
    const active = this.thinking || tools.some((tool) => tool.status === "running");
    this.label.textContent = `${active ? "Working ·" : this.thoughts ? "Thought ·" : "Used"} ${tools.length} tool${tools.length === 1 ? "" : "s"}`;
    if (!tools.length) this.label.textContent = this.thinking ? "Thinking" : "Thought";
    const failed = tools.filter((tool) => tool.status === "failed").length;
    this.failure.textContent = failed ? `${failed} failed` : "";
    this.failure.hidden = !failed;
  }
}

// Incomplete turns and tools-only results stay inspectable without extra clicks.
export function revealWork(root: ParentNode): void {
  for (const group of Array.from(root.querySelectorAll<HTMLDetailsElement>(".work-group"))) group.open = true;
}
