import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useState, type FormEvent } from "react";
import { Link, useParams } from "react-router";
import { api, ApiError } from "../api";
import { quote } from "../config/format";
import { CopyCommand } from "../components/CopyCommand";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { reasonNext, reasonWords } from "../reasons";
import { useCanRun } from "../run/shared";
import { runLook, shortRun } from "../run/states";
import { type LampState } from "../status";
import { Ago } from "../components/Ago";
import { useWho } from "../people";

// Anything a plan says about an item but "right" and "would change".
const itemWords: Record<string, string> = { failed: "could not be checked", skipped: "not checked", unknown: "not known" };

// One plan: what it found on each host. An owner or operator applies it here with its hash, as the CLI does (ADR-110 §4).
export function PlanPage() {
  const { id = "" } = useParams();
  const plan = useQuery({ queryKey: ["config-plan", id], queryFn: () => api.configPlan(id), refetchInterval: (q) => (q.state.data?.state === "pending" ? 2_000 : false) });
  const provenance = useQuery({ queryKey: ["provenance-plan", id], queryFn: () => api.planProvenance(id) });
  const p = plan.data;
  const hosts = p?.hosts ?? [];
  const items = hosts.flatMap((h) => h.items ?? []);
  const changing = items.filter((i) => i.status === "drifted").length;
  const right = items.filter((i) => i.status === "compliant").length;
  const rows = hosts.flatMap((host) => (host.items ?? []).filter((item) => item.status !== "compliant").map((item) => ({ host, item })));
  const touched = hosts.filter((h) => (h.items ?? []).some((i) => i.status === "drifted"));
  // Hosts nobody could look at: without a word about them the plan reads as "nothing to do".
  const unseen = hosts.filter((h) => h.errorClass);
  const reasons = [...new Set(unseen.map((h) => h.errorClass!))];
  const assignments = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const name = assignments.data?.find((a) => a.id === p?.assignmentId)?.name;
  const who = useWho();
  const applies = provenance.data?.applies ?? [];
  const canApply = useCanRun();
  return (
    <div className="page">
      <p className="small muted">
        <Link to="/plans">Plans and applies</Link> / <span className="mono" title={id}>{id.slice(0, 8)}</span>
      </p>
      {plan.error && <Failure title="Couldn't load the plan" error={plan.error} onRetry={() => void plan.refetch()} />}
      {plan.isPending && <Spinner size="sm" label="Loading plan…" />}
      {p && (
        <>
          <header className="page-head">
            <div>
              <h1 className="title">{name ? `Plan for ${name}` : `Plan ${p.id.slice(0, 8)}`}</h1>
              <p className="small muted">
                Revision {p.revision}
                {p.state !== "complete" && ` · ${p.state === "pending" ? "looking at the hosts" : p.state}`}
                {p.createdAt && <> · planned <Ago at={p.createdAt} /></>}
                {p.createdBy ? ` by ${who(p.createdBy)}` : ""}
              </p>
            </div>
          </header>
          <p>
            {changing > 0
              ? `${touched.length} of ${hosts.length} ${hosts.length === 1 ? "host" : "hosts"} would change: ${changing} ${changing === 1 ? "item" : "items"}.`
              : unseen.length === 0 && items.length > 0 && "Nothing to change: every host already looks as written down."}
          </p>
          {reasons.map((reason) => {
            const count = unseen.filter((h) => h.errorClass === reason).length;
            return (
              <section key={reason} className="banner" aria-label="Not checked">
                <div>
                  <p>
                    {count} of {hosts.length} {hosts.length === 1 ? "host" : "hosts"} could not be checked. {reasonWords(reason)}
                  </p>
                  {reasonNext[reason] && (
                    <p className="small muted">
                      <strong>Next:</strong> {reasonNext[reason]}
                    </p>
                  )}
                </div>
              </section>
            );
          })}
          {rows.length > 0 && (
            <table className="card table" aria-label="What would change">
              <thead>
                <tr className="label">
                  <th>Host</th>
                  <th>Item</th>
                  <th>Now → after</th>
                </tr>
              </thead>
              <tbody>
                {rows.map(({ host, item }) => (
                  <tr key={`${host.hostId}/${item.id}`} className="needs">
                    <td className="host-name">{host.name}</td>
                    <td className="small">
                      {item.type} <span className="mono">{item.id}</span>
                    </td>
                    <td className="small mono">
                      {item.status !== "drifted" && <div>{itemWords[item.status] ?? item.status}</div>}
                      {(item.changes ?? []).map((c) => (
                        <div key={c.property}>
                          <span className="muted">{c.property}:</span> {String(JSON.stringify(c.from) ?? "")} → {String(JSON.stringify(c.to) ?? "")}
                        </div>
                      ))}
                      {item.truncated && <div className="muted">changes cut short</div>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {right > 0 && (
            <details className="card already">
              <summary>
                {right} {right === 1 ? "item is" : "items are"} already right
              </summary>
              <ul className="small">
                {hosts
                  .map((h) => ({ h, fine: (h.items ?? []).filter((i) => i.status === "compliant") }))
                  .filter(({ fine }) => fine.length > 0)
                  .map(({ h, fine }) => (
                    <li key={h.hostId}>
                      <span className="host-name">{h.name}</span>{" "}
                      <span className="muted">{fine.map((i) => `${i.type} ${i.id}`).join(", ")}</span>
                    </li>
                  ))}
              </ul>
            </details>
          )}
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
          <section aria-label="Applies" className="applies">
            <h2 className="heading">{applies.length > 0 ? "What was applied" : "Apply it"}</h2>
            {provenance.data && applies.length === 0 && (
              <p className="small muted">{changing > 0 ? "Nothing has changed yet. Applying does what the list above says, and nothing else." : "There is nothing to apply."}</p>
            )}
            {applies.length > 0 && <ApplyStatus planId={p.id} />}
            {provenance.error && <Failure title="Couldn't load the applies" error={provenance.error} onRetry={() => void provenance.refetch()} />}
            {applies.map((a, n) => (
              <p key={n} className="small muted">
                {a.createdAt && <>Applied <Ago at={a.createdAt} /> by {who(a.createdBy)}</>}
                {a.rolloutId && (
                  <>
                    {" "}
                    ·{" "}
                    <Link to={`/rollouts/${encodeURIComponent(a.rolloutId)}`} title={a.rolloutId}>
                      rollout <span className="mono">{a.rolloutId.slice(0, 8)}</span>
                    </Link>
                  </>
                )}
                {(a.operations ?? []).map((o) => (
                  <Fragment key={o.id}>
                    {" "}
                    ·{" "}
                    <Link to={`/runs/${encodeURIComponent(o.id)}`} title={o.id}>
                      run <span className="mono">{shortRun(o.id)}</span>
                    </Link>
                    {o.state ? ` ${runLook(o.state).label.toLowerCase()}` : ""}
                  </Fragment>
                ))}
              </p>
            ))}
            {p.state === "complete" && p.hash && changing > 0 && (
              <ApplyButton planId={p.id} hash={p.hash} items={changing} hosts={touched.length} allowed={canApply} again={applies.length > 0} />
            )}
            {changing > 0 && (
              <>
                {p.hash && <p className="small muted">It is refused if a host has changed since the plan was made.</p>}
                <InTerminal commands={[`machinarchy assignments apply ${quote(p.id)}`]} />
              </>
            )}
          </section>
        </>
      )}
    </div>
  );
}

// ApplyButton asks once, with the counts the CLI asks with, then sends the hash of the plan that was read.
function ApplyButton({ planId, hash, items, hosts, allowed, again }: { planId: string; hash: string; items: number; hosts: number; allowed: boolean; again: boolean }) {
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
        <button type="button" className={again ? "btn" : "btn btn-primary"} disabled={!allowed} onClick={() => setOpen(true)}>
          {again ? "Apply again…" : "Apply…"}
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
            <CopyCommand label="In the terminal:" command={`machinarchy assignments apply ${quote(planId)}`} />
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

const failedItems = (host: { items?: { id: string; type: string; status: string; error?: { message?: string } }[] | null }) =>
  (host.items ?? []).filter((i) => ["failed", "skipped", "not_run", "unknown"].includes(i.status));

// ApplyStatus shows the latest apply, and when its runs wait for approval, who decides and where.
function ApplyStatus({ planId }: { planId: string }) {
  const apply = useQuery({ queryKey: ["config-apply", planId], queryFn: () => api.configApply(planId), refetchInterval: (q) => (q.state.data?.state === "pending" ? 5_000 : false) });
  const waiting = useQuery({ queryKey: ["approvals"], queryFn: api.pendingRuns, refetchInterval: 10_000 });
  const who = useWho();
  const a = apply.data;
  if (apply.error) return <Failure title="Couldn't load the apply" error={apply.error} onRetry={() => void apply.refetch()} />;
  if (!a) return <Spinner size="sm" label="Loading apply…" />;
  const held = new Set((waiting.data ?? []).map((r) => r.id));
  const broken = (a.hosts ?? []).some((h) => h.state === "failed" || failedItems(h).length > 0);
  const state: { lamp: LampState; label: string } =
    a.state === "pending"
      ? { lamp: "working", label: "Applying" }
      : broken
        ? { lamp: "danger", label: "Not everything worked" }
        : { lamp: "done", label: a.state === "expired" ? "Applied; the details were cleared after their time" : "Applied" };
  const holding = (a.hosts ?? []).filter((h) => held.has(h.operationId));
  return (
    <div className="card applied" role="group" aria-label="Latest apply">
      <p>
        <Lamp state={state.lamp} label={state.label} />
      </p>
      {holding.length > 0 && (
        <p className="small" role="status">
          Waiting for approval: an owner other than {a.createdBy ? who(a.createdBy) : "the person who applied"} decides on <Link to="/approvals">Approvals</Link>. Nothing is changed until then.
        </p>
      )}
      {(a.hosts ?? []).length > 0 && (
        <ul>
          {(a.hosts ?? []).map((h) => {
            const failed = failedItems(h);
            const look: { lamp: LampState; label: string } = held.has(h.operationId)
              ? { lamp: "attention", label: "Waiting for approval" }
              : h.state === "pending"
                ? { lamp: "working", label: "Working" }
                : h.state === "failed" || failed.length > 0
                  ? { lamp: "danger", label: "Failed" }
                  : { lamp: "done", label: "Done" };
            const changed = (h.items ?? []).filter((i) => i.status === "changed").length;
            return (
              <li key={h.hostId}>
                <span className="host-name">{h.name}</span>
                <Lamp state={look.lamp} label={look.label} />
                <span className="small muted">
                  {h.errorClass
                    ? reasonWords(h.errorClass)
                    : failed.length > 0
                      ? failed.map((i) => `${i.type} ${i.id}: ${i.error?.message ?? i.status}`).join("; ")
                      : changed > 0 && `${changed} ${changed === 1 ? "item" : "items"} changed`}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
