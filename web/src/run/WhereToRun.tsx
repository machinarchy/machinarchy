import { useQueries, useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import { api, type Host } from "../api";
import { HostProblem } from "../components/Explained";
import { Icon } from "../components/Icon";
import { Info } from "../components/Info";
import { Lamp } from "../components/Lamp";
import { compareHosts, hostProblem, hostState, labelText, via } from "../status";

/** So many rows at once; "Pick all" takes the others too, and the search finds them. */
const ROWS = 200;
/** So many groups that fit what is typed are looked up. */
const GROUPS = 3;
const TAGS = 8;

const count = (n: number) => `${n} ${n === 1 ? "host" : "hosts"}`;

/** What is known about hosts in a few words: "all ready", "1 being checked". */
function readiness(hosts: Host[]): string {
  const states = hosts.map(hostState);
  const waiting = states.filter((s) => s.needsYou).length;
  const checking = states.filter((s) => s.label === "Checking").length;
  return [waiting && `${waiting} not ready`, checking && `${checking} being checked`].filter(Boolean).join(", ") || "all ready";
}

/** The hosts of a run on one line, and a list to change them. */
export function WhereToRun({
  hosts,
  running,
  picked,
  onPicked,
  standard,
  again = [],
  open,
  onOpen,
  onLeave,
  children,
}: {
  /** Every host that can be picked, also a picked one outside the environment. */
  hosts: Host[];
  /** The hosts it runs on now. */
  running: Host[];
  picked: string[];
  onPicked: (ids: string[]) => void;
  /** They are the template's own hosts. */
  standard: boolean;
  /** The hosts of a retry: they failed, so what is known about them locks none. */
  again?: string[];
  open: boolean;
  onOpen: (open: boolean) => void;
  /** A link was followed out of the window. */
  onLeave: () => void;
  children: ReactNode;
}) {
  return (
    <section className="run-part" aria-label="Where to run it">
      <div className="run-part-head">
        <h3>Where</h3>
        <button type="button" className="run-change" aria-expanded={open} aria-label={open ? "Done with the hosts" : "Change the hosts"} onClick={() => onOpen(!open)}>
          {open ? "Done" : "Change"}
        </button>
      </div>
      {open ? (
        <HostList hosts={hosts} picked={picked} onPicked={onPicked} standard={standard} again={again} onLeave={onLeave} />
      ) : (
        <div className="run-hosts">
          <Lamp state={running.length === 0 ? "idle" : readiness(running) === "all ready" ? "ok" : "attention"} label="" />
          <span className="run-hosts-names mono">{running.map((h) => h.metadata.name).join(", ") || "No host yet"}</span>
          {running.length > 0 && (
            <span className="small muted">
              {count(running.length)} · {[standard && "the template's own", readiness(running)].filter(Boolean).join(", ")}
            </span>
          )}
        </div>
      )}
      {children}
    </section>
  );
}

function HostList({ hosts, picked, onPicked, standard, again, onLeave }: { hosts: Host[]; picked: string[]; onPicked: (ids: string[]) => void; standard: boolean; again: string[]; onLeave: () => void }) {
  const [query, setQuery] = useState("");
  const typed = query.trim().toLowerCase();
  const groups = useQuery({ queryKey: ["host-groups"], queryFn: api.hostGroups });
  const named = typed ? (groups.data ?? []).filter((g) => g.name.toLowerCase().includes(typed)).slice(0, GROUPS) : [];
  const members = useQueries({
    queries: named.map((g) => ({ queryKey: ["group-hosts", g.name], queryFn: () => api.previewTargets({ groups: [g.name] }) })),
    combine: (answers) => new Set(answers.flatMap((a) => (a.data?.hosts ?? []).map((h) => h.metadata.id))),
  });
  // Only the server knows which of the hosts behind an agent can run a program.
  const agents = hosts.filter((h) => via(h) === "Agent").map((h) => h.metadata.id);
  const rule = { include: agents };
  const able = useQuery({ queryKey: ["run-targets", rule], queryFn: () => api.previewTargets(rule, "exec.run"), enabled: agents.length > 0 });
  const unable = new Map((able.data?.leftOut ?? []).map((h) => [h.hostId, h.reason]));

  const tagsOf = (h: Host) => Object.entries(h.metadata.labels ?? {}).map(([key, value]) => `${key}=${value}`);
  const tally = new Map<string, number>();
  for (const tag of hosts.flatMap(tagsOf)) tally.set(tag, (tally.get(tag) ?? 0) + 1);
  const tags = [...tally].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, TAGS);

  const fitting = hosts
    .filter((h) => !typed || h.metadata.name.toLowerCase().includes(typed) || tagsOf(h).some((t) => t.toLowerCase().includes(typed)) || members.has(h.metadata.id))
    .sort(compareHosts);
  const isLocked = (h: Host) => (hostState(h).needsYou && !again.includes(h.metadata.id)) || unable.has(h.metadata.id);
  const ready = fitting.filter((h) => !isLocked(h));
  const locked = fitting.filter(isLocked);
  const chosen = new Set(picked);
  const all = ready.length > 0 && ready.every((h) => chosen.has(h.metadata.id));
  const which = `${ready.length} ${typed ? "that match" : "that can run"}`;

  const flip = (id: string) => onPicked(chosen.has(id) ? picked.filter((x) => x !== id) : [...picked, id]);
  const flipAll = () => {
    const ids = ready.map((h) => h.metadata.id);
    onPicked(all ? picked.filter((id) => !ids.includes(id)) : [...new Set([...picked, ...ids])]);
  };

  return (
    <>
      {standard && <p className="small muted">It runs on the template's own hosts. Pick some to choose yours.</p>}
      <div className="run-box run-find">
        <Icon name="search" />
        <input
          type="search"
          aria-label="Find hosts by name, tag or group"
          placeholder="Find by name, tag or group"
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          // It must not start the run.
          onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
        />
      </div>
      {tags.length > 0 && (
        <div className="chips">
          {tags.map(([tag, n]) => (
            <button key={tag} type="button" className={query === tag ? "chip on" : "chip"} aria-pressed={query === tag} onClick={() => setQuery(query === tag ? "" : tag)}>
              <span className="mono">{tag}</span> <span className="muted">{n}</span>
            </button>
          ))}
        </div>
      )}
      <div className="run-list run-rows" role="group" aria-label="Hosts">
        {ready.length > 1 && (
          <label className="run-row run-all">
            <input type="checkbox" checked={all} onChange={flipAll} />
            {all ? `All ${which} are picked` : `Pick all ${which}`}
          </label>
        )}
        {ready.slice(0, ROWS).map((h) => {
          const state = hostState(h);
          return (
            <label key={h.metadata.id} className="run-row">
              <input type="checkbox" checked={chosen.has(h.metadata.id)} onChange={() => flip(h.metadata.id)} />
              <span className="run-row-name mono">{h.metadata.name}</span> <Lamp state={state.lamp} label={state.label} /> <span className="run-row-tags small muted">{labelText(h)}</span>
            </label>
          );
        })}
        {ready.length > ROWS && <p className="run-list-head">{ready.length - ROWS} more. Type a part of the name to find them.</p>}
        {locked.length > 0 && (
          <>
            <p className="run-list-head run-locked-head" aria-hidden="true">
              Can't run now
            </p>
            <ul aria-label="Can't run now">
              {locked.slice(0, ROWS).map((h) => (
                <LockedRow key={h.metadata.id} host={h} unable={unable.get(h.metadata.id)} onLeave={onLeave} />
              ))}
            </ul>
          </>
        )}
        {fitting.length === 0 && <p className="run-list-head">{hosts.length === 0 ? "No hosts yet." : "No host has this in its name, tags or groups."}</p>}
      </div>
    </>
  );
}

const NO_PROGRAMS = "Runs no programs";

/** A host that cannot be picked: what is wrong in the words of the Hosts page, and the way there. */
function LockedRow({ host, unable, onLeave }: { host: Host; unable?: string; onLeave: () => void }) {
  const state = hostState(host);
  const problem = hostProblem(host);
  const name = host.metadata.name;
  return (
    <li className="run-row run-locked">
      <Icon name="lock" />
      <span className="run-row-name mono">{name}</span> <Lamp state={problem ? state.lamp : "idle"} label={problem ? state.label : NO_PROGRAMS} />
      <Link to={`/hosts/${host.metadata.id}`} aria-label={`Open ${name}`} className="small" onClick={onLeave}>
        Open the host
      </Link>
      <Info title={problem ? state.label : NO_PROGRAMS} label={`Why ${name} cannot run`}>
        {problem ? (
          <>
            <HostProblem problem={problem} />
            <p>Locked, because no run can start there until this is solved.</p>
          </>
        ) : (
          <p>{unable}</p>
        )}
      </Info>
    </li>
  );
}
