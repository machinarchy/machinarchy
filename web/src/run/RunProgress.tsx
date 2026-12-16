import { useMutation } from "@tanstack/react-query";
import { api, type Operation } from "../api";
import { Lamp } from "../components/Lamp";
import { useRunEvents } from "../live";
import type { LampState } from "../status";

const targetStates: Record<string, { lamp: LampState; label: string }> = {
  Pending: { lamp: "idle", label: "Waiting to start" },
  Running: { lamp: "working", label: "Running" },
  Succeeded: { lamp: "done", label: "Done" },
  Failed: { lamp: "danger", label: "Failed" },
  TimedOut: { lamp: "danger", label: "Timed out" },
  Cancelled: { lamp: "idle", label: "Cancelled" },
  Interrupted: { lamp: "danger", label: "Interrupted" },
  Lost: { lamp: "danger", label: "Lost" },
};

// Both mean the server has no executor builds to upload to a host.
const noExecutor = new Set(["executor_unavailable", "detached_unsupported"]);

export function RunProgress({ initial, onAgain }: { initial: Operation; onAgain: () => void }) {
  const progress = useRunEvents(initial.id);
  const operation = progress.operation ?? initial;
  const cancel = useMutation({ mutationFn: () => api.cancelRun(initial.id) });
  const waiting = operation.status.state === "PendingApproval";
  const active = ["PendingApproval", "Queued", "Running"].includes(operation.status.state);

  return (
    <div className="drawer-body">
      <p>
        Run <span className="mono">{operation.id}</span>: <strong>{operation.status.state}</strong>
      </p>
      {operation.spec?.template && (
        <p className="small muted">
          From template <span className="mono">{operation.spec.template.name}</span>, revision {operation.spec.template.revision}
        </p>
      )}
      {waiting && <p className="card needs note">Waiting for another person to approve this run.</p>}
      {progress.lost && (
        <p className="alert" role="alert">
          Live updates stopped. Run <code>machinarchy run {operation.id}</code> to see the result.
        </p>
      )}
      {operation.status.targets.map((target) => {
        const state = targetStates[target.state] ?? { lamp: "idle" as const, label: target.state };
        const output = progress.output[target.spec.hostId];
        const code = target.result?.exitCode;
        return (
          <section key={target.spec.hostId} className="card target">
            <header>
              <span className="mono">{target.spec.displayName}</span>
              <Lamp state={state.lamp} label={state.label} />
              <span className="small muted">
                {code !== undefined && `exit ${code}`} {target.result?.errorClass}
              </span>
            </header>
            {output?.stdout && (
              <pre tabIndex={0} aria-label={`Output from ${target.spec.displayName}`}>
                {output.stdout}
              </pre>
            )}
            {output?.stderr && (
              <pre tabIndex={0} className="stderr" aria-label={`Errors from ${target.spec.displayName}`}>
                {output.stderr}
              </pre>
            )}
            {output?.truncated && <p className="small muted">Part of the output was not kept.</p>}
          </section>
        );
      })}
      {operation.status.targets.some((t) => noExecutor.has(t.result?.errorClass ?? "")) && (
        <p className="alert" role="alert">
          This server has no executor builds, so it cannot run programs on SSH hosts. Set{" "}
          <code>MACHINARCHY_EXECUTOR_DIR</code> and restart it.
        </p>
      )}
      {cancel.error && (
        <p className="alert" role="alert">
          {cancel.error.message}
        </p>
      )}
      <div className="chips">
        {active && (
          <button type="button" className="btn" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
            Cancel run
          </button>
        )}
        <button type="button" className="btn" onClick={onAgain}>
          New run
        </button>
      </div>
    </div>
  );
}
