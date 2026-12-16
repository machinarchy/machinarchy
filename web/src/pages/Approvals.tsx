import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Spinner } from "../components/Spinner";
import { Voice } from "../quiet";
import { Approval, useDecision, visible } from "../run/Approval";
import { EnforcementApproval, useEnforcementApproval } from "../run/EnforcementApproval";
import { useWaiting } from "../run/waiting";
import { useWorkflowDecision, WorkflowApproval, type WorkflowDecision } from "../run/WorkflowApproval";
import { ago, hostState } from "../status";

export function Approvals() {
  const decision = useDecision();
  const workflowDecision = useWorkflowDecision();
  const enforcementDecision = useEnforcementApproval();
  // The bell leads here, so the hosts it also counted are named.
  const hosts = useShell().hosts.filter((h) => hostState(h).needsYou).length;
  const { runs, workflows, enforcement, count } = useWaiting();
  const lists = [runs, workflows, enforcement];
  const complete = lists.every((q) => q.data) && !workflows.data?.truncated && !enforcement.data?.truncated;
  const refused = [
    [decision.variables?.id, decision.error],
    [workflowDecision.variables?.id, workflowDecision.error],
    [enforcementDecision.variables?.id, enforcementDecision.error],
  ] as const;

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Approvals</h1>
          {lists.some((q) => q.isPending) && <Spinner size="sm" label="Loading approvals…" />}
        </div>
      </header>
      {hosts > 0 && (
        <p>
          <Link to="/hosts?view=needs">
            {hosts} {hosts === 1 ? "host also needs" : "hosts also need"} you
          </Link>
        </p>
      )}
      {refused.map(
        ([id, error]) =>
          error && (
            <p key={id} className="alert" role="alert">
              {id}: {error.message}
            </p>
          ),
      )}
      {runs.error && <Failure title="Couldn't load approvals" error={runs.error} onRetry={() => void runs.refetch()} />}
      {workflows.error && (
        <Failure title="Couldn't load workflow approvals" error={workflows.error} onRetry={() => void workflows.refetch()} />
      )}
      {enforcement.error && (
        <Failure title="Couldn't load enforcement approvals" error={enforcement.error} onRetry={() => void enforcement.refetch()} />
      )}
      {workflows.data?.truncated && (
        <p className="small muted">
          Not every workflow run was checked. <span className="mono">machinarchy workflows runs NAME</span> lists the rest.
        </p>
      )}
      {enforcement.data?.truncated && (
        <p className="small muted">
          Not every assignment was checked. <span className="mono">machinarchy assignments show NAME</span> says whether one waits.
        </p>
      )}
      {complete && count === 0 && (
        <EmptyState title="Nothing waits for approval">
          <Voice>All quiet on the line.</Voice>
          <p>Runs, applies, workflow runs and enforcement that need a second person show here.</p>
        </EmptyState>
      )}
      {runs.data?.map((run) => (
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
      {workflows.data?.items.map((run) => (
        <section key={run.id} className="card needs note approval" aria-label={`Workflow run ${run.id}`}>
          <p>
            <span className="mono">{run.id}</span>{" "}
            <span className="small muted">
              workflow {visible(run.workflowName)} · started {ago(run.createdAt)}
            </span>
          </p>
          <HeldWorkflow id={run.id} decision={workflowDecision} />
        </section>
      ))}
      {enforcement.data?.items.map((assignment) => (
        <section key={assignment.id} className="card needs note approval" aria-label={`Enforcement of ${assignment.name}`}>
          <p>
            <span className="mono">{visible(assignment.name)}</span> <span className="small muted">enforcement</span>
          </p>
          <EnforcementApproval assignment={assignment} decision={enforcementDecision} />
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

function HeldWorkflow({ id, decision }: { id: string; decision: WorkflowDecision }) {
  const query = useQuery({ queryKey: ["workflow-run", id], queryFn: () => api.workflowRun(id) });
  if (query.data) return <WorkflowApproval run={query.data} decision={decision} />;
  if (query.error) return <Failure title="Couldn't load this run" error={query.error} onRetry={() => void query.refetch()} />;
  return <Spinner size="sm" label="Loading run…" />;
}
