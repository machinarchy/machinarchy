// What both ways of starting a run share: the hosts, the command preview and
// the button with what can stop it.
import { useMutation, useQuery, type UseMutationOptions, type UseMutationResult } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { ApiError, api, type Environment, type Host, type LeftOutHost, type Operation, type TargetRule } from "../api";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { environmentsOf, Where } from "../components/Where";
import { compareHosts, hostState, via } from "../status";
import { Careful } from "./Careful";
import { caution } from "./caution";
import { useMay } from "../may";

export const ATTACHED_MAX_SECONDS = 900;
const PROTECTED = "protected_environment_confirmation_required";

type Body = Record<string, unknown>;
export type Submit = UseMutationResult<Operation, Error, Body>;

// crypto.randomUUID exists only over HTTPS or on localhost.
const newKey = () => "web-" + Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");

/**
 * Sends a run under a key of its own. The key stays while the same run is sent
 * again after it failed, because the answer to an earlier try may have been
 * lost. A changed run, and one after a run that was created, get a new key.
 */
export function useSubmitRun(options: Pick<UseMutationOptions<Operation, Error, Body>, "onSuccess" | "onError">): Submit {
  const unanswered = useRef<{ request: string; key: string }>(undefined);
  return useMutation({
    ...options,
    mutationFn: async (body: Body) => {
      // What the server does not count as part of the request (ADR-072 §1).
      const request = JSON.stringify({ ...body, expectTargetsHash: undefined, confirmEnvironment: undefined });
      if (unanswered.current?.request !== request) unanswered.current = { request, key: newKey() };
      const run = await api.submitRun(body, unanswered.current.key);
      unanswered.current = undefined;
      return run;
    },
  });
}

// No answer at all, or one that does not say whether the run was created.
const answerLost = (error: Error) =>
  !(error instanceof ApiError) || [500, 502, 504].includes(error.status) || error.code === "database_unavailable";

// quote shows one argument as a POSIX shell would need it typed, for the CLI
// line only. The server receives the arguments as they are.
export function quote(arg: string): string {
  return /^[A-Za-z0-9_./:=@%+,-]+$/.test(arg) ? arg : `'${arg.replaceAll("'", `'\\''`)}'`;
}

/** The rule to ask the server about picked hosts: only a host reached through an agent can be unable to run a program. */
export const pickedRule = (picked: Host[]): TargetRule | undefined =>
  picked.some((h) => via(h) === "Agent") ? { include: picked.map((h) => h.metadata.id) } : undefined;

/**
 * Asks the server what a program would run on. A host that cannot run one is
 * left out only after the person agreed to the list they see (skipUnsupported).
 */
export function useRunTargets(rule: TargetRule | undefined) {
  const preview = useQuery({
    queryKey: ["run-targets", rule],
    queryFn: () => api.previewTargets(rule!, "exec.run"),
    enabled: !!rule,
  });
  const data = rule ? preview.data : undefined;
  const [agreedTo, setAgreedTo] = useState("");
  const leftOut = data?.leftOut ?? [];
  // Picked hosts that the server no longer has. A rule that left hosts out
  // would pass over them, so nothing runs until they are taken off the list.
  const gone = rule?.include ? (data?.unknownIncludes ?? []) : [];
  // Agreement is to one list: another one is asked about again.
  const agreed = leftOut.length > 0 && agreedTo === data?.targetsHash;
  return {
    preview,
    leftOut,
    leftOutIds: new Set(leftOut.map((h) => h.hostId)),
    gone,
    agreed,
    agree: (yes: boolean) => setAgreedTo(yes ? (data?.targetsHash ?? "") : ""),
    waiting: (!!rule && preview.isLoading) || gone.length > 0 || (leftOut.length > 0 && !agreed),
    /** What a run that leaves hosts out sends in place of its own targets. */
    skipping: leftOut.length > 0 ? { targets: rule, expectTargetsHash: data?.targetsHash, skipUnsupported: true } : undefined,
  };
}

export function LeftOut({ targets, count, picked }: { targets: ReturnType<typeof useRunTargets>; count: number; picked: Host[] }) {
  const { leftOut, agreed, agree, gone } = targets;
  if (gone.length > 0) {
    const names = gone.map((id) => picked.find((h) => h.metadata.id === id)?.metadata.name ?? id).join(", ");
    return (
      <p className="alert" role="alert">
        {names} {gone.length === 1 ? "is" : "are"} no longer there. Take {gone.length === 1 ? "it" : "them"} off the list to run.
      </p>
    );
  }
  if (leftOut.length === 0) return null;
  return (
    <div className="left-out" role="group" aria-label="Left out">
      <LeftOutList hosts={leftOut} />
      {count > 0 ? (
        <label className="check">
          <input type="checkbox" checked={agreed} onChange={(e) => agree(e.target.checked)} />
          Leave {leftOut.length} {leftOut.length === 1 ? "host" : "hosts"} out and run on {count}
        </label>
      ) : (
        <p className="small attention-text">None of these hosts can run a program.</p>
      )}
    </div>
  );
}

/** Each reason once, with the hosts it holds for. */
export function LeftOutList({ hosts }: { hosts: LeftOutHost[] }) {
  return [...new Set(hosts.map((h) => h.reason))].map((reason) => (
    <p key={reason} className="small attention-text">
      Left out <span className="mono">{hosts.filter((h) => h.reason === reason).map((h) => h.displayName).join(", ")}</span>: {reason}
    </p>
  ));
}

export function HostPicker({
  picked,
  hostIds,
  onChange,
  leftOut,
}: {
  picked: Host[];
  hostIds: string[];
  onChange: (ids: string[]) => void;
  /** The picked hosts the run does not go to. */
  leftOut?: Set<string>;
}) {
  const { hosts } = useShell();
  const running = picked.filter((h) => !leftOut?.has(h.metadata.id));
  return (
    <fieldset>
      <legend>Hosts</legend>
      <div className="chips">
        {picked.map((h) => (
          <button
            key={h.metadata.id}
            type="button"
            className="chip on mono"
            aria-label={`Remove ${h.metadata.name}`}
            onClick={() => onChange(hostIds.filter((id) => id !== h.metadata.id))}
          >
            {h.metadata.name} ×
          </button>
        ))}
      </div>
      <select
        className="field"
        aria-label="Add a host"
        value=""
        onChange={(e) => e.target.value && onChange([...hostIds, e.target.value])}
      >
        <option value="">Add a host…</option>
        {hosts
          .filter((h) => !hostIds.includes(h.metadata.id))
          .sort(compareHosts)
          .map((h) => (
            <option key={h.metadata.id} value={h.metadata.id}>
              {h.metadata.name}
            </option>
          ))}
      </select>
      {running.length > 0 && (
        <table className="table card will-run" aria-label="Will run on">
          <caption className="small">
            Will run on {running.length} {running.length === 1 ? "host" : "hosts"}
          </caption>
          <tbody>
            {running.map((h) => {
              const state = hostState(h);
              return (
                <tr key={h.metadata.id}>
                  <td className="mono">{h.metadata.name}</td>
                  <td>
                    <Lamp state={state.lamp} label={state.label} />
                  </td>
                  <td>
                    <span className="tag">{via(h)}</span>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </fieldset>
  );
}

export function CommandPreview({ argv }: { argv: string[] }) {
  return (
    <div className="command" aria-label="Command">
      {argv.length > 0 ? (
        argv.map((arg, i) => (
          <span key={i} className={i === 0 ? "exec" : "arg"}>
            {arg === "" ? "(empty)" : arg}
          </span>
        ))
      ) : (
        <span className="muted">No program yet</span>
      )}
    </div>
  );
}

// useConfirmation holds what is typed to confirm a protected environment.
export function useConfirmation() {
  const [confirm, setConfirm] = useState("");
  const body = confirm ? { confirmEnvironment: confirm.split(",").map((s) => s.trim()) } : {};
  return { confirm, setConfirm, body };
}

/** The protected environments among these hosts: the server asks for each name. */
export function protectedNames(hosts: Host[], environments: Environment[]): string[] {
  const used = new Set(hosts.map((h) => h.metadata.environmentId));
  return environments.filter((e) => e.protected && used.has(e.id)).map((e) => e.name);
}

function CopyCliCommand({ command }: { command: string }) {
  const [result, setResult] = useState("");
  // The clipboard exists only over HTTPS or on localhost.
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(command))
      .then(
        () => setResult("Copied"),
        () => setResult("Couldn't copy"),
      );
  return (
    <button type="button" className="btn btn-ghost drawer-foot-copy" title={command} onClick={() => void copy()}>
      {result || "Copy CLI command"}
    </button>
  );
}

export function useCanRun() {
  return useMay().somewhere;
}

// AllowHint says how a refused program gets allowed. The command's arguments are
// not repeated: they can hold anything a person typed.
function AllowHint({ message }: { message: string }) {
  if (message.includes("execution is disabled")) return <p className="small">An owner turns running programs on in the server's settings.</p>;
  return (
    <p className="small">
      An owner can allow it, naming the program and one pattern per argument, for example:{" "}
      <code>machinarchy runtime-config allow "systemctl is-active {"{unit}"}"</code>
    </p>
  );
}

// Why the run is started, for whoever approves it or reads it later.
export function ReasonField({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return (
    <>
      <label>
        Why (optional)
        <input className="field" maxLength={200} value={value} onChange={(e) => onChange(e.target.value)} />
      </label>
      <p className="small muted">Whoever approves or reads the run sees this. Do not write passwords here.</p>
    </>
  );
}

/** What a submission says about its reason: nothing when there is none. */
export const reasonBody = (reason: string) => (reason.trim() ? { reason: reason.trim() } : {});

export function SubmitBar({
  submit,
  confirmation,
  ready,
  hosts,
  hostCount,
  argv,
  cli,
  label,
  onCancel,
}: {
  submit: Submit;
  confirmation: ReturnType<typeof useConfirmation>;
  ready: boolean;
  // The hosts it goes to, to name a protected environment before the server has to.
  hosts: Host[];
  hostCount: number;
  // What it runs, to say it when that can cut the connection or cannot be undone.
  argv?: string[];
  // The same run as a CLI line, to copy; without it the footer has no copy button.
  cli?: string;
  // What the button says, when that is clearer than the number of hosts.
  label?: string;
  onCancel?: () => void;
}) {
  const canRun = useCanRun();
  const { environments } = useShell();
  const guarded = protectedNames(hosts, environments);
  const where = environmentsOf(hosts, environments);
  const about = argv && caution(argv);
  const needsConfirmation = guarded.length > 0 || (submit.error instanceof ApiError && submit.error.code === PROTECTED);
  return (
    <>
      {submit.error && (
        <p className="alert" role="alert">
          {submit.error.message}
          {answerLost(submit.error) && ". The run may have been created. Press Run again without changing anything: it will not run twice."}
        </p>
      )}
      {submit.error instanceof ApiError && submit.error.code === "execution_not_allowed" && <AllowHint message={submit.error.message} />}
      {!canRun && <p className="small muted">Your role can look but not run. An operator or owner can.</p>}
      <footer className="drawer-foot">
        <div className="drawer-foot-says" role="status">
          {about ? (
            <Careful about={about} hosts={hosts.map((h) => h.metadata.name)} environments={where} />
          ) : (
            // A protected environment is named below.
            guarded.length === 0 &&
            where.length > 0 && (
              <p className="small muted">
                {hostCount} {hostCount === 1 ? "host" : "hosts"}
                <Where environments={where} />
              </p>
            )
          )}
        </div>
        {needsConfirmation && (
          <div className="confirm">
            {guarded.length > 0 && (
              <p className="small">
                <strong>{guarded.join(" and ")}</strong> {guarded.length === 1 ? "is a protected environment" : "are protected environments"}
                {guarded.length > 1 && ": type the names with a comma between them"}.
              </p>
            )}
            <label>
              Type the protected environment's name to confirm
              <input className="field mono" value={confirmation.confirm} onChange={(e) => confirmation.setConfirm(e.target.value)} />
            </label>
          </div>
        )}
        {cli && <CopyCliCommand command={cli} />}
        {onCancel && (
          <button type="button" className="btn btn-ghost" onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="submit" className="btn btn-primary" disabled={!canRun || !ready || (guarded.length > 0 && !confirmation.confirm.trim()) || submit.isPending}>
          {label ?? `Run on ${hostCount} ${hostCount === 1 ? "host" : "hosts"}`}
        </button>
      </footer>
    </>
  );
}
