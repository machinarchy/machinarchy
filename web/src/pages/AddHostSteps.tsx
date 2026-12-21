import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { api, type GeneratedProfile } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { quote } from "../run/shared";
import { hostState } from "../status";
import { ConnectionTest, HostForm, NewKeyProfile, useAddedHost } from "./AddHost";

// The page of numbered steps for the first host (ADR-108 §5, ADR-102): over SSH
// (with a new key when there is no access profile yet) or with an agent. The
// short dialog on the Hosts page stays for more SSH hosts.
export function AddHostSteps() {
  const { me } = useShell();
  const [params, setParams] = useSearchParams();
  const how = params.get("how") === "agent" ? "agent" : "ssh";
  const owner = me.role === "owner";

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Add your first host</h1>
          <p className="small muted">Nothing is installed or changed on a machine until you run a command yourself.</p>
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
            <button type="button" className={how === "ssh" ? "btn btn-primary" : "btn"} aria-pressed={how === "ssh"} onClick={() => setParams({})}>
              Over SSH
            </button>
            <button
              type="button"
              className={how === "agent" ? "btn btn-primary" : "btn"}
              aria-pressed={how === "agent"}
              onClick={() => setParams({ how: "agent" })}
            >
              With an agent
            </button>
          </div>
          {how === "ssh" ? <SSHSteps /> : <AgentSteps />}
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

function SSHSteps() {
  const profiles = useQuery({ queryKey: ["access-profiles"], queryFn: api.accessProfiles });
  // Kept here so a refetch of the profiles cannot hide the new key before it is copied.
  const [made, setMade] = useState<GeneratedProfile | null>(null);
  const { added, check, onAdded } = useAddedHost();
  const navigate = useNavigate();
  const keyStep = made !== null || profiles.data?.length === 0;
  const signedIn = !profiles.isPending && !profiles.error && !keyStep;

  return (
    <ol className="card steps" aria-label="Steps">
      <Step n={1} title="Choose how to sign in" done={signedIn}>
        {profiles.isPending && <Spinner size="sm" label="Loading access profiles…" />}
        {profiles.error && <Failure title="Couldn't load access profiles" error={profiles.error} onRetry={() => void profiles.refetch()} />}
        {keyStep && <NewKeyProfile made={made} onMade={setMade} onContinue={() => void profiles.refetch().then(() => setMade(null))} />}
        {signedIn && <p className="small muted">An access profile exists. Pick it in the next step.</p>}
      </Step>
      <Step n={2} title="Name the machine" done={added !== null}>
        {signedIn && !added && <HostForm profiles={profiles.data ?? []} onAdded={onAdded} submit="Add the host" />}
        {added && (
          <p className="small">
            <span className="mono">{added.metadata.name}</span> is added.
          </p>
        )}
      </Step>
      <Step n={3} title="Test the connection">
        {added && <ConnectionTest host={added} check={check} onClose={() => navigate("/hosts")} />}
      </Step>
    </ol>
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
