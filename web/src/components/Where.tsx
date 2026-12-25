import { useQuery } from "@tanstack/react-query";
import { api, type Environment } from "../api";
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

/**
 * The environments these hosts are in. Read from every host: a run may touch
 * hosts outside the environment that is chosen in the top bar. Nothing where
 * there is one environment only, because then it says nothing.
 */
export function useWhere(hostIds: string[]): Environment[] {
  const { environments } = useShell();
  const hosts = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts() });
  if (environments.length < 2) return [];
  const ids = new Set(hosts.data?.filter((h) => hostIds.includes(h.metadata.id)).map((h) => h.metadata.environmentId));
  return environments.filter((e) => ids.has(e.id));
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
