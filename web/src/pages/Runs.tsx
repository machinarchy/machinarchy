import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router";
import { api, type OperationSummary, type RunFilter } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { usePhone } from "../phone";
import { Voice } from "../quiet";
import { hostCounts, runActive, runAsker, runHosts, runLook, runTitle, shortRun } from "../run/states";
import { visible } from "../visible";
import { Ago } from "../components/Ago";
import { SortField, SortHead, Table, useOrder, type OrderColumn } from "../components/Table";
import { AddHostButton } from "./AddHost";
import { Took } from "../components/Took";

const views: Record<string, { name: string; states: string[] }> = {
  all: { name: "All", states: [] },
  running: { name: "Running", states: ["Running", "CancelRequested"] },
  waiting: { name: "Waiting", states: ["PendingApproval"] },
  failed: { name: "Failed", states: ["Failed", "PartiallySucceeded", "TimedOut", "Interrupted"] },
};

// What waits for a yes, then what went wrong, then what runs.
const lamps = ["attention", "danger", "working"];
const lampRank = (lamp: string) => (lamps.includes(lamp) ? lamps.indexOf(lamp) : lamps.length);

const columnsFor = (me: number): Record<string, OrderColumn<OperationSummary>> => ({
  run: { value: runTitle, words: ["Run, A to Z", "Run, Z to A"] },
  result: { value: (run) => `${lampRank(runLook(run.state).lamp)} ${runLook(run.state).label}`, words: ["Result, problems first", "Result, problems last"] },
  hosts: { value: (run) => Object.values(run.targets ?? {}).reduce((sum, n) => sum + n, 0) || undefined, down: true, words: ["Hosts, fewest first", "Hosts, most first"] },
  asked: { value: (run) => runAsker(run, me), words: ["Asked by, A to Z", "Asked by, Z to A"] },
  started: { value: (run) => Date.parse(run.createdAt), down: true, words: ["Oldest first", "Newest first"] },
  took: { value: tookMs, down: true, words: ["Took, shortest first", "Took, longest first"] },
});

/** As long as Took shows: nothing for a run that never started. */
function tookMs({ startedAt, finishedAt, state }: OperationSummary): number | undefined {
  if (!startedAt || (!finishedAt && state !== "Running" && state !== "CancelRequested")) return undefined;
  return (finishedAt ? Date.parse(finishedAt) : Date.now()) - Date.parse(startedAt);
}

/** The start of a day typed in a date field, in the reader's time zone, or `later` days after it. */
function dayStart(value: string, later = 0): string | undefined {
  const [, year, month, day] = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value)?.map(Number) ?? [];
  return year ? new Date(year, month - 1, day + later).toISOString() : undefined;
}

function useRunList(filter: RunFilter, enabled = true) {
  const query = useInfiniteQuery({
    queryKey: ["runs", filter],
    queryFn: ({ pageParam }) => api.runs(pageParam, filter),
    initialPageParam: "",
    getNextPageParam: (page) => page.nextCursor || undefined,
    enabled,
    // There is no stream of the list: read it often while something runs.
    refetchInterval: (q) =>
      q.state.data?.pages.some((p) => p.items?.some((run) => runActive(run.state))) ? 3_000 : 15_000,
  });
  const runs: OperationSummary[] = query.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  return { query, runs };
}

export function Runs() {
  const { openRun, hosts, hostsLoaded, me } = useShell();
  const phone = usePhone();
  const [params, setParams] = useSearchParams();
  const view = Object.hasOwn(views, params.get("view") ?? "") ? params.get("view")! : "all";
  const host = params.get("host") ?? "";
  const from = params.get("from") ?? "";
  const to = params.get("to") ?? "";
  const scope: RunFilter = { host: host || undefined, createdAfter: dayStart(from), createdBefore: dayStart(to, 1) };
  const narrowed = !!(scope.host || scope.createdAfter || scope.createdBefore);
  // The chips count the runs of the chosen host and days. A chip's own list is
  // asked from the server, which looks through every run, not the loaded ones.
  const all = useRunList(scope);
  const some = useRunList({ ...scope, states: views[view].states }, view !== "all");
  const { query, runs } = view === "all" ? all : some;
  const order = useOrder(columnsFor(me.id), "-started");
  const shown = order.sort(runs);

  const set = (name: string, value: string) =>
    setParams((before) => {
      const after = new URLSearchParams(before);
      if (value) after.set(name, value);
      else after.delete(name);
      return after;
    });
  const count = (key: string) => {
    if (key !== "all" && key === view && some.query.data) return `${shown.length}${query.hasNextPage ? "+" : ""}`;
    const loaded = all.runs.filter((r) => key === "all" || views[key].states.includes(r.state)).length;
    return `${loaded}${all.query.hasNextPage ? "+" : ""}`;
  };
  const filtered = narrowed || view !== "all";
  const filters = (
    <div className="chips run-filters">
      <label className="small muted">
        Host{" "}
        <select className="field" value={host} onChange={(e) => set("host", e.target.value)}>
          <option value="">Any host</option>
          {hosts.map((h) => (
            <option key={h.metadata.id} value={h.metadata.id}>
              {visible(h.metadata.name)}
            </option>
          ))}
          {host && !hosts.some((h) => h.metadata.id === host) && <option value={host}>A host not in this list</option>}
        </select>
      </label>
      <label className="small muted">
        From <input type="date" className="field" value={from} max={to || undefined} onChange={(e) => set("from", e.target.value)} />
      </label>
      <label className="small muted">
        To <input type="date" className="field" value={to} min={from || undefined} onChange={(e) => set("to", e.target.value)} />
      </label>
      {filtered && (
        <button type="button" className="btn btn-ghost btn-sm" onClick={order.clearFilters}>
          Clear filters
        </button>
      )}
    </div>
  );

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Runs</h1>
          <p className="small muted">Every command Machinarchy ran or will run{order.changed ? "." : ", newest first."}</p>
          {query.isPending && <Spinner size="sm" label="Loading runs…" />}
        </div>
        <button type="button" className="btn wide-only" onClick={() => openRun([])}>
          Run on hosts
        </button>
      </header>
      {(all.runs.length > 0 || filtered) && (
        <>
          <div className="chips">
            {Object.entries(views).map(([key, item]) => (
              <button
                key={key}
                type="button"
                className={key === view ? "chip on" : "chip"}
                aria-pressed={key === view}
                onClick={() => set("view", key === "all" ? "" : key)}
              >
                {item.name} <span className="count">{count(key)}</span>
              </button>
            ))}
          </div>
          {phone ? (
            <details className="more-options" open={narrowed || undefined}>
              <summary>Host and days</summary>
              {filters}
            </details>
          ) : (
            filters
          )}
        </>
      )}
      {query.error && <Failure title="Couldn't load runs" error={query.error} onRetry={() => void query.refetch()} />}
      {query.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[62, 48, 70, 54]} />
          </div>
        </Skeleton>
      )}
      {query.data && shown.length === 0 && !filtered && (
        <EmptyState title="No runs yet" pose="wave">
          <Voice>A quiet order. For now.</Voice>
          <p>Here you will see every command, who asked for it, who said yes and what each host answered.</p>
          <div className="chips">
            {hostsLoaded && hosts.length === 0 ? (
              <AddHostButton primary />
            ) : (
              <button type="button" className="btn btn-primary" onClick={() => openRun([], { argv: ["uptime"] })}>
                Run uptime
              </button>
            )}
          </div>
        </EmptyState>
      )}
      {query.data && shown.length === 0 && filtered && <p className="muted">No run matches these filters.</p>}
      {phone && shown.length > 0 && <SortField order={order} start="Newest first" />}
      {shown.length > 0 && order.changed && (query.hasNextPage || !phone) && (
        <div className="chips">
          {query.hasNextPage && (
            <span className="small muted">
              Only the newest {shown.length} are loaded and sorted. Older runs are not in this order yet.
            </span>
          )}
          {!phone && (
            <>
              <span className="grow" />
              <button type="button" className="link small" onClick={order.reset}>
                Newest first
              </button>
            </>
          )}
        </div>
      )}
      {shown.length > 0 && (
        <Table label="Runs" brief>
          <thead>
            <tr className="label">
              <SortHead order={order} by="run">Run</SortHead>
              <SortHead order={order} by="result">Result</SortHead>
              <SortHead order={order} by="hosts">Hosts</SortHead>
              <SortHead order={order} by="asked">Asked by</SortHead>
              <SortHead order={order} by="started">Started</SortHead>
              <SortHead order={order} by="took">Took</SortHead>
            </tr>
          </thead>
          <tbody>
            {shown.map((run) => {
              const state = runLook(run.state);
              return (
                <tr key={run.id} className={run.state === "PendingApproval" ? "needs" : undefined}>
                  <td>
                    {/* One link for the name and the ID. Only a command is set as code. */}
                    <Link className="run-link" to={`/runs/${run.id}`}>
                      <span className={run.title && !run.template ? "run-title mono" : "run-title"} title={run.title && visible(run.title)}>
                        {runTitle(run)}
                      </span>{" "}
                      <span className="run-id small mono muted" title={run.id}>
                        {shortRun(run.id)}
                      </span>
                    </Link>
                  </td>
                  <td>
                    <Lamp state={state.lamp} label={state.label} />
                  </td>
                  <td className="small">
                    {runHosts(run)}
                    <div className="muted">{hostCounts(run.targets)}</div>
                  </td>
                  <td className="small">{runAsker(run, me.id)}</td>
                  <td className="small muted"><Ago at={run.createdAt} /></td>
                  <td className="small muted wide-only">
                    <Took startedAt={run.startedAt} finishedAt={run.finishedAt} state={run.state} />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </Table>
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
