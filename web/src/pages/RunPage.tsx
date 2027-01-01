import { useMutation, useQuery } from "@tanstack/react-query";
import { Fragment, useEffect, useState } from "react";
import { Link, Navigate, useParams } from "react-router";
import { api, ApiError, type Operation } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { useWhere, Where } from "../components/Where";
import { useRunEvents } from "../live";
import { useWho } from "../people";
import { Approval, useDecision } from "../run/Approval";
import { PREPARE, Preparation } from "../run/Preparation";
import { NotRetried, RetryFailed } from "../run/RetryFailed";
import { RunResults } from "../run/RunResults";
import type { StartCommand } from "../run/command";
import { useMay } from "../may";
import { CommandPreview, LeftOutList, useCanRun } from "../run/shared";
import { hostCounts, runActive, runCancellable, runFailed, runLook, runTitle as listedTitle, shortRun, shortRunPrefix, taskName } from "../run/states";
import { visible } from "../visible";
import { Ago } from "../components/Ago";
import { Took } from "../components/Took";

export function RunPage() {
  const { id = "" } = useParams();
  const prefix = shortRunPrefix(id);
  return prefix === undefined ? <WholeRun id={id} /> : <ShortRun key={prefix} prefix={prefix} />;
}

/** The fewest characters of an ID that are looked up, as in the CLI. */
const PREFIX_MIN = 6;

/**
 * Finds the run a short ID means among the newest runs, as the CLI does. The
 * list holds only what this person may see, so a run out of sight reads like one
 * that does not exist.
 */
function ShortRun({ prefix }: { prefix: string }) {
  const whole = prefix.length === 36;
  const short = `r-${prefix}`;
  const query = useQuery({
    queryKey: ["run-prefix", prefix],
    queryFn: async () => (await api.newestRuns()).filter((run) => run.id.toLowerCase().startsWith(prefix)),
    enabled: !whole && prefix.length >= PREFIX_MIN,
  });
  const found = query.data ?? [];
  if (whole) return <Navigate to={`/runs/${prefix}`} replace />;
  if (found.length === 1) return <Navigate to={`/runs/${found[0].id}`} replace />;

  return (
    <div className="page">
      <nav aria-label="Breadcrumb" className="crumbs small muted">
        <Link to="/runs">Runs</Link> / <span className="mono">{short}</span>
      </nav>
      <h1 className="title mono">{short}</h1>
      {query.isLoading ? (
        <Spinner size="sm" label="Looking up the run…" />
      ) : query.error ? (
        <Failure title="Couldn't look up this run" error={query.error} onRetry={() => void query.refetch()} />
      ) : found.length === 0 ? (
        <p>
          There is no run with this ID. A finished run is deleted after its retention, and a short ID is looked up only among the{" "}
          {api.newestRunsLimit} newest runs.
        </p>
      ) : (
        <>
          <p>
            {found.length} runs start with {short}. Choose one:
          </p>
          <ul>
            {found.map((run) => (
              <li key={run.id}>
                <Link className="mono" to={`/runs/${run.id}`}>
                  {run.id}
                </Link>{" "}
                {listedTitle(run)}, <Ago at={run.createdAt} />
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function WholeRun({ id }: { id: string }) {
  const query = useQuery({ queryKey: ["run", id], queryFn: () => api.run(id) });
  const missing = query.error instanceof ApiError && query.error.status === 404;

  return (
    <div className="page">
      <nav aria-label="Breadcrumb" className="crumbs small muted">
        <Link to="/runs">Runs</Link> / <span className="mono" title={id}>{shortRun(id)}</span>
      </nav>
      <h1 className="title">{runTitle(query.data) ?? <span className="mono">{shortRun(id)}</span>}</h1>
      {query.data ? (
        // Keyed, so nothing of one run shows under another.
        <Follow key={id} initial={query.data} />
      ) : query.isPending ? (
        <Spinner size="sm" label="Loading run…" />
      ) : missing ? (
        <p>There is no run with this ID. A finished run is deleted after its retention.</p>
      ) : (
        query.error && <Failure title="Couldn't load this run" error={query.error} onRetry={() => void query.refetch()} />
      )}
    </div>
  );
}

/** The command in plain words, when the run's spec carries it (a reader's does not). */
function runTitle(operation?: Operation): string | undefined {
  const argv = operation?.spec?.task?.input?.argv;
  if (argv?.length) return `Run ${argv.join(" ")}`;
  const task = operation?.spec?.task?.name;
  return task && task !== "exec.run" ? taskName(task) : undefined;
}

/** The same command and limits again; only a program can be repeated here. */
function again(operation: Operation): StartCommand | undefined {
  const task = operation.spec?.task;
  if (!task?.input?.argv?.length) return undefined;
  const { concurrency = 0 } = operation.spec ?? {};
  return {
    argv: task.input.argv,
    timeoutSeconds: task.timeoutSeconds,
    detach: task.input.detach ?? false,
    atOnce: concurrency > 0 && concurrency < operation.status.targets.length ? concurrency : undefined,
  };
}

/** One segment per host: green done, red not, grey for the rest. */
function ResultBar({ targets }: { targets: Operation["status"]["targets"] }) {
  if (targets.length === 0) return null;
  const done = targets.filter((t) => t.state === "Succeeded").length;
  const failed = targets.filter((t) => runFailed(t.state)).length;
  return (
    <div className="result-bar" role="img" aria-label={`${done} of ${targets.length} hosts done, ${failed} failed`}>
      {targets.map((t) => (
        <span key={t.spec.hostId} className={t.state === "Succeeded" ? "seg ok" : runFailed(t.state) ? "seg bad" : "seg"} />
      ))}
    </div>
  );
}

/** The command argument by argument, and the limits it ran with. */
function WhatRan({ operation }: { operation: Operation }) {
  const task = operation.spec?.task;
  if (!task?.input?.argv?.length) return null;
  const { concurrency = 0 } = operation.spec ?? {};
  const limits = [
    `up to ${task.timeoutSeconds} s on each host`,
    concurrency > 0 && concurrency < operation.status.targets.length && `${concurrency} ${concurrency === 1 ? "host" : "hosts"} at a time`,
    task.input.detach && "keeps running after the connection closes",
  ].filter(Boolean);
  return (
    <details className="in-terminal what-ran">
      <summary>The exact command</summary>
      <CommandPreview argv={task.input.argv} />
      <p className="small muted">No shell, {limits.join(" · ")}</p>
    </details>
  );
}

function CopyCli({ command }: { command: string }) {
  const [result, setResult] = useState("");
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(command))
      .then(
        () => setResult("Copied"),
        () => setResult("Couldn't copy"),
      );
  return (
    <button type="button" className="btn btn-ghost for-terminal" onClick={() => void copy()}>
      {result || "Copy CLI"}
    </button>
  );
}

function Follow({ initial }: { initial: Operation }) {
  const progress = useRunEvents(initial.id);
  const operation = progress.operation ?? initial;
  const canRun = useCanRun();
  const { me, openRun, setOwnTitle } = useShell();
  const { onHosts } = useMay();
  const decision = useDecision();
  const cancel = useMutation({ mutationFn: () => api.cancelRun(initial.id) });
  const retries = useQuery({ queryKey: ["run-retries", initial.id], queryFn: () => api.retries(initial.id) });
  const retryOf = operation.spec?.retryOf;
  const state = runLook(operation.status.state);
  // Someone who went to another tab reads there how the run ended.
  const ownTitle = runActive(operation.status.state) ? `Run ${shortRun(operation.id)}` : `${state.label}: ${shortRun(operation.id)}`;
  useEffect(() => {
    setOwnTitle(ownTitle);
    return () => setOwnTitle(undefined);
  }, [ownTitle, setOwnTitle]);
  const repeat = again(operation);
  const hostIds = operation.status.targets.map((t) => t.spec.hostId);
  // A new try of what this person may not run is a new request.
  const asks = me.runRequests === true && !!repeat && !onHosts(hostIds);
  const mine = operation.requested && operation.createdBy?.userId === me.id;
  const approval = operation.status.approval;
  const held = approval?.decision;
  const who = useWho();
  const where = useWhere(operation.status.targets.map((t) => t.spec.hostId));
  const neverStarted =
    held === "rejected" ? "Rejected: nothing ran." : held === "expired" ? "Nobody decided in time: nothing ran." : "";
  const startedYet = !neverStarted && operation.status.state !== "PendingApproval";
  const counts: Record<string, number> = {};
  for (const target of operation.status.targets) counts[target.state] = (counts[target.state] ?? 0) + 1;

  return (
    <>
      <header className="page-head">
        <div>
          <Lamp state={state.lamp} label={state.label} />
          <p className="small muted">
            {hostCounts(counts)}
            {operation.createdAt && <> · {startedYet ? "started" : "asked"} <Ago at={operation.createdAt} /></>}
            {operation.startedAt && (operation.finishedAt || runActive(operation.status.state)) && (
              <>
                {" · "}
                <Took startedAt={operation.startedAt} finishedAt={operation.finishedAt} state={operation.status.state} label="took " />
              </>
            )}
          </p>
          {/* Who asked and who said yes: what the product is for. */}
          {operation.createdBy && operation.status.state !== "PendingApproval" && (
            <p className="small muted">
              Asked by <span className="ink">{operation.scheduleId ? "a schedule" : who(operation.createdBy)}</span>
              {(held === "approved" || held === "confirmed" || held === "rejected") && approval?.decidedByUserId && (
                <>
                  {" · "}
                  {held} by <span className="ink">{who({ userId: approval.decidedByUserId })}</span> <Ago at={approval.decidedAt} />
                  {approval.note && <> ({visible(approval.note)})</>}
                </>
              )}
              {where.length > 0 && (
                <>
                  {" · "}
                  {operation.status.targets.length} {operation.status.targets.length === 1 ? "host" : "hosts"}
                  <Where environments={where} />
                </>
              )}
            </p>
          )}
          {operation.spec?.reason && operation.status.state !== "PendingApproval" && <p className="small">Reason: {visible(operation.spec.reason)}</p>}
          {operation.spec?.leftOut && <LeftOutList hosts={operation.spec.leftOut} />}
          {operation.spec?.template && (
            <p className="small muted">
              From template <span className="mono">{operation.spec.template.name}</span>, revision {operation.spec.template.revision}
            </p>
          )}
          {retryOf && (
            <p className="small muted">
              Retry of{" "}
              <Link to={`/runs/${retryOf}`} className="mono" title={retryOf}>
                {shortRun(retryOf)}
              </Link>
            </p>
          )}
          {!!retries.data?.length && (
            <p className="small muted">
              Retried by{" "}
              {retries.data.map((r, i) => (
                <Fragment key={r.id}>
                  {i > 0 && ", "}
                  <Link to={`/runs/${r.id}`} className="mono" title={r.id}>
                    {shortRun(r.id)}
                  </Link>
                </Fragment>
              ))}
            </p>
          )}
        </div>
        <div className="actions">
          <CopyCli command={`machinarchy run ${shortRun(operation.id)}`} />
          {(canRun || asks) && !runActive(operation.status.state) && repeat && operation.status.targets.length > 0 && (
            <button type="button" className="btn" onClick={() => openRun(hostIds, repeat)}>
              Run again
            </button>
          )}
          {(canRun || mine) && runCancellable(operation.status.state) && (
            <button type="button" className="btn" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
              Cancel run
            </button>
          )}
          {!neverStarted && <RetryFailed operation={operation} onAsk={asks ? (ids) => openRun(ids, repeat) : undefined} />}
        </div>
      </header>
      {/* While it waits, the card below shows it. */}
      {operation.status.state !== "PendingApproval" && <WhatRan operation={operation} />}
      {operation.status.state !== "PendingApproval" && operation.spec?.task?.name === PREPARE && operation.spec.task.input?.lists && (
        <details className="in-terminal what-ran">
          <summary>What it was to change</summary>
          <Preparation operation={operation} />
        </details>
      )}
      <ResultBar targets={operation.status.targets} />
      {/* While it waits, the card below says it. */}
      {decision.error && operation.status.state !== "PendingApproval" && (
        <p className="alert" role="alert">
          {decision.error.message}
        </p>
      )}
      {operation.status.state === "PendingApproval" && (
        <section className="card needs note approval single" aria-label="Approval">
          <p>{operation.requested ? "Waiting for an owner to say yes or no." : "Waiting for another person to approve this run."}</p>
          <Approval operation={operation} decision={decision} />
        </section>
      )}
      {neverStarted && <p className="small muted">{neverStarted}</p>}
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
      {!neverStarted && <NotRetried operation={operation} />}
      <RunResults operation={operation} progress={progress} />
    </>
  );
}
