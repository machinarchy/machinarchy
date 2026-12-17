import type { Operation } from "../api";
import { Lamp } from "../components/Lamp";
import type { RunProgress } from "../live";
import { targetLook } from "./states";

// Both mean the server has no executor builds to upload to a host.
const noExecutor = new Set(["executor_unavailable", "detached_unsupported"]);

/** Each host of a run with its state and its own output. */
export function RunTargets({ operation, output }: { operation: Operation; output: RunProgress["output"] }) {
  return (
    <>
      {operation.status.targets.map((target) => {
        const state = targetLook(target.state);
        const text = output[target.spec.hostId];
        const code = target.result?.exitCode;
        return (
          <section key={target.spec.hostId} className="card target" aria-label={target.spec.displayName}>
            <header>
              <span className="mono">{target.spec.displayName}</span>
              <Lamp state={state.lamp} label={state.label} />
              <span className="small muted">
                {code !== undefined && `exit ${code}`} {target.result?.errorClass}
              </span>
            </header>
            {text?.stdout && (
              <pre tabIndex={0} aria-label={`Output from ${target.spec.displayName}`}>
                {text.stdout}
              </pre>
            )}
            {text?.stderr && (
              <pre tabIndex={0} className="stderr" aria-label={`Errors from ${target.spec.displayName}`}>
                {text.stderr}
              </pre>
            )}
            {text?.truncated && <p className="small muted">Part of the output was not kept.</p>}
            {target.outputExpired && <p className="small muted">The output is no longer kept.</p>}
          </section>
        );
      })}
      {operation.status.targets.some((t) => noExecutor.has(t.result?.errorClass ?? "")) && (
        <p className="alert" role="alert">
          This server has no executor builds, so it cannot run programs on SSH hosts. Set{" "}
          <code>MACHINARCHY_EXECUTOR_DIR</code> and restart it.
        </p>
      )}
    </>
  );
}
