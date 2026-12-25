import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { api, type ConfigPlanSummary } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";
import { useWho } from "../people";

type Filter = "all" | "applied" | "not";

// Plans, newest first. A list knows only whether a plan was applied; the apply itself is read on the plan.
export function Plans() {
  const [cursors, setCursors] = useState<string[]>([""]);
  const [filter, setFilter] = useState<Filter>("all");
  const assignments = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const names = new Map((assignments.data ?? []).map((a) => [a.id, a.name]));
  // Nothing to filter yet. The first page of the list reads the same answer.
  const start = useQuery({ queryKey: ["config-plans", ""], queryFn: () => api.configPlans("") });
  const nothing = start.data !== undefined && (start.data.items ?? []).length === 0;
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Plans and applies</h1>
          <p className="small muted">A plan says what would change; an apply is a plan that ran. Newest first.</p>
        </div>
      </header>
      <CopyCommand label="New plan:" command="machinarchy assignments plan NAME" />
      {!nothing && (
        <div className="chips">
          {(["all", "applied", "not"] as Filter[]).map((f) => (
            <button key={f} type="button" className={f === filter ? "chip on" : "chip"} aria-pressed={f === filter} onClick={() => setFilter(f)}>
              {f === "all" ? "All" : f === "applied" ? "Applied" : "Not applied"}
            </button>
          ))}
        </div>
      )}
      {cursors.map((cursor, i) => (
        <PlanPageOf
          key={cursor}
          cursor={cursor}
          filter={filter}
          names={names}
          first={i === 0}
          last={i === cursors.length - 1}
          onOlder={(next) => setCursors((c) => [...c, next])}
        />
      ))}
    </div>
  );
}

function PlanPageOf({
  cursor,
  filter,
  names,
  first,
  last,
  onOlder,
}: {
  cursor: string;
  filter: Filter;
  names: Map<string, string>;
  first: boolean;
  last: boolean;
  onOlder: (cursor: string) => void;
}) {
  const page = useQuery({ queryKey: ["config-plans", cursor], queryFn: () => api.configPlans(cursor) });
  const items = (page.data?.items ?? []).filter((p) => (filter === "all" ? true : filter === "applied" ? p.applied : !p.applied));
  return (
    <>
      {page.error && <Failure title="Couldn't load plans" error={page.error} onRetry={() => void page.refetch()} />}
      {page.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[62, 48, 70]} />
          </div>
        </Skeleton>
      )}
      {first && page.data && (page.data.items ?? []).length === 0 && (
        <EmptyState title="No plans yet" pose="look">
          <p>A plan looks at the hosts and says what would change, before anything does. Open an assignment and press Make a plan.</p>
        </EmptyState>
      )}
      {items.length > 0 && (
        <Table label="Plans" brief>
          <thead>
            <tr className="label">
              <th>Plan for</th>
              <th>State</th>
              <th>Who</th>
              <th>When</th>
              <th>Hosts</th>
            </tr>
          </thead>
          <tbody>
            {items.map((p) => (
              <Row key={p.id} plan={p} assignment={names.get(p.assignmentId)} />
            ))}
          </tbody>
        </Table>
      )}
      {last && page.data?.nextCursor && (
        <button type="button" className="btn btn-ghost btn-sm" onClick={() => onOlder(page.data!.nextCursor!)}>
          Older
        </button>
      )}
    </>
  );
}

function Row({ plan: p, assignment }: { plan: ConfigPlanSummary; assignment?: string }) {
  const who = useWho();
  return (
    <tr>
      <td>
        <Link className="run-link" to={`/plans/${encodeURIComponent(p.id)}`}>
          <span className="run-title">
            {assignment ?? p.assignmentId} r{p.revision}
          </span>{" "}
          <span className="run-id small mono muted" title={p.id}>
            {p.id.slice(0, 8)}
          </span>
        </Link>
      </td>
      <td>{p.applied ? <Lamp state="ok" label="Applied" /> : <Lamp state="idle" label="Not applied" />}</td>
      <td className="small">{who(p.createdBy, true)}</td>
      <td className="small"><Ago at={p.createdAt} /></td>
      <td className="small">
        {p.hosts} {p.hosts === 1 ? "host" : "hosts"}
      </td>
    </tr>
  );
}
