import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { api, type RolloutSummary } from "../api";
import { rolloutLook, whoIs } from "../config/format";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";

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
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Rollouts</h1>
          <p className="small muted">Applies done in batches, with a health check between them. A canary goes first.</p>
        </div>
      </header>
      <p className="small muted">This page reads rollouts; waiting ones are decided on Approvals.</p>
      <p className="cli mono">machinarchy assignments apply PLAN --rollout-batch-size N --canary N</p>
      <div className="chips">
        {(["all", "running", "needs", "finished"] as Filter[]).map((f) => (
          <button key={f} type="button" className={f === filter ? "chip on" : "chip"} aria-pressed={f === filter} onClick={() => setFilter(f)}>
            {f === "all" ? "All" : f === "running" ? "Running" : f === "needs" ? "Needs you" : "Finished"}
          </button>
        ))}
      </div>
      {cursors.map((cursor, i) => (
        <Chunk key={cursor} cursor={cursor} filter={filter} first={i === 0} last={i === cursors.length - 1} onOlder={(n) => setCursors((c) => [...c, n])} />
      ))}
    </div>
  );
}

function Chunk({ cursor, filter, first, last, onOlder }: { cursor: string; filter: Filter; first: boolean; last: boolean; onOlder: (c: string) => void }) {
  const page = useQuery({ queryKey: ["config-rollouts", cursor], queryFn: () => api.rollouts(cursor) });
  const names = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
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
        <table className="card table" aria-label="Rollouts">
          <thead>
            <tr className="label">
              <th>ID</th>
              <th>What</th>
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
                <tr key={r.id}>
                  <td>
                    <Link className="host-name mono" to={`/rollouts/${encodeURIComponent(r.id)}`}>
                      {r.id}
                    </Link>
                  </td>
                  <td className="small">{(r.assignmentId && byId.get(r.assignmentId)) ?? r.assignmentId ?? ""}</td>
                  <td className="small">{r.hosts ?? ""}</td>
                  <td>
                    <Lamp state={look.lamp} label={look.label} />
                    {!!r.totalFailures && <div className="small muted">{r.totalFailures} failed</div>}
                    {r.reason && <div className="small muted">{r.reason}</div>}
                  </td>
                  <td className="small">{whoIs(r.actor)}</td>
                  <td className="small"><Ago at={r.createdAt} /></td>
                </tr>
              );
            })}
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
