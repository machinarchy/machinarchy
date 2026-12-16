import { useMutation, useQuery } from "@tanstack/react-query";
import { Fragment } from "react";
import { Link, useParams } from "react-router";
import { api, ApiError, type Operation } from "../api";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { useRunEvents } from "../live";
import { Approval, useDecision } from "../run/Approval";
import { RetryFailed } from "../run/RetryFailed";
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
  const decision = useDecision();
  const cancel = useMutation({ mutationFn: () => api.cancelRun(initial.id) });
  const retries = useQuery({ queryKey: ["run-retries", initial.id], queryFn: () => api.retries(initial.id) });
  const retryOf = operation.spec?.retryOf;
  const state = runLook(operation.status.state);
  const held = operation.status.approval?.decision;
  const neverStarted =
    held === "rejected" ? "Rejected: nothing ran." : held === "expired" ? "Nobody decided in time: nothing ran." : "";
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
          {retryOf && (
            <p className="small muted">
              Retry of{" "}
              <Link to={`/runs/${retryOf}`} className="mono">
                {retryOf}
              </Link>
            </p>
          )}
          {!!retries.data?.length && (
            <p className="small muted">
              Retried by{" "}
              {retries.data.map((r, i) => (
                <Fragment key={r.id}>
                  {i > 0 && ", "}
                  <Link to={`/runs/${r.id}`} className="mono">
                    {r.id}
                  </Link>
                </Fragment>
              ))}
            </p>
          )}
        </div>
        {canRun && runCancellable(operation.status.state) && (
          <button type="button" className="btn" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
            Cancel run
          </button>
        )}
      </header>
      {decision.error && (
        <p className="alert" role="alert">
          {decision.error.message}
        </p>
      )}
      {operation.status.state === "PendingApproval" && (
        <section className="card needs note approval" aria-label="Approval">
          <p>Waiting for another person to approve this run.</p>
          <Approval operation={operation} decision={decision} />
        </section>
      )}
      {neverStarted && <p className="small muted">{neverStarted}</p>}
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
      {!neverStarted && <RetryFailed operation={operation} />}
      <RunTargets operation={operation} output={progress.output} />
    </>
  );
}
