import { useQuery } from "@tanstack/react-query";
import { Fragment, useState } from "react";
import { Link } from "react-router";
import { api, type OperationSummary } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Spinner } from "../components/Spinner";
import { Voice } from "../quiet";
import { Approval, useDecision, visible } from "../run/Approval";
import { EnforcementApproval, useEnforcementApproval } from "../run/EnforcementApproval";
import { RolloutApproval, useRolloutDecision, type RolloutDecision } from "../run/RolloutApproval";
import { runTitle, shortRun } from "../run/states";
import { useWaiting } from "../run/waiting";
import { useWorkflowDecision, WorkflowApproval, type WorkflowDecision } from "../run/WorkflowApproval";
import { hostState } from "../status";
import { Ago } from "../components/Ago";

export function Approvals() {
  const decision = useDecision();
  const workflowDecision = useWorkflowDecision();
  const enforcementDecision = useEnforcementApproval();
  const rolloutDecision = useRolloutDecision();
  // The bell leads here, so the hosts it also counted are named.
  const hosts = useShell().hosts.filter((h) => hostState(h).needsYou).length;
  const { me } = useShell();
  const {
    runs, rollouts, workflows, enforcement, count, alone, forYou,
    runsForYou, rolloutsForYou, workflowsForYou, enforcementForYou,
    // What you started or resumed, and enforcement you changed last, waits for someone else.
    runsYours, rolloutsYours, workflowsYours, enforcementYours,
  } = useWaiting(me);
  const [view, setView] = useState<"waiting" | "mine">("waiting");
  const mine = count - forYou;
  const showMine = view === "mine";
  const lists = [runs, rollouts, workflows, enforcement];
  const complete = lists.every((q) => q.data) && !workflows.data?.truncated && !enforcement.data?.truncated;
  // A card says why its decision was refused. When the item left the list, or its
  // card is not shown, the page says it.
  const refused = (
    [
      [decision, runsForYou],
      [workflowDecision, workflowsForYou],
      [rolloutDecision, rolloutsForYou],
      [enforcementDecision, enforcementForYou],
    ] as const
  )
    .map(([{ variables, error }, cards]) => ({ id: variables?.id, error, onCard: !showMine && cards.some((c) => c.id === variables?.id) }))
    .filter(({ onCard }) => !onCard);

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Approvals</h1>
          <p className="small muted">
            Runs, rollouts, workflow steps and enforcement that need a second person.{" "}
            {count > 0
              ? `${count} ${count === 1 ? "is" : "are"} waiting.`
              : "Nothing is waiting."}{" "}
            Nothing runs until someone says yes.
          </p>
          {lists.some((q) => q.isPending) && <Spinner size="sm" label="Loading approvals…" />}
        </div>
        {count > 0 && !alone && <p className="small muted">You can't approve your own requests.</p>}
      </header>
      {hosts > 0 && (
        <p>
          <Link to="/hosts?view=needs">
            {hosts} {hosts === 1 ? "host also needs" : "hosts also need"} you
          </Link>
        </p>
      )}
      {refused.map(
        ({ id, error }) =>
          error && (
            <p key={id} className="alert" role="alert">
              {id}: {visible(error.message)}
            </p>
          ),
      )}
      {runs.error && <Failure title="Couldn't load approvals" error={runs.error} onRetry={() => void runs.refetch()} />}
      {rollouts.error && (
        <Failure title="Couldn't load rollout approvals" error={rollouts.error} onRetry={() => void rollouts.refetch()} />
      )}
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
        <EmptyState title="Nothing waiting" pose="rest">
          <Voice>The machines are behaving.</Voice>
          <p>When someone asks to change hosts, you'll see the exact command here and say yes or no. Runs, applies, rollouts, workflow runs and enforcement that need a second person show here. You can't approve your own requests.</p>
        </EmptyState>
      )}
      {count > 0 && (
        <div className="chips">
          {(
            [
              ["waiting", "Waiting for you", forYou],
              ["mine", "Your requests", mine],
            ] as const
          ).map(([key, name, n]) => (
            <button key={key} type="button" className={key === view ? "chip on" : "chip"} aria-pressed={key === view} onClick={() => setView(key)}>
              {name} <span className="count">{n}</span>
            </button>
          ))}
        </div>
      )}
      {showMine && mine === 0 && count > 0 && <p className="small muted">You have nothing waiting on someone else.</p>}
      {!showMine && forYou === 0 && count > 0 && <p className="small muted">Nothing is waiting for you.</p>}
      {showMine &&
        runsYours.map((run) => (
          <section key={run.id} className="card note approval" aria-label={`Run ${run.id}`}>
            <p className="approval-label small">Run · your request</p>
            <p>
              <span className="mono">{runTitle(run)}</span>{" "}
              <Link to={`/runs/${run.id}`} className="small mono nowrap" title={run.id}>
                {shortRun(run.id)}
              </Link>{" "}
              <span className="small muted">
                · asked <Ago at={run.createdAt} />
              </span>
            </p>
            <p className="small muted">Waiting for someone else to approve it.</p>
          </section>
        ))}
      {showMine &&
        rolloutsYours.map((rollout) => (
          <section key={rollout.id} className="card note approval" aria-label={`Rollout ${rollout.id}`}>
            <p className="approval-label small">Rollout · your request</p>
            <p>
              <span className="mono">{rollout.id}</span> <span className="small muted">rollout · started <Ago at={rollout.createdAt} /></span>
            </p>
            <p className="small muted">Waiting for someone else to approve it.</p>
          </section>
        ))}
      {showMine &&
        workflowsYours.map((run) => (
          <section key={run.id} className="card note approval" aria-label={`Workflow run ${run.id}`}>
            <p className="approval-label small">Workflow · your request</p>
            <p>
              <strong>{visible(run.workflowName)}</strong>{" "}
              <span className="small muted">
                <span className="mono" title={run.id}>{run.id.slice(0, 8)}</span> · started <Ago at={run.createdAt} />
              </span>
            </p>
            <p className="small muted">Waiting for someone else to approve it.</p>
          </section>
        ))}
      {showMine &&
        enforcementYours.map((assignment) => (
          <section key={assignment.id} className="card note approval" aria-label={`Enforcement of ${assignment.name}`}>
            <p className="approval-label small">Enforcement · your request</p>
            <p>
              <span className="mono">{visible(assignment.name)}</span> <span className="small muted">enforcement</span>
            </p>
            <p className="small muted">Waiting for someone else to approve it.</p>
          </section>
        ))}
      {!showMine && runsForYou.map((run, i) => (
        <Fragment key={run.id}>
        {run.requested && runsForYou[i - 1]?.createdBy?.userId !== run.createdBy?.userId && <Requests runs={runsForYou.filter((r) => r.requested && r.createdBy?.userId === run.createdBy?.userId)} />}
        <section className="card needs note approval" aria-label={`Run ${run.id}`}>
          <p className="approval-label small">Run · waiting for you</p>
          <p>
            <span className="mono">{runTitle(run)}</span>{" "}
            <Link to={`/runs/${run.id}`} className="small mono nowrap" title={run.id}>
              {shortRun(run.id)}
            </Link>{" "}
            <span className="small muted">
              · asked <Ago at={run.createdAt} />
            </span>
          </p>
          <Held id={run.id} decision={decision} />
          <p className="small">
            <Link to={`/runs/${run.id}`}>View details</Link>
          </p>
        </section>
        </Fragment>
      ))}
      {!showMine && rolloutsForYou.map((rollout) => (
        <section key={rollout.id} className="card needs note approval" aria-label={`Rollout ${rollout.id}`}>
          <p className="approval-label small">Rollout · waiting for you</p>
          <p>
            <span className="mono">{rollout.id}</span> <span className="small muted">rollout · started <Ago at={rollout.createdAt} /></span>
          </p>
          <HeldRollout id={rollout.id} decision={rolloutDecision} />
        </section>
      ))}
      {!showMine && workflowsForYou.map((run) => (
        <section key={run.id} className="card needs note approval" aria-label={`Workflow run ${run.id}`}>
          <p className="approval-label small">Workflow · waiting for you</p>
          <p>
            <strong>{visible(run.workflowName)}</strong>{" "}
            <span className="small muted">
              <span className="mono" title={run.id}>{run.id.slice(0, 8)}</span> · started <Ago at={run.createdAt} />
            </span>
          </p>
          <HeldWorkflow id={run.id} decision={workflowDecision} />
        </section>
      ))}
      {!showMine && enforcementForYou.map((assignment) => (
        <section key={assignment.id} className="card needs note approval" aria-label={`Enforcement of ${assignment.name}`}>
          <p className="approval-label small">Enforcement · waiting for you</p>
          <p>
            <span className="mono">{visible(assignment.name)}</span> <span className="small muted">enforcement</span>
          </p>
          <EnforcementApproval assignment={assignment} decision={enforcementDecision} />
        </section>
      ))}
    </div>
  );
}

/** Many requests of one person are seen as such, and still decided one by one. */
function Requests({ runs }: { runs: OperationSummary[] }) {
  if (runs.length < 2) return null;
  const name = runs[0].createdByName;
  return (
    <p className="small muted">
      {runs.length} requests of {name ? <strong className="ink">{visible(name)}</strong> : "one person"}, who may not run them alone. You decide each one by itself.
    </p>
  );
}

function Held({ id, decision }: { id: string; decision: ReturnType<typeof useDecision> }) {
  // Whoever asked may lose the right to run it while it waits.
  const query = useQuery({ queryKey: ["run", id], queryFn: () => api.run(id), refetchInterval: 10_000 });
  if (query.data) return <Approval operation={query.data} decision={decision} />;
  if (query.error) return <Failure title="Couldn't load this run" error={query.error} onRetry={() => void query.refetch()} />;
  return <Spinner size="sm" label="Loading run…" />;
}

function HeldRollout({ id, decision }: { id: string; decision: RolloutDecision }) {
  const query = useQuery({ queryKey: ["rollout", id], queryFn: () => api.rollout(id), refetchInterval: 10_000 });
  if (query.data) return <RolloutApproval rollout={query.data} decision={decision} />;
  if (query.error) return <Failure title="Couldn't load this rollout" error={query.error} onRetry={() => void query.refetch()} />;
  return <Spinner size="sm" label="Loading rollout…" />;
}

function HeldWorkflow({ id, decision }: { id: string; decision: WorkflowDecision }) {
  const query = useQuery({ queryKey: ["workflow-run", id], queryFn: () => api.workflowRun(id) });
  if (query.data) return <WorkflowApproval run={query.data} decision={decision} />;
  if (query.error) return <Failure title="Couldn't load this run" error={query.error} onRetry={() => void query.refetch()} />;
  return <Spinner size="sm" label="Loading run…" />;
}
