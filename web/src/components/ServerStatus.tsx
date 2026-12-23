import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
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
  let release = "";
  if (status.isError) [lamp, text] = ["danger", "Server not reachable"];
  else if (status.data) {
    const { ready, version } = status.data;
    if (ready) [lamp, text, release] = ["ok", "Server ok", /^\d/.test(version) ? `v${version}` : version];
    else [lamp, text] = ["danger", "Server not ready"];
  }
  return (
    <Link to="/settings/server" className="side-status" title={release ? `${text}, ${release}` : text}>
      <span className={`lamp lamp-${lamp}`} aria-hidden="true">
        <span className="eyes">
          <span className="eye" />
          <span className="eye" />
        </span>
      </span>
      <span className="side-label">{text}</span>
      {release && <span className="side-release">{release}</span>}
    </Link>
  );
}
