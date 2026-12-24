// Which schedules need a person, for the bell and the Schedules page.
import type { Schedule } from "./api";

const badRuns = ["Failed", "PartiallySucceeded", "TimedOut", "Interrupted"];

/** The latest ended run of an enabled schedule, when it did not work. */
export function failedRun(s: Schedule): string | undefined {
  const run = s.status?.lastRun;
  return s.enabled && run && badRuns.includes(run.state) ? run.operationId : undefined;
}

export interface ScheduleProblem {
  text: string;
  /** When it happened, shown after the text, and why. */
  at?: string;
  reason?: string;
  runId?: string;
}

export function scheduleProblem(s: Schedule): ScheduleProblem | undefined {
  if (s.status?.suspendedReason) return { text: `Suspended: ${s.status.suspendedReason}` };
  // A person turned it off: nothing to tell them.
  if (!s.enabled) return undefined;
  const last = s.status?.lastFiring;
  if (last?.outcome === "refused" || last?.outcome === "missed") {
    const what = last.outcome === "refused" ? "Refused" : "Missed";
    return { text: what, at: last.scheduledFor, reason: last.reason };
  }
  const runId = failedRun(s);
  return runId ? { text: "Its last finished run failed", runId } : undefined;
}
