import { useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router";
import { api, HOSTS_LIMIT, type Host } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { SortField, SortHead, useOrder, type OrderColumn } from "../components/Table";
import { usePhone } from "../phone";
import { usePreference } from "../prefs";
import { Voice } from "../quiet";
import { compareHosts, hostHelp, hostState, hostStateOrder, keyPending, labelText, via } from "../status";
import { EnvironmentName } from "../components/Where";
import { AddHostButton } from "./AddHost";
import { FirstSuccess, firstSuccess, useRuns } from "./FirstSuccess";
import { StartHere } from "./StartHere";
import { TrustKey } from "./TrustKey";
import { Ago } from "../components/Ago";

const views: Record<string, { name: string; keep: (host: Host) => boolean }> = {
  all: { name: "All", keep: () => true },
  needs: { name: "Needs you", keep: (h) => hostState(h).needsYou },
  unreachable: { name: "Unreachable", keep: (h) => hostState(h).lamp === "danger" },
  working: { name: "Working", keep: (h) => hostState(h).lamp === "working" },
  agent: { name: "Agent", keep: (h) => via(h) === "Agent" },
  ssh: { name: "SSH", keep: (h) => via(h) === "SSH" },
};

const columns: Record<string, OrderColumn<Host>> = {
  host: { value: (h) => h.metadata.name, words: ["Host, A to Z", "Host, Z to A"] },
  via: { value: via, words: ["Via, agent first", "Via, SSH first"] },
  state: { value: hostStateOrder, words: ["State, needs you first", "State, needs you last"] },
  seen: { value: (h) => (h.status.lastObservedAt ? Date.parse(h.status.lastObservedAt) : undefined), down: true, words: ["Last seen, oldest first", "Last seen, newest first"] },
};

// Fixes is the panel of hosts that need a person, each with its fix button.
function Fixes({ hosts }: { hosts: Host[] }) {
  const queries = useQueryClient();
  const [checking, setChecking] = useState<string>();
  const [away, setAway] = useState<Set<string>>(new Set());
  const test = useMutation({
    mutationFn: (id: string) => api.checkHost(id),
    onSettled: () => void queries.invalidateQueries({ queryKey: ["hosts"] }),
  });
  const rows = hosts.filter((h) => !away.has(h.metadata.id));
  if (rows.length === 0) return null;
  return (
    <section className="card fixes" aria-label="Needs you">
      <header className="fixes-head">
        <strong>Needs you</strong> <span className="count count-attention">{rows.length}</span>
        <span className="grow" />
        <span className="small muted">Each one has a fix button. Nothing else on this page needs you.</span>
      </header>
      {rows.map((host) => {
        const state = hostState(host);
        const id = host.metadata.id;
        return (
          <div key={id} className="fix needs">
            <Lamp state={state.lamp} label={state.label} />
            <span className="grow">
              <Link className="host-name mono" to={`/hosts/${id}`}>
                {host.metadata.name}
              </Link>{" "}
              <span className="small muted">{hostHelp(host)}</span>
            </span>
            {keyPending(host) ? (
              <>
                <button type="button" className="btn btn-sm" onClick={() => setChecking(id)}>
                  Check the key
                </button>
                <button type="button" className="btn btn-ghost btn-sm" onClick={() => setAway((a) => new Set(a).add(id))}>
                  Not now
                </button>
              </>
            ) : (
              <button type="button" className="btn btn-sm" disabled={test.isPending} onClick={() => test.mutate(id)}>
                Test connection
              </button>
            )}
          </div>
        );
      })}
      {checking && <TrustKey id={checking} onClose={() => setChecking(undefined)} />}
    </section>
  );
}

// checkedAgo is the newest check of any host.
function checkedAgo(hosts: Host[]): ReactNode {
  const seen = hosts.map((h) => h.status.lastObservedAt).filter((t): t is string => !!t);
  return seen.length ? <>checked <Ago at={seen.sort().at(-1)} /></> : "not checked yet";
}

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
  const { hosts, hostsLoading, hostsLoaded: loaded, hostsError, retryHosts, environment, environments, openRun } = useShell();
  const [guide, setGuide] = usePreference("guide", "on");
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const phone = usePhone();
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const view = views[params.get("view") ?? "all"] ? (params.get("view") ?? "all") : "all";
  const filter = params.get("q") ?? "";
  const set = (name: string, value: string, replace = false) =>
    setParams(
      (before) => {
        const after = new URLSearchParams(before);
        if (value) after.set(name, value);
        else after.delete(name);
        return after;
      },
      { replace },
    );
  // Typing replaces the address, so Back leaves the page instead of undoing letters.
  const setFilter = (value: string) => set("q", value, true);
  const order = useOrder(columns);
  const shown = order.sort(hosts.filter(views[view].keep).filter((h) => matches(h, filter)).sort(compareHosts));
  const selected = order.sort(hosts.filter((h) => picked.has(h.metadata.id)).sort(compareHosts));
  const toggle = (id: string) =>
    setPicked((before) => {
      const after = new Set(before);
      if (!after.delete(id)) after.add(id);
      return after;
    });

  // The first run that succeeds is marked once, until the guide is put away.
  const runs = useRuns(guide === "on" && hosts.length > 0);
  const first = guide === "on" ? firstSuccess(runs.data) : undefined;

  // With every environment on one list, each host says which one it is in.
  const mixed = !environment && environments.length > 1;
  const pickedHere = shown.filter((h) => picked.has(h.metadata.id)).length;
  const toggleShown = () =>
    setPicked((before) => {
      const after = new Set(before);
      for (const h of shown) if (pickedHere === shown.length) after.delete(h.metadata.id);
        else after.add(h.metadata.id);
      return after;
    });

  const where = environment ? ` in ${environment.name}` : "";
  const none = loaded && hosts.length === 0;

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
              {where} · {checkedAgo(hosts)}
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

      {loaded && !none && <Fixes hosts={hosts.filter((h) => hostState(h).needsYou).sort(compareHosts)} />}

      {loaded && !none && (
        <div className="chips">
          {Object.entries(views).map(([key, item]) => (
            <button
              key={key}
              type="button"
              className={key === view ? "chip on" : "chip"}
              aria-pressed={key === view}
              onClick={() => set("view", key === "all" ? "" : key)}
            >
              {item.name} <span className="count">{hosts.filter(item.keep).length}</span>
            </button>
          ))}
          {!phone && <span className="grow" />}
          {phone ? (
            <SortField order={order} start="Needs you first, then by name" />
          ) : order.changed ? (
            <button type="button" className="link small" onClick={order.reset}>
              Needs you first
            </button>
          ) : (
            <span className="small muted">Needs you first, then by name</span>
          )}
        </div>
      )}
      {hosts.length >= HOSTS_LIMIT && (
        <p className="small muted">Only the first {HOSTS_LIMIT} hosts are loaded, so only they are listed and sorted here.</p>
      )}

      {selected.length > 0 && (
        <div className="selection" role="toolbar" aria-label="Selected hosts">
          <strong>{selected.length} selected</strong>
          <span className="mono small muted" title={selected.map((h) => h.metadata.name).join(", ")}>
            {selected.map((h) => h.metadata.name).join(", ")}
          </span>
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
        <EmptyState title="No hosts yet" pose="server">
          <Voice>The workshop is ready. It needs machines.</Voice>
          <p className="small muted">
            Add a machine Machinarchy can reach over SSH, or install the agent on one behind a firewall. Nothing is installed or changed
            when you add a host.
          </p>
          <div className="chips">
            <AddHostButton primary />
            <button type="button" className="btn" onClick={() => navigate("/hosts/new?how=agent")}>
              Install an agent
            </button>
            <Link to="/start" className="btn btn-ghost">
              Show the setup guide
            </Link>
          </div>
          <CopyCommand command="machinarchy hosts add web-01 10.0.1.1" />
        </EmptyState>
      )}

      {loaded && !none && (
        <table className="card table hosts-table" aria-label="Hosts">
          <thead>
            <tr className="label">
              <th className="pick">
                <input
                  type="checkbox"
                  aria-label={`Select all ${shown.length}`}
                  disabled={shown.length === 0}
                  checked={shown.length > 0 && pickedHere === shown.length}
                  ref={(box) => {
                    if (box) box.indeterminate = pickedHere > 0 && pickedHere < shown.length;
                  }}
                  onChange={toggleShown}
                />
              </th>
              <SortHead order={order} by="host">Host</SortHead>
              <SortHead order={order} by="via">Via</SortHead>
              <SortHead order={order} by="state">State</SortHead>
              <SortHead order={order} by="seen">Last seen</SortHead>
            </tr>
          </thead>
          <tbody>
            {shown.map((host) => {
              const state = hostState(host);
              const id = host.metadata.id;
              const at = mixed ? environments.find((e) => e.id === host.metadata.environmentId) : undefined;
              const labels = labelText(host);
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
                    <div className="small muted">
                      {at && <EnvironmentName environment={at} />}
                      {at && labels && " · "}
                      {labels}
                    </div>
                  </td>
                  <td>
                    <span className="tag">{via(host)}</span>
                  </td>
                  <td>
                    <Lamp state={state.lamp} label={state.label} />
                  </td>
                  <td className="small muted"><Ago at={host.status.lastObservedAt} /></td>
                </tr>
              );
            })}
            {shown.length === 0 && (
              <tr>
                <td colSpan={5} className="no-match">
                  <p>
                    {filter.trim() ? (
                      <>
                        No host matches <span className="mono">{filter.trim()}</span>
                      </>
                    ) : (
                      `No host is in “${views[view].name}”.`
                    )}
                  </p>
                  <button type="button" className="btn btn-sm" onClick={order.clearFilters}>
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
