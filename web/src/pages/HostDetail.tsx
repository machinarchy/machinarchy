import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api, ApiError, type Capacity } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { ago, hostState, labelText } from "../status";

const gib = (bytes: number) => `${(bytes / 1024 ** 3).toFixed(1)} GiB`;
const capacity = (c?: Capacity) => (c ? `${gib(c.availableBytes)} free of ${gib(c.totalBytes)}` : undefined);

export function HostDetail() {
  const { id = "" } = useParams();
  const { hosts, openRun } = useShell();
  const query = useQuery({ queryKey: ["host", id], queryFn: () => api.host(id) });

  // The list may already know the name, so it shows at once.
  const known = hosts.find((h) => h.metadata.id === id)?.metadata.name;

  const missing = query.error instanceof ApiError && query.error.status === 404;
  // A refetch that fails keeps what was loaded; a host that is gone does not.
  if (!query.data || missing) {
    return (
      <div className="page">
        <Link to="/hosts" className="small">
          Hosts
        </Link>
        {known && <h1 className="title mono">{known}</h1>}
        {query.isPending ? (
          <>
            <Spinner size="sm" label="Loading host…" />
            <Skeleton>
              <div className="card skel-block">
                <Lines widths={[22, 90, 84, 62, 76]} />
              </div>
            </Skeleton>
          </>
        ) : missing ? (
          <p>There is no host with this ID.</p>
        ) : (
          query.error && <Failure title="Couldn't load this host" error={query.error} onRetry={() => void query.refetch()} />
        )}
      </div>
    );
  }
  const host = query.data;
  const state = hostState(host);
  const facts = host.facts;
  const rows: [string, string | undefined][] = [
    ["Address", host.spec.accessTarget?.endpoint],
    ["Labels", labelText(host)],
    ["System", facts ? [facts.osName ?? facts.osPlatform, facts.osVersion].filter(Boolean).join(" ") : undefined],
    ["Kernel", facts?.kernel],
    ["Architecture", facts?.architecture],
    ["CPUs", facts ? String(facts.logicalCpus) : undefined],
    ["Memory", capacity(facts?.memory)],
    ["Root disk", capacity(facts?.rootFs)],
    ["Facts collected", facts ? ago(facts.collectedAt) : undefined],
    ["Last seen", ago(host.status.lastObservedAt)],
  ];

  return (
    <div className="page">
      <Link to="/hosts" className="small">
        Hosts
      </Link>
      <header className="page-head">
        <div>
          <h1 className="title mono">{host.metadata.name}</h1>
          <Lamp state={state.lamp} label={state.label} />
        </div>
        <button type="button" className="btn btn-primary" onClick={() => openRun([host.metadata.id])}>
          Run on this host
        </button>
      </header>
      {query.error && <Failure title="Couldn't refresh this host" error={query.error} onRetry={() => void query.refetch()} />}
      {state.needsYou && (
        <p className="card needs note">
          This host is waiting for you. Run <code>machinarchy hosts trust {host.metadata.name}</code> if it is a key check.
        </p>
      )}
      <section className="card">
        <h2 className="section-title">About</h2>
        <dl className="facts">
          {rows.map(([name, value]) => (
            <div key={name}>
              <dt className="muted small">{name}</dt>
              <dd className="mono small">{value || "—"}</dd>
            </div>
          ))}
        </dl>
      </section>
      <section className="card">
        <h2 className="section-title">Conditions</h2>
        <ul className="conditions">
          {(host.status.conditions ?? []).map((c) => (
            <li key={c.type}>
              <strong>{c.type}</strong> <span className="mono small">{c.status}</span>
              <span className="muted small">
                {c.reason}
                {c.message ? `: ${c.message}` : ""}
              </span>
            </li>
          ))}
        </ul>
      </section>
      <p className="cli mono">machinarchy hosts show {host.metadata.name}</p>
    </div>
  );
}
