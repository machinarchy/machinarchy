import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api, type Workflow, type WorkflowStep } from "../api";
import { quote, rolloutLook } from "../config/format";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";

// What a step does, in words. A reader's document has no arguments.
function stepWords(step: WorkflowStep): string {
  switch (step.kind) {
    case "run":
      return "runs a program";
    case "capability":
      return "runs an agent task";
    case "apply":
      return "applies a configuration";
    case "health_check":
      return "checks the hosts";
    case "approval":
      return "waits for a second person";
  }
  return step.kind;
}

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
          <p className="small muted">Several steps in a row, a few hosts at a time, with a pause for a yes or a health check between them.</p>
        </div>
      </header>
      {selected && <CopyCommand label="Start it:" command={`machinarchy workflows start ${quote(selected.name)} --on TAG --batch-size 1`} />}
      {list.error && <Failure title="Couldn't load workflows" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && workflows.length === 0 && (
        <EmptyState title="No workflows yet" pose="list">
          <p>A workflow does a longer job in order, for example: take a host out, restart it, check it, put it back. Then the next host.</p>
          <CopyCommand command="machinarchy workflows create NAME --file FILE" />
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

const lampOf = (state: string) => {
  const { lamp, label } = rolloutLook(state);
  return { state: lamp, label };
};

function Detail({ workflow }: { workflow: Workflow }) {
  const version = useQuery({ queryKey: ["workflow-version", workflow.id, workflow.latestVersion], queryFn: () => api.workflowVersion(workflow.id, workflow.latestVersion) });
  const runs = useQuery({ queryKey: ["workflow-runs", workflow.id], queryFn: () => api.workflowRuns(workflow.id) });
  const stages = version.data?.document?.stages ?? [];
  return (
    <section aria-label={workflow.name} className="config-detail">
      <h2 className="title">
        {workflow.name} <span className="small muted mono">v{workflow.latestVersion}</span>
      </h2>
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
                  <strong>{step.id}</strong> <span className="muted">{stepWords(step)}</span>{" "}
                  {step.argv && <span className="mono">{step.argv.map(quote).join(" ")}</span>}
                  {step.assignment && <span className="mono">{step.assignment}</span>}
                </li>
              ))}
            </ul>
          </li>
        ))}
      </ol>
      <h3 className="label">Runs</h3>
      {runs.error && <Failure title="Couldn't load runs" error={runs.error} onRetry={() => void runs.refetch()} />}
      {runs.data && runs.data.length === 0 && <p className="small muted">No runs yet.</p>}
      {runs.data && runs.data.length > 0 && (
        <Table label="Workflow runs">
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
                <td className="mono small" title={r.id}>
                  {r.id.slice(0, 8)}
                </td>
                <td className="small">v{r.workflowVersion}</td>
                <td className="small">
                  <Lamp {...(r.state === "pending_approval" ? { state: "attention" as const, label: "Waiting for approval" } : lampOf(r.state))} />
                  {r.totalFailures > 0 && <span className="muted"> · {r.totalFailures} failed</span>}
                  {r.reason && <div className="muted">{r.reason}</div>}
                </td>
                <td className="small">{r.hosts}</td>
                <td className="small"><Ago at={r.createdAt} /></td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </section>
  );
}
