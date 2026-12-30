import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { api } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { quote } from "../run/shared";
import { hostState } from "../status";
import { ConnectionTest, HostForm, useAddedHost, useKeys } from "./AddHost";
import { may } from "../may";

// The page for the first host (ADR-108 §5, ADR-102): over SSH, with a summary of
// what will happen beside the fields, or with an agent, in numbered steps. The
// short dialog on the Hosts page stays for more SSH hosts.
export function AddHostSteps() {
  const { me, hosts } = useShell();
  const [params, setParams] = useSearchParams();
  const how = params.get("how") === "agent" ? "agent" : "ssh";
  const owner = may(me).owner;

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">{hosts.length > 0 ? "Add a host" : "Add your first host"}</h1>
          <p className="small muted">
            {how === "ssh"
              ? "Machinarchy connects to it. Nothing is installed and nothing changes on the machine."
              : "For a machine Machinarchy cannot reach: a small program on it calls Machinarchy instead."}
          </p>
        </div>
        <Link to="/hosts" className="btn btn-ghost">
          Back to hosts
        </Link>
      </header>
      {!owner ? (
        <section className="card note">
          <p>An owner can add hosts.</p>
        </section>
      ) : (
        <>
          <div className="chips" role="group" aria-label="How Machinarchy reaches it">
            <button type="button" className={how === "ssh" ? "chip on" : "chip"} aria-pressed={how === "ssh"} onClick={() => setParams({})}>
              Over SSH
            </button>
            <button
              type="button"
              className={how === "agent" ? "chip on" : "chip"}
              aria-pressed={how === "agent"}
              onClick={() => setParams({ how: "agent" })}
            >
              With an agent
            </button>
          </div>
          {how === "ssh" ? <SSHHost /> : <AgentSteps />}
        </>
      )}
    </div>
  );
}

function Step({ n, title, done, children }: { n: number; title: string; done?: boolean; children?: React.ReactNode }) {
  return (
    <li className="step">
      <strong>
        {n}. {title}
        {done && <span className="small muted"> · Done</span>}
      </strong>
      {children}
    </li>
  );
}

function SSHHost() {
  const keys = useKeys();
  const { query } = keys;
  const { added, check, onAdded } = useAddedHost();
  const navigate = useNavigate();
  if (added) {
    return (
      <section className="card section" aria-label="Test the connection">
        <ConnectionTest host={added} check={check} onClose={() => navigate("/hosts")} />
      </section>
    );
  }
  if (query.isPending) return <Spinner size="sm" label="Loading your keys…" />;
  if (query.error && !query.data) return <Failure title="Couldn't load the keys" error={query.error} onRetry={() => void query.refetch()} />;
  return <HostForm keys={keys} onAdded={onAdded} page />;
}

// Addresses that only the machine itself reaches, as the CLI judges them.
export function sameMachineOnly(url: string): boolean {
  let host: string;
  try {
    host = new URL(url).hostname.replace(/\.$/, "");
  } catch {
    return false;
  }
  return host === "localhost" || host.endsWith(".localhost") || /^127\./.test(host) || ["0.0.0.0", "[::1]", "[::]"].includes(host) || host.startsWith("[::ffff:7f");
}

// Without an address of its own the server leaves agents the one the CLI uses,
// which is taken to be the one of this page.
function AddressWarning() {
  const { data } = useQuery({ queryKey: ["agent-server"], queryFn: api.agentServer, retry: false });
  if (!data) return null;
  const url = data.agentUrl || window.location.origin;
  if (!sameMachineOnly(url)) return null;
  return (
    <p className="alert small">
      {data.agentUrl ? "Agents are told to connect to " : "You reach this server at "}
      <span className="mono">{url}</span>, which only the machine it runs on can reach. Before you add a host, set{" "}
      <span className="mono">MACHINARCHY_AGENT_GATEWAY_URL</span> on the server, or add{" "}
      <span className="mono">--agent-url https://HOST:PORT</span> to the command.
    </p>
  );
}

function AgentSteps() {
  const { hosts } = useShell();
  const [name, setName] = useState("");
  const clean = name.trim();
  const bad = /\s/.test(clean);
  const host = clean && !bad ? hosts.find((h) => h.metadata.name === clean) : undefined;
  const state = host && hostState(host);

  return (
    <ol className="card steps" aria-label="Steps">
      <Step n={1} title="Name the machine">
        <label>
          Name
          <input className="field mono" data-autofocus value={name} onChange={(e) => setName(e.target.value)} />
          <span className="muted">{bad ? "A name has no spaces." : "How you'll find it."}</span>
        </label>
      </Step>
      <Step n={2} title="Add it and get the install command" done={host !== undefined}>
        <p className="small muted">
          This adds the host and prints a one-time token with the command to run on the machine. The CLI makes it so the token is not kept in the
          browser.
        </p>
        <AddressWarning />
        <CopyCommand command={`machinarchy hosts add ${quote(clean && !bad ? clean : "NAME")} --agent`} />
      </Step>
      <Step n={3} title="Run it on the machine and wait">
        {host && state ? (
          <>
            <p>
              <Lamp state={state.lamp} label={state.label} />
            </p>
            <Link className="btn" to={`/hosts/${host.metadata.id}`}>
              Open the host
            </Link>
          </>
        ) : (
          <p className="small muted" aria-live="polite">
            The host appears here once the agent reports in.
          </p>
        )}
      </Step>
    </ol>
  );
}
