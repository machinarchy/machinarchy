import type { Operation } from "../api";
import { Explained } from "../components/Explained";
import { Lamp } from "../components/Lamp";
import type { RunProgress } from "../live";
import { targetLook } from "./states";
import { TargetOutput } from "./TargetOutput";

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
            {target.result?.explanation && <Explained explanation={target.result.explanation} />}
            {(text?.stdout || text?.stderr) && (
              <TargetOutput host={target.spec.displayName} stdout={text.stdout} stderr={text.stderr} partial={text.truncated} live={target.state === "Running"} />
            )}
            {text?.truncated && <p className="small muted">Part of the output was not kept.</p>}
            {target.outputExpired && <p className="small muted">The output is no longer kept.</p>}
          </section>
        );
      })}
    </>
  );
}
