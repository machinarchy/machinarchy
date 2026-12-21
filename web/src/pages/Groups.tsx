import { useQuery } from "@tanstack/react-query";
import { api } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lines, Skeleton } from "../components/Skeleton";

export function Groups() {
  const groups = useQuery({ queryKey: ["host-groups"], queryFn: api.hostGroups });
  const relationships = useQuery({ queryKey: ["host-relationships"], queryFn: api.hostRelationships });
  const hosts = useQuery({ queryKey: ["hosts-all"], queryFn: () => api.hosts() });
  const hostName = new Map((hosts.data ?? []).map((h) => [h.metadata.id, h.metadata.name]));
  const groupName = new Map((groups.data ?? []).map((g) => [g.id, g.name]));
  const end = (e: { hostId: string; service?: string }) => `${hostName.get(e.hostId) ?? e.hostId}${e.service ? ` (${e.service})` : ""}`;
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Groups</h1>
          <p className="small muted">Saved selections of hosts, and which hosts depend on which. Members are worked out when a run starts.</p>
        </div>
      </header>
      <p className="small muted">This page reads groups and relationships; changing them is done in the CLI.</p>
      <h2 className="label">Groups</h2>
      <p className="cli mono">machinarchy hosts groups</p>
      {groups.error && <Failure title="Couldn't load groups" error={groups.error} onRetry={() => void groups.refetch()} />}
      {groups.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {groups.data && groups.data.length === 0 && (
        <EmptyState title="No groups yet">
          <p>A group saves a selector or lists other groups. Create one in the CLI.</p>
        </EmptyState>
      )}
      {(groups.data ?? []).length > 0 && (
        <table className="card table" aria-label="Groups">
          <thead>
            <tr className="label">
              <th>Name</th>
              <th>Selector</th>
              <th>Includes</th>
              <th>About</th>
            </tr>
          </thead>
          <tbody>
            {(groups.data ?? []).map((g) => (
              <tr key={g.id}>
                <td className="host-name">{g.name}</td>
                <td className="small mono">{g.selector}</td>
                <td className="small">{(g.includes ?? []).map((id) => groupName.get(id) ?? id).join(", ")}</td>
                <td className="small">{g.description}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <h2 className="label">Relationships</h2>
      <p className="cli mono">machinarchy hosts relationships</p>
      {relationships.error && <Failure title="Couldn't load relationships" error={relationships.error} onRetry={() => void relationships.refetch()} />}
      {relationships.data && relationships.data.length === 0 && <p className="small muted">No relationships declared.</p>}
      {(relationships.data ?? []).length > 0 && (
        <table className="card table" aria-label="Relationships">
          <thead>
            <tr className="label">
              <th>Host</th>
              <th>Depends on</th>
            </tr>
          </thead>
          <tbody>
            {(relationships.data ?? []).map((r) => (
              <tr key={r.id}>
                <td className="small">{end(r.from)}</td>
                <td className="small">{end(r.to)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
