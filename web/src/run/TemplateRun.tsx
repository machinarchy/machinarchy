// A run from a saved template (ADR-106): the caller gives its parameters and
// may change the hosts and time limit. The server builds the command from the
// revision shown here and checks it as any run.
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, type Host, type RunTemplate, type RunTemplateRevision } from "../api";
import { Failure } from "../components/Failure";
import { Spinner } from "../components/Spinner";
import { ParamField } from "./ParamField";
import {
  ATTACHED_MAX_SECONDS,
  CommandPreview,
  HostPicker,
  LeftOut,
  pickedRule,
  quote,
  SubmitBar,
  ReasonField,
  reasonBody,
  useCanRun,
  useConfirmation,
  useRunTargets,
  type Submit,
} from "./shared";

interface Props {
  picked: Host[];
  hostIds: string[];
  onHosts: (ids: string[]) => void;
  submit: Submit;
  confirmation: ReturnType<typeof useConfirmation>;
  onClose: () => void;
}

export function TemplateRun({ templates, first, ...props }: Props & { templates: RunTemplate[]; first?: string }) {
  const canRun = useCanRun();
  // The revision is pinned when chosen: one published later changes nothing here.
  const pin = (t: RunTemplate) => ({ id: t.id, name: t.name, revision: t.latestRevision, description: t.description });
  const [chosen, setChosen] = useState(() => pin(templates.find((t) => t.id === first) ?? templates[0]));
  // Only those who may run may read what a template runs.
  const revision = useQuery({
    queryKey: ["run-template", chosen.id, chosen.revision],
    queryFn: () => api.runTemplateRevision(chosen.id, chosen.revision),
    enabled: canRun,
    staleTime: Infinity,
  });

  const choose = (t: RunTemplate) => {
    props.submit.reset();
    setChosen(pin(t));
  };
  const picker = (
    <>
      <div role="group" aria-label="Template">
        <p className="small">
          <strong>Pick a template</strong> <span className="muted">Safe commands your team made.</span>
        </p>
        <div className="template-cards">
          {templates.map((t) => (
            <button
              key={t.id}
              type="button"
              className={t.id === chosen.id ? "card template-card on" : "card template-card"}
              aria-pressed={t.id === chosen.id}
              onClick={() => choose(t)}
            >
              {t.name}
            </button>
          ))}
        </div>
      </div>
      <p className="small muted">
        {chosen.description && `${chosen.description} · `}Revision {chosen.revision}
      </p>
    </>
  );

  if (revision.data) {
    return <RevisionForm key={`${chosen.id}/${chosen.revision}`} name={chosen.name} id={chosen.id} revision={revision.data} picker={picker} {...props} />;
  }
  return (
    <form className="drawer-body" onSubmit={(e) => e.preventDefault()}>
      {picker}
      {!canRun ? (
        <SubmitBar submit={props.submit} confirmation={props.confirmation} ready={false} hosts={props.picked} hostCount={props.picked.length} onCancel={props.onClose} />
      ) : revision.error ? (
        <Failure title="Couldn't load the template" error={revision.error} onRetry={() => void revision.refetch()} />
      ) : (
        <Spinner label="Loading the template…" />
      )}
    </form>
  );
}

function RevisionForm({
  id,
  name,
  revision,
  picker,
  picked,
  hostIds,
  onHosts,
  submit,
  confirmation,
  onClose,
}: Props & { id: string; name: string; revision: RunTemplateRevision; picker: React.ReactNode }) {
  const spec = revision.spec;
  const params = (spec.args ?? []).flatMap((a) => (a.param ? [a.param] : []));
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(params.map((p) => [p.name, p.default ?? ""])),
  );
  const [ownTimeout, setTimeoutSeconds] = useState<number>();
  const [watch, setWatch] = useState<boolean>();
  const [reason, setReason] = useState("");

  const timeout = ownTimeout ?? spec.timeoutSeconds;
  // A watched run is detached, which cannot retry: a template with a retry is
  // not watched unless the person asks.
  const detach = (watch ?? !spec.retry) || timeout > ATTACHED_MAX_SECONDS;

  // With no host picked, the run goes to the template's default target, held to
  // the hosts shown here.
  const useDefault = hostIds.length === 0 && spec.targets !== undefined;
  const targets = useRunTargets(useDefault ? spec.targets : pickedRule(picked));
  const preview = targets.preview;
  const defaults = (useDefault && preview.data?.hosts) || [];
  const running = useDefault ? defaults : picked.filter((h) => !targets.leftOutIds.has(h.metadata.id));
  const count = running.length;

  // An empty box means the parameter's default.
  const given = Object.fromEntries(Object.entries(values).filter(([, v]) => v !== ""));
  const complete = params.every((p) => values[p.name] || p.default);
  const argv = [
    spec.program,
    ...(spec.args ?? []).map((a) => (a.param ? values[a.param.name] || a.param.default || `<${a.param.name}>` : (a.value ?? ""))),
  ];
  const cli = [
    "machinarchy run --template",
    quote(name),
    `--revision ${revision.number}`,
    ...Object.entries(given).map(([k, v]) => `--param ${quote(`${k}=${v}`)}`),
    useDefault ? "" : `--on ${quote(picked.map((h) => h.metadata.name).join(",") || "HOST")}`,
    ownTimeout === undefined ? "" : `--timeout ${timeout}s`,
    detach ? "--detach" : "",
    targets.leftOut.length > 0 && "--skip-unsupported",
    reason.trim() && `--reason ${quote(reason.trim())}`,
  ]
    .filter(Boolean)
    .join(" ");
  const ready = complete && count > 0 && !targets.waiting;

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || submit.isPending) return;
    submit.mutate(
      {
        template: { ref: id, revision: revision.number, values: given, detach, timeoutSeconds: timeout },
        ...(targets.skipping ??
          (useDefault
            ? { targets: spec.targets, expectTargetsHash: preview.data?.targetsHash }
            : { hostIds: picked.map((h) => h.metadata.id) })),
        ...reasonBody(reason),
        ...confirmation.body,
      },
      // The hosts may have changed since they were shown.
      { onError: () => void ((useDefault || targets.skipping) && preview.refetch()) },
    );
  };

  return (
    <form className="drawer-body" onSubmit={send}>
      {picker}
      <HostPicker picked={picked} hostIds={hostIds} onChange={onHosts} leftOut={targets.leftOutIds} />
      {useDefault && (
        <div>
          <p className="small muted">The template's default hosts. Add a host to choose your own.</p>
          {preview.isPending ? (
            <Spinner size="sm" label="Finding the hosts…" />
          ) : preview.error ? (
            <p className="alert" role="alert">
              {preview.error.message}
            </p>
          ) : (
            <p className="mono">{defaults.map((h) => h.metadata.name).join(", ") || "No host matches."}</p>
          )}
        </div>
      )}

      <LeftOut targets={targets} count={count} picked={picked} />

      {params.map((p) => (
        <ParamField key={p.name} param={p} value={values[p.name]} onChange={(value) => setValues({ ...values, [p.name]: value })} />
      ))}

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
      <label className="check">
        <input type="checkbox" checked={detach} disabled={timeout > ATTACHED_MAX_SECONDS} onChange={(e) => setWatch(e.target.checked)} />
        Show output while it runs
      </label>
      {spec.retry && (
        <p className="small muted">
          This template tries a failed host up to {spec.retry.maxAttempts} times, only when output is not shown while it runs.
        </p>
      )}

      <ReasonField value={reason} onChange={setReason} />

      <CommandPreview argv={argv} />

      <SubmitBar submit={submit} confirmation={confirmation} ready={ready} hosts={running} hostCount={count} argv={argv} cli={cli} onCancel={onClose} />
    </form>
  );
}
