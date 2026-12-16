import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, type OperationSummary } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { Voice } from "../quiet";
import { hostCounts, runActive, runLook } from "../run/states";
import { ago } from "../status";

export function Runs() {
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

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Runs</h1>
          {query.isPending && <Spinner size="sm" label="Loading runs…" />}
        </div>
      </header>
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
      {runs.length > 0 && (
        <table className="card table" aria-label="Runs">
          <thead>
            <tr className="label">
              <th>Run</th>
              <th>State</th>
              <th>Hosts</th>
              <th>Started</th>
            </tr>
          </thead>
          <tbody>
            {runs.map((run) => {
              const state = runLook(run.state);
              return (
                <tr key={run.id}>
                  <td>
                    <Link className="host-name mono" to={`/runs/${run.id}`}>
                      {run.id}
                    </Link>
                    <div className="small muted">{run.task}</div>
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
