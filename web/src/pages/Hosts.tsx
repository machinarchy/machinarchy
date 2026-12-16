import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { Host } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Dialog } from "../components/Dialog";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { usePreference } from "../prefs";
import { Voice } from "../quiet";
import { ago, compareHosts, hostState, labelText } from "../status";
import { AddHostButton } from "./AddHost";
import { FirstSuccess, firstSuccess, useRuns } from "./FirstSuccess";
import { StartHere } from "./StartHere";

const views: Record<string, { name: string; keep: (host: Host) => boolean }> = {
  all: { name: "All", keep: () => true },
  needs: { name: "Needs you", keep: (h) => hostState(h).needsYou },
  unreachable: { name: "Unreachable", keep: (h) => hostState(h).lamp === "danger" },
  working: { name: "Working", keep: (h) => hostState(h).lamp === "working" },
};

// matches reads "role=web" as a label and anything else as part of a name.
function matches(host: Host, filter: string): boolean {
  return filter
    .toLowerCase()
    .split(/[\s,]+/)
    .filter(Boolean)
    .every((term) => {
      const [key, value] = term.split("=");
      if (value === undefined) return host.metadata.name.toLowerCase().includes(term);
      return Object.entries(host.metadata.labels ?? {}).some(
        ([k, v]) => k.toLowerCase() === key && v.toLowerCase().includes(value),
      );
    });
}

// The install command carries a one-time token, so the CLI makes it.
function InstallAgent({ onClose }: { onClose: () => void }) {
  const { me } = useShell();
  return (
    <Dialog label="Install an agent" className="modal" onClose={onClose}>
      <h2 className="heading">Install an agent</h2>
      <p className="small muted">
        For a machine behind a firewall. This command adds the host and prints a one-time token with the command to run on the machine.
      </p>
      <CopyCommand command="machinarchy hosts add web-01 --agent" />
      {me.role !== "owner" && <p className="small muted">An owner can add hosts.</p>}
      <button type="button" className="btn" onClick={onClose}>
        Close
      </button>
    </Dialog>
  );
}

export function Hosts() {
  const { hosts, hostsLoading, hostsLoaded: loaded, hostsError, retryHosts, environment, openRun } = useShell();
  const [guide, setGuide] = usePreference("guide", "on");
  const [params, setParams] = useSearchParams();
  const [filter, setFilter] = useState("");
  const [installing, setInstalling] = useState(false);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const view = views[params.get("view") ?? "all"] ? (params.get("view") ?? "all") : "all";
  const shown = hosts.filter(views[view].keep).filter((h) => matches(h, filter)).sort(compareHosts);
  const selected = hosts.filter((h) => picked.has(h.metadata.id));
  const toggle = (id: string) =>
    setPicked((before) => {
      const after = new Set(before);
      if (!after.delete(id)) after.add(id);
      return after;
    });

  // The first run that succeeds is marked once, until the guide is put away.
  const runs = useRuns(guide === "on" && hosts.length > 0);
  const first = guide === "on" ? firstSuccess(runs.data) : undefined;

  const where = environment ? ` in ${environment.name}` : "";
  const none = loaded && hosts.length === 0;
  const clear = () => {
    setFilter("");
    setParams({});
  };

  // A server with no hosts opens on the guide until it is skipped. An empty
  // environment is not a new server.
  if (none && !environment && !hostsError && guide === "on") return <StartHere onSkip={() => setGuide("skipped")} />;

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Hosts</h1>
          {hostsLoading && <Spinner size="sm" label={`Loading hosts${where}…`} />}
          {loaded && (
            <p className="small muted">
              {hosts.length} {hosts.length === 1 ? "host" : "hosts"}
              {where}
            </p>
          )}
        </div>
        <div className="chips">
          <input
            className="field filter"
            aria-label="Filter hosts"
            placeholder="Filter: web, role=web"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          {loaded && <AddHostButton note={!none} />}
        </div>
      </header>
      {first && <FirstSuccess run={first} onDismiss={() => setGuide("skipped")} />}

      {loaded && !none && (
        <div className="chips">
          {Object.entries(views).map(([key, item]) => (
            <button
              key={key}
              type="button"
              className={key === view ? "chip on" : "chip"}
              aria-pressed={key === view}
              onClick={() => setParams(key === "all" ? {} : { view: key })}
            >
              {item.name} <span className="count">{hosts.filter(item.keep).length}</span>
            </button>
          ))}
        </div>
      )}

      {selected.length > 0 && (
        <div className="selection" role="toolbar" aria-label="Selected hosts">
          <strong>{selected.length} selected</strong>
          <span className="mono small muted">{selected.map((h) => h.metadata.name).join(", ")}</span>
          <span className="grow" />
          <button type="button" className="btn btn-ghost btn-sm" onClick={() => setPicked(new Set())}>
            Clear
          </button>
          <button type="button" className="btn btn-primary btn-sm" onClick={() => openRun(selected.map((h) => h.metadata.id))}>
            Run on {selected.length} {selected.length === 1 ? "host" : "hosts"}
          </button>
        </div>
      )}

      {hostsError && <Failure title="Couldn't load hosts" error={hostsError} onRetry={retryHosts} />}
      {hostsLoading && (
        <Skeleton>
          <div className="chips">
            {[64, 96, 104, 84].map((width) => (
              <span key={width} className="skel skel-chip" style={{ width }} />
            ))}
          </div>
          <div className="card">
            {[38, 30, 46, 34].map((width) => (
              <div key={width} className="skel-row">
                <Lines widths={[width, 18]} />
              </div>
            ))}
          </div>
        </Skeleton>
      )}

      {none && (
        <EmptyState title="No hosts yet">
          <Voice>The workshop is ready. It needs machines.</Voice>
          <p className="small muted">
            Add a machine Machinarchy can reach over SSH, or install the agent on one behind a firewall. Nothing is installed or changed
            when you add a host.
          </p>
          <div className="chips">
            <AddHostButton primary />
            <button type="button" className="btn" onClick={() => setInstalling(true)}>
              Install an agent
            </button>
            <Link to="/start" className="btn btn-ghost">
              Show the setup guide
            </Link>
          </div>
          <CopyCommand command="machinarchy hosts add web-01 10.0.1.1" />
        </EmptyState>
      )}
      {installing && <InstallAgent onClose={() => setInstalling(false)} />}

      {loaded && !none && (
        <table className="card table" aria-label="Hosts">
          <thead>
            <tr className="label">
              <th className="pick">
                <span className="sr">Select</span>
              </th>
              <th>Host</th>
              <th>State</th>
              <th>Last seen</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((host) => {
              const state = hostState(host);
              const id = host.metadata.id;
              const classes = [state.needsYou ? "needs" : "", picked.has(id) ? "selected" : ""].join(" ").trim();
              return (
                <tr key={id} className={classes}>
                  <td className="pick">
                    <input
                      type="checkbox"
                      aria-label={`Select ${host.metadata.name}`}
                      checked={picked.has(id)}
                      onChange={() => toggle(id)}
                    />
                  </td>
                  <td>
                    <Link className="host-name mono" to={`/hosts/${id}`}>
                      {host.metadata.name}
                    </Link>
                    <div className="small muted">{labelText(host)}</div>
                  </td>
                  <td>
                    <Lamp state={state.lamp} label={state.label} />
                  </td>
                  <td className="small muted">{ago(host.status.lastObservedAt)}</td>
                </tr>
              );
            })}
            {shown.length === 0 && (
              <tr>
                <td colSpan={4} className="no-match">
                  <p>
                    {filter.trim() ? (
                      <>
                        No host matches <span className="mono">{filter.trim()}</span>
                      </>
                    ) : (
                      `No host is in “${views[view].name}”.`
                    )}
                  </p>
                  <button type="button" className="btn btn-sm" onClick={clear}>
                    Clear filter
                  </button>
                </td>
              </tr>
            )}
          </tbody>
        </table>
      )}
    </div>
  );
}
