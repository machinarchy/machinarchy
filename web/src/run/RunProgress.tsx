import { useMutation } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, type Operation } from "../api";
import { useRunEvents } from "../live";
import { Lamp } from "../components/Lamp";
import { useOnlyOwner } from "./OnlyOwner";
import { RunTargets } from "./RunTargets";
import { ShareRun } from "./ShareRun";
import { runCancellable, runLook, shortRun } from "./states";

export function RunProgress({ initial, onAgain, onLeave }: { initial: Operation; onAgain: () => void; onLeave: () => void }) {
  const progress = useRunEvents(initial.id);
  const operation = progress.operation ?? initial;
  const cancel = useMutation({ mutationFn: () => api.cancelRun(initial.id) });
  const state = runLook(operation.status.state);
  const waiting = operation.status.state === "PendingApproval";
  const { confirms } = useOnlyOwner(operation.id, waiting, { error: null, variables: undefined });
  const active = runCancellable(operation.status.state);

  return (
    <div className="drawer-body">
      <p>
        <Lamp state={state.lamp} label={state.label} />{" "}
        <span className="small muted mono" title={operation.id}>
          {shortRun(operation.id)}
        </span>
      </p>
      <Link to={`/runs/${operation.id}`} className="small" onClick={onLeave}>
        Open the run page
      </Link>
      {operation.spec?.template && (
        <p className="small muted">
          From template <span className="mono">{operation.spec.template.name}</span>, revision {operation.spec.template.revision}
        </p>
      )}
      {waiting && (
        <div className="card needs note">
          {confirms ? (
            <p>
              You are the only owner, so nobody else can say yes. <Link to={`/runs/${operation.id}`} onClick={onLeave}>Confirm it with a fresh code</Link>.
            </p>
          ) : (
            <>
              <p>Waiting for another person to approve this run.</p>
              <ShareRun id={operation.id} />
            </>
          )}
        </div>
      )}
      {progress.lost && (
        <p className="alert" role="alert">
          Live updates are paused; trying again. You can also run <code>machinarchy run {operation.id}</code>.
        </p>
      )}
      <RunTargets operation={operation} output={progress.output} />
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
