// Above the sidebar's foot: what runs now, the hosts opened last, and Rivet on
// a good day. It only shows; nothing is started or decided from here.
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api, type Host, type OperationSummary } from "../api";
import { useQuiet } from "../quiet";
import { useRecentHosts } from "../recent";
import { taskName } from "../run/states";
import { hostState, keyPending, type LampState } from "../status";
import { visible } from "../visible";
import { Rivet } from "./Rivet";

interface Props {
  /** The hosts this person can see; undefined until read, and after a failure. */
  hosts?: Host[];
  /** The host and approval lists were read whole, and none needs this person. */
  nothingWaits: boolean;
  /** A page of Settings is open: only what runs is shown there. */
  settings: boolean;
  closed: boolean;
}

export function SideExtras({ hosts, nothingWaits, settings, closed }: Props) {
  const running = useQuery({
    queryKey: ["runs", "running"],
    queryFn: api.runningRuns,
    // As often as the Runs page: there is no stream of the list.
    refetchInterval: (q) => (q.state.data?.length ? 3_000 : 15_000),
  });
  const runs = running.error ? [] : (running.data ?? []);
  const recent = useRecentHosts().flatMap((id) => hosts?.find((h) => h.metadata.id === id) ?? []);
  const calm = nothingWaits && !!hosts?.length && !!running.data && !running.error && runs.length === 0;

  return (
    <>
      {runs.length > 0 && (
        <div className="side-now">
          <RunningNow run={runs[0]} closed={closed} />
          {runs.length > 1 && !closed && (
            <Link to="/runs" className="side-more">
              and {runs.length - 1} more
            </Link>
          )}
        </div>
      )}
      {!settings && !closed && recent.length > 0 && <Recent hosts={recent} />}
      {!settings && !closed && calm && <Rest />}
    </>
  );
}

// The order of the bar's pieces, and what a state counts as.
const pieces: [kind: string, states: string[]][] = [
  ["done", ["Succeeded"]],
  ["danger", ["Failed", "TimedOut", "Interrupted", "Lost"]],
  ["idle", ["Cancelled"]],
  ["working", ["Running"]],
  ["pending", ["Pending"]],
];

function RunningNow({ run, closed }: { run: OperationSummary; closed: boolean }) {
  const counts = pieces.map(([kind, states]) => [kind, states.reduce((n, s) => n + (run.targets?.[s] ?? 0), 0)] as const);
  const of = (kind: string) => counts.find(([k]) => k === kind)![1];
  const total = counts.reduce((n, [, count]) => n + count, 0);
  const done = total - of("working") - of("pending");
  const kind = visible(taskName(run.task));
  const hosts = `${done} of ${total} ${total === 1 ? "host" : "hosts"} done`;
  const failed = of("danger") ? `, ${of("danger")} failed` : "";
  const label = `Running now: ${kind}, ${hosts}${failed}`;

  if (closed) {
    return (
      <Link to={`/runs/${run.id}`} className="side-now-card small-card" title={`Running now: ${kind}`} aria-label={label}>
        <Eyes lamp="working" />
        <span>
          {done}/{total}
        </span>
      </Link>
    );
  }
  // Up to 10 hosts a piece each; more fill one bar by their share.
  const share = total > 10;
  return (
    <Link to={`/runs/${run.id}`} className="side-now-card" aria-label={label}>
      <span className="side-now-head">
        <Eyes lamp="working" />
        <span className="side-grow">Running now</span>
        <Elapsed since={run.startedAt ?? run.createdAt} />
      </span>
      <span className="side-now-kind mono">{kind}</span>
      <span className={share ? "side-bar share" : "side-bar"} aria-hidden="true">
        {counts.flatMap(([state, count]) =>
          share
            ? count > 0 && <span key={state} className={state} style={{ flexGrow: count }} />
            : Array.from({ length: count }, (_, i) => <span key={`${state}${i}`} className={state} />),
        )}
      </span>
      <span>
        {hosts}
        {of("danger") > 0 && ` · ${of("danger")} failed`}
      </span>
    </Link>
  );
}

function Elapsed({ since }: { since: string }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, []);
  const seconds = Math.max(0, Math.floor((now - Date.parse(since)) / 1000));
  return <span>{seconds < 60 ? `${seconds} s` : seconds < 3600 ? `${Math.floor(seconds / 60)} min` : `${Math.floor(seconds / 3600)} h`}</span>;
}

// A few words for a narrow row; the host's page says the rest.
function say(host: Host): string {
  if (keyPending(host)) return "key check";
  const { label } = hostState(host);
  return label === "Host key changed" ? "key changed" : label.toLowerCase();
}

function Recent({ hosts }: { hosts: Host[] }) {
  return (
    <section className="side-recent" aria-label="Recently opened hosts">
      <span className="side-recent-head">Recently opened</span>
      {hosts.map((host) => (
        <Link key={host.metadata.id} to={`/hosts/${host.metadata.id}`} className="side-host">
          <Eyes lamp={hostState(host).lamp} />
          <span className="side-host-name mono">{visible(host.metadata.name)}</span>
          <span>{say(host)}</span>
        </Link>
      ))}
    </section>
  );
}

function Rest() {
  const [quiet] = useQuiet();
  if (quiet) return null;
  return (
    <div className="side-rest">
      <Rivet pose="rest" size={60} />
      <span>Nothing needs you.</span>
    </div>
  );
}

// The words beside the lamp say what its colour says.
function Eyes({ lamp }: { lamp: LampState }) {
  return (
    <span className={`lamp lamp-${lamp}`} aria-hidden="true">
      <span className="eyes">
        <span className="eye" />
        <span className="eye" />
      </span>
    </span>
  );
}
