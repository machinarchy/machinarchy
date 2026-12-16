import { useMutation, useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, ApiError } from "../api";
import { Dialog } from "../components/Dialog";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { RunProgress } from "./RunProgress";

const ATTACHED_MAX_SECONDS = 900;
// The CLI's default for a run that is watched, and the most the server takes.
const ATTACHED_CONCURRENCY = 5;
const MAX_CONCURRENCY = 20;
const PROTECTED = "protected_environment_confirmation_required";

// quote shows one argument as a POSIX shell would need it typed, for the CLI
// line only. The server receives the arguments as they are.
export function quote(arg: string): string {
  return /^[A-Za-z0-9_./:=@%+,-]+$/.test(arg) ? arg : `'${arg.replaceAll("'", `'\\''`)}'`;
}

export function RunDrawer({ initialHostIds, onClose }: { initialHostIds: string[]; onClose: () => void }) {
  const { hosts, me } = useShell();
  const [hostIds, setHostIds] = useState(initialHostIds);
  const [program, setProgram] = useState("");
  const [args, setArgs] = useState<string[]>([]);
  const [timeout, setTimeoutSeconds] = useState(60);
  const [watch, setWatch] = useState(true);
  const [confirm, setConfirm] = useState("");

  const argv = [program, ...args];
  // A picked host may be outside the environment the list is limited to.
  const everywhere = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts() });
  const picked = hostIds
    .map((id) => hosts.find((h) => h.metadata.id === id) ?? everywhere.data?.find((h) => h.metadata.id === id))
    .filter((h) => h !== undefined);
  // Watching needs a detached run: only its output is readable while it runs.
  const detach = watch || timeout > ATTACHED_MAX_SECONDS;
  const submit = useMutation({
    mutationFn: () =>
      api.submitRun({
        hostIds: picked.map((h) => h.metadata.id),
        concurrency: Math.min(picked.length, detach ? MAX_CONCURRENCY : ATTACHED_CONCURRENCY),
        task: { name: "exec.run", input: { argv, detach }, timeoutSeconds: timeout },
        ...(confirm ? { confirmEnvironment: confirm.split(",").map((s) => s.trim()) } : {}),
      }),
  });
  const needsConfirmation = submit.error instanceof ApiError && submit.error.code === PROTECTED;
  const canRun = me.role === "owner" || me.role === "operator";
  const cli = [
    "machinarchy run --on",
    quote(picked.map((h) => h.metadata.name).join(",") || "HOST"),
    `--timeout ${timeout}s`,
    detach ? "--detach" : "",
    "--",
    ...(program ? argv.map(quote) : ["PROGRAM"]),
  ]
    .filter(Boolean)
    .join(" ");
  const hostWord = picked.length === 1 ? "host" : "hosts";

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (program && picked.length > 0 && !submit.isPending) submit.mutate();
  };

  return (
    <Dialog label="Run" className="drawer" onClose={onClose}>
      <header className="drawer-head">
        <h2 className="heading">Run</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <div className="drawer-tabs" role="tablist">
        <button type="button" role="tab" aria-selected="true" className="tab active">
          Program
        </button>
      </div>

      {submit.data ? (
        <RunProgress initial={submit.data} onAgain={() => submit.reset()} />
      ) : (
        <form className="drawer-body" onSubmit={send}>
          <fieldset>
            <legend>Hosts</legend>
            <div className="chips">
              {picked.map((h) => (
                <button
                  key={h.metadata.id}
                  type="button"
                  className="chip on mono"
                  aria-label={`Remove ${h.metadata.name}`}
                  onClick={() => setHostIds(hostIds.filter((id) => id !== h.metadata.id))}
                >
                  {h.metadata.name} ×
                </button>
              ))}
            </div>
            <select
              className="field"
              aria-label="Add a host"
              value=""
              onChange={(e) => e.target.value && setHostIds([...hostIds, e.target.value])}
            >
              <option value="">Add a host…</option>
              {hosts
                .filter((h) => !hostIds.includes(h.metadata.id))
                .map((h) => (
                  <option key={h.metadata.id} value={h.metadata.id}>
                    {h.metadata.name}
                  </option>
                ))}
            </select>
          </fieldset>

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

          <fieldset>
            <legend>Arguments</legend>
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

          <div className="command" aria-label="Command">
            {program ? (
              argv.map((arg, i) => (
                <span key={i} className={i === 0 ? "exec" : "arg"}>
                  {arg === "" ? "(empty)" : arg}
                </span>
              ))
            ) : (
              <span className="muted">No program yet</span>
            )}
          </div>
          <p className="cli mono">{cli}</p>

          {submit.error && (
            <p className="alert" role="alert">
              {submit.error.message}
            </p>
          )}
          {needsConfirmation && (
            <label>
              Type the protected environment's name to confirm
              <input className="field mono" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
            </label>
          )}
          {!canRun && <p className="small muted">Your role can look but not run. An operator or owner can.</p>}
          <button
            type="submit"
            className="btn btn-primary"
            disabled={!canRun || !program || picked.length === 0 || submit.isPending}
          >
            Run on {picked.length} {hostWord}
          </button>
        </form>
      )}
    </Dialog>
  );
}
