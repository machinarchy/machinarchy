// What hosts prepare changes: every line of every host, none shortened.
import type { AllowLine, Operation, PrepareList } from "../api";
import { visible } from "../visible";

export const PREPARE = "executor.prepare";

/** How many hosts one confirmation by the only owner covers. */
export const MAX_PREPARE_ALONE = 10;

/** What the only owner types: the host, for several the assignment, without one their number. */
export function confirmWord(operation: Operation) {
  const hosts = operation.status.targets;
  const assignments = operation.spec?.task?.input?.assignments ?? [];
  if (hosts.length === 1) return hosts[0].spec.displayName;
  return assignments.length === 1 ? assignments[0].name : String(hosts.length);
}

const about: Record<string, string> = {
  hand: "written by hand",
  machinarchy: "by hosts prepare",
  assignment: "for the assignment",
  allow: "with --allow",
};

function state(list: PrepareList, remove: boolean) {
  if (remove) {
    return list.afterSha256 === "none"
      ? "The root service and its list are taken away."
      : "The root service is taken away; what was written by hand stays in the file.";
  }
  if (!list.service) return "Not prepared yet: the root service is installed.";
  if (!list.add.length && !list.drop.length) return "Prepared: gets the server's program and key, its list stays.";
  return "Prepared.";
}

function Lines({ title, lines }: { title: string; lines: AllowLine[] }) {
  if (lines.length === 0) return null;
  return (
    <>
      <p className="label">{title}</p>
      <ul className="small" aria-label={title}>
        {lines.map((line) => (
          <li key={line.line}>
            <span className="mono">{visible(line.line)}</span>{" "}
            {about[line.from] && <span className="muted">{about[line.from]}</span>}
            {line.root && <strong> amounts to root</strong>}
          </li>
        ))}
      </ul>
    </>
  );
}

export function Preparation({ operation }: { operation: Operation }) {
  const input = operation.spec?.task?.input;
  const lists = input?.lists ?? [];
  const names = new Map(operation.status.targets.map((t) => [t.spec.hostId, t.spec.displayName]));
  return (
    <>
      <p>
        Prepares hosts for tasks that need root. It signs in once with the access entry{" "}
        {input?.access ? (
          <>
            <strong>{visible(input.access.name)}</strong>, login <span className="mono">{visible(input.access.user)}</span>, revision {input.access.revision}
          </>
        ) : (
          <span className="mono">{visible(input?.profile ?? "")}</span>
        )}
        , which has sudo.
      </p>
      {!!input?.assignments?.length && (
        <p className="small muted">For {input.assignments.map((a) => `${visible(a.name)}, revision ${a.revision}`).join("; ")}</p>
      )}
      {lists.map((list) => {
        const hosts = list.hosts.map((id) => visible(names.get(id) ?? id)).join(", ");
        return (
          <section key={list.hosts.join()} className="item" aria-label={`List of ${hosts}`}>
            <h3 className="mono">{hosts}</h3>
            <p className="small">{state(list, input?.remove ?? false)}</p>
            <p className="small">
              Login <span className="mono">{visible(list.login.user)}</span>{" "}
              {input?.remove ? "may no longer use the root service" : "may use the root service"}{" "}
              <span className="muted">(access entry of the host, revision {list.login.revision})</span>
            </p>
            <Lines title="Stays" lines={list.keep} />
            <Lines title="Is added" lines={list.add} />
            <Lines title="Is taken out" lines={list.drop.map((line) => ({ line, from: "" }))} />
          </section>
        );
      })}
      {lists.some((list) => list.add.length > 0) && (
        <p>These lines stay. From then on Machinarchy can change what they name as root, also with other content than today.</p>
      )}
      {lists.some((list) => list.add.some((line) => line.root)) && (
        <p className="alert">A line marked “amounts to root” is a known way to all of root. Other lines can lead there too.</p>
      )}
    </>
  );
}
