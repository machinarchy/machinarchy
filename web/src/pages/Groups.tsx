import { useQuery } from "@tanstack/react-query";
import { api } from "../api";
import { CopyCommand } from "../components/CopyCommand";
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
          <p className="small muted">A name for the hosts you often pick together. Who is in it is worked out each time, from their tags.</p>
        </div>
      </header>
      {(groups.data ?? []).length > 0 && <CopyCommand label="New group:" command="machinarchy hosts groups create web --tagged role=web" />}
      {groups.error && <Failure title="Couldn't load groups" error={groups.error} onRetry={() => void groups.refetch()} />}
      {groups.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {groups.data && groups.data.length === 0 && (
        <EmptyState title="No groups yet" pose="server">
          <p>Give the hosts you pick together a name, such as “web” for everything tagged role=web. New hosts with that tag join by themselves.</p>
          <CopyCommand command="machinarchy hosts groups create web --tagged role=web" />
        </EmptyState>
      )}
      {(groups.data ?? []).length > 0 && (
        <table className="card table" aria-label="Groups">
          <thead>
            <tr className="label">
              <th>Name</th>
              <th>Hosts tagged</th>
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
      <h2 className="heading">What depends on what</h2>
      <p className="small muted">A plan warns you when it touches a host that others depend on.</p>
      <CopyCommand label="New dependency:" command="machinarchy hosts relationships create web-01 db-primary" />
      {relationships.error && <Failure title="Couldn't load relationships" error={relationships.error} onRetry={() => void relationships.refetch()} />}
      {relationships.data && relationships.data.length === 0 && <p className="small muted">Nothing is written down yet.</p>}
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
