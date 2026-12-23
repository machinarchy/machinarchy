import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api, type Workflow } from "../api";
import { quote } from "../config/format";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";

export function Workflows() {
  const { name } = useParams();
  const list = useQuery({ queryKey: ["workflows"], queryFn: api.workflows });
  const workflows = list.data ?? [];
  const selected = workflows.find((w) => w.name === name) ?? (name ? undefined : workflows[0]);
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Workflows</h1>
          <p className="small muted">Staged runs in batches, with approvals and health checks between steps.</p>
        </div>
      </header>
      <p className="small muted">This page reads workflows and their runs; starting and deciding are done in the CLI or on Approvals.</p>
      <p className="cli mono">machinarchy workflows</p>
      {list.error && <Failure title="Couldn't load workflows" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && workflows.length === 0 && (
        <EmptyState title="No workflows yet">
          <p>A workflow lists stages of steps. Create one in the CLI, then read it here.</p>
        </EmptyState>
      )}
      {name && list.data && !selected && <p className="muted">No workflow is named {name}.</p>}
      {selected && (
        <div className="config-split">
          <nav aria-label="Workflows" className="config-list">
            {workflows.map((w) => (
              <Link key={w.id} to={`/workflows/${encodeURIComponent(w.name)}`} className={w.id === selected.id ? "card config-pick on" : "card config-pick"}>
                <span className="host-name">{w.name}</span>
                <span className="small muted mono">v{w.latestVersion}</span>
              </Link>
            ))}
          </nav>
          <Detail key={selected.id} workflow={selected} />
        </div>
      )}
    </div>
  );
}

function Detail({ workflow }: { workflow: Workflow }) {
  const version = useQuery({ queryKey: ["workflow-version", workflow.id, workflow.latestVersion], queryFn: () => api.workflowVersion(workflow.id, workflow.latestVersion) });
  const runs = useQuery({ queryKey: ["workflow-runs", workflow.id], queryFn: () => api.workflowRuns(workflow.id) });
  const stages = version.data?.document?.stages ?? [];
  return (
    <section aria-label={workflow.name} className="config-detail">
      <h2 className="title">
        {workflow.name} <span className="small muted mono">v{workflow.latestVersion}</span>
      </h2>
      <p className="cli mono">machinarchy workflows show {quote(workflow.name)}</p>
      {version.error && <Failure title="Couldn't load the version" error={version.error} onRetry={() => void version.refetch()} />}
      <ol className="card revision-list" aria-label="Stages">
        {stages.map((stage, i) => (
          <li key={i} className="stage">
            <span className="label">
              Stage {i + 1}
              {stage.parallel ? " · parallel" : ""}
            </span>
            <ul>
              {stage.steps.map((step) => (
                <li key={step.id} className="small">
                  <span className="mono">{step.id}</span> <span className="muted">{step.kind}</span>
                </li>
              ))}
            </ul>
          </li>
        ))}
      </ol>
      <h3 className="label">Runs</h3>
      <p className="cli mono">machinarchy workflows runs {quote(workflow.name)}</p>
      {runs.error && <Failure title="Couldn't load runs" error={runs.error} onRetry={() => void runs.refetch()} />}
      {runs.data && runs.data.length === 0 && <p className="small muted">No runs yet.</p>}
      {runs.data && runs.data.length > 0 && (
        <table className="card table" aria-label="Workflow runs">
          <thead>
            <tr className="label">
              <th>Run</th>
              <th>Version</th>
              <th>State</th>
              <th>Hosts</th>
              <th>Started</th>
            </tr>
          </thead>
          <tbody>
            {runs.data.map((r) => (
              <tr key={r.id}>
                <td className="mono small">{r.id}</td>
                <td className="small">v{r.workflowVersion}</td>
                <td className="small">
                  {r.state}
                  {r.totalFailures > 0 && <span className="muted"> · {r.totalFailures} failed</span>}
                  {r.reason && <div className="muted">{r.reason}</div>}
                </td>
                <td className="small">{r.hosts}</td>
                <td className="small"><Ago at={r.createdAt} /></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
