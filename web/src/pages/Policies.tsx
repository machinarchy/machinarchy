import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useParams } from "react-router";
import { api, type ConfigPolicy } from "../api";
import { quote } from "../config/format";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";

export function Policies() {
  const { name } = useParams();
  const list = useQuery({ queryKey: ["config-policies"], queryFn: api.configPolicies });
  const policies = list.data ?? [];
  const selected = policies.find((p) => p.name === name) ?? (name ? undefined : policies[0]);

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Policies</h1>
          <p className="small muted">Rules a change must keep before it reaches a host. A policy that enforces can block a plan or an apply.</p>
        </div>
      </header>
      <p className="small muted">This page reads policies; publishing them is done in the CLI.</p>
      <p className="cli mono">machinarchy policies</p>
      {list.error && <Failure title="Couldn't load policies" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && policies.length === 0 && (
        <EmptyState title="No policies yet">
          <p>A policy lists rules for configurations. Publish one in the CLI, then read it here.</p>
        </EmptyState>
      )}
      {name && list.data && !selected && <p className="muted">No policy is named {name}.</p>}
      {selected && (
        <div className="config-split">
          <nav aria-label="Policies" className="config-list">
            {policies.map((p) => (
              <Link key={p.id} to={`/policies/${encodeURIComponent(p.name)}`} className={p.id === selected.id ? "card config-pick on" : "card config-pick"}>
                <span className="host-name">{p.name}</span>
                <span className="small muted mono">r{p.latestRevision}</span>
              </Link>
            ))}
          </nav>
          <Detail key={selected.id} policy={selected} />
        </div>
      )}
    </div>
  );
}

function Detail({ policy }: { policy: ConfigPolicy }) {
  const [number, setNumber] = useState(policy.latestRevision);
  const revisions = useQuery({ queryKey: ["config-policy-revisions", policy.id], queryFn: () => api.configPolicyRevisions(policy.id) });
  const revision = useQuery({ queryKey: ["config-policy-revision", policy.id, number], queryFn: () => api.configPolicyRevision(policy.id, number) });

  return (
    <section aria-label={policy.name} className="config-detail">
      <h2 className="title">
        {policy.name} <span className="small muted mono">r{number}</span>
        {revision.data?.mode && <span className="small muted"> · {revision.data.mode}</span>}
      </h2>
      <p className="cli mono">machinarchy policies show {quote(policy.name)}</p>
      {revision.error && <Failure title="Couldn't load the revision" error={revision.error} onRetry={() => void revision.refetch()} />}
      {revision.data && (
        <pre className="card document mono" aria-label="Rules">
          {JSON.stringify(revision.data.document, null, 2)}
        </pre>
      )}
      <h3 className="label">Revisions</h3>
      <p className="cli mono">machinarchy policies revisions {quote(policy.name)}</p>
      {revisions.error && <Failure title="Couldn't load revisions" error={revisions.error} onRetry={() => void revisions.refetch()} />}
      <ul className="card revision-list" aria-label="Revisions">
        {[...(revisions.data ?? [])]
          .sort((a, b) => b.number - a.number)
          .map((r) => (
            <li key={r.number}>
              <button type="button" className={r.number === number ? "revision on" : "revision"} onClick={() => setNumber(r.number)}>
                <span className="mono">r{r.number}</span>
                <span className="small muted">
                  <Ago at={r.createdAt} />
                  {r.mode ? ` · ${r.mode}` : ""}
                </span>
              </button>
            </li>
          ))}
      </ul>
    </section>
  );
}
