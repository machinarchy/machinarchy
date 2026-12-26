import type { UseMutationResult } from "@tanstack/react-query";
import type { CheckStep, HostCheck } from "../api";
import type { LampState } from "../status";
import { Ago } from "./Ago";
import { Explained } from "./Explained";
import { Failure } from "./Failure";
import { Lamp } from "./Lamp";
import { Spinner } from "./Spinner";

const names: Record<string, string> = {
  address: "Address",
  port: "Port",
  hostKey: "Host key",
  login: "Sign-in",
  executor: "Executor",
};

// A first key that waits for a person is no fault.
const waits = new Set(["HostKeyPendingApproval", "HostKeyNotTrusted"]);

function lamp(step: CheckStep): { state: LampState; label: string } {
  if (step.state === "ok") return { state: "ok", label: "OK" };
  if (step.state !== "failed") return { state: "idle", label: "Not checked" };
  if (step.reason === "HostKeyTrusting") return { state: "working", label: "Being saved" };
  return waits.has(step.reason ?? "") ? { state: "attention", label: "Waits for you" } : { state: "danger", label: "Failed" };
}

/** How far a check came, one line per step. It stops at the first that failed. */
export function CheckSteps({ check }: { check: HostCheck }) {
  if (!check.steps?.length) return null;
  return (
    <ol className="check-steps small" aria-label="Steps of the check">
      {check.steps.map((step) => (
        <li key={step.name}>
          <strong>{names[step.name] ?? step.name}</strong>
          <Lamp {...lamp(step)} />
          {step.lastKnownAt ? (
            <span className="muted">
              last known <Ago at={step.lastKnownAt} />
            </span>
          ) : (
            step.name === "executor" && check.ready && <span className="muted">nothing has run on this host yet</span>
          )}
          {/* What stops a host is said once, with the host; this one is ready. */}
          {check.ready && step.explanation && <Explained explanation={step.explanation} />}
        </li>
      ))}
    </ol>
  );
}

/** The answer to "Check now" on the page of a host. said is what the page already explains. */
export function CheckAnswer({ check, said }: { check: UseMutationResult<HostCheck, Error, void>; said?: string }) {
  if (check.isIdle || (check.data && !check.data.steps?.length)) return null;
  return (
    <section className="card note" aria-label="This check" aria-live="polite">
      {check.isPending && <Spinner size="sm" label="Checking the host…" />}
      {check.error && <Failure title="Couldn't check this host" error={check.error} onRetry={() => check.mutate()} />}
      {check.data && (
        <>
          <h2 className="small">This check</h2>
          <CheckSteps check={check.data} />
          {!check.data.ready && check.data.explanation && check.data.explanation.summary !== said && <Explained explanation={check.data.explanation} />}
        </>
      )}
    </section>
  );
}
