import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { Link, useParams } from "react-router";
import { api, ApiError } from "../api";
import { quote, whoIs } from "../config/format";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { Spinner } from "../components/Spinner";
import { useCanRun } from "../run/shared";
import { Ago } from "../components/Ago";

// One plan: what it found on each host. An owner or operator applies it here with its hash, as the CLI does (ADR-110 §4).
export function PlanPage() {
  const { id = "" } = useParams();
  const plan = useQuery({ queryKey: ["config-plan", id], queryFn: () => api.configPlan(id), refetchInterval: (q) => (q.state.data?.state === "pending" ? 2_000 : false) });
  const provenance = useQuery({ queryKey: ["provenance-plan", id], queryFn: () => api.planProvenance(id) });
  const p = plan.data;
  const hosts = p?.hosts ?? [];
  const items = hosts.flatMap((h) => h.items ?? []);
  const changing = items.filter((i) => i.status === "drifted").length;
  const applies = provenance.data?.applies ?? [];
  const canApply = useCanRun();
  return (
    <div className="page">
      <p className="small muted">
        <Link to="/plans">Plans and applies</Link> / <span className="mono">{id}</span>
      </p>
      {plan.error && <Failure title="Couldn't load the plan" error={plan.error} onRetry={() => void plan.refetch()} />}
      {plan.isPending && <Spinner size="sm" label="Loading plan…" />}
      {p && (
        <>
          <header className="page-head">
            <div>
              <h1 className="title">Plan {p.id}</h1>
              <p className="small muted">
                Configuration {p.configurationId} r{p.revision} · {p.state}
                {p.createdAt && <> · planned <Ago at={p.createdAt} /></>}
                {p.createdBy ? ` by ${whoIs(p.createdBy)}` : ""}
              </p>
            </div>
          </header>
          <p className="small">
            {hosts.length} {hosts.length === 1 ? "host" : "hosts"} in the plan · {changing} {changing === 1 ? "item changes" : "items change"}
          </p>
          <table className="card table" aria-label="Plan hosts">
            <thead>
              <tr className="label">
                <th>Host</th>
                <th>Item</th>
                <th>Status</th>
                <th>What changes</th>
              </tr>
            </thead>
            <tbody>
              {hosts.flatMap((h) =>
                (h.items ?? []).map((i) => (
                  <tr key={`${h.hostId}/${i.id}`} className={i.status === "drifted" ? "needs" : undefined}>
                    <td className="host-name">{h.name}</td>
                    <td className="mono small">
                      {i.type} {i.id}
                    </td>
                    <td className="small">{i.status}</td>
                    <td className="small mono">
                      {(i.changes ?? []).map((c) => (
                        <div key={c.property}>
                          {c.property}: {String(JSON.stringify(c.from) ?? "")} → {String(JSON.stringify(c.to) ?? "")}
                        </div>
                      ))}
                      {i.truncated && <div className="muted">changes cut short</div>}
                    </td>
                  </tr>
                )),
              )}
            </tbody>
          </table>
          {p.impact && p.impact.relationships.length > 0 && (
            <section aria-label="Who else is affected">
              <h2 className="label">Who else is affected</h2>
              <ul className="small">
                {p.impact.relationships.map((r) => (
                  <li key={r.id}>
                    {r.from.name} depends on {r.to.name}
                  </li>
                ))}
              </ul>
            </section>
          )}
          <section aria-label="Applies">
            <h2 className="label">Applies</h2>
            {p.state === "complete" && p.hash && changing > 0 && (
              <ApplyButton planId={p.id} hash={p.hash} items={changing} hosts={hosts.filter((h) => (h.items ?? []).some((i) => i.status === "drifted")).length} allowed={canApply} />
            )}
            {applies.length > 0 && <ApplyStatus planId={p.id} />}
            {provenance.error && <Failure title="Couldn't load the applies" error={provenance.error} onRetry={() => void provenance.refetch()} />}
            {provenance.data && applies.length === 0 && <p className="small muted">This plan has not been applied.</p>}
            {applies.map((a, n) => (
              <p key={n} className="small">
                {a.createdAt && <>Applied <Ago at={a.createdAt} /> by {whoIs(a.createdBy)} · </>}
                {a.rolloutId && (
                  <>
                    rollout{" "}
                    <Link className="mono" to={`/rollouts/${encodeURIComponent(a.rolloutId)}`}>
                      {a.rolloutId}
                    </Link>{" "}
                  </>
                )}
                {(a.operations ?? []).map((o) => (
                  <Link key={o.id} className="mono" to={`/runs/${encodeURIComponent(o.id)}`}>
                    {o.id}
                    {o.state ? ` (${o.state})` : ""}{" "}
                  </Link>
                ))}
              </p>
            ))}
            <p className="cli mono">machinarchy assignments apply {quote(p.id)}</p>
            {p.hash && <p className="small muted">The apply names this plan by its hash, so it is refused if the hosts changed since.</p>}
          </section>
        </>
      )}
    </div>
  );
}

// ApplyButton asks once, with the counts the CLI asks with, then sends the hash of the plan that was read.
function ApplyButton({ planId, hash, items, hosts, allowed }: { planId: string; hash: string; items: number; hosts: number; allowed: boolean }) {
  const queries = useQueryClient();
  const [open, setOpen] = useState(false);
  const [confirm, setConfirm] = useState("");
  const apply = useMutation<unknown, Error>({
    mutationFn: () => api.applyPlan(planId, { hash, ...(confirm.trim() ? { confirmEnvironment: confirm.split(",").map((s) => s.trim()) } : {}) }),
    onSuccess: () => {
      setOpen(false);
      void queries.invalidateQueries({ queryKey: ["provenance-plan", planId] });
      void queries.invalidateQueries({ queryKey: ["config-apply", planId] });
      void queries.invalidateQueries({ queryKey: ["approvals"] });
    },
  });
  const protectedEnvironment = apply.error instanceof ApiError && apply.error.code === "protected_environment_confirmation_required";
  const send = (event: FormEvent) => {
    event.preventDefault();
    if (!apply.isPending) apply.mutate();
  };
  return (
    <>
      <div className="chips">
        <button type="button" className="btn btn-primary" disabled={!allowed} onClick={() => setOpen(true)}>
          Apply…
        </button>
        {!allowed && <span className="small muted">An owner or an operator can apply a plan.</span>}
      </div>
      {open && (
        <Dialog label="Apply plan" className="modal" onClose={() => setOpen(false)}>
          <form className="modal-form" onSubmit={send}>
            <h2 className="heading">Apply plan</h2>
            <p>
              Change {items} {items === 1 ? "item" : "items"} on {hosts} {hosts === 1 ? "host" : "hosts"}?
            </p>
            <p className="small muted">A host that changed since the plan is refused for that item. The approval policy may hold the apply until an owner other than you decides.</p>
            {apply.error && (
              <p className="alert" role="alert">
                {apply.error.message}
              </p>
            )}
            {protectedEnvironment && (
              <label>
                Type the protected environment's name to confirm
                <input className="field mono" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
              </label>
            )}
            <p className="cli mono">machinarchy assignments apply {quote(planId)}</p>
            <div className="chips">
              <button type="submit" className="btn btn-primary" disabled={apply.isPending}>
                Apply
              </button>
              <button type="button" className="btn btn-ghost" onClick={() => setOpen(false)}>
                Not now
              </button>
            </div>
          </form>
        </Dialog>
      )}
    </>
  );
}

// ApplyStatus shows the latest apply, and when its runs wait for approval, who decides and where.
function ApplyStatus({ planId }: { planId: string }) {
  const apply = useQuery({ queryKey: ["config-apply", planId], queryFn: () => api.configApply(planId), refetchInterval: (q) => (q.state.data?.state === "pending" ? 5_000 : false) });
  const waiting = useQuery({ queryKey: ["approvals"], queryFn: api.pendingRuns, refetchInterval: 10_000 });
  const a = apply.data;
  if (apply.error) return <Failure title="Couldn't load the apply" error={apply.error} onRetry={() => void apply.refetch()} />;
  if (!a) return <Spinner size="sm" label="Loading apply…" />;
  const held = new Set((waiting.data ?? []).map((r) => r.id));
  const holding = (a.hosts ?? []).filter((h) => held.has(h.operationId));
  return (
    <div aria-label="Latest apply">
      <p className="small">
        Latest apply: {a.state}
        {a.createdBy ? ` · requested by ${whoIs(a.createdBy)}` : ""}
      </p>
      {holding.length > 0 && (
        <p className="small" role="status">
          Waiting for approval: an owner other than {a.createdBy ? whoIs(a.createdBy) : "the person who applied"} decides on <Link to="/approvals">Approvals</Link>. Nothing is changed until then.
        </p>
      )}
      {(a.hosts ?? []).length > 0 && (
        <ul className="small">
          {(a.hosts ?? []).map((h) => (
            <li key={h.hostId}>
              {h.name}: {held.has(h.operationId) ? "waiting for approval" : h.state}
              {h.errorClass ? ` (${h.errorClass})` : ""}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
