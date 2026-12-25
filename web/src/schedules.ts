// Which schedules need a person, for the bell and the Schedules page.
import type { Schedule } from "./api";

const badRuns = ["Failed", "PartiallySucceeded", "TimedOut", "Interrupted"];

/** The latest ended run of an enabled schedule, when it did not work. */
export function failedRun(s: Schedule): string | undefined {
  const run = s.status?.lastRun;
  return s.enabled && run && badRuns.includes(run.state) ? run.operationId : undefined;
}

const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

/** A timetable in words, for the shapes people write most; nothing for the others. */
export function cronWords(cron: string): string {
  const [minute, hour, day, month, week, ...rest] = cron.trim().split(/\s+/);
  if (week === undefined || rest.length > 0 || month !== "*") return "";
  const plain = (field: string) => /^\d{1,2}$/.test(field);
  if (plain(hour) && plain(minute)) {
    const at = `${hour.padStart(2, "0")}:${minute.padStart(2, "0")}`;
    if (day === "*" && week === "*") return `Every day at ${at}`;
    if (day === "*" && week === "1-5") return `Monday to Friday at ${at}`;
    if (day === "*" && /^[0-6]$/.test(week)) return `Every ${weekdays[Number(week)]} at ${at}`;
    if (plain(day) && week === "*") return `Day ${Number(day)} of every month at ${at}`;
    return "";
  }
  if (hour !== "*" || day !== "*" || week !== "*") return "";
  const step = Number(/^\*\/(\d{1,2})$/.exec(minute)?.[1]);
  // "Every 25 minutes" would not be true: it starts again at each full hour.
  if (step > 1 && 60 % step === 0) return `Every ${step} minutes`;
  return plain(minute) ? `Every hour at minute ${Number(minute)}` : "";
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
