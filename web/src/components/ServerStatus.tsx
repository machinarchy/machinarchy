import { useEffect, useState } from "react";
import { Link } from "react-router";
import { useServerStatus, type Lost } from "../live";
import { ago } from "../status";

/** Under the top bar while nothing new arrives: that it is so, and how old what the page shows is. */
export function ConnectionLost({ lost }: { lost: Lost }) {
  // The age grows while nothing else happens.
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 10_000);
    return () => clearInterval(timer);
  }, []);
  const at = new Date(lost.since);
  const today = at.toDateString() === new Date(now).toDateString();
  return (
    <section className="connection-lost" aria-label="Connection">
      {/* Only this is read out: the age changes. */}
      <strong role="alert">{lost.why === "unreachable" ? "No connection to the server." : "The server is not ready."}</strong>{" "}
      What you see is from{" "}
      <time dateTime={at.toISOString()}>
        {at.toLocaleString(undefined, { ...(today ? {} : { dateStyle: "medium" }), timeStyle: "short" })} ({ago(at.toISOString(), now)})
      </time>{" "}
      or earlier. It is read again by itself as soon as the server answers.
    </section>
  );
}

// The sidebar's foot: whether the server is ready, and which release it runs.
export function ServerStatus() {
  const status = useServerStatus();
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
