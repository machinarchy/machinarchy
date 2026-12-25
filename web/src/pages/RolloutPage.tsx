import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api } from "../api";
import { quote, rolloutLook } from "../config/format";
import { Failure } from "../components/Failure";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { type LampState } from "../status";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";
import { useWho } from "../people";
import { reasonWords } from "../reasons";

const batchLook = (state: string | undefined, failed: number): { lamp: LampState; label: string } =>
  failed > 0 ? { lamp: "danger", label: "Failed" } : state === "finished" ? { lamp: "ok", label: "Done" } : state === "running" ? { lamp: "working", label: "Running" } : { lamp: "idle", label: "Not started" };

const hostStates: Record<string, { lamp: LampState; label: string }> = {
  pending: { lamp: "idle", label: "Not started" },
  released: { lamp: "working", label: "Running" },
  succeeded: { lamp: "done", label: "Done" },
  failed: { lamp: "danger", label: "Failed" },
};
const hostLook = (state: string | undefined) => (state ? (hostStates[state] ?? { lamp: "idle" as const, label: state }) : { lamp: "idle" as const, label: "Not started" });
const gateWords: Record<string, string> = {
  waiting: "then a health check",
  checking: "checking that they are healthy",
  passed: "health check passed",
  failed: "health check failed",
};
const verbs: Record<string, string> = { pause: "Pause", resume: "Resume", abort: "end" };

// One rollout: its batches and hosts. Pause, resume and abort are CLI commands, shown as such.
export function RolloutPage() {
  const { id = "" } = useParams();
  const rollout = useQuery({ queryKey: ["rollout", id], queryFn: () => api.rollout(id) });
  const r = rollout.data;
  const look = r ? rolloutLook(r.state, r.releasedBatch) : undefined;
  const who = useWho();
  const assignments = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const name = assignments.data?.find((a) => a.id === r?.assignmentId)?.name;
  // What the CLI can still do with it.
  const can = r?.state === "running" ? ["pause", "abort"] : r?.state === "paused" ? ["resume", "abort"] : [];
  return (
    <div className="page">
      <p className="small muted">
        <Link to="/rollouts">Rollouts</Link> / <span className="mono" title={id}>{id.slice(0, 8)}</span>
      </p>
      {rollout.error && <Failure title="Couldn't load the rollout" error={rollout.error} onRetry={() => void rollout.refetch()} />}
      {rollout.isPending && <Spinner size="sm" label="Loading rollout…" />}
      {r && look && (
        <>
          <header className="page-head">
            <div>
              <h1 className="title">{name ? `Rollout of ${name}` : `Rollout ${r.id.slice(0, 8)}`}</h1>
              <p className="small muted">
                <Lamp state={look.lamp} label={look.label} /> · {r.hosts.length} hosts, up to {r.batchSize} at a time · stops at {r.failureThreshold} failed
                {r.healthGate ? " · each batch is checked before the next" : ""}
                {r.createdAt && <> · started <Ago at={r.createdAt} /></>}
                {r.createdAt ? " by " : " · by "}
                {who(r.actor)}
              </p>
              {r.reason && <p className="small">{r.reason}</p>}
              <p className="small">
                <Link to={`/plans/${encodeURIComponent(r.planId)}`} title={r.planId}>
                  See the plan
                </Link>
                {(r.state === "pending_approval") && (
                  <>
                    {" "}
                    · waits for approval on <Link to="/approvals">Approvals</Link>
                  </>
                )}
              </p>
            </div>
          </header>
          {can.length > 0 && <InTerminal label={`${can.map((c) => verbs[c]).join(" or ")} it in the terminal`} commands={can.map((c) => `machinarchy assignments rollout ${c} ${quote(r.id)}`)} />}
          <section aria-label="Batches" className="chips">
            {r.batches.map((b) => {
              const bl = batchLook(b.state, b.failed);
              const names = r.hosts.filter((h) => h.batch === b.number).map((h) => h.name);
              return (
                <div key={b.number} className="card note" aria-label={`Batch ${b.number}`}>
                  <p className="label">
                    Batch {b.number}
                    {b.number === 1 && r.canarySize ? " · canary" : ""}
                  </p>
                  <p>
                    {b.hosts ?? names.length} {(b.hosts ?? names.length) === 1 ? "host" : "hosts"}
                  </p>
                  <p className="small mono">{names.slice(0, 2).join(", ")}{names.length > 2 ? `, +${names.length - 2}` : ""}</p>
                  <Lamp state={bl.lamp} label={bl.label} />
                  <p className="small muted">
                    {b.succeeded} ok, {b.failed} failed
                    {b.gate?.state ? ` · ${gateWords[b.gate.state] ?? `health check ${b.gate.state}`}` : ""}
                  </p>
                </div>
              );
            })}
          </section>
          <Table label="Rollout hosts">
            <thead>
              <tr className="label">
                <th>Host</th>
                <th>Batch</th>
                <th>State</th>
              </tr>
            </thead>
            <tbody>
              {r.hosts.map((h) => (
                <tr key={h.hostId}>
                  <td className="host-name">{h.name}</td>
                  <td className="small">{h.batch}</td>
                  <td>
                    <Lamp state={hostLook(h.state).lamp} label={hostLook(h.state).label} />
                    {h.errorClass && <div className="small muted">{reasonWords(h.errorClass)}</div>}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        </>
      )}
    </div>
  );
}
