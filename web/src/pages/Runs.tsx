import { useInfiniteQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { api, type OperationSummary } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { Voice } from "../quiet";
import { hostCounts, runActive, runLook, shortRun, taskName } from "../run/states";
import { ago } from "../status";

const views: Record<string, { name: string; keep: (state: string) => boolean }> = {
  all: { name: "All", keep: () => true },
  running: { name: "Running", keep: (s) => s === "Running" || s === "CancelRequested" },
  waiting: { name: "Waiting", keep: (s) => s === "PendingApproval" },
  failed: { name: "Failed", keep: (s) => ["Failed", "PartiallySucceeded", "TimedOut", "Interrupted"].includes(s) },
};

export function Runs() {
  const { openRun } = useShell();
  const [view, setView] = useState("all");
  const query = useInfiniteQuery({
    queryKey: ["runs"],
    queryFn: ({ pageParam }) => api.runs(pageParam),
    initialPageParam: "",
    getNextPageParam: (page) => page.nextCursor || undefined,
    // There is no stream of the list: read it often while something runs.
    refetchInterval: (q) =>
      q.state.data?.pages.some((p) => p.items?.some((run) => runActive(run.state))) ? 3_000 : 15_000,
  });
  const runs: OperationSummary[] = query.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  const shown = runs.filter((r) => views[view].keep(r.state));

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Runs</h1>
          <p className="small muted">Every command Machinarchy ran or will run, newest first.</p>
          {query.isPending && <Spinner size="sm" label="Loading runs…" />}
        </div>
        <button type="button" className="btn" onClick={() => openRun([])}>
          Run on hosts
        </button>
      </header>
      {runs.length > 0 && (
        <div className="chips">
          {Object.entries(views).map(([key, item]) => (
            <button key={key} type="button" className={key === view ? "chip on" : "chip"} aria-pressed={key === view} onClick={() => setView(key)}>
              {item.name} <span className="count">{runs.filter((r) => item.keep(r.state)).length}</span>
            </button>
          ))}
        </div>
      )}
      {query.error && <Failure title="Couldn't load runs" error={query.error} onRetry={() => void query.refetch()} />}
      {query.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[62, 48, 70, 54]} />
          </div>
        </Skeleton>
      )}
      {query.data && runs.length === 0 && (
        <EmptyState title="No runs yet">
          <Voice>A quiet order. For now.</Voice>
          <p>Nothing has run yet. Press Run to start a program on your hosts.</p>
        </EmptyState>
      )}
      {runs.length > 0 && shown.length === 0 && <p className="muted">No {views[view].name.toLowerCase()} runs among the ones loaded.</p>}
      {shown.length > 0 && (
        <table className="card table" aria-label="Runs">
          <thead>
            <tr className="label">
              <th>Run</th>
              <th>Result</th>
              <th>Hosts</th>
              <th>Started</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((run) => {
              const state = runLook(run.state);
              return (
                <tr key={run.id} className={run.state === "PendingApproval" ? "needs" : undefined}>
                  <td>
                    {taskName(run.task)}
                    <div>
                      <Link className="run-id small mono" to={`/runs/${run.id}`} title={run.id}>
                        {shortRun(run.id)}
                      </Link>
                    </div>
                  </td>
                  <td>
                    <Lamp state={state.lamp} label={state.label} />
                  </td>
                  <td className="small">{hostCounts(run.targets)}</td>
                  <td className="small muted">{ago(run.createdAt)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
      {query.hasNextPage && (
        <div className="chips">
          <button type="button" className="btn btn-sm" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
            Show older runs
          </button>
        </div>
      )}
    </div>
  );
}
