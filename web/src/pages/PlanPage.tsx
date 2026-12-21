import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api } from "../api";
import { quote, whoIs } from "../config/format";
import { Failure } from "../components/Failure";
import { Spinner } from "../components/Spinner";
import { ago } from "../status";

// One plan: what it found on each host. Applying needs the plan hash and is done in the CLI.
export function PlanPage() {
  const { id = "" } = useParams();
  const plan = useQuery({ queryKey: ["config-plan", id], queryFn: () => api.configPlan(id) });
  const provenance = useQuery({ queryKey: ["provenance-plan", id], queryFn: () => api.planProvenance(id) });
  const p = plan.data;
  const hosts = p?.hosts ?? [];
  const items = hosts.flatMap((h) => h.items ?? []);
  const changing = items.filter((i) => i.status === "drifted").length;
  const applies = provenance.data?.applies ?? [];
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
                {p.createdAt ? ` · planned ${ago(p.createdAt)}` : ""}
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
            {provenance.error && <Failure title="Couldn't load the applies" error={provenance.error} onRetry={() => void provenance.refetch()} />}
            {provenance.data && applies.length === 0 && <p className="small muted">This plan has not been applied.</p>}
            {applies.map((a, n) => (
              <p key={n} className="small">
                {a.createdAt ? `Applied ${ago(a.createdAt)} by ${whoIs(a.createdBy)} · ` : ""}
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
