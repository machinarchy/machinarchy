import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useParams } from "react-router";
import { api, type ConfigPolicy } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lines, Skeleton } from "../components/Skeleton";
import { Ago } from "../components/Ago";

interface Rule {
  id?: string;
  check?: string;
  types?: string[];
  paths?: string[];
  limit?: number;
  minApprovers?: number;
}

// A rule as a sentence. A check this page does not know keeps its own name.
function ruleWords(rule: Rule): string {
  const { limit = 0, minApprovers = 1 } = rule;
  switch (rule.check) {
    case "forbidden_item_type":
      return `No item of type ${(rule.types ?? []).join(", ")}.`;
    case "forbidden_path":
      return `No file or directory at or below ${(rule.paths ?? []).join(", ")}.`;
    case "no_world_writable":
      return "No file or directory that everybody may write.";
    case "max_targets":
      return `An assignment reaches ${limit} ${limit === 1 ? "host" : "hosts"} at most.`;
    case "max_batch_size":
      return `An assignment changes ${limit} ${limit === 1 ? "host" : "hosts"} at once at most.`;
    case "no_enforce":
      return "No assignment changes hosts by itself (enforce mode).";
    case "reviewed_revision":
      return `Each revision has ${minApprovers} recorded ${minApprovers === 1 ? "review" : "reviews"} or more.`;
  }
  return rule.check ?? "";
}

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
          <p className="small muted">Rules for configurations. A policy only reports what breaks a rule, or stops the change when it enforces.</p>
        </div>
      </header>
      {policies.length > 0 && <CopyCommand label="New policy:" command="machinarchy policies create NAME --file FILE" />}
      {list.error && <Failure title="Couldn't load policies" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && policies.length === 0 && (
        <EmptyState title="No policies yet" pose="list">
          <p>A policy is a safety net, for example: no configuration may touch /etc/ssh, and no change reaches more than 20 hosts.</p>
          <CopyCommand command="machinarchy policies create NAME --file FILE" />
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

  const found = (revision.data?.document as { rules?: Rule[] } | undefined)?.rules;
  const rules = Array.isArray(found) ? found : [];

  return (
    <section aria-label={policy.name} className="config-detail">
      <h2 className="title">
        {policy.name} <span className="small muted mono">r{number}</span>
        {revision.data?.mode && <span className="small muted"> · {revision.data.mode === "enforce" ? "stops changes" : "only reports"}</span>}
      </h2>
      {revision.error && <Failure title="Couldn't load the revision" error={revision.error} onRetry={() => void revision.refetch()} />}
      {revision.data && (
        <>
          {rules.length > 0 && (
            <ul className="card revision-list" aria-label="Rules in words">
              {rules.map((rule, i) => (
                <li key={rule.id ?? i} className="stage">
                  {ruleWords(rule)} <span className="small mono muted">{rule.id}</span>
                </li>
              ))}
            </ul>
          )}
          <details className="more-options">
            <summary>The document as published</summary>
            <pre className="card document mono" aria-label="Rules">
              {JSON.stringify(revision.data.document, null, 2)}
            </pre>
          </details>
        </>
      )}
      <h3 className="label">Revisions</h3>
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
