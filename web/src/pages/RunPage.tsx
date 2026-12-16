import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api, ApiError, type Operation } from "../api";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { useRunEvents } from "../live";
import { RunTargets } from "../run/RunTargets";
import { useCanRun } from "../run/shared";
import { hostCounts, runCancellable, runLook } from "../run/states";
import { ago } from "../status";

export function RunPage() {
  const { id = "" } = useParams();
  const query = useQuery({ queryKey: ["run", id], queryFn: () => api.run(id) });
  const missing = query.error instanceof ApiError && query.error.status === 404;

  return (
    <div className="page">
      <Link to="/runs" className="small">
        Runs
      </Link>
      <h1 className="title mono">{id}</h1>
      {query.data ? (
        // Keyed, so nothing of one run shows under another.
        <Follow key={id} initial={query.data} />
      ) : query.isPending ? (
        <Spinner size="sm" label="Loading run…" />
      ) : missing ? (
        <p>There is no run with this ID.</p>
      ) : (
        query.error && <Failure title="Couldn't load this run" error={query.error} onRetry={() => void query.refetch()} />
      )}
    </div>
  );
}

function Follow({ initial }: { initial: Operation }) {
  const progress = useRunEvents(initial.id);
  const operation = progress.operation ?? initial;
  const canRun = useCanRun();
  const cancel = useMutation({ mutationFn: () => api.cancelRun(initial.id) });
  const state = runLook(operation.status.state);
  const counts: Record<string, number> = {};
  for (const target of operation.status.targets) counts[target.state] = (counts[target.state] ?? 0) + 1;

  return (
    <>
      <header className="page-head">
        <div>
          <Lamp state={state.lamp} label={state.label} />
          <p className="small muted">
            {hostCounts(counts)}
            {operation.createdAt && ` · started ${ago(operation.createdAt)}`}
          </p>
          {operation.spec?.template && (
            <p className="small muted">
              From template <span className="mono">{operation.spec.template.name}</span>, revision {operation.spec.template.revision}
            </p>
          )}
        </div>
        {canRun && runCancellable(operation.status.state) && (
          <button type="button" className="btn" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
            Cancel run
          </button>
        )}
      </header>
      {operation.status.state === "PendingApproval" && (
        <p className="card needs note">Waiting for another person to approve this run.</p>
      )}
      {!canRun && <p className="small muted">Output is shown to operators and owners.</p>}
      {progress.lost && (
        <p className="alert" role="alert">
          Live updates stopped. Reload the page, or run <code>machinarchy run {operation.id}</code>.
        </p>
      )}
      {cancel.error && (
        <p className="alert" role="alert">
          {cancel.error.message}
        </p>
      )}
      <RunTargets operation={operation} output={progress.output} />
    </>
  );
}
