import { useQuery } from "@tanstack/react-query";
import { api, type Environment, type Host } from "../api";
import { useShell } from "./Frame";
import { Icon } from "./Icon";

/** An environment by name, with a lock when it asks for its name first. */
export function EnvironmentName({ environment }: { environment: Environment }) {
  return (
    <span className="environment">
      {environment.protected && <Icon name="lock" size={12} />}
      {environment.name}
      {environment.protected && <span className="sr"> (protected)</span>}
    </span>
  );
}

// It stands beside the others, or "3 hosts in production" would be said when one is in none.
const none: Environment = { id: 0, name: "no environment", protected: false };

/** The environments these hosts are in. Nothing where there is one environment only, because then it says nothing. */
export function environmentsOf(hosts: Host[], environments: Environment[]): Environment[] {
  if (environments.length < 2) return [];
  const ids = new Set(hosts.map((h) => h.metadata.environmentId || none.id));
  return [...environments, none].filter((e) => ids.has(e.id));
}

/**
 * The same for the hosts with these IDs. Read from every host: a run may touch
 * hosts outside the environment that is chosen in the top bar.
 */
export function useWhere(hostIds: string[]): Environment[] {
  const { environments } = useShell();
  const hosts = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts() });
  return environmentsOf(hosts.data?.filter((h) => hostIds.includes(h.metadata.id)) ?? [], environments);
}

/** " in production and staging", or nothing. */
export function Where({ environments }: { environments: Environment[] }) {
  return environments.map((e, i) => (
    <span key={e.id}>
      {i === 0 ? " in " : i === environments.length - 1 ? " and " : ", "}
      <EnvironmentName environment={e} />
    </span>
  ));
}
