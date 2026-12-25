import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import { api, ApiError, type Capacity } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Explained } from "../components/Explained";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { EnvironmentName } from "../components/Where";
import { rememberHost } from "../recent";
import { quote } from "../run/shared";
import { conditionText, explain, hostProblem, hostState, keyPending, via } from "../status";
import { Ago } from "../components/Ago";

const gib = (bytes: number) => `${(bytes / 1024 ** 3).toFixed(1)} GiB`;
const used = (c?: Capacity) => (c && c.totalBytes ? `${Math.round((1 - c.availableBytes / c.totalBytes) * 100)}% of ${gib(c.totalBytes)}` : undefined);

export function HostDetail() {
  const { id = "" } = useParams();
  const { hosts, me, environments, openRun, openTrust } = useShell();
  const query = useQuery({ queryKey: ["host", id], queryFn: () => api.host(id) });
  const queries = useQueryClient();
  const check = useMutation({
    mutationFn: () => api.checkHost(id),
    onSettled: () => {
      void queries.invalidateQueries({ queryKey: ["host", id] });
      void queries.invalidateQueries({ queryKey: ["hosts"] });
    },
  });

  // Only a host that was read counts as opened.
  const opened = query.data?.metadata.id;
  useEffect(() => {
    if (opened) rememberHost(opened);
  }, [opened]);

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
  const problem = hostProblem(host);
  const facts = host.facts;
  const tiles: [string, ReactNode][] = [
    ["System", facts ? [facts.osName ?? facts.osPlatform, facts.osVersion].filter(Boolean).join(" ") : undefined],
    ["Kernel", facts?.kernel],
    ["CPU", facts ? `${facts.logicalCpus} cores · ${facts.architecture}` : undefined],
    ["Memory", facts?.memory ? gib(facts.memory.totalBytes) : undefined],
    ["Disk /", used(facts?.rootFs)],
    ["Address", host.spec.accessTarget?.endpoint],
    ["Reached", via(host) === "Agent" ? `Agent · ${state.label}` : `SSH · ${state.label}`],
    ["Last seen", <Ago key="seen" at={host.status.lastObservedAt} />],
  ];
  const labels = Object.entries(host.metadata.labels ?? {});
  const at = environments.length > 1 ? environments.find((e) => e.id === host.metadata.environmentId) : undefined;
  const ready = state.lamp === "ok";

  return (
    <div className="page">
      <Link to="/hosts" className="small">
        Hosts
      </Link>
      <header className="page-head">
        <div>
          <h1 className="title mono">
            {host.metadata.name} <span className="tag">{via(host)}</span>
          </h1>
          <Lamp state={state.lamp} label={state.label} />
          {at && (
            <span className="small muted">
              {" "}
              · in <EnvironmentName environment={at} />
            </span>
          )}
        </div>
        <div className="head-actions">
          <button type="button" className="btn" disabled={check.isPending} onClick={() => check.mutate()}>
            Check now
          </button>
          {/* The main button only where a run can work. */}
          <button type="button" className={ready ? "btn btn-primary" : "btn"} onClick={() => openRun([host.metadata.id])}>
            Run on this host
          </button>
        </div>
      </header>
      {labels.length > 0 && (
        <ul className="label-chips" aria-label="Labels">
          {labels.map(([k, v]) => (
            <li key={k} className="mono small">
              {k}={v}
            </li>
          ))}
        </ul>
      )}
      {query.error && <Failure title="Couldn't refresh this host" error={query.error} onRetry={() => void query.refetch()} />}
      {keyPending(host) ? (
        <div className="card needs note">
          <p>This host sent its SSH key for the first time. Compare it once before Machinarchy talks to it.</p>
          {me.role === "owner" ? (
            <button type="button" className="btn btn-sm" onClick={() => openTrust(host.metadata.id)}>
              Check the key
            </button>
          ) : (
            <p className="small muted">An owner checks host keys.</p>
          )}
        </div>
      ) : (
        state.needsYou && (
          <div className="card needs note">
            {problem?.explanation ? (
              <Explained explanation={problem.explanation} message={problem.reason === "TargetNotAllowed" ? problem.message : undefined} />
            ) : (
              <p>{problem && explain(problem)}</p>
            )}
          </div>
        )
      )}
      <dl className="tiles">
        {tiles
          .filter(([, value]) => facts || value)
          .map(([name, value]) => (
            <div key={name} className="card tile">
              <dt className="muted small">{name}</dt>
              <dd className="mono small">{value || "—"}</dd>
            </div>
          ))}
      </dl>
      {!facts && ready && (
        <section className="card note" aria-label="Details not read yet">
          <p className="small">System, processor, memory and disk are not known yet. Reading them changes nothing on the machine.</p>
          <CopyCommand command={`machinarchy run --do system.facts --on ${quote(host.metadata.name)}`} />
        </section>
      )}
      <section className="card">
        <h2 className="section-title">Conditions</h2>
        <ul className="conditions">
          {(host.status.conditions ?? []).map((c) => (
            <li key={c.type}>
              <strong>{c.type}</strong> <span className="mono small">{c.status}</span>
              <span className="muted small">
                {conditionText(c)}
              </span>
              {c !== problem && !keyPending(host) && c.explanation && <Explained explanation={c.explanation} />}
            </li>
          ))}
        </ul>
      </section>
      <InTerminal commands={[`machinarchy hosts show ${quote(host.metadata.name)}`]} />
    </div>
  );
}
