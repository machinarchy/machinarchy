import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { Link } from "react-router";
import type { Host, Operation } from "../api";
import { Dialog } from "../components/Dialog";
import { Icon } from "../components/Icon";
import { Lamp } from "../components/Lamp";
import { useRunEvents } from "../live";
import { ShareRun } from "../run/ShareRun";
import { quote, SubmitBar, useConfirmation, useSubmitRun } from "../run/shared";
import { runActive, runLook } from "../run/states";
import { via } from "../status";

/** Asks one host for its details, with the same run as `machinarchy run --do system.facts`. */
export function CollectDetails({ host, onClose }: { host: Host; onClose: () => void }) {
  const { name } = host.metadata;
  const confirmation = useConfirmation();
  const submit = useSubmitRun({});
  const title = `Collect the details of ${name}`;
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <header className="modal-head">
        <h2 className="heading">{title}</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      {submit.data ? (
        <Collecting run={submit.data} host={host.metadata.id} onClose={onClose} />
      ) : (
        <form
          className="modal-form"
          onSubmit={(event) => {
            event.preventDefault();
            submit.mutate({ targets: { include: [name] }, task: { name: "system.facts" }, ...confirmation.body });
          }}
        >
          <p>System, processor, memory, disks and network addresses. Reading them changes no settings on the machine.</p>
          {via(host) === "SSH" && (
            <p className="small muted">Over SSH a small helper program reads them. When it is not on the host yet, Machinarchy copies it there first (about 5 MB).</p>
          )}
          <SubmitBar
            submit={submit}
            confirmation={confirmation}
            ready
            hosts={[host]}
            cli={`machinarchy run --do system.facts --on ${quote(name)}`}
            label="Collect details"
            onCancel={onClose}
          />
        </form>
      )}
    </Dialog>
  );
}

function Collecting({ run, host, onClose }: { run: Operation; host: string; onClose: () => void }) {
  const queries = useQueryClient();
  const { operation = run, lost } = useRunEvents(run.id);
  const { state } = operation.status;
  const look = runLook(state);
  const done = state === "Succeeded";
  // The page then shows them, and says when they were reported.
  useEffect(() => {
    if (!done) return;
    void queries.invalidateQueries({ queryKey: ["host", host] });
    void queries.invalidateQueries({ queryKey: ["hosts"] });
    void queries.invalidateQueries({ queryKey: ["runs"] });
    onClose();
  }, [done, host, queries, onClose]);
  return (
    <>
      <p role="status">
        <Lamp state={look.lamp} label={look.label} />
      </p>
      {lost && (
        <p className="alert" role="alert">
          Live updates are paused; trying again.
        </p>
      )}
      {state === "PendingApproval" ? (
        <>
          <p>An owner has to say yes first. The details show up on the page of the host afterwards.</p>
          <ShareRun id={run.id} />
        </>
      ) : !runActive(state) && !done ? (
        <p>
          The details did not arrive. <Link to={`/runs/${run.id}`}>See what went wrong</Link>.
        </p>
      ) : (
        <p className="small muted">You can close this: it goes on, and the page of the host shows the answer.</p>
      )}
      <div className="chips">
        <button type="button" className="btn" data-autofocus onClick={onClose}>
          Close
        </button>
      </div>
    </>
  );
}
