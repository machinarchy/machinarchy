import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, type Host } from "../api";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { Spinner } from "../components/Spinner";
import { compareHosts } from "../status";
import { SAFE_COMMANDS, shellWord, splitCommand, type StartCommand } from "./command";
import { RunProgress } from "./RunProgress";
import { ATTACHED_MAX_SECONDS, CommandPreview, HostPicker, LeftOut, pickedRule, quote, ReasonField, reasonBody, SubmitBar, useConfirmation, useRunTargets, useSubmitRun } from "./shared";
import { TemplateRun } from "./TemplateRun";

// The CLI's default for a run that is watched, and the most the server takes
// for each kind of run. A detached run works on all its hosts at once unless
// the number says otherwise.
const ATTACHED_CONCURRENCY = 5;
const MAX_ATTACHED_CONCURRENCY = 20;
const MAX_DETACHED_CONCURRENCY = 200;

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
  const { hosts } = useShell();
  const [hostIds, setHostIds] = useState(initialHostIds);
  const [chosenTab, setTab] = useState<"template" | "program" | undefined>(command && "program");
  const [program, setProgram] = useState(command ? quote(command.argv[0]) : "");
  const [args, setArgs] = useState<string[]>(command?.argv.slice(1) ?? []);
  const [timeout, setTimeoutSeconds] = useState(command?.timeoutSeconds ?? 60);
  const [watch, setWatch] = useState(command?.detach ?? true);
  const [atOnce, setAtOnce] = useState(command?.atOnce ? String(command.atOnce) : "");
  const confirmation = useConfirmation();
  const [reason, setReason] = useState("");

  // A picked host may be outside the environment the list is limited to.
  const everywhere = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts() });
  const picked = hostIds
    .map((id) => hosts.find((h) => h.metadata.id === id) ?? everywhere.data?.find((h) => h.metadata.id === id))
    .filter((h) => h !== undefined)
    .sort(compareHosts);
  const targets = useRunTargets(pickedRule(picked));
  const running = picked.filter((h) => !targets.leftOutIds.has(h.metadata.id));
  const templates = useQuery({ queryKey: ["run-templates"], queryFn: api.runTemplates });
  // Templates come first, unless there are none.
  const tab = chosenTab ?? (templates.isPending || templates.data?.length ? "template" : "program");
  const queries = useQueryClient();
  const submit = useSubmitRun({
    // The setup guide stops looking after a failed run; this wakes it.
    // The reason belongs to the run that was sent, not to the next one.
    onSuccess: () => {
      setReason("");
      void queries.invalidateQueries({ queryKey: ["first-run"] });
    },
  });

  const choose = (next: "template" | "program") => {
    submit.reset();
    setTab(next);
  };
  const tabButton = (name: "template" | "program", label: string) => (
    <button type="button" role="tab" aria-selected={tab === name} className={tab === name ? "tab active" : "tab"} onClick={() => choose(name)}>
      {label}
    </button>
  );

  // Watching needs a detached run: only its output is readable while it runs.
  const detach = watch || timeout > ATTACHED_MAX_SECONDS;
  // A whole command may be typed in the first box; each box after it is one argument as typed.
  const typed = splitCommand(program);
  const argv = typed.words.length > 0 ? [...typed.words, ...args] : [];
  const plain = shellWord(typed.words);
  const most = detach ? MAX_DETACHED_CONCURRENCY : MAX_ATTACHED_CONCURRENCY;
  const chosen = Number(atOnce);
  const validAtOnce = atOnce === "" || (Number.isInteger(chosen) && chosen >= 1 && chosen <= most);
  const concurrency = Math.min(running.length, atOnce !== "" && validAtOnce ? chosen : detach ? MAX_DETACHED_CONCURRENCY : ATTACHED_CONCURRENCY);
  const cli = [
    "machinarchy run --on",
    quote(picked.map((h) => h.metadata.name).join(",") || "HOST"),
    `--timeout ${timeout}s`,
    detach ? "--detach" : "",
    targets.leftOut.length > 0 && "--skip-unsupported",
    atOnce !== "" && validAtOnce ? `--concurrency ${chosen}` : "",
    reason.trim() && `--reason ${quote(reason.trim())}`,
    "--",
    ...(argv.length > 0 ? argv.map(quote) : ["PROGRAM"]),
  ]
    .filter(Boolean)
    .join(" ");
  const ready = validAtOnce && !!argv[0] && !typed.open && running.length > 0 && !targets.waiting;

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || submit.isPending) return;
    submit.mutate(
      {
        ...(targets.skipping ?? { hostIds: picked.map((h: Host) => h.metadata.id) }),
        concurrency,
        task: { name: "exec.run", input: { argv, detach }, timeoutSeconds: timeout },
        ...reasonBody(reason),
        ...confirmation.body,
      },
      // The hosts may have changed since they were shown.
      { onError: () => void (targets.skipping && targets.preview.refetch()) },
    );
  };

  return (
    <Dialog label="Run on hosts" className="drawer" onClose={onClose}>
      <header className="drawer-head">
        <h2 className="heading">Run on hosts</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <div className="drawer-tabs" role="tablist">
        {tabButton("template", "Template")}
        {tabButton("program", "Program")}
      </div>

      {submit.data ? (
        <RunProgress initial={submit.data} onAgain={() => submit.reset()} onLeave={onClose} />
      ) : tab === "template" ? (
        templates.isPending ? (
          <div className="drawer-body">
            <Spinner label="Loading templates…" />
          </div>
        ) : templates.error ? (
          <div className="drawer-body">
            <Failure title="Couldn't load templates" error={templates.error} onRetry={() => void templates.refetch()} />
          </div>
        ) : templates.data.length === 0 ? (
          <div className="drawer-body">
            <p className="muted">
              No templates yet. Create one with <code>machinarchy templates create</code>.
            </p>
          </div>
        ) : (
          <TemplateRun
            templates={templates.data} first={templateId}
            picked={picked}
            hostIds={hostIds}
            onHosts={setHostIds}
            submit={submit}
            confirmation={confirmation}
            onClose={onClose}
          />
        )
      ) : (
        <form className="drawer-body" onSubmit={send}>
          <HostPicker picked={picked} hostIds={hostIds} onChange={setHostIds} leftOut={targets.leftOutIds} />
          <LeftOut targets={targets} count={running.length} picked={picked} />

          <label>
            Program
            <input
              data-autofocus
              className="field mono"
              placeholder="uptime"
              spellCheck={false}
              autoCapitalize="off"
              value={program}
              onChange={(e) => setProgram(e.target.value)}
            />
          </label>
          <p className="small muted">
            Type a whole command, such as <span className="mono">df -h /var</span>. Safe ones to try:
          </p>
          <div className="chips">
            {SAFE_COMMANDS.map((safe) => (
              <button
                key={safe}
                type="button"
                className={args.length === 0 && program === safe ? "chip on mono" : "chip mono"}
                onClick={() => {
                  setProgram(safe);
                  setArgs([]);
                }}
              >
                {safe}
              </button>
            ))}
          </div>
          {typed.open && <p className="small attention-text">A quote is still open. Close it, or remove it.</p>}
          {plain && !typed.open && (
            <p className="small attention-text">
              No shell runs here, so <span className="mono">{plain}</span> is passed on as plain text. Run one program at a time.
            </p>
          )}

          <fieldset>
            <legend>More arguments</legend>
            <p className="small muted">One box is one argument. No shell reads them, so quotes and | stay as typed.</p>
            {args.map((arg, i) => (
              <div className="argument" key={i}>
                <input
                  className="field mono"
                  aria-label={`Argument ${i + 1}`}
                  spellCheck={false}
                  autoCapitalize="off"
                  value={arg}
                  onChange={(e) => setArgs(args.map((a, j) => (j === i ? e.target.value : a)))}
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove argument ${i + 1}`}
                  onClick={() => setArgs(args.filter((_, j) => j !== i))}
                >
                  <Icon name="close" />
                </button>
              </div>
            ))}
            <button type="button" className="btn btn-sm" onClick={() => setArgs([...args, ""])}>
              Add argument
            </button>
          </fieldset>

          <ReasonField value={reason} onChange={setReason} />

          <details className="more-options">
            <summary>More options</summary>
            <label>
              Time limit per host, seconds
              <input
                className="field"
                type="number"
                min={1}
                max={86400}
                value={timeout}
                onChange={(e) => setTimeoutSeconds(Number(e.target.value))}
              />
            </label>
            <label>
              Hosts at once
              <input
                className="field"
                type="number"
                min={1}
                max={most}
                placeholder={String(Math.max(1, Math.min(running.length, detach ? MAX_DETACHED_CONCURRENCY : ATTACHED_CONCURRENCY)))}
                value={atOnce}
                aria-invalid={!validAtOnce}
                onChange={(e) => setAtOnce(e.target.value)}
              />
            </label>
            <p className="small muted">
              {concurrency >= running.length ? `All ${running.length} host${running.length === 1 ? "" : "s"} at once` : `${concurrency} hosts at a time`}
            </p>
            <label className="check">
              <input type="checkbox" checked={detach} disabled={timeout > ATTACHED_MAX_SECONDS} onChange={(e) => setWatch(e.target.checked)} />
              Show output while it runs
            </label>
          </details>

          <p className="small muted">Exactly what will run</p>
          <CommandPreview argv={argv} />

          <SubmitBar submit={submit} confirmation={confirmation} ready={ready} hosts={running} hostCount={running.length} argv={argv} cli={cli} onCancel={onClose} />
        </form>
      )}
    </Dialog>
  );
}
