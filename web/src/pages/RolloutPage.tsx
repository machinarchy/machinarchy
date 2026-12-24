import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api } from "../api";
import { quote, rolloutLook, whoIs } from "../config/format";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { type LampState } from "../status";
import { Ago } from "../components/Ago";

const batchLook = (state: string | undefined, failed: number): { lamp: LampState; label: string } =>
  failed > 0 ? { lamp: "danger", label: "Failed" } : state === "finished" ? { lamp: "ok", label: "Done" } : state === "running" ? { lamp: "working", label: "Running" } : { lamp: "idle", label: "Not started" };

// One rollout: its batches and hosts. Pause, resume and abort are CLI commands, shown as such.
export function RolloutPage() {
  const { id = "" } = useParams();
  const rollout = useQuery({ queryKey: ["rollout", id], queryFn: () => api.rollout(id) });
  const r = rollout.data;
  const look = r ? rolloutLook(r.state, r.releasedBatch) : undefined;
  return (
    <div className="page">
      <p className="small muted">
        <Link to="/rollouts">Rollouts</Link> / <span className="mono">{id}</span>
      </p>
      {rollout.error && <Failure title="Couldn't load the rollout" error={rollout.error} onRetry={() => void rollout.refetch()} />}
      {rollout.isPending && <Spinner size="sm" label="Loading rollout…" />}
      {r && look && (
        <>
          <header className="page-head">
            <div>
              <h1 className="title">Rollout {r.id}</h1>
              <p className="small muted">
                <Lamp state={look.lamp} label={look.label} /> · {r.hosts.length} hosts, up to {r.batchSize} at a time · stops at {r.failureThreshold} failed
                {r.healthGate ? " · each batch is checked before the next" : ""}
                {r.createdAt && <> · started <Ago at={r.createdAt} /></>}
                {r.createdAt ? " by " : " · by "}
                {whoIs(r.actor)}
              </p>
              {r.reason && <p className="small">{r.reason}</p>}
              <p className="small">
                Plan <Link className="mono" to={`/plans/${encodeURIComponent(r.planId)}`}>{r.planId}</Link>
                {(r.state === "pending_approval") && (
                  <>
                    {" "}
                    · waits for approval on <Link to="/approvals">Approvals</Link>
                  </>
                )}
              </p>
            </div>
          </header>
          <p className="cli mono">machinarchy assignments rollout pause {quote(r.id)}</p>
          <p className="cli mono">machinarchy assignments rollout abort {quote(r.id)}</p>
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
                    {b.gate?.state ? ` · health check ${b.gate.state}` : ""}
                  </p>
                </div>
              );
            })}
          </section>
          <table className="card table" aria-label="Rollout hosts">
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
                  <td className="small">
                    {h.state ?? ""}
                    {h.errorClass ? ` · ${h.errorClass}` : ""}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </div>
  );
}
