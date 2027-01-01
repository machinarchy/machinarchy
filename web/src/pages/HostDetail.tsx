import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link, useParams } from "react-router";
import { api, ApiError, type Environment, type FileEntry, type Host, type HostDrift, type HostFacts } from "../api";
import { Ago } from "../components/Ago";
import { CopyCommand } from "../components/CopyCommand";
import { CheckAnswer } from "../components/CheckSteps";
import { Explained, HostProblem } from "../components/Explained";
import { Failure } from "../components/Failure";
import { FromImport } from "../components/FromImport";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { EnvironmentName } from "../components/Where";
import { driftLook } from "../config/format";
import { fileLook, filePath, revisions } from "../files";
import { reasonWords } from "../reasons";
import { rememberHost } from "../recent";
import { protectedNames, quote, useCanRun, useConfirmation } from "../run/shared";
import { runActive, runLook, runTitle } from "../run/states";
import { gib, used } from "../size";
import { conditionText, hostProblem, hostState, keyPending, shortReason, via } from "../status";
import { visible } from "../visible";
import { privateFolder } from "../cli";
import { installCommand, knownCertificate } from "./AddHostSteps";
import { CollectDetails } from "./CollectDetails";
import { may } from "../may";

export function HostDetail() {
  const { id = "" } = useParams();
  const { hosts, me, environments, openRun, openTrust } = useShell();
  const query = useQuery({ queryKey: ["host", id], queryFn: () => api.host(id) });
  const drift = useQuery({ queryKey: ["host", id, "drift"], queryFn: () => api.hostDrift(id), retry: false });
  const files = useQuery({ queryKey: ["files", id], queryFn: () => api.files(id), retry: false });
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
        <nav aria-label="Breadcrumb" className="crumbs small muted">
          <Link to="/hosts">Hosts</Link>
        </nav>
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
  const { name } = host.metadata;
  const state = hostState(host);
  const problem = hostProblem(host);
  const labels = Object.entries(host.metadata.labels ?? {});
  const at = environments.length > 1 ? environments.find((e) => e.id === host.metadata.environmentId) : undefined;
  const ready = state.lamp === "ok";
  const drifted = (drift.data?.assignments ?? []).filter((a) => a.state === "drift");

  return (
    <div className="page">
      <nav aria-label="Breadcrumb" className="crumbs small muted">
        <Link to="/hosts">Hosts</Link> / <span className="mono">{name}</span>
      </nav>
      <header className="page-head">
        <div className="host-title">
          <h1 className="title mono">
            {name} <span className="tag">{via(host)}</span>
          </h1>
          <Lamp state={state.lamp} label={state.label} />
          {host.status.lastObservedAt && (
            <span className="small muted">
              checked <Ago at={host.status.lastObservedAt} />
            </span>
          )}
          {(at || labels.length > 0) && (
            <ul className="label-chips" aria-label="Environment and labels">
              {at && (
                <li className="small">
                  <EnvironmentName environment={at} />
                </li>
              )}
              {labels.map(([k, v]) => (
                <li key={k} className="mono small">
                  {k}={v}
                </li>
              ))}
            </ul>
          )}
        </div>
        <div className="head-actions">
          {/* With a problem, checking again stands beside what to do about it. */}
          {!problem && (
            <button type="button" className="btn" disabled={check.isPending} onClick={() => check.mutate()}>
              Check now
            </button>
          )}
          {/* The main button only where a run can work. */}
          <button type="button" className={ready ? "btn btn-primary" : "btn"} onClick={() => openRun([host.metadata.id])}>
            Run a command
          </button>
        </div>
      </header>
      <FromImport kind="host" id={host.metadata.id} />
      {query.error && <Failure title="Couldn't refresh this host" error={query.error} onRetry={() => void query.refetch()} />}
      <section className={!problem ? "card says" : state.lamp === "danger" ? "card says bad" : "card says needs"} aria-label="How it is">
        <div>
          {keyPending(host) ? (
            <>
              <h2 className="heading">Its key waits for you</h2>
              <p>This host sent its SSH key for the first time. Compare it once before Machinarchy talks to it.</p>
              {may(me).owner ? (
                <button type="button" className="btn btn-primary" onClick={() => openTrust(host.metadata.id)}>
                  Check the key
                </button>
              ) : (
                <p className="small muted">An owner checks host keys.</p>
              )}
            </>
          ) : problem ? (
            <>
              <h2 className="heading">{shortReason(problem.reason) ?? state.label}</h2>
              <HostProblem problem={problem} />
              {problem.reason === "AgentOnTwoMachines" &&
                (me.role === "owner" ? <SettleAgent host={host} environments={environments} /> : <p className="small muted">An owner says which machine is this host.</p>)}
              <div className="chips">
                <button type="button" className="btn btn-primary" disabled={check.isPending} onClick={() => check.mutate()}>
                  Check again
                </button>
                <span className="small muted">Only tests the connection. It runs no command.</span>
              </div>
            </>
          ) : ready ? (
            <>
              <h2 className="heading">{name} is working</h2>
              <p>{via(host) === "Agent" ? "Its agent is online" : "Machinarchy can sign in to it"}, so runs can start here.</p>
            </>
          ) : (
            <>
              <h2 className="heading">Checking {name}</h2>
              <p>The first answer has not come yet. This page changes by itself when it does.</p>
            </>
          )}
        </div>
        {drifted.map((a) => (
          <div key={a.assignmentId} className="needs drifted">
            <div>
              <Lamp state="attention" label={`${a.driftedItems?.length || "Some"} ${a.driftedItems?.length === 1 ? "item differs" : "items differ"}`} />
              <p>
                <span className="mono">{(a.driftedItems ?? []).slice(0, 3).join(", ") || "This host"}</span>
                {(a.driftedItems?.length ?? 0) > 3 && ` and ${a.driftedItems!.length - 3} more`} {(a.driftedItems?.length ?? 0) > 1 ? "are" : "is"} not as{" "}
                <span className="mono">{a.assignmentName}</span> says.{" "}
                {a.checkedAt && (
                  <span className="small muted">
                    Checked <Ago at={a.checkedAt} />
                  </span>
                )}
              </p>
            </div>
            <Link to={`/assignments/${encodeURIComponent(a.assignmentName)}`} className="btn" aria-label={`See how it differs from ${a.assignmentName}`}>
              See the drift
            </Link>
          </div>
        ))}
      </section>
      <CheckAnswer check={check} said={problem?.explanation?.summary} />
      {files.data?.length ? (
        <>
          <div className="host-lanes">
            <FilesHere hostId={host.metadata.id} files={files.data} />
            <OnThisHost drift={drift} />
          </div>
          <LastRuns host={host} />
        </>
      ) : (
        <div className="host-lanes">
          <LastRuns host={host} />
          <OnThisHost drift={drift} />
        </div>
      )}
      {files.error && !(files.error instanceof ApiError && files.error.status === 403) && (
        <section className="card section" aria-label="Files on this host">
          <h2>Files on this host</h2>
          <Missed error={files.error} onRetry={() => void files.refetch()} />
        </section>
      )}
      <Details host={host} ready={ready} />
      <details className="in-terminal">
        <summary>Conditions</summary>
        <p className="small muted">What the server stores about this host, as it stands there. It helps in a bug report.</p>
        <ul className="conditions">
          {(host.status.conditions ?? []).map((c) => (
            <li key={c.type}>
              <strong>{c.type}</strong> <span className="mono small">{c.status}</span>
              <span className="muted small">{conditionText(c)}</span>
              {c !== problem && !keyPending(host) && c.explanation && <Explained explanation={c.explanation} />}
            </li>
          ))}
        </ul>
      </details>
      <InTerminal commands={[`machinarchy hosts show ${quote(name)}`, `machinarchy hosts check ${quote(name)}`]} />
    </div>
  );
}

/** One part of the page did not load: a line in its place, because the rest is still good. */
function Missed({ error, onRetry }: { error: Error; onRetry: () => void }) {
  return (
    <p className="small">
      Couldn't load this: {error.message}.{" "}
      <button type="button" className="link small" onClick={onRetry}>
        Try again
      </button>
    </p>
  );
}

/** Its latest runs. The state is the whole run's, so the number of hosts stands beside it. */
function LastRuns({ host }: { host: Host }) {
  const { id, name } = host.metadata;
  const query = useQuery({
    queryKey: ["runs", "host", id],
    queryFn: () => api.hostRuns(id),
    refetchInterval: (q) => (q.state.data?.some((run) => runActive(run.state)) ? 3_000 : 15_000),
  });
  const runs = query.data ?? [];
  return (
    <section className="card" aria-label="Last runs on this host">
      <header className="lane-head">
        <h2>Last runs on this host</h2>
        {runs.length > 0 && (
          <Link to={`/runs?host=${encodeURIComponent(id)}`} className="small" aria-label={`All runs on ${name}`}>
            All runs
          </Link>
        )}
      </header>
      {query.isPending ? (
        <Skeleton>
          <div className="skel-block">
            <Lines widths={[80, 64, 72]} />
          </div>
        </Skeleton>
      ) : query.error && !query.data ? (
        <Missed error={query.error} onRetry={() => void query.refetch()} />
      ) : runs.length === 0 ? (
        <p className="small muted">Nothing has run here yet.</p>
      ) : (
        <ul className="lane">
          {runs.map((run) => {
            const look = runLook(run.state);
            const count = Object.values(run.targets ?? {}).reduce((sum, n) => sum + n, 0);
            return (
              <li key={run.id}>
                <Link to={`/runs/${run.id}`}>{runTitle(run)}</Link>
                <span>
                  <Lamp state={look.lamp} label={look.label} />
                  {count > 1 && <span className="small muted"> on {count} hosts</span>}
                </span>
                <span className="small muted">
                  <Ago at={run.createdAt} />
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

const FIRST_FILES = 8;

/** The files that its configurations name, those that need a look first. */
function FilesHere({ hostId, files }: { hostId: string; files: FileEntry[] }) {
  const needs = (f: FileEntry) => f.state === "drift" || f.state === "error";
  const sorted = [...files.filter(needs), ...files.filter((f) => !needs(f))];
  return (
    <section className="card" aria-label="Files on this host">
      <header className="lane-head">
        <h2>Files on this host</h2>
        <Link to={`/files?host=${encodeURIComponent(hostId)}`} className="small" aria-label="All files on this host">
          {files.length > FIRST_FILES ? `All ${files.length} files` : "All files"}
        </Link>
      </header>
      <ul className="lane files-here">
        {sorted.slice(0, FIRST_FILES).map((f) => {
          const look = fileLook(f.state);
          return (
            <li key={`${f.configurationId}/${f.path}`}>
              <Link to={filePath(f.path)} className="mono">
                {visible(f.path)}
              </Link>
              <span className="small muted">
                {f.configuration} <span className="mono">{revisions((f.environments ?? []).flatMap((e) => e.versions ?? []))}</span>
              </span>
              <Lamp state={look.lamp} label={look.label} />
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** The configurations that are meant for it, as the last checks found them. */
function OnThisHost({ drift }: { drift: UseQueryResult<HostDrift> }) {
  // Somebody who may not read configurations has nothing to see here.
  if (drift.error instanceof ApiError && drift.error.status === 403) return null;
  const list = drift.data?.assignments ?? [];
  return (
    <section className="card" aria-label="Configurations on this host">
      <header className="lane-head">
        <h2>Configurations on this host</h2>
        <Link to="/assignments" className="small">
          Assignments
        </Link>
      </header>
      {drift.isPending ? (
        <Skeleton>
          <div className="skel-block">
            <Lines widths={[70, 58]} />
          </div>
        </Skeleton>
      ) : drift.error && !drift.data ? (
        <Missed error={drift.error} onRetry={() => void drift.refetch()} />
      ) : list.length === 0 ? (
        <p className="small muted">No check of a configuration has included this host yet.</p>
      ) : (
        <ul className="lane">
          {list.map((a) => {
            const look = driftLook(a.state);
            return (
              <li key={a.assignmentId}>
                <Link to={`/assignments/${encodeURIComponent(a.assignmentName)}`} className="mono">
                  {a.assignmentName}
                </Link>
                <span>
                  <Lamp state={look.lamp} label={look.label} />
                  {a.errorClass && <span className="small muted"> {reasonWords(a.errorClass)}</span>}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

/** What the host said about itself the last time it was asked. */
function Details({ host, ready }: { host: Host; ready: boolean }) {
  const canRun = useCanRun();
  const [open, setOpen] = useState(false);
  const close = useCallback(() => setOpen(false), []);
  const { facts } = host;
  const endpoint = host.spec.accessTarget?.endpoint;
  const disks = facts?.disks?.length ? facts.disks.map((d) => [`Disk ${d.mount}`, used(d)]) : [["Disk /", used(facts?.rootFs)]];
  const rows = (
    facts
      ? [
          ["System", system(facts)],
          ["Kernel", facts.kernel],
          ["CPU", `${facts.logicalCpus} ${facts.logicalCpus === 1 ? "core" : "cores"} · ${facts.architecture}`],
          ["Memory", facts.memory && gib(facts.memory.totalBytes)],
          ...disks,
          ...addresses(facts),
          ...Object.entries(facts.custom ?? {}),
        ]
      : []
  ) as [string, string | undefined][];
  if (endpoint) rows.push(["Reached at", endpoint]);
  return (
    <section className="card details" aria-label="Details">
      <header className="lane-head">
        <h2>Details</h2>
        {facts && (
          <span className="small muted">
            reported <Ago at={facts.collectedAt} />
          </span>
        )}
        {ready && (
          <button type="button" className="btn btn-sm" disabled={!canRun} title={canRun ? undefined : "An operator or owner can collect them"} onClick={() => setOpen(true)}>
            Collect details
          </button>
        )}
      </header>
      {!facts && (
        <p className="small muted">
          System, processor, memory and disks are not known yet. {ready ? "Reading them changes no settings on the machine." : "They can be read when the host is ready."}
        </p>
      )}
      <dl>
        {rows.map(([term, value]) => (
          <div key={term}>
            <dt className="small muted">{visible(term)}</dt>
            <dd className={value ? "mono" : "muted"}>{value ? visible(value) : "not reported"}</dd>
          </div>
        ))}
      </dl>
      {via(host) === "Agent" && <AgentVersion hostId={host.metadata.id} />}
      {open && <CollectDetails host={host} onClose={close} />}
    </section>
  );
}

/** The release of its agent, and how to update one that is behind the release
 * the server carries. Somebody who may not read agents sees nothing. */
function AgentVersion({ hostId }: { hostId: string }) {
  const agents = useQuery({ queryKey: ["agents"], queryFn: api.agents });
  const agent = agents.data?.find((a) => a.hostId === hostId && !a.revokedAt);
  const behind = agent?.agentVersion !== undefined && !!agent.availableVersion;
  const { data: server } = useQuery({ queryKey: ["agent-server"], queryFn: api.agentServer, retry: false, enabled: behind });
  if (!agent?.agentVersion) return null;
  // Only a release number goes into a command that runs as root.
  const newer = /^\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(agent.availableVersion ?? "") ? agent.availableVersion : undefined;
  return (
    <div className="agent-version">
      <p>
        <span className="small muted">Agent </span>
        <span className="mono">{visible(agent.agentVersion.replace(/^v/, ""))}</span>
        {newer && (
          <>
            {" · "}
            <span>{newer} is available</span>
          </>
        )}
      </p>
      {newer && (
        <CopyCommand
          label="To update it, run this on the machine. Its settings and identity stay."
          command={
            server?.installUrl && server.installSha256
              ? installCommand({ url: server.installUrl, sha256: server.installSha256 }, "", knownCertificate(server.installUrl))
              : `${privateFolder} curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --remote-name https://github.com/machinarchy/machinarchy-agent/releases/download/v${newer}/install.sh && sudo bash install.sh)`
          }
        />
      )}
    </div>
  );
}

/** The name mostly holds the version already: "Ubuntu 24.04.5 LTS" with "24.04". */
function system({ osName, osPlatform, osVersion = "" }: HostFacts): string {
  const name = osName ?? osPlatform;
  return name.includes(osVersion) ? name : `${name} ${osVersion}`;
}

/** One row per network card that is up, without what only the machine itself can reach. */
function addresses(facts: HostFacts): [string, string][] {
  return (facts.interfaces ?? [])
    .filter((i) => i.up && i.name !== "lo")
    .map((i): [string, string] => [`Address (${i.name})`, (i.addresses ?? []).filter((a) => !a.toLowerCase().startsWith("fe80:")).map((a) => a.split("/")[0]).join(", ")])
    .filter(([, found]) => found);
}

// SettleAgent lets an owner say that the machine that still reports is this
// host (ADR-134 §3). The server refuses while the other one was seen lately.
function SettleAgent({ host, environments }: { host: Host; environments: Environment[] }) {
  const { id, name, revision } = host.metadata;
  const queries = useQueryClient();
  // Read again while the page is open: which machine reports can change.
  const agents = useQuery({ queryKey: ["agents"], queryFn: api.agents, refetchInterval: 5_000 });
  // What was typed counts only for the address it was typed under.
  const [entry, setEntry] = useState({ address: "", name: "" });
  const confirmation = useConfirmation();
  const trust = useMutation({
    mutationFn: (seen: { agentId: string; expectedAddress: string }) =>
      api.trustAgent(id, { expectedRevision: revision, ...seen, ...confirmation.body }),
    onSettled: () => {
      void queries.invalidateQueries({ queryKey: ["hosts"] });
      void queries.invalidateQueries({ queryKey: ["host", id] });
    },
  });
  const agent = agents.data?.find((a) => a.hostId === id && !a.revokedAt && a.sharedSince);
  if (agents.error) return <Failure title="Couldn't read its agent" error={agents.error} onRetry={() => void agents.refetch()} />;
  if (!agent) return null;
  const address = agent.address ?? "";
  if (!agent.canSettle) {
    return (
      <p className="settle">
        Two addresses still report: <span className="mono">{address || "an unknown address"}</span> and{" "}
        <span className="mono">{agent.otherAddress || "an unknown address"}</span>. Switch off the machine that is not this host, or
        remove its agent. Ten minutes after it was last seen, you can let the other one go on here.
      </p>
    );
  }
  const typed = entry.address === address ? entry.name : "";
  const guarded = protectedNames([host], environments).length > 0;
  const ready = typed === name && (!guarded || confirmation.confirm.trim() !== "");
  const send = (event: FormEvent) => {
    event.preventDefault();
    if (ready && !trust.isPending) trust.mutate({ agentId: agent.id, expectedAddress: address });
  };
  return (
    <form onSubmit={send} className="settle">
      <p>
        One machine alone has reported for ten minutes. You can let the one at{" "}
        <span className="mono">{address || "an unknown address"}</span> go on. The other one was at{" "}
        <span className="mono">{agent.otherAddress || "an unknown address"}</span>.
      </p>
      <label>
        Type {name} to say that this machine is it
        <input className="field mono" value={typed} onChange={(e) => setEntry({ address, name: e.target.value })} autoComplete="off" autoCapitalize="off" spellCheck={false} />
      </label>
      {guarded && (
        <label>
          Type the protected environment's name to confirm
          <input className="field mono" value={confirmation.confirm} onChange={(e) => confirmation.setConfirm(e.target.value)} />
        </label>
      )}
      {trust.error && (
        <p className="alert" role="alert">
          {trust.error.message}
        </p>
      )}
      <button type="submit" className="btn" disabled={!ready || trust.isPending}>
        Let it go on
      </button>
    </form>
  );
}
