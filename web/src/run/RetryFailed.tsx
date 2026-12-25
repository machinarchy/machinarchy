// A new run of the same command on the hosts of a finished run that failed or
// timed out, as `run ID --retry-failed`. A host whose outcome is unknown, or
// that was cancelled, may already have run the command, so it is only listed.
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { api, type Operation } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { Icon } from "../components/Icon";
import { Spinner } from "../components/Spinner";
import { commandOf } from "./caution";
import { CommandPreview, SubmitBar, useCanRun, useConfirmation, useSubmitRun } from "./shared";
import { runActive } from "./states";

// The CLI's defaults and limits for how many hosts run at once.
const ATTACHED_CONCURRENCY = 5;
const DETACHED_CONCURRENCY = 200;

type Target = Operation["status"]["targets"][number];

const retried = new Set(["Failed", "TimedOut"]);
const unknown = new Set(["Interrupted", "Lost"]);
const names = (targets: Target[]) => targets.map((t) => t.spec.displayName).join(", ");

function split(operation: Operation) {
  const targets = operation.status.targets;
  return {
    again: targets.filter((t) => retried.has(t.state)),
    unknown: targets.filter((t) => unknown.has(t.state)),
    cancelled: targets.filter((t) => t.state === "Cancelled"),
  };
}

function Skipped({ plan }: { plan: ReturnType<typeof split> }) {
  return (
    <>
      {plan.unknown.length > 0 && (
        <p className="small muted">
          Not retried, outcome unknown (the command may already have run there): <span className="mono">{names(plan.unknown)}</span>
        </p>
      )}
      {plan.cancelled.length > 0 && (
        <p className="small muted">
          Not retried, cancelled (the command may have run there before the cancel):{" "}
          <span className="mono">{names(plan.cancelled)}</span>
        </p>
      )}
    </>
  );
}

/** Why no host can be retried, when some did not finish. With a failed host the window says it. */
export function NotRetried({ operation }: { operation: Operation }) {
  const plan = split(operation);
  return runActive(operation.status.state) || plan.again.length > 0 ? null : <Skipped plan={plan} />;
}

export function RetryFailed({ operation }: { operation: Operation }) {
  const canRun = useCanRun();
  const [open, setOpen] = useState(false);
  const plan = split(operation);
  if (runActive(operation.status.state) || plan.again.length === 0) return null;
  return (
    <div className="retry">
      <button type="button" className="btn btn-primary" disabled={!canRun} onClick={() => setOpen(true)}>
        Retry failed hosts
      </button>
      {!canRun && <p className="small muted">An operator or owner can retry.</p>}
      {open && <RetryDialog operation={operation} plan={plan} onClose={() => setOpen(false)} />}
    </div>
  );
}

function RetryDialog({
  operation,
  plan,
  onClose,
}: {
  operation: Operation;
  plan: ReturnType<typeof split>;
  onClose: () => void;
}) {
  const navigate = useNavigate();
  const queries = useQueryClient();
  const confirmation = useConfirmation();
  const ids = plan.again.map((t) => t.spec.hostId);
  // Read again each time the dialog opens: hosts change.
  const preview = useQuery({
    queryKey: ["retry-targets", operation.id, ids],
    queryFn: () => api.previewTargets({ include: ids }),
    gcTime: 0,
  });
  const submit = useSubmitRun({
    onSuccess: (run) => {
      void queries.invalidateQueries({ queryKey: ["run-retries", operation.id] });
      void queries.invalidateQueries({ queryKey: ["runs"] });
      void queries.invalidateQueries({ queryKey: ["first-run"] });
      onClose();
      void navigate(`/runs/${run.id}`);
    },
    // The hosts may have changed since they were shown.
    onError: () => void preview.refetch(),
  });

  const task = operation.spec?.task;
  const argv = task?.input?.argv;
  const hosts = preview.data?.hosts ?? [];
  const gone = plan.again.filter((t) => preview.data?.unknownIncludes?.includes(t.spec.hostId));

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (!task || hosts.length === 0 || submit.isPending) return;
    // Only a program takes a concurrency; a retry policy is not carried over.
    const most = operation.spec?.concurrency || (task.input?.detach ? DETACHED_CONCURRENCY : ATTACHED_CONCURRENCY);
    submit.mutate({
      targets: { include: hosts.map((h) => h.metadata.id) },
      expectTargetsHash: preview.data?.targetsHash,
      task,
      ...(argv ? { concurrency: Math.min(most, hosts.length) } : {}),
      retryOf: operation.id,
      ...confirmation.body,
    });
  };

  return (
    <Dialog label="Retry failed hosts" className="drawer" onClose={onClose}>
      <header className="drawer-head">
        <h2 className="heading">Retry failed hosts</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <form className="drawer-body" onSubmit={send}>
        <p>A new run of the same command. This run is not changed.</p>
        <CommandPreview argv={argv ?? (task ? [task.name, JSON.stringify(task.input ?? {})] : [])} />
        {preview.isPending ? (
          <Spinner size="sm" label="Finding the hosts…" />
        ) : preview.error ? (
          <Failure title="Couldn't find the hosts" error={preview.error} onRetry={() => void preview.refetch()} />
        ) : (
          <p className="mono" aria-label="Hosts to retry">
            {hosts.map((h) => h.metadata.name).join(", ") || "None of these hosts is managed any more."}
          </p>
        )}
        {gone.length > 0 && (
          <p className="small muted">
            No longer managed: <span className="mono">{names(gone)}</span>
          </p>
        )}
        <Skipped plan={plan} />
        <CopyCommand label="In the terminal:" command={`machinarchy run ${operation.id} --retry-failed`} />
        <SubmitBar submit={submit} confirmation={confirmation} ready={!!task && hosts.length > 0} hosts={hosts} hostCount={hosts.length} argv={commandOf(task)} />
      </form>
    </Dialog>
  );
}
