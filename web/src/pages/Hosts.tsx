import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { Host } from "../api";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { ago, compareHosts, hostState, labelText } from "../status";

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

export function Hosts() {
  const { hosts, hostsLoading, hostsError, environment, openRun } = useShell();
  const [params, setParams] = useSearchParams();
  const [filter, setFilter] = useState("");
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

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Hosts</h1>
          <p className="small muted">
            {hosts.length} {hosts.length === 1 ? "host" : "hosts"}
            {environment ? ` in ${environment.name}` : ""}
          </p>
        </div>
        <input
          className="field filter"
          aria-label="Filter hosts"
          placeholder="Filter: web, role=web"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      </header>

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

      {hostsError && (
        <p className="alert" role="alert">
          Couldn't load hosts: {hostsError.message}
        </p>
      )}
      {hostsLoading && <p className="muted">Loading hosts…</p>}

      {!hostsLoading && !hostsError && (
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
                <td colSpan={4} className="muted">
                  {hosts.length === 0 ? (
                    <>
                      No hosts yet. Add one with <code>machinarchy hosts add</code>.
                    </>
                  ) : (
                    "No host matches."
                  )}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      )}
    </div>
  );
}
