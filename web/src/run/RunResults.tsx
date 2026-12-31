// What a run did on each host: the hosts on the left, what the chosen one
// answered on the right. On a phone the answer opens under its host. Hosts
// that answered the same can be one row, so 50 hosts read as "3 hosts, failed"
// and "47 hosts, done".
import { useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import { Link, useSearchParams } from "react-router";
import type { Operation } from "../api";
import { Explained } from "../components/Explained";
import { Icon } from "../components/Icon";
import { Lamp } from "../components/Lamp";
import type { RunProgress } from "../live";
import { usePhone } from "../phone";
import { visible } from "../visible";
import { FactsTable, factRows } from "./FactsTable";
import { runActive, runFailed, targetLook } from "./states";
import { TargetOutput } from "./TargetOutput";
import { useMay } from "../may";

type Target = Operation["status"]["targets"][number];

// From so many hosts on, equal answers are one row from the start.
const MANY = 9;
// So many hosts of a row are named in it.
const NAMED = 3;

// Of equal answers, what needs somebody comes first and what is fine last.
const order = (state: string) => (runFailed(state) ? 0 : state === "Running" ? 1 : state === "Pending" ? 2 : state === "Succeeded" ? 4 : 3);

/** Nothing about the two is different, the reason of a failure included. */
function same(a: Target, b: Target, output: RunProgress["output"]): boolean {
  const [x, y] = [output[a.spec.hostId], output[b.spec.hostId]];
  return (
    a.state === b.state &&
    a.result?.exitCode === b.result?.exitCode &&
    a.result?.errorClass === b.result?.errorClass &&
    a.result?.explanation?.why === b.result?.explanation?.why &&
    !a.outputExpired === !b.outputExpired &&
    !x?.truncated === !y?.truncated &&
    (x?.stdout ?? "") === (y?.stdout ?? "") &&
    (x?.stderr ?? "") === (y?.stderr ?? "")
  );
}

/**
 * One row for each host, or one for all hosts with the same state, exit code
 * and output. Failed hosts are first; the others keep the order of the run
 * when each has its row, so the list stays still while they finish.
 */
export function resultRows(targets: Target[], output: RunProgress["output"], together: boolean): Target[][] {
  const rows = together ? groupSame(targets, output) : targets.map((target) => [target]);
  const rank = together ? order : (state: string) => (runFailed(state) ? 0 : 1);
  return rows.sort((a, b) => rank(a[0].state) - rank(b[0].state));
}

/** Hosts with the same state, exit code and output together, in the order of the run. Nobody can say that of output that is withheld. */
export function groupSame(targets: Target[], output: RunProgress["output"], withheld = false): Target[][] {
  if (withheld) return targets.map((target) => [target]);
  const rows: Target[][] = [];
  for (const target of targets) {
    const row = rows.find((r) => same(r[0], target, output));
    if (row) row.push(target);
    else rows.push([target]);
  }
  return rows;
}

/** The first of them by name, and how many more. */
export const someNames = (row: Target[]) =>
  row
    .slice(0, NAMED)
    .map((t) => t.spec.displayName)
    .join(", ") + (row.length > NAMED ? ` and ${row.length - NAMED} more` : "");

const ending = (target: Target) => {
  const code = target.result?.exitCode;
  return targetLook(target.state).label + (code ? ` · exit ${code}` : "");
};

/** The answer of a task other than a program is JSON: one value on each line. */
function readable(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

export function RunResults({ operation, progress }: { operation: Operation; progress: RunProgress }) {
  const { targets } = operation.status;
  const { output } = progress;
  const canSee = useMay().onHosts(targets.map((t) => t.spec.hostId));
  const [params, setParams] = useSearchParams();
  const [choice, setChoice] = useState<boolean>();
  const [opened, setOpened] = useState<string>();
  const phone = usePhone();
  const [closed, setClosed] = useState(false);
  const tapped = useRef<{ id: string; row: HTMLElement; top: number }>(undefined);
  const panel = useRef<HTMLElement>(null);
  const together = choice ?? targets.length >= MANY;
  const rows = useMemo(() => resultRows(targets, output, together), [targets, output, together]);
  const equal = useMemo(() => targets.length > NAMED && resultRows(targets, output, true).length < targets.length, [targets, output]);
  // The first host that failed opens, and stays open when more of them fail.
  const failed = rows.find((row) => runFailed(row[0].state));
  if (!opened && failed) setOpened(failed[0].spec.hostId);

  // The address keeps the chosen host, so a link opens on it. Until something
  // fails the first host of the run is open: the page must not jump each time
  // a host is done.
  const wanted = params.get("host") ?? opened ?? targets[0]?.spec.hostId;
  const shown = rows.find((row) => row.some((t) => t.spec.hostId === wanted)) ?? rows[0];
  const shownId = shown?.[0].spec.hostId;
  // On a phone the answer above the tapped host goes away: the host stays under the finger.
  useLayoutEffect(() => {
    const { id, row, top } = tapped.current ?? {};
    if (!row || id !== shownId) return;
    tapped.current = undefined;
    window.scrollBy(0, row.getBoundingClientRect().top - top!);
  }, [shownId, closed]);
  // While a run waits for approval, the card above names its hosts and nothing has an answer.
  if (targets.length === 0 || (phone && operation.status.state === "PendingApproval")) return null;
  const pick = (row: Target[], event: MouseEvent<HTMLElement>) => {
    const id = row[0].spec.hostId;
    if (phone) {
      tapped.current = { id, row: event.currentTarget, top: event.currentTarget.getBoundingClientRect().top };
      setClosed(row === shown && !closed);
    }
    setParams({ host: id }, { replace: true });
    if (!phone) panel.current?.scrollIntoView?.({ block: "nearest" });
  };
  const move = (event: KeyboardEvent<HTMLButtonElement>) => {
    const step = event.key === "ArrowDown" ? 1 : event.key === "ArrowUp" ? -1 : 0;
    const buttons = [...(event.currentTarget.closest("ul")?.querySelectorAll<HTMLButtonElement>("button") ?? [])];
    const next = step ? buttons[buttons.indexOf(event.currentTarget) + step] : undefined;
    if (!next) return;
    event.preventDefault();
    next.focus();
    next.click();
  };

  const inList = phone && targets.length > 1;
  const answer = <Answer panel={panel} row={shown} operation={operation} progress={progress} canSee={canSee} inList={inList} />;
  if (targets.length === 1) return answer;
  return (
    <div className="results">
      <section className="card results-list" aria-label="Hosts in this run">
        <header>
          <h2>{targets.length} hosts</h2>
          {equal && (
            <button type="button" className={together ? "chip on" : "chip"} aria-pressed={together} title="Hosts with the same state, exit code and output are one row" onClick={() => setChoice(!together)}>
              Group same results
            </button>
          )}
        </header>
        <ul>
          {rows.map((row) => {
            const [first] = row;
            const open = row === shown && !(phone && closed);
            const why = !(phone && open) && runFailed(first.state) && ((canSee && firstLine(output[first.spec.hostId])) || first.result?.explanation?.summary);
            return (
              <li key={first.spec.hostId}>
                <button type="button" className="result-row" aria-current={!phone && open ? "true" : undefined} aria-expanded={phone ? open : undefined} onClick={(e) => pick(row, e)} onKeyDown={move}>
                  <strong className={row.length === 1 ? "mono" : undefined}>{row.length === 1 ? first.spec.displayName : `${row.length} hosts`}</strong>
                  <Lamp state={targetLook(first.state).lamp} label={ending(first)} />
                  {row.length > 1 && <span className="small muted">{someNames(row)}</span>}
                  {why && <span className="small muted one-line">{why}</span>}
                  {phone && <Icon name="chevron" />}
                </button>
                {phone && open && answer}
              </li>
            );
          })}
        </ul>
      </section>
      {!phone && answer}
    </div>
  );
}

const firstLine = (text?: { stdout: string; stderr: string }) => visible((text?.stderr || text?.stdout || "").trim().split("\n")[0].slice(0, 200));

/** Why there is no output, when there is none. */
function silence(operation: Operation, target: Target, finished: boolean): string | undefined {
  const { state, approval } = operation.status;
  if (approval?.decision === "rejected" || approval?.decision === "expired") return "Nothing ran here.";
  if (state === "PendingApproval") return "Nothing has run yet. It starts when the run is approved.";
  if (target.state === "Pending") return runActive(state) ? "Not started yet." : "Nothing ran here.";
  if (target.state === "Running") return "Nothing printed so far.";
  if (target.state === "Cancelled") return "Nothing was printed before it was cancelled.";
  if (target.state === "Lost" || target.state === "Interrupted") return "No output came back.";
  // Until everything has arrived nobody knows, and a command that did not start prints nothing.
  return finished && target.result?.explanation?.ran !== "no" ? "It printed nothing." : undefined;
}

function Answer({
  panel,
  row,
  operation,
  progress,
  canSee,
  inList,
}: {
  panel: React.RefObject<HTMLElement | null>;
  row: Target[];
  operation: Operation;
  progress: RunProgress;
  canSee: boolean;
  /** Under its host, whose row already says the name and how it ended. */
  inList: boolean;
}) {
  const [target] = row;
  const { hostId, displayName } = target.spec;
  const text = progress.output[hostId];
  const task = operation.spec?.task?.name;
  const facts = task === "system.facts" && text?.stdout ? factRows(text.stdout) : undefined;
  const name = row.length === 1 ? displayName : `${row.length} hosts`;
  const stdout = text && task && task !== "exec.run" ? readable(text.stdout) : (text?.stdout ?? "");
  const printed = text && (text.stdout || text.stderr) && (
    // Keyed, so what was looked for in one host is not still looked for in the next.
    <TargetOutput key={hostId} host={name} stdout={stdout} stderr={text.stderr} partial={text.truncated} live={target.state === "Running"} />
  );
  const reason = !target.result?.explanation && target.result?.errorClass;
  const why = !canSee ? "Output is shown to operators and owners." : target.outputExpired ? "The output is no longer kept." : progress.withheld && !printed ? "You may not see the output." : !printed && silence(operation, target, progress.finished);
  return (
    <section ref={panel} className="card target answer" aria-label={name}>
      {!inList && (
        <header>
          <h2 className={row.length === 1 ? "mono" : undefined}>{row.length === 1 ? <Link to={`/hosts/${hostId}`}>{displayName}</Link> : printed ? `${name}, the same output` : name}</h2>
          <Lamp state={targetLook(target.state).lamp} label={ending(target)} />
          {reason && <span className="small muted">{reason}</span>}
        </header>
      )}
      {inList && reason && <p className="small muted">{reason}</p>}
      {row.length > 1 && (
        <details className="in-terminal same">
          <summary>Which {row.length} hosts</summary>
          <p className="mono small">
            {row.map((t, i) => (
              <span key={t.spec.hostId}>
                <Link to={`/hosts/${t.spec.hostId}`}>{t.spec.displayName}</Link>
                {i < row.length - 1 && ","}
              </span>
            ))}
          </p>
        </details>
      )}
      {target.result?.explanation && <Explained explanation={target.result.explanation} />}
      {facts ? (
        <>
          <FactsTable rows={facts} />
          <details className="in-terminal same">
            <summary>As the host sent it</summary>
            {printed}
          </details>
        </>
      ) : (
        printed
      )}
      {text?.truncated && <p className="small muted">Part of the output was not kept.</p>}
      {why && <p className="small muted">{why}</p>}
      {inList && row.length === 1 && (
        <p className="small">
          <Link to={`/hosts/${hostId}`}>Open {displayName}</Link>
        </p>
      )}
    </section>
  );
}
