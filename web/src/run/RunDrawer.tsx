import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Operation, type RunPreview } from "../api";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { environmentsOf, Where } from "../components/Where";
import { useRunEvents } from "../live";
import { compareHosts, hostState } from "../status";
import { ApprovalBox, asksFirst, isBlocked } from "./ApprovalBox";
import { asksForRole, useAsking } from "./asking";
import { Careful } from "./Careful";
import { caution } from "./caution";
import { shellWord, splitCommand, type StartCommand } from "./command";
import { useForecast } from "./forecast";
import { HowToRun, settle, usualConcurrency, type How, type Usual } from "./HowToRun";
import { headline, hostsWord, names as namesOf, split } from "./outcome";
import { RunProgress } from "./RunProgress";
import {
  CANNOT_RUN,
  ConfirmEnvironment,
  CopyCli,
  LeftOut,
  LeftOutList,
  pickedRule,
  quote,
  ReasonField,
  reasonBody,
  SubmitError,
  useCanRun,
  useConfirmation,
  useGuard,
  useRunTargets,
  useSubmitRun,
} from "./shared";
import { runActive, shortRun } from "./states";
import { visible } from "../visible";
import { paramsOf, pin, revisionQuery, WhatToRun, type Picked } from "./WhatToRun";
import { WhereToRun } from "./WhereToRun";

/** The form as a retry of this run fills it in. */
function retryForm(run: Operation) {
  const task = run.spec?.task;
  const { concurrency } = run.spec ?? {};
  const detach = task?.input?.detach ?? false;
  const how: How = {
    seconds: task?.timeoutSeconds?.toString(),
    // The usual number stays unsaid, as when the run was started.
    atOnce: concurrency && concurrency !== Math.min(run.status.targets.length, usualConcurrency(detach)) ? String(concurrency) : "",
    watch: detach,
  };
  return { argv: task?.input?.argv ?? [], how, ids: split(run).again.map((t) => t.spec.hostId) };
}

export function RunDrawer({
  initialHostIds,
  command,
  templateId,
  onClose,
}: {
  initialHostIds: string[];
  /** Opens ready to run this, as "Run again" does. */
  command?: StartCommand;
  /** Opens with this template picked, as its Run button does. */
  templateId?: string;
  onClose: () => void;
}) {
  const { hosts, environment, environments } = useShell();
  const canRun = useCanRun();
  const { canStart, mustAsk } = useAsking();
  const [hostIds, setHostIds] = useState(initialHostIds);
  const [text, setText] = useState(command ? command.argv.map(quote).join(" ") : "");
  const [template, setTemplate] = useState<Picked>();
  const [wanted, setWanted] = useState(templateId);
  const [values, setValues] = useState<Record<string, string>>({});
  const [how, setHow] = useState<How>({ seconds: command?.timeoutSeconds?.toString(), atOnce: command?.atOnce ? String(command.atOnce) : "", watch: command?.detach });
  const [reason, setReason] = useState("");
  const [ask, setAsk] = useState(false);
  const [open, setOpen] = useState<"what" | "where" | "how" | undefined>(command || templateId ? undefined : "what");
  // The finished run whose failed hosts the form was filled in with.
  const [failed, setFailed] = useState<Operation>();
  const [byChoice, setByChoice] = useState(false);
  const confirmation = useConfirmation();

  const templates = useQuery({ queryKey: ["run-templates"], queryFn: api.runTemplates });
  if (wanted && templates.data) {
    // The revision is pinned when it is picked.
    const found = templates.data.find((t) => t.id === wanted);
    setWanted(undefined);
    if (found) setTemplate(pin(found));
  }
  // Only those who may run may read what a template runs.
  const revision = useQuery({ ...revisionQuery(template?.id ?? "", template?.revision ?? 0), enabled: canRun && !!template });
  const spec = template && revision.data?.spec;

  // A picked host may be outside the environment the list is limited to.
  const everywhere = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts() });
  const picked = hostIds
    .map((id) => hosts.find((h) => h.metadata.id === id) ?? everywhere.data?.find((h) => h.metadata.id === id))
    .filter((h) => h !== undefined)
    .sort(compareHosts);
  // What goes out: the words of the box, or what the template makes of its values.
  const typed = splitCommand(text);
  // It stays a retry while the command and the kind of host do; anything else is a run of its own.
  const before = failed && retryForm(failed);
  const retry =
    before && !template && !typed.open && typed.words.length === before.argv.length && typed.words.every((w, i) => w === before.argv[i]) && hostIds.every((id) => before.ids.includes(id))
      ? before
      : undefined;
  // A host of a retry failed a moment ago, so what is known about it stops nothing: the server tries.
  const isLocked = (h: (typeof picked)[number]) => !retry && hostState(h).needsYou;
  const locked = picked.filter(isLocked);
  const able = picked.filter((h) => !isLocked(h));
  // With no host picked, the run goes to the template's own target, held to the
  // hosts shown here.
  const standard = hostIds.length === 0 && spec?.targets !== undefined;
  const asRetry = !!retry && hostIds.length > 0;
  const targets = useRunTargets(standard ? spec.targets : asRetry ? { include: hostIds } : pickedRule(able), asRetry);
  const running = standard || asRetry ? (targets.preview.data?.hosts ?? []) : able.filter((h) => !targets.leftOutIds.has(h.metadata.id));

  const queries = useQueryClient();
  const submit = useSubmitRun({
    onSuccess: () => {
      // The setup guide stops looking after a failed run; this wakes it.
      void queries.invalidateQueries({ queryKey: ["first-run"] });
      if (asRetry) void queries.invalidateQueries({ queryKey: ["run-retries", failed?.id] });
    },
  });

  const sent = submit.data;
  const progress = useRunEvents(sent?.id);
  // Until the stream says more, the answer to the submission.
  const operation = progress.operation?.id === sent?.id ? (progress.operation ?? sent) : sent;

  const params = paramsOf(template && revision.data);
  const valueOf = (name: string, standardValue = "") => values[name] ?? standardValue;
  // An empty box means the parameter's default.
  const given = Object.fromEntries(params.map((p) => [p.name, valueOf(p.name, p.default)]).filter(([, value]) => value !== ""));
  const missing = params.find((p) => !given[p.name] && !p.default);
  const argv = template
    ? spec
      ? [spec.program, ...(spec.args ?? []).map((a) => (a.param ? given[a.param.name] || a.param.default || `<${a.param.name}>` : (a.value ?? "")))]
      : []
    : typed.words;
  const plain = !template && !typed.open && shellWord(typed.words);

  const usual: Usual = spec ? { seconds: spec.timeoutSeconds, concurrency: spec.concurrency, attempts: spec.retry?.maxAttempts } : { seconds: 60 };
  const set = settle(how, usual, running.length);
  const run: RunPreview = template
    ? { template: { ref: template.id, revision: template.revision, values: given, detach: set.detach, timeoutSeconds: set.timeout } }
    : { task: { name: "exec.run", input: { argv, detach: set.detach }, timeoutSeconds: set.timeout } };

  // Why the button is off, first things first.
  const noTemplate = !!template && mustAsk(running);
  const cannot = noTemplate
    ? "Your role can look, not run. You can ask an owner for a command, but not for a template."
    : !argv[0]
    ? template
      ? "The template is not loaded yet."
      : "Type a command, or pick one from the list."
    : !template && typed.open
      ? "Close the open quote first."
      : missing
        ? `Fill in ${missing.label || missing.name}.`
        : !set.validSeconds || !set.validAtOnce
          ? `Under How, ${set.validSeconds ? `hosts at once is a number from 1 to ${set.most}` : "the time limit is a number from 1 to 86400"}.`
          : targets.gone.length > 0
            ? "Take the host that is gone off the list."
            : (standard || able.length > 0 || asRetry) && targets.preview.isLoading
              ? "Finding the hosts…"
              : running.length === 0
                ? asRetry
                  ? targets.preview.error
                    ? "The hosts could not be read."
                    : targets.leftOut.length > 0
                      ? "None of these hosts can run a program."
                      : "None of these hosts is managed any more."
                  : "Pick at least one host."
                : targets.waiting
                  ? "Say above whether to leave hosts out."
                  : "";

  const rule = standard ? spec.targets : { include: running.map((h) => h.metadata.id) };
  const forecast = useForecast(canStart && !cannot && !sent ? run : undefined, rule);
  const role = canStart && asksForRole(forecast, mustAsk(running));
  const asking = ask || role;
  const asks = asksFirst(forecast, asking);
  const guard = useGuard(submit, running);
  const ready = canStart && !cannot && !isBlocked(forecast) && !(guard.guarded.length > 0 && !confirmation.confirm.trim());

  // With --retry-failed the CLI picks the same hosts by itself; anything changed is said in full.
  const untouched =
    asRetry && hostIds.length === retry.ids.length && how.seconds === retry.how.seconds && how.atOnce === retry.how.atOnce && how.watch === retry.how.watch && !reason.trim() && !asking;
  const names = quote(picked.map((h) => h.metadata.name).filter((_, i) => able.includes(picked[i])).join(",") || "HOST");
  const inFull = [
    "machinarchy run",
    ...(template ? ["--template", quote(template.name), `--revision ${template.revision}`, ...Object.entries(given).map(([k, v]) => `--param ${quote(`${k}=${v}`)}`)] : []),
    !standard && `--on ${names}`,
    (!template || how.seconds !== undefined) && `--timeout ${set.timeout}s`,
    set.detach && "--detach",
    targets.leftOut.length > 0 && "--skip-unsupported",
    set.chosen && `--concurrency ${set.chosen}`,
    reason.trim() && `--reason ${quote(reason.trim())}`,
    asking && "--ask-approval",
    ...(template ? [] : ["--", ...(argv.length > 0 ? argv.map(quote) : ["PROGRAM"])]),
  ]
    .filter(Boolean)
    .join(" ");
  const cli = untouched ? `machinarchy run ${shortRun(failed!.id)} --retry-failed` : inFull;

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || submit.isPending) return;
    setByChoice(ask && forecast.state === "said" && !forecast.run.needsApproval);
    submit.mutate(
      {
        ...run,
        ...(asRetry
          ? {
              targets: { include: [...running, ...targets.leftOut.map((h) => ({ metadata: { id: h.hostId } }))].map((h) => h.metadata.id) },
              expectTargetsHash: targets.preview.data?.targetsHash,
              ...(targets.leftOut.length > 0 ? { skipUnsupported: true } : {}),
              retryOf: failed!.id,
            }
          : (targets.skipping ?? (standard ? { targets: spec.targets, expectTargetsHash: targets.preview.data?.targetsHash } : { hostIds: able.map((h) => h.metadata.id) }))),
        // Left out, the server takes the template's own number.
        ...(!template || set.chosen ? { concurrency: set.concurrency } : {}),
        ...reasonBody(reason),
        ...(asking ? { askApproval: true } : {}),
        ...confirmation.body,
      },
      // The hosts may have changed since they were shown.
      { onError: () => void ((standard || asRetry || targets.skipping) && targets.preview.refetch()) },
    );
  };
  const change = (next: () => void) => {
    // What the server said was about the run before.
    if (submit.error) submit.reset();
    next();
  };

  // Back to the form. What was typed for one run only does not go into the next one.
  const back = (nothingRan: boolean) => {
    if (!nothingRan) {
      setReason("");
      setFailed(undefined);
    }
    confirmation.setConfirm("");
    submit.reset();
  };
  const fill = (ids: string[], argv: string[], next: How) => {
    back(false);
    setHostIds(ids);
    setText(argv.map(quote).join(" "));
    setTemplate(undefined);
    setValues({});
    setHow(next);
    setAsk(false);
    setOpen(argv.length > 0 ? undefined : "what");
  };
  const again = (run: Operation) => {
    const { ids, argv, how } = retryForm(run);
    fill(ids, argv, how);
    setFailed(run);
  };

  const head = useVisibleHeight();
  const where = environmentsOf(running, environments);
  const about = caution(argv);
  const count = hostsWord(running.length);
  const title = operation ? headline(operation) : asRetry ? "Retry" : "Run on hosts";
  const known = [...hosts, ...picked.filter((h) => !hosts.includes(h))];

  return (
    <Dialog label="Run on hosts" className="drawer run-window" onClose={onClose} view={operation ? `${operation.id} ${operation.status.state === "CancelRequested" ? "stops" : runActive(operation.status.state) ? "goes on" : "ended"}` : "form"}>
      {/* Always there and only the title, so that a change of state is read out once. */}
      <span className="sr" role="status" ref={head}>
        {operation && title}
      </span>
      {operation ? (
        <RunProgress
          key={operation.id}
          operation={operation}
          progress={progress}
          byChoice={byChoice}
          onBack={back}
          onRetry={() => again(operation)}
          onOther={(ids) => fill(ids, [], { atOnce: "" })}
          onLeave={onClose}
        />
      ) : (
        <form className="run-form" onSubmit={send}>
          <header className="drawer-head">
            <h2 className="heading">{title}</h2>
            <span className="small muted">{environment?.name}</span>
            <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
              <Icon name="close" />
            </button>
          </header>
          <div className="run-body">
            {asRetry && <Again run={failed!} gone={targets.missing} />}
            <WhatToRun
              text={text}
              onText={(next) => change(() => setText(next))}
              template={template}
              onTemplate={(next) =>
                change(() => {
                  setTemplate(next);
                  setValues({});
                })
              }
              loading={!!wanted && !templates.error}
              templates={templates}
              revision={revision}
              values={values}
              onValue={(name, value) => change(() => setValues({ ...values, [name]: value }))}
              list={open === "what"}
              onList={(yes) => setOpen(yes ? "what" : open === "what" ? undefined : open)}
            />
            {!template && typed.open && <p className="small attention-text">A quote is still open. Close it, or remove it.</p>}
            {plain && (
              <p className="small attention-text">
                No shell runs here, so <span className="mono">{plain}</span> is passed on as plain text. Run one program at a time.
              </p>
            )}

            <WhereToRun
              hosts={known}
              running={running}
              picked={hostIds}
              onPicked={(ids) => change(() => setHostIds(ids))}
              standard={standard}
              again={asRetry ? hostIds : undefined}
              open={open === "where"}
              onOpen={(yes) => setOpen(yes ? "where" : undefined)}
              onLeave={onClose}
            >
              {standard && targets.preview.error && <Failure title="Couldn't find the template's hosts" error={targets.preview.error} onRetry={() => void targets.preview.refetch()} />}
              {asRetry && targets.preview.error && <Failure title="Couldn't find the hosts" error={targets.preview.error} onRetry={() => void targets.preview.refetch()} />}
              {locked.length > 0 && (
                <div>
                  <LeftOutList hosts={locked.map((h) => ({ hostId: h.metadata.id, displayName: h.metadata.name, reason: hostState(h).label }))} />
                </div>
              )}
              <LeftOut targets={targets} count={running.length} picked={picked} />
            </WhereToRun>

            <HowToRun how={how} onChange={setHow} usual={usual} hosts={running.length} withheld={role} open={open === "how"} onOpen={(yes) => setOpen(yes ? "how" : undefined)} />
            <div className="run-part">
              <ReasonField value={reason} onChange={setReason} />
            </div>
          </div>

          <footer className="run-foot">
            <SubmitError submit={submit} />
            {!canStart ? (
              <p className="muted">{CANNOT_RUN}</p>
            ) : cannot ? (
              <p className="muted">{cannot}</p>
            ) : (
              <div className="run-parts" role="group" aria-label="Exactly what will run">
                <span>Runs</span>
                {argv.map((arg, i) => (
                  <span key={i} className={i === 0 ? "part first" : "part"}>
                    {arg === "" ? "(empty)" : visible(arg)}
                  </span>
                ))}
                <span>
                  on <strong>{count}</strong>
                  <Where environments={where} />
                </span>
              </div>
            )}
            <div className="run-careful" role="status">
              {about && running.length > 0 && <Careful about={about} hosts={running.map((h) => h.metadata.name)} environments={where} />}
            </div>
            <ConfirmEnvironment guard={guard} confirmation={confirmation} />
            <ApprovalBox forecast={forecast} ask={ask} role={role} onAsk={setAsk} onLeave={onClose} />
            <div className="run-acts">
              <CopyCli command={cli} disabled={!canStart || !!cannot} />
              <button type="button" className="btn btn-ghost" onClick={onClose}>
                Cancel
              </button>
              <button type="submit" className="btn btn-primary" disabled={!ready || submit.isPending}>
                {asks ? "Ask for approval" : `Run on ${count}`}
              </button>
            </div>
          </footer>
        </form>
      )}
    </Dialog>
  );
}

/** What a retry is, and which hosts it leaves out. */
function Again({ run, gone }: { run: Operation; gone: string[] }) {
  const { again, unknown, cancelled } = split(run);
  const mayHaveRun = [...unknown, ...cancelled];
  const noLonger = again.filter((t) => gone.includes(t.spec.hostId));
  return (
    <div className="run-again">
      <Icon name="refresh" />
      <div>
        <strong>Again, only where it failed</strong>
        <p className="small muted">This is a new run. The run before stays as it is.</p>
        {mayHaveRun.length > 0 && (
          <p className="small muted">
            Left out, because the command may have run there: <span className="mono">{namesOf(mayHaveRun)}</span>
          </p>
        )}
        {noLonger.length > 0 && (
          <p className="small muted">
            Left out, because no longer managed: <span className="mono">{namesOf(noLonger)}</span>
          </p>
        )}
      </div>
    </div>
  );
}

/** Keeps the window as high as what is seen of the screen: a phone's keyboard covers the rest, and with it the button. */
function useVisibleHeight() {
  const inside = useRef<HTMLElement>(null);
  useEffect(() => {
    const seen = window.visualViewport;
    const box = inside.current?.parentElement;
    if (!seen || !box) return;
    const fit = () => {
      box.style.setProperty("--seen-height", `${seen.height}px`);
      box.style.setProperty("--seen-top", `${seen.offsetTop}px`);
    };
    fit();
    seen.addEventListener("resize", fit);
    seen.addEventListener("scroll", fit);
    return () => {
      seen.removeEventListener("resize", fit);
      seen.removeEventListener("scroll", fit);
    };
  }, []);
  return inside;
}
