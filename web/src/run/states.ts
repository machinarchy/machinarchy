// How the pages name the states of a run and of one host in it.
import type { OperationSummary } from "../api";
import type { LampState } from "../status";
import { visible } from "../visible";

export interface StateLook {
  lamp: LampState;
  label: string;
}

const targetStates: Record<string, StateLook> = {
  Pending: { lamp: "idle", label: "Waiting to start" },
  Running: { lamp: "working", label: "Running" },
  Succeeded: { lamp: "done", label: "Done" },
  Failed: { lamp: "danger", label: "Failed" },
  TimedOut: { lamp: "danger", label: "Timed out" },
  Cancelled: { lamp: "idle", label: "Cancelled" },
  Interrupted: { lamp: "danger", label: "Interrupted" },
  Lost: { lamp: "danger", label: "Lost" },
};

const runStates: Record<string, StateLook> = {
  PendingApproval: { lamp: "attention", label: "Waiting for approval" },
  Queued: { lamp: "idle", label: "Queued" },
  Running: { lamp: "working", label: "Running" },
  CancelRequested: { lamp: "working", label: "Cancelling" },
  Succeeded: { lamp: "done", label: "Done" },
  PartiallySucceeded: { lamp: "danger", label: "Partly failed" },
  Failed: { lamp: "danger", label: "Failed" },
  Cancelled: { lamp: "idle", label: "Cancelled" },
  TimedOut: { lamp: "danger", label: "Timed out" },
  Interrupted: { lamp: "danger", label: "Interrupted" },
};

const look = (states: Record<string, StateLook>, state: string): StateLook => states[state] ?? { lamp: "idle", label: state };

export const targetLook = (state: string) => look(targetStates, state);
export const runLook = (state: string) => look(runStates, state);

/** One host did not get to a good end. */
export const runFailed = (state: string) => ["Failed", "TimedOut", "Interrupted", "Lost"].includes(state);

/** The run has not ended yet. */
export const runActive = (state: string) => ["PendingApproval", "Queued", "Running", "CancelRequested"].includes(state);

/** A run can still be asked to stop. */
export const runCancellable = (state: string) => runActive(state) && state !== "CancelRequested";

/** "2 Done · 1 Failed", in the order of the states above. */
export function hostCounts(counts: Record<string, number>): string {
  return Object.keys(targetStates)
    .filter((state) => counts[state])
    .map((state) => `${counts[state]} ${targetStates[state].label.toLowerCase()}`)
    .join(" · ");
}

// Tasks by their work, not by their name in the API.
const tasks: Record<string, string> = {
  "exec.run": "Run a program",
  "system.facts": "Collect host details",
  "system.packages": "List packages",
  "service.status": "Check a service",
  "service.control": "Start or stop a service",
  "config.observe": "Check a configuration",
  "config.apply": "Apply a configuration",
  "executor.look": "Read what hosts allow",
  "executor.prepare": "Prepare hosts",
};
export const taskName = (task: string) => tasks[task] ?? task;

/** What a listed run ran: its template, its command, or its kind of work. */
export function runTitle(run: OperationSummary): string {
  return visible(run.template?.name || run.title || (run.titleHidden ? "Command hidden" : taskName(run.task)));
}

/** "3 hosts"; nothing when the list does not say. */
export function runHosts(run: OperationSummary): string {
  const count = Object.values(run.targets ?? {}).reduce((sum, n) => sum + n, 0);
  return count ? `${count} ${count === 1 ? "host" : "hosts"}` : "";
}

/** Who asked for a listed run. Only an owner is told the names of others. */
export function runAsker(run: OperationSummary, me: number): string {
  if (run.scheduleId) return "A schedule";
  // No person and no token: the server's own work, such as a drift check.
  if (run.createdBy && !run.createdBy.userId && !run.createdBy.apiTokenId && !run.createdByName) return "Machinarchy";
  const who = run.createdBy?.userId === me ? "You" : visible(run.createdByName || "Another member");
  return run.createdBy?.apiTokenId ? `${who}, with an API token` : who;
}

/** What a short run ID starts with: 1a2b3c4d of r-1a2b3c4d, with or without the r-. Nothing for a whole ID. */
export function shortRunPrefix(id: string): string | undefined {
  const text = id.toLowerCase();
  if (/^r-[0-9a-z-]+$/.test(text)) return text.slice(2);
  return /^[0-9a-f-]{6,35}$/.test(text) ? text : undefined;
}

/** The short ID the CLI prints and accepts, such as r-4a957762. */
export const shortRun = (id: string) => (/^[0-9a-f]{8}-[0-9a-f-]{27}$/.test(id) ? `r-${id.slice(0, 8)}` : id);
