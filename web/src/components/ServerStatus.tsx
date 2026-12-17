import { useQuery } from "@tanstack/react-query";
import { api } from "../api";

// The sidebar's foot: whether the server is ready, and which release it runs.
export function ServerStatus() {
  const status = useQuery({
    queryKey: ["server-status"],
    queryFn: async () => ({ ready: await api.ready(), version: (await api.version()).version }),
    refetchInterval: 30_000,
    retry: false,
  });
  let lamp = "idle";
  let text = "Checking server…";
  if (status.isError) [lamp, text] = ["danger", "Server not reachable"];
  else if (status.data) {
    const { ready, version } = status.data;
    const release = /^\d/.test(version) ? `v${version}` : version;
    [lamp, text] = ready ? ["ok", `Server ok · ${release}`] : ["danger", "Server not ready"];
  }
  return (
    <div className="side-item side-status" title={text}>
      <span className={`lamp lamp-${lamp}`} aria-hidden="true">
        <span className="eyes">
          <span className="eye" />
          <span className="eye" />
        </span>
      </span>
      <span className="side-label">{text}</span>
    </div>
  );
}
