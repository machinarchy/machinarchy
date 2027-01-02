import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { api, type AgentServer, type Host } from "../api";
import { privateFolder } from "../cli";
import { CopyCommand } from "../components/CopyCommand";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { useUnsaved } from "../components/Unsaved";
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
  const [changed, setChanged] = useState(false);
  const unsaved = useUnsaved(changed);
  if (added) {
    return (
      <section className="card section" aria-label="Test the connection">
        <ConnectionTest host={added} check={check} onClose={() => navigate("/hosts")} />
      </section>
    );
  }
  if (query.isPending) return <Spinner size="sm" label="Loading your keys…" />;
  if (query.error && !query.data) return <Failure title="Couldn't load the keys" error={query.error} onRetry={() => void query.refetch()} />;
  return (
    <>
      <HostForm keys={keys} onAdded={onAdded} onChanged={setChanged} page />
      {unsaved.question}
    </>
  );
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

// Names that no public authority signs a certificate for, as the CLI judges
// them (innerSuffixes in internal/cli/profile/inner.go).
const INNER = /(^[^.]+|\.(local|internal|home\.arpa|localdomain|lan|home|corp|intranet|private|test))$/;

/** Whether any machine can be expected to accept the certificate of this address. */
export function knownCertificate(address: string): boolean {
  let url: URL;
  try {
    url = new URL(address);
  } catch {
    return false;
  }
  const host = url.hostname.replace(/\.$/, "");
  return url.protocol === "https:" && !host.startsWith("[") && !/^\d+(\.\d+){3}$/.test(host) && !INNER.test(host);
}

/**
 * What to run on the machine (ADR-137), the same as the CLI prints. Where the
 * machine may not know the certificate, the script is compared before it runs, in
 * the private folder;
 * `curl -k … | sudo bash` is never shown. Without a token it updates the agent.
 */
export function installCommand(server: { url: string; sha256: string }, token: string, known: boolean): string {
  const url = server.url.includes("[") ? `'${server.url}'` : server.url;
  return known
    ? `curl -fsS ${url} | sudo bash${token && ` -s -- ${token}`}`
    : `${privateFolder}\ncurl -fsSko agent.sh ${url} &&\necho '${server.sha256}  agent.sh' | sha256sum -c --quiet &&\nsudo bash agent.sh${token && ` ${token}`})`;
}

// The first address that only the server's own machine reaches: of the
// installer, then for agents. Without an address of its own the server leaves
// agents the one the CLI uses, which is taken to be the one of this page.
function AddressWarning({ data }: { data: AgentServer }) {
  const agents = data.agentUrl || window.location.origin;
  const install = data.installUrl && sameMachineOnly(data.installUrl) ? new URL(data.installUrl).origin : "";
  if (!install && !sameMachineOnly(agents)) return null;
  return (
    <p className="alert small">
      {install ? "The machine is told to fetch the agent from " : data.agentUrl ? "Agents are told to connect to " : "You reach this server at "}
      <span className="mono">{install || agents}</span>, which only the machine it runs on can reach. Before you add a host, set{" "}
      <span className="mono">{install ? "MACHINARCHY_PUBLIC_URL" : "MACHINARCHY_AGENT_GATEWAY_URL"}</span> on the server
      {!data.installUrl && (
        <>
          , or add <span className="mono">--agent-url https://HOST:PORT</span> to the command
        </>
      )}
      .
    </p>
  );
}

// addAgentHost does what `machinarchy hosts add NAME --agent` does.
async function addAgentHost(name: string, environmentId?: number): Promise<Host> {
  const shared = (await api.accessProfiles()).find((p) => p.name.toLowerCase() === "agents");
  if (shared && (await api.accessProfile(shared.id)).spec?.connectorKind !== "agent")
    throw new Error("The access entry “agents” is not for agents. Add the host with the CLI and name another one with --access.");
  const profile = shared ?? (await api.createAgentProfile());
  return api.createAgentHost({ name, environmentId, spec: { accessProfileId: profile.id } });
}

function InstallLine({ name, server, issued }: { name: string; server: { url: string; sha256: string }; issued: { token: string; expiresAt: string } }) {
  const usual = knownCertificate(server.url);
  const [refused, setRefused] = useState(false);
  const known = usual && !refused;
  return (
    <>
      <p className="small">
        Run {known ? "this line" : "these lines together"} on <strong>{name}</strong> (Linux with systemd). The token in {known ? "it" : "them"} works once, until{" "}
        {new Date(issued.expiresAt).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}, and is shown only now.
      </p>
      <CopyCommand command={installCommand(server, issued.token, known)} />
      {!known && (
        <p className="small muted">
          <span className="mono">-k</span> is right here: the machine may not know the certificate of this server, and the checksum proves the script instead.
        </p>
      )}
      <p className="small muted">
        Without the token at the end it asks for it, so it stays out of the shell's history. On a machine that has joined that updates the agent.
      </p>
      {usual && (
        <p>
          <button type="button" className="link small" onClick={() => setRefused(!refused)}>
            {refused ? "Back to the short line" : "curl reports a certificate problem"}
          </button>
        </p>
      )}
    </>
  );
}

function AgentSteps() {
  const { hosts, environment } = useShell();
  const queries = useQueryClient();
  const { data: server } = useQuery({ queryKey: ["agent-server"], queryFn: api.agentServer, retry: false });
  const [name, setName] = useState("");
  const [added, setAdded] = useState<Host | null>(null);
  // Kept here only: a query or the storage of the browser would keep the token.
  const [issued, setIssued] = useState<{ token: string; expiresAt: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const clean = name.trim();
  const bad = /\s/.test(clean);
  const host = clean && !bad ? hosts.find((h) => h.metadata.name === clean) : undefined;
  const state = host && hostState(host);
  const waiting = host?.status.conditions?.some((c) => c.type === "Ready" && c.reason === "AgentNotEnrolled");
  const installer = server?.installUrl && server.installSha256 ? { url: server.installUrl, sha256: server.installSha256 } : null;
  // A host of before gets a new token with the CLI, which asks for its name.
  const taken = host !== undefined && host.metadata.id !== added?.metadata.id;

  // Once the host is there, by this page or the CLI, nothing typed is left.
  const unsaved = useUnsaved(clean !== "" && !added && !host);

  const add = async (event: FormEvent) => {
    event.preventDefault();
    if (!clean || bad || busy || taken) return;
    setBusy(true);
    setProblem("");
    try {
      // After a failure at the token the host is there already.
      const mine = added ?? (await addAgentHost(clean, environment?.id));
      setAdded(mine);
      void queries.invalidateQueries({ queryKey: ["hosts"] });
      setIssued(await api.createEnrollmentToken(mine.metadata.id));
    } catch (error) {
      setProblem(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <ol className="card steps" aria-label="Steps">
        <Step n={1} title="Name the machine">
          <label>
            Name
            <input className="field mono" data-autofocus value={name} readOnly={added !== null} onChange={(e) => setName(e.target.value)} />
            <span className="muted">{bad ? "A name has no spaces." : "How you'll find it."}</span>
          </label>
        </Step>
        <Step n={2} title="Add it and get the install command" done={issued !== null || (!installer && host !== undefined)}>
          {server && <AddressWarning data={server} />}
          {!installer || taken ? (
            <>
              <p className="small muted">
                {taken
                  ? "A host with this name is there already. This prints a new one-time token with the command to run on the machine."
                  : "This adds the host and prints a one-time token with the command to run on the machine."}
              </p>
              <CopyCommand command={taken ? `machinarchy hosts enroll ${quote(clean)}` : `machinarchy hosts add ${quote(clean && !bad ? clean : "NAME")} --agent`} />
            </>
          ) : issued ? (
            <InstallLine name={clean} server={installer} issued={issued} />
          ) : (
            <form onSubmit={(event) => void add(event)}>
              <p className="small muted">
                This adds the host{environment ? ` to the ${environment.name} environment` : ""} and shows one command to run on the machine. It holds a token that
                works once.
              </p>
              {problem && (
                <p className="alert" role="alert">
                  {problem}
                </p>
              )}
              <div className="chips">
                <button type="submit" className="btn btn-primary" disabled={!clean || bad || busy}>
                  {added ? "Try again" : "Add the host"}
                </button>
              </div>
              <InTerminal commands={[`machinarchy hosts add ${quote(clean && !bad ? clean : "NAME")} --agent${environment ? ` --env ${quote(environment.name)}` : ""}`]} />
            </form>
          )}
        </Step>
        <Step n={3} title="Run it on the machine and wait">
          {host && state && !waiting ? (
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
      {unsaved.question}
    </>
  );
}
