// How the pages name the states of a run and of one host in it.
import type { LampState } from "../status";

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
