// What became of a run, in the words of the Run window: its title, its numbers,
// and which hosts a retry takes.
import type { Operation } from "../api";
import { runActive } from "./states";

export type Target = Operation["status"]["targets"][number];

const retried = new Set(["Failed", "TimedOut"]);
const unknown = new Set(["Interrupted", "Lost"]);

export const names = (targets: Target[]) => targets.map((t) => t.spec.displayName).join(", ");
export const hostsWord = (n: number) => `${n} ${n === 1 ? "host" : "hosts"}`;

/** Nobody can say how it ended there: the command may have run. */
export const isUnknown = (target: Target) => unknown.has(target.state);

/** The hosts a retry takes, and those it only names because the command may have run there. */
export function split(operation: Operation) {
  const targets = operation.status.targets;
  return {
    again: targets.filter((t) => retried.has(t.state)),
    unknown: targets.filter(isUnknown),
    cancelled: targets.filter((t) => t.state === "Cancelled"),
  };
}

/** Why a run ended before anything started: turned down, not answered, or cancelled. */
export function neverStarted(operation: Operation): "rejected" | "expired" | "cancelled" | undefined {
  const { state, approval, targets } = operation.status;
  if (approval?.decision === "rejected" || approval?.decision === "expired") return approval.decision;
  const untouched = targets.every((t) => t.state === "Cancelled" || t.state === "Pending");
  return state === "Cancelled" && !operation.startedAt && untouched ? "cancelled" : undefined;
}

/** The title of the window: what happens now, or how it ended. */
export function headline(operation: Operation): string {
  const { state, targets } = operation.status;
  const all = hostsWord(targets.length);
  if (state === "PendingApproval") return "Waiting for approval";
  if (state === "Queued") return `Starting on ${all}`;
  if (state === "Running") return `Running on ${all}`;
  if (state === "CancelRequested") return "Cancelling";
  const never = neverStarted(operation);
  if (never) return never === "rejected" ? "Rejected" : never === "expired" ? "Nobody answered in time" : "This run was cancelled";
  const plan = split(operation);
  const of = (part: Target[]) => (targets.length === 1 ? all : `${part.length} of ${all}`);
  if (plan.again.length > 0) return didNotStart(targets) ? "Nothing started" : `Failed on ${of(plan.again)}`;
  if (plan.unknown.length > 0) return `Result unknown on ${of(plan.unknown)}`;
  if (plan.cancelled.length > 0) return `Cancelled on ${of(plan.cancelled)}`;
  return `Done on ${all}`;
}

/** The command reached none of these hosts, and the server is sure of it. */
export const didNotStart = (targets: Target[]) =>
  targets.length > 0 && targets.every((t) => retried.has(t.state) && t.result?.explanation?.ran === "no");

/** The numbers in words. */
export function tally(operation: Operation): string {
  const { state, targets } = operation.status;
  const all = hostsWord(targets.length);
  if (neverStarted(operation)) return `Asked for ${all}`;
  const { again, unknown, cancelled } = split(operation);
  const done = targets.filter((t) => t.state === "Succeeded").length;
  const wrong = [again.length && `${again.length} failed`, unknown.length && `${unknown.length} unknown`, cancelled.length && `${cancelled.length} cancelled`].filter(Boolean);
  if (runActive(state)) return [`${done} of ${all} done`, ...wrong].join(", ");
  if (didNotStart(targets)) return `Tried on ${all}`;
  return wrong.length > 0 ? [...wrong, done && `${done} done`].filter(Boolean).join(", ") : `${done} of ${all} done, none failed`;
}
