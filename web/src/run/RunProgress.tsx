// What follows the button in the Run window: waiting for a yes, running, and how
// it ended, worst first.
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { api, type Operation } from "../api";
import { Ago } from "../components/Ago";
import { Explained } from "../components/Explained";
import { Icon } from "../components/Icon";
import { Lamp } from "../components/Lamp";
import { Took } from "../components/Took";
import { useWhere } from "../components/Where";
import type { RunProgress as Progress } from "../live";
import { useMay } from "../may";
import { useWho } from "../people";
import { usePhone } from "../phone";
import type { LampState } from "../status";
import { visible } from "../visible";
import { useOnlyOwner } from "./OnlyOwner";
import { didNotStart, headline, hostsWord, isUnknown, names, neverStarted, split, tally, type Target } from "./outcome";
import { groupSame, someNames } from "./RunResults";
import { LeftOutList, quote } from "./shared";
import { ShareRun } from "./ShareRun";
import { runActive, runCancellable, shortRun, targetLook, type StateLook } from "./states";
import { TargetOutput } from "./TargetOutput";

/** Up to so many hosts each have their own piece of the bar. */
const PIECES = 40;
/** So many answers at once: 200 different ones would stop the window. */
const ANSWERS = 20;
/** From so many hosts on, their list scrolls by itself. */
const LONG = 8;

export function RunProgress({
  operation,
  progress,
  byChoice,
  onBack,
  onRetry,
  onOther,
  onLeave,
}: {
  operation: Operation;
  progress: Progress;
  /** No rule asked for approval: the person did. */
  byChoice: boolean;
  /** Back to the form, still filled in; nothingRan also keeps what belongs to one run. */
  onBack: (nothingRan: boolean) => void;
  onRetry: () => void;
  /** The form with these hosts and no command. */
  onOther: (hostIds: string[]) => void;
  onLeave: () => void;
}) {
  const { state, targets } = operation.status;
  const phone = usePhone();
  const queries = useQueryClient();
  const active = runActive(state);
  const waiting = state === "PendingApproval";
  const never = neverStarted(operation);
  // The bell, the Approvals page and the lists of runs show it too.
  useEffect(() => {
    for (const queryKey of [["runs"], ["approvals"], ["palette-runs"]]) void queries.invalidateQueries({ queryKey });
  }, [queries, state]);

  const cancel = useMutation({
    mutationFn: () => api.cancelRun(operation.id),
    // Nothing ran, so there is nothing to look at. Approved a moment before, it runs, and the window stays.
    onSuccess: (after) => {
      if (waiting && neverStarted(after)) onBack(true);
    },
  });

  const environments = useWhere(targets.map((t) => t.spec.hostId));
  const argv = operation.spec?.task?.input?.argv;
  const bad = targets.filter((t) => !never && ["Failed", "TimedOut", "Interrupted", "Lost", "Cancelled"].includes(t.state));
  const problems = groupSame(bad, progress.output, progress.withheld).sort((a, b) => rank(a[0]) - rank(b[0]));
  // While hosts print, each keeps its own place: together they would part and meet with every line.
  const rest = targets.filter((t) => !bad.includes(t));
  const ended = groupSame(rest.filter((t) => t.state === "Succeeded"), progress.output, progress.withheld);
  const fine = rest.flatMap((t) => (t.state === "Succeeded" ? ended.filter((row) => row[0] === t) : [[t]]));
  const plan = split(operation);
  const retry = !active && !never && !!argv?.length && plan.again.length > 0;
  const left = retry ? [...plan.unknown, ...plan.cancelled] : [];
  const seconds = operation.spec?.task?.timeoutSeconds;
  const answers = <Answers rows={fine} progress={progress} />;
  const done = targets.filter((t) => t.state === "Succeeded");

  return (
    <>
      <header className="drawer-head">
        <h2 className="heading">{headline(operation)}</h2>
        {environments.length > 0 && <span className="small muted">{environments.map((e) => e.name).join(", ")}</span>}
        <button type="button" className="icon-button" aria-label="Close" onClick={onLeave}>
          <Icon name="close" />
        </button>
      </header>
      <div className="run-body run-after">
        <div className="run-what">
          {argv && <p className="mono run-line">{visible(argv.map(quote).join(" "))}</p>}
          {!waiting && !never && <Bar targets={active ? targets : [...problems.flat(), ...fine.flat()]} />}
          <p className="small muted">
            {waiting ? (
              <>
                Asked <Ago at={operation.createdAt} />, for {hostsWord(targets.length)}
              </>
            ) : (
              tally(operation)
            )}
            {operation.startedAt && (
              <>
                {" · "}
                <Took startedAt={operation.startedAt} finishedAt={operation.finishedAt} state={state} label="took " />
              </>
            )}
            {" · "}
            <span className="mono" title={operation.id}>
              {shortRun(operation.id)}
            </span>
          </p>
          {operation.spec?.template && (
            <p className="small muted">
              From template <span className="mono">{operation.spec.template.name}</span>, revision {operation.spec.template.revision}
            </p>
          )}
          {operation.spec?.leftOut && <LeftOutList hosts={operation.spec.leftOut} />}
        </div>

        {progress.lost && (
          <p className="alert" role="alert">
            Live updates are paused; trying again. You can also run <code>machinarchy run {operation.id}</code>.
          </p>
        )}
        {cancel.error && (
          <p className="alert" role="alert">
            {cancel.error.message}
          </p>
        )}
        {waiting && <Waiting operation={operation} byChoice={byChoice} onLeave={onLeave} />}
        {never && <Never operation={operation} why={never} />}

        {(active || never || problems.length === 0) && <Hosts targets={targets} say={waiting ? "Not started" : never ? "Nothing ran" : undefined} />}
        <Some noun="results">
          {problems.map((row) => (
            <Problem key={row[0].spec.hostId} row={row} progress={progress} seconds={seconds} onOther={onOther} onLeave={onLeave} />
          ))}
        </Some>
        {!waiting && !never && (active || problems.length === 0 ? answers : done.length > 0 && <Fine targets={done}>{answers}</Fine>)}
      </div>

      <footer className="run-foot">
        <div className="run-acts run-after-acts">
          <p className="small muted run-say">
            {waiting
              ? "You can close this. The page of the run shows the answer."
              : active
                ? state === "CancelRequested"
                  ? "You can close this."
                  : "You can close this. It keeps running."
                : left.length > 0 && `Retry leaves out ${someNames(left)}.`}
          </p>
          {runCancellable(state) && (
            <button type="button" className="btn btn-ghost" data-stops disabled={cancel.isPending || cancel.isSuccess} onClick={() => cancel.mutate()}>
              Cancel the run
            </button>
          )}
          {!active && (
            <button type="button" className="btn btn-ghost" onClick={() => onBack(!!never)}>
              {phone ? "New run" : "Run something else"}
            </button>
          )}
          <Link to={`/runs/${operation.id}`} className="btn" onClick={onLeave}>
            {phone && !active ? "Run page" : "Open the run page"}
          </Link>
          {retry && (
            <button type="button" className="btn btn-primary" onClick={onRetry}>
              Retry on {plan.again.length === 1 ? names(plan.again) : hostsWord(plan.again.length)}
            </button>
          )}
        </div>
      </footer>
    </>
  );
}

// What failed is first, then what nobody knows, then what was cancelled.
const rank = (target: Target) => (isUnknown(target) ? 1 : target.state === "Cancelled" ? 2 : 0);

/** How the window names one host: an unknown result is not a failure. */
const look = (target: Target): StateLook => (isUnknown(target) ? { lamp: "attention", label: "Result unknown" } : targetLook(target.state));

/** One piece for each host, or for many hosts one bar in parts. The words beside it say the same. */
function Bar({ targets }: { targets: Target[] }) {
  const lamps = targets.map((t) => look(t).lamp);
  const parts: { lamp: LampState; n: number }[] =
    targets.length <= PIECES
      ? lamps.map((lamp) => ({ lamp, n: 1 }))
      : (["danger", "attention", "done", "working", "idle"] as const).map((lamp) => ({ lamp, n: lamps.filter((l) => l === lamp).length })).filter((p) => p.n > 0);
  return (
    <div className="run-bar" aria-hidden="true">
      {parts.map((part, i) => (
        <span key={i} className={`run-bar-${part.lamp}`} style={{ flexGrow: part.n }} />
      ))}
    </div>
  );
}

/** "15:42", with the day when that is not today. */
function clock(at: string): string {
  const date = new Date(at);
  const today = date.toDateString() === new Date().toDateString();
  return date.toLocaleString(undefined, today ? { timeStyle: "short" } : { dateStyle: "medium", timeStyle: "short" });
}

function Waiting({ operation, byChoice, onLeave }: { operation: Operation; byChoice: boolean; onLeave: () => void }) {
  const { owner } = useMay();
  const { confirms } = useOnlyOwner(operation.id, true, { error: null, variables: undefined });
  const until = operation.status.approval?.expiresAt;
  const end = until && (
    <>
      {" "}
      If nobody answers by <time dateTime={until}>{clock(until)}</time>, it is cancelled.
    </>
  );
  return (
    <section className="run-card must" aria-label="Approval">
      <p className="run-card-title">
        <Lamp state="attention" label="" />
        <strong>{confirms ? "It needs your code" : `${owner ? "Another owner" : "An owner"} has to say yes`}</strong>
      </p>
      {confirms ? (
        <p>
          Nothing has started. You are the only owner, so nobody else can say yes.{" "}
          <Link to={`/runs/${operation.id}`} onClick={onLeave}>
            Confirm it with a fresh code
          </Link>
          .{end}
        </p>
      ) : (
        <>
          <p>
            Nothing has started. They see it at their bell, and on its page this exact command and these hosts.{end}
            {byChoice && " You asked for this yourself, so you can cancel it and run without asking."}
          </p>
          <ShareRun id={operation.id} short />
        </>
      )}
    </section>
  );
}

/** Turned down, not answered or cancelled while the window was open. */
function Never({ operation, why }: { operation: Operation; why: "rejected" | "expired" | "cancelled" }) {
  const who = useWho();
  const { approval } = operation.status;
  // Only owners decide, also where the name is not for this person to read.
  const by = approval?.decidedByUserId ? who({ userId: approval.decidedByUserId }, true).replace("Another member", "An owner") : "An owner";
  return (
    <section className="run-card" aria-label="Why nothing ran">
      <p className="run-card-title">
        <Lamp state="idle" label="" />
        <strong>{why === "rejected" ? "Rejected: nothing ran." : why === "expired" ? "Nobody decided in time: nothing ran." : "Cancelled before it started: nothing ran."}</strong>
      </p>
      {why === "rejected" && (
        <p>
          {by} said no
          {approval?.decidedAt && (
            <>
              {" "}
              <Ago at={approval.decidedAt} />
            </>
          )}
          .{approval?.note && <> They wrote: {visible(approval.note)}</>}
        </p>
      )}
    </section>
  );
}

function Hosts({ targets, say }: { targets: Target[]; say?: string }) {
  const long = targets.length > LONG;
  return (
    <ul className={long ? "run-list run-rows run-results long" : "run-list run-rows run-results"} aria-label="Hosts" tabIndex={long ? 0 : undefined}>
      {targets.map((t) => {
        const state = look(t);
        return (
          <li key={t.spec.hostId} className="run-row">
            <span className="run-row-name mono">{t.spec.displayName}</span> <Lamp state={say ? "idle" : state.lamp} label={say ?? state.label} />
          </li>
        );
      })}
    </ul>
  );
}

/** The first of many, and a button for more. */
function Some({ children, noun }: { children: ReactNode[]; noun: string }) {
  const [shown, setShown] = useState(ANSWERS);
  const rest = children.length - shown;
  return (
    <>
      {children.slice(0, shown)}
      {rest > 0 && (
        <button type="button" className="btn btn-sm run-more" onClick={() => setShown(shown + ANSWERS)}>
          Show {Math.min(rest, ANSWERS)} more of {children.length} {noun}
        </button>
      )}
    </>
  );
}

/** Every name of a row that names only the first. */
function AllNames({ row }: { row: Target[] }) {
  if (someNames(row) === names(row)) return null;
  return (
    <details className="in-terminal">
      <summary>Which {row.length} hosts</summary>
      <p className="mono small">{names(row)}</p>
    </details>
  );
}

/** What is not there of the output, in words. */
function Missing({ target, progress }: { target: Target; progress: Progress }) {
  const { stdout, stderr } = progress.output[target.spec.hostId] ?? {};
  return (
    <>
      {progress.withheld && target.result?.explanation?.ran !== "no" && <p className="small muted">You may not see {stdout || stderr ? "more of " : ""}the output.</p>}
      {progress.output[target.spec.hostId]?.truncated && <p className="small muted">Part of the output was not kept.</p>}
      {target.outputExpired && <p className="small muted">The output is no longer kept.</p>}
    </>
  );
}

/** What one host answered, or several that answered the same. */
function Answers({ rows, progress }: { rows: Target[][]; progress: Progress }) {
  const text = (row: Target[]) => progress.output[row[0].spec.hostId];
  const said = rows.filter((row) => text(row)?.stdout || text(row)?.stderr || row[0].outputExpired || text(row)?.truncated);
  // Until everything has arrived nobody knows.
  const quiet = progress.finished || progress.withheld ? rows.filter((row) => row[0].state === "Succeeded" && !said.includes(row)).flat() : [];
  return (
    <>
      <Some noun="answers">
        {said.map((row) => {
          const [target] = row;
          const { stdout = "", stderr = "", truncated = false } = text(row) ?? {};
          return (
            <section key={target.spec.hostId} className="run-part run-answer" aria-label={`Answer of ${someNames(row)}`}>
              <div className="run-part-head">
                <h3>
                  {row.length > 1 ? `The same answer from ${hostsWord(row.length)}` : "Answer"} <span className="small muted mono">{someNames(row)}</span>
                </h3>
              </div>
              <AllNames row={row} />
              {(stdout || stderr) && (
                <div className="card target">
                  <TargetOutput host={someNames(row)} stdout={stdout} stderr={stderr} partial={truncated} live={target.state === "Running"} />
                </div>
              )}
              <Missing target={target} progress={progress} />
            </section>
          );
        })}
      </Some>
      {quiet.length > 0 && (
        <p className="small muted">
          {progress.withheld ? (
            <>
              You may not see the output of <span className="mono">{someNames(quiet)}</span>.
            </>
          ) : (
            <>
              <span className="mono">{someNames(quiet)}</span> printed nothing, which is normal for many commands.
            </>
          )}
        </p>
      )}
    </>
  );
}

/** What happened, when the server has no explanation for it. */
function inWords(row: Target[], printed: boolean, finished: boolean, seconds?: number): string {
  const [{ state, result }] = row;
  const said = printed ? (row.length > 1 ? ` ${row.length === 2 ? "Both" : `All ${row.length}`} hosts said the same:` : " This is what it said:") : finished ? " It printed nothing." : "";
  if (isUnknown(row[0])) return "Nobody can say how it ended. It may have run, or not. Look at the host before you run it again.";
  if (state === "Cancelled") return `It was cancelled. If it had started, it may have run in part.${printed ? said : ""}`;
  if (state === "TimedOut") return `It was still running after ${seconds ? `${seconds} seconds` : "its time limit"}, so it was stopped.${said}`;
  if (result?.exitCode) return `The command ran and ended with an error.${said}`;
  return `It failed${result?.errorClass ? `: ${result.errorClass}` : ""}.${printed ? said : ""}`;
}

/** Hosts where it went wrong the same way. */
function Problem({ row, progress, seconds, onOther, onLeave }: { row: Target[]; progress: Progress; seconds?: number; onOther: (hostIds: string[]) => void; onLeave: () => void }) {
  const [target] = row;
  const { hostId, displayName } = target.spec;
  const state = look(target);
  const { stdout = "", stderr = "", truncated = false } = progress.output[hostId] ?? {};
  const printed = !!(stdout || stderr);
  const explanation = target.result?.explanation;
  const code = target.result?.exitCode;
  const who = someNames(row);
  return (
    <section className={`run-card bad ${state.lamp}`} aria-label={`${state.label}: ${who}`}>
      <header>
        <h3 className="mono">{who}</h3>
        <Lamp state={state.lamp} label={state.label} />
        <span className="small muted">{code !== undefined ? `exit code ${code}` : didNotStart([target]) && "did not start"}</span>
      </header>
      <AllNames row={row} />
      {explanation ? <Explained explanation={explanation} /> : <p>{inWords(row, printed, progress.finished && !progress.withheld, seconds)}</p>}
      {printed && (
        <div className="target">
          <TargetOutput host={who} stdout={stdout} stderr={stderr} partial={truncated} errorsFirst />
        </div>
      )}
      <Missing target={target} progress={progress} />
      <p className="run-links small">
        <button type="button" className="link" onClick={() => onOther(row.map((t) => t.spec.hostId))}>
          Run another command {row.length === 1 ? `on ${displayName}` : "there"}
        </button>
        {row.length === 1 && (
          <Link to={`/hosts/${hostId}`} onClick={onLeave}>
            Open the host
          </Link>
        )}
      </p>
    </section>
  );
}

/** The hosts where it worked, in one line that opens. */
function Fine({ targets, children }: { targets: Target[]; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className="run-hosts run-fine" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Lamp state="done" label={`Done on ${hostsWord(targets.length)}`} />
        <span className="run-hosts-names mono muted">{names(targets)}</span>
        <span className="small run-fine-word">{open ? "Hide" : "Show"}</span>
      </button>
      {open && children}
    </>
  );
}
