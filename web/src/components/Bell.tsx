// The bell's panel: what needs a person, hosts and approvals apart. A row says
// why and opens the place where it is fixed; nothing is approved from here,
// because the exact command is not in sight.
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { Host, Me, Schedule } from "../api";
import { taskName } from "../run/states";
import { scheduleProblem } from "../schedules";
import type { useWaiting } from "../run/waiting";
import { compareHosts, hostState, keyPending, shortReason, type LampState } from "../status";
import { visible } from "../visible";
import { Ago } from "./Ago";

const SHOWN = 5;

interface Props {
  me: Me;
  hosts: Host[];
  hostsQuery: { isPending: boolean; error: Error | null; refetch: () => unknown };
  waiting: ReturnType<typeof useWaiting>;
  schedulesQuery: { data?: Schedule[]; isPending: boolean; error: Error | null; refetch: () => unknown };
  onTrust: (hostId: string) => void;
  onClose: () => void;
}

export function Bell({ me, hosts, hostsQuery, waiting, schedulesQuery, onTrust, onClose }: Props) {
  const needy = hosts.filter((h) => hostState(h).needsYou).sort(compareHosts);
  const { runs, rollouts, workflows, enforcement } = waiting;
  const lists = [
    { what: "hosts", ...hostsQuery },
    { what: "runs", ...runs },
    { what: "rollouts", ...rollouts },
    { what: "workflow runs", ...workflows },
    { what: "enforcement", ...enforcement },
    { what: "schedules", ...schedulesQuery },
  ];
  const [hostList, ...rest] = lists;
  const approvalLists = rest.slice(0, -1);
  const scheduleList = rest[rest.length - 1];
  const broken = (schedulesQuery.data ?? []).flatMap((s) => {
    const problem = scheduleProblem(s);
    return problem ? [{ id: s.id, name: s.name, ...problem }] : [];
  });
  const unchecked = !!(workflows.data?.truncated || enforcement.data?.truncated);
  const total = needy.length + waiting.forYou + broken.length;
  const quiet = total === 0 && !unchecked && lists.every((l) => !l.error);
  const loading = lists.some((l) => l.isPending);

  const approvals = [
    ...waiting.runsForYou.map((r) => {
      const count = Object.values(r.targets ?? {}).reduce((sum, n) => sum + n, 0);
      const on = count ? ` on ${count} ${count === 1 ? "host" : "hosts"}` : "";
      return { key: r.id, title: visible(taskName(r.task)) + on, asked: r.createdAt };
    }),
    ...waiting.rolloutsForYou.map((r) => ({ key: r.id, title: "Rollout", asked: r.createdAt })),
    ...(workflows.data?.items ?? []).map((r) => ({ key: r.id, title: `Workflow ${visible(r.workflowName)}`, asked: r.createdAt })),
    ...(enforcement.data?.items ?? []).map((a) => ({ key: a.id, title: `Enforcement of ${visible(a.name)}`, asked: undefined })),
  ];

  return (
    <div className="menu bell-menu" role="region" aria-label="Notifications">
      <h2 className="bell-title">
        Needs you {total > 0 && <span className="count count-attention">{total}</span>}
      </h2>
      {quiet &&
        (loading ? (
          <p className="bell-note small muted">Checking…</p>
        ) : (
          <div className="bell-row">
            <Eyes lamp="ok" />
            <div className="bell-text">
              <div>Nothing is waiting for you</div>
              <div className="small muted">Hosts and approvals that need a person show up here.</div>
            </div>
          </div>
        ))}
      {(needy.length > 0 || hostList.error) && (
        <Group name="Hosts" count={needy.length} to="/hosts?view=needs" noun={["host", "hosts"]} onClose={onClose}>
          <Failed lists={[hostList]} />
          {needy.slice(0, SHOWN).map((host) => (
            <HostRow key={host.metadata.id} host={host} owner={me.role === "owner"} onTrust={onTrust} onClose={onClose} />
          ))}
        </Group>
      )}
      {(broken.length > 0 || scheduleList.error) && (
        <Group name="Schedules" count={broken.length} to="/schedules" noun={["schedule", "schedules"]} onClose={onClose}>
          <Failed lists={[scheduleList]} />
          {broken.slice(0, SHOWN).map((s) => (
            <div key={s.id} className="bell-row needs">
              <Eyes lamp={s.runId ? "danger" : "attention"} />
              <div className="bell-text">
                <div className="bell-name mono">{visible(s.name)}</div>
                <div className="small muted">
                  {visible(s.text)}
                  {s.at && <> <Ago at={s.at} /></>}
                  {s.reason && `: ${visible(s.reason)}`}
                </div>
              </div>
              <Link
                to={s.runId ? `/runs/${s.runId}` : "/schedules"}
                className="btn btn-sm"
                aria-label={s.runId ? `Open the failed run of ${visible(s.name)}` : `See the schedule ${visible(s.name)}`}
                onClick={onClose}
              >
                {s.runId ? "Open the run" : "See"}
              </Link>
            </div>
          ))}
        </Group>
      )}
      {(approvals.length > 0 || unchecked || approvalLists.some((l) => l.error)) && (
        <Group name="Approvals" count={approvals.length} to="/approvals" noun={["approval", "approvals"]} onClose={onClose}>
          <Failed lists={approvalLists} />
          {unchecked && <p className="bell-note small muted">Not everything was checked. Approvals says what was left out.</p>}
          {approvals.slice(0, SHOWN).map((a) => (
            <div key={a.key} className="bell-row needs">
              <Eyes lamp="attention" />
              <div className="bell-text">
                <div className="bell-name">{a.title}</div>
                {a.asked && <div className="small muted">asked <Ago at={a.asked} /></div>}
              </div>
              <Link to="/approvals" className="btn btn-sm" onClick={onClose}>
                Review
              </Link>
            </div>
          ))}
        </Group>
      )}
    </div>
  );
}

function Group({ name, count, to, noun, onClose, children }: { name: string; count: number; to: string; noun: [string, string]; onClose: () => void; children: ReactNode }) {
  return (
    <section className="bell-group" aria-label={name}>
      <div className="bell-group-head">
        <h3 className="small muted">{name}</h3>
        <Link to={to} className="small" aria-label={count ? `See all ${count} ${noun[count === 1 ? 0 : 1]}` : `See all ${noun[1]}`} onClick={onClose}>
          {count ? `See all ${count}` : "See all"}
        </Link>
      </div>
      {children}
    </section>
  );
}

function Failed({ lists }: { lists: { what: string; error: Error | null; refetch: () => unknown }[] }) {
  return lists.map(
    ({ what, error, refetch }) =>
      error && (
        <div key={what} className="bell-row" role="alert">
          <Eyes lamp="danger" />
          <div className="bell-text">
            <div>Couldn't load {what}</div>
            <div className="small muted">{visible(error.message)}</div>
          </div>
          <button type="button" className="btn btn-sm" aria-label={`Retry ${what}`} onClick={() => void refetch()}>
            Retry
          </button>
        </div>
      ),
  );
}

function HostRow({ host, owner, onTrust, onClose }: { host: Host; owner: boolean; onTrust: (hostId: string) => void; onClose: () => void }) {
  const state = hostState(host);
  const { id, name } = host.metadata;
  const first = keyPending(host);
  const reason = host.status.conditions?.find((c) => c.type === "Ready")?.reason ?? "";
  const seen = host.status.lastObservedAt;
  return (
    <div className="bell-row needs">
      <Eyes lamp={state.lamp} />
      <div className="bell-text">
        <div className="bell-name mono">{visible(name)}</div>
        <div className="small muted">
          {first ? "First SSH key, compare it once" : (shortReason(reason) ?? state.label)}
          {!first && seen && <> · <Ago at={seen} /></>}
        </div>
      </div>
      {first && owner ? (
        <button
          type="button"
          className="btn btn-sm"
          aria-label={`Check the key of ${visible(name)}`}
          onClick={() => {
            onClose();
            onTrust(id);
          }}
        >
          Check the key
        </button>
      ) : (
        <Link to={`/hosts/${id}`} className="btn btn-sm" aria-label={`${first ? "Open" : "See how to fix it:"} ${visible(name)}`} onClick={onClose}>
          {first ? "Open" : "See how to fix it"}
        </Link>
      )}
    </div>
  );
}

// The row's line says in words what the lamp says in colour.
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
