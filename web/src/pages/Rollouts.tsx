import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { api, type RolloutSummary } from "../api";
import { rolloutLook } from "../config/format";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";
import { useWho } from "../people";

type Filter = "all" | "running" | "needs" | "finished";
const matches = (r: RolloutSummary, f: Filter) =>
  f === "all" ||
  (f === "running" && r.state === "running") ||
  (f === "needs" && (r.state === "pending_approval" || r.state === "paused")) ||
  (f === "finished" && (r.state === "completed" || r.state === "aborted"));

// Applies in batches. Starting, pausing and deciding are done in the CLI or on Approvals.
export function Rollouts() {
  const [cursors, setCursors] = useState<string[]>([""]);
  const [filter, setFilter] = useState<Filter>("all");
  // Nothing to filter yet. The first page of the list reads the same answer.
  const start = useQuery({ queryKey: ["config-rollouts", ""], queryFn: () => api.rollouts("") });
  const nothing = start.data !== undefined && (start.data.items ?? []).length === 0;
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Rollouts</h1>
          <p className="small muted">Applies done in batches, with a health check between them. A canary goes first.</p>
        </div>
      </header>
      <CopyCommand label="Start one from a plan:" command="machinarchy assignments apply PLAN-ID --batch-size 10 --canary-size 1" />
      {!nothing && (
        <div className="chips">
          {(["all", "running", "needs", "finished"] as Filter[]).map((f) => (
            <button key={f} type="button" className={f === filter ? "chip on" : "chip"} aria-pressed={f === filter} onClick={() => setFilter(f)}>
              {f === "all" ? "All" : f === "running" ? "Running" : f === "needs" ? "Needs you" : "Finished"}
            </button>
          ))}
        </div>
      )}
      {cursors.map((cursor, i) => (
        <Chunk key={cursor} cursor={cursor} filter={filter} first={i === 0} last={i === cursors.length - 1} onOlder={(n) => setCursors((c) => [...c, n])} />
      ))}
    </div>
  );
}

function Chunk({ cursor, filter, first, last, onOlder }: { cursor: string; filter: Filter; first: boolean; last: boolean; onOlder: (c: string) => void }) {
  const page = useQuery({ queryKey: ["config-rollouts", cursor], queryFn: () => api.rollouts(cursor) });
  const names = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const who = useWho();
  const byId = new Map((names.data ?? []).map((a) => [a.id, a.name]));
  const items = (page.data?.items ?? []).filter((r) => matches(r, filter));
  return (
    <>
      {page.error && <Failure title="Couldn't load rollouts" error={page.error} onRetry={() => void page.refetch()} />}
      {page.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[62, 48, 70]} />
          </div>
        </Skeleton>
      )}
      {first && page.data && (page.data.items ?? []).length === 0 && (
        <EmptyState title="No rollouts yet">
          <p>A rollout applies a plan to its hosts in batches. Start one in the CLI.</p>
        </EmptyState>
      )}
      {items.length > 0 && (
        <Table label="Rollouts">
          <thead>
            <tr className="label">
              <th>Rollout</th>
              <th>Hosts</th>
              <th>State</th>
              <th>Who</th>
              <th>Started</th>
            </tr>
          </thead>
          <tbody>
            {items.map((r) => {
              const look = rolloutLook(r.state, r.releasedBatch);
              return (
                <tr key={r.id} className={look.lamp === "attention" ? "needs" : undefined}>
                  <td>
                    <Link className="host-name" to={`/rollouts/${encodeURIComponent(r.id)}`} title={r.id}>
                      {(r.assignmentId && byId.get(r.assignmentId)) ?? "A rollout"} <span className="run-id small mono muted">{r.id.slice(0, 8)}</span>
                    </Link>
                  </td>
                  <td className="small">{r.hosts ?? ""}</td>
                  <td>
                    <Lamp state={look.lamp} label={look.label} />
                    {!!r.totalFailures && !r.reason && <div className="small muted">{r.totalFailures} failed</div>}
                    {r.reason && <div className="small muted">{r.reason}</div>}
                  </td>
                  <td className="small">{who(r.actor, true)}</td>
                  <td className="small"><Ago at={r.createdAt} /></td>
                </tr>
              );
            })}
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
