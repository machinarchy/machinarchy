import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { api, type ConfigPlanSummary } from "../api";
import { whoIs } from "../config/format";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";

type Filter = "all" | "applied" | "not";

// Plans, newest first. A list knows only whether a plan was applied; the apply itself is read on the plan.
export function Plans() {
  const [cursors, setCursors] = useState<string[]>([""]);
  const [filter, setFilter] = useState<Filter>("all");
  const assignments = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const names = new Map((assignments.data ?? []).map((a) => [a.id, a.name]));
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Plans and applies</h1>
          <p className="small muted">A plan says what would change; an apply is a plan that ran. Newest first.</p>
        </div>
      </header>
      <p className="small muted">This page reads plans; making one and applying it are done in the CLI.</p>
      <p className="cli mono">machinarchy assignments plan NAME</p>
      <div className="chips">
        {(["all", "applied", "not"] as Filter[]).map((f) => (
          <button key={f} type="button" className={f === filter ? "chip on" : "chip"} aria-pressed={f === filter} onClick={() => setFilter(f)}>
            {f === "all" ? "All" : f === "applied" ? "Applied" : "Not applied"}
          </button>
        ))}
      </div>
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
        <EmptyState title="No plans yet">
          <p>A plan observes the hosts of an assignment and says what an apply would change. Make one in the CLI.</p>
        </EmptyState>
      )}
      {items.length > 0 && (
        <table className="card table" aria-label="Plans">
          <thead>
            <tr className="label">
              <th>ID</th>
              <th>What</th>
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
        </table>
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
  return (
    <tr>
      <td>
        <Link className="host-name mono" to={`/plans/${encodeURIComponent(p.id)}`}>
          {p.id}
        </Link>
      </td>
      <td className="small">
        {assignment ?? p.assignmentId} r{p.revision}
      </td>
      <td>{p.applied ? <Lamp state="ok" label="Applied" /> : <Lamp state="idle" label="Not applied" />}</td>
      <td className="small">{whoIs(p.createdBy)}</td>
      <td className="small"><Ago at={p.createdAt} /></td>
      <td className="small">{p.hosts}</td>
    </tr>
  );
}
