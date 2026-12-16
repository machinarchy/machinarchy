import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Spinner } from "../components/Spinner";
import { Voice } from "../quiet";
import { Approval, useDecision } from "../run/Approval";
import { ago, hostState } from "../status";

export function Approvals() {
  const decision = useDecision();
  // The bell leads here, so the hosts it also counted are named.
  const hosts = useShell().hosts.filter((h) => hostState(h).needsYou).length;
  // There is no stream of the list.
  const query = useQuery({ queryKey: ["approvals"], queryFn: api.pendingRuns, refetchInterval: 10_000 });

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Approvals</h1>
          {query.isPending && <Spinner size="sm" label="Loading approvals…" />}
        </div>
      </header>
      {hosts > 0 && (
        <p>
          <Link to="/hosts?view=needs">
            {hosts} {hosts === 1 ? "host also needs" : "hosts also need"} you
          </Link>
        </p>
      )}
      {decision.error && (
        <p className="alert" role="alert">
          {decision.variables?.id}: {decision.error.message}
        </p>
      )}
      {query.error && <Failure title="Couldn't load approvals" error={query.error} onRetry={() => void query.refetch()} />}
      {query.data?.length === 0 && (
        <EmptyState title="Nothing waits for approval">
          <Voice>All quiet on the line.</Voice>
          <p>Runs and applies that need a second person show here.</p>
        </EmptyState>
      )}
      {query.data?.map((run) => (
        <section key={run.id} className="card needs note approval" aria-label={`Run ${run.id}`}>
          <p>
            <Link to={`/runs/${run.id}`} className="mono">
              {run.id}
            </Link>{" "}
            <span className="small muted">
              {run.task} · asked {ago(run.createdAt)}
            </span>
          </p>
          <Held id={run.id} decision={decision} />
        </section>
      ))}
    </div>
  );
}

function Held({ id, decision }: { id: string; decision: ReturnType<typeof useDecision> }) {
  const query = useQuery({ queryKey: ["run", id], queryFn: () => api.run(id) });
  if (query.data) return <Approval operation={query.data} decision={decision} />;
  if (query.error) return <Failure title="Couldn't load this run" error={query.error} onRetry={() => void query.refetch()} />;
  return <Spinner size="sm" label="Loading run…" />;
}
