import { useNavigate } from "react-router";
import { CopyCommand } from "../components/CopyCommand";
import { useShell } from "../components/Frame";
import { Rivet } from "../components/Rivet";
import { usePreference } from "../prefs";
import { quote, useCanRun } from "../run/shared";
import { hostState, keyPending } from "../status";
import { AddHostButton } from "./AddHost";
import { FirstSuccess, firstSuccess, useRuns } from "./FirstSuccess";

// The setup guide: where a new server's Hosts page starts. A step is done when
// the server shows it, not when a button was pressed.
export function StartHere({ onSkip }: { onSkip?: () => void }) {
  const { hosts, me, openRun, openTrust } = useShell();
  const navigate = useNavigate();
  const canRun = useCanRun();
  const [guide, setGuide] = usePreference("guide", "on");
  const runs = useRuns();
  const first = guide === "on" ? firstSuccess(runs.data) : undefined;
  const succeeded = runs.data?.items?.some((run) => run.state === "Succeeded") ?? false;

  const ready = hosts.filter((h) => hostState(h).lamp === "ok");
  const waiting = hosts.find(keyPending);
  const done = [hosts.length > 0, ready.length > 0, succeeded];
  const skip = () => {
    setGuide("skipped");
    // Inside the Hosts page it is that page's copy of the choice that shows.
    if (onSkip) onSkip();
    else navigate("/hosts");
  };
  const title = (step: number, text: string) => (
    <strong>
      {step + 1}. {text}
      {done[step] && <span className="small muted"> · Done</span>}
    </strong>
  );

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Welcome to Machinarchy</h1>
          <p className="small muted">Three short steps to your first safe check.</p>
        </div>
        <Rivet size={88} />
      </header>
      {first && <FirstSuccess run={first} onDismiss={skip} />}
      <section className="card" aria-label="Start here">
        <div className="guide-head">
          <h2 className="heading">Start here</h2>
          <span className="small muted">{done.filter(Boolean).length} of 3 done</span>
          <button type="button" className="btn btn-ghost btn-sm" onClick={skip}>
            Skip the guide
          </button>
        </div>
        <ol className="guide">
          <li>
            <div>
              {title(0, "Add your first host")}
              <p className="small muted">A name, an address and how to sign in. Nothing on the machine changes.</p>
            </div>
            <div className="chips">
              <AddHostButton primary={!done[0]} />
            </div>
          </li>
          <li>
            <div>
              {title(1, "Check its key")}
              <p className="small muted">
                The first time a host answers, compare its fingerprint once, so nobody can pretend to be that machine.
              </p>
              {waiting && <CopyCommand command={`machinarchy hosts trust ${quote(waiting.metadata.name)}`} />}
            </div>
            {waiting && (
              <div className="chips">
                {me.role === "owner" ? (
                  <button type="button" className="btn" onClick={() => openTrust(waiting.metadata.id)}>
                    Check the key
                  </button>
                ) : (
                  <span className="small muted">An owner checks host keys.</span>
                )}
              </div>
            )}
          </li>
          <li>
            <div>
              {title(2, "Run a read-only check")}
              <p className="small muted">
                <span className="mono">uptime</span> reads how long the machine has run and its load. You see it before it runs.
              </p>
            </div>
            <div className="chips">
              <button
                type="button"
                className="btn"
                disabled={!canRun || ready.length === 0}
                onClick={() => openRun(ready.map((h) => h.metadata.id), { argv: ["uptime"] })}
              >
                Run uptime
              </button>
              {!canRun && <span className="small muted">An operator or owner can run.</span>}
            </div>
          </li>
        </ol>
      </section>
      <section className="card note">
        <p className="small muted">Prefer the terminal? This adds a host:</p>
        <CopyCommand command="machinarchy hosts add web-01 10.0.1.1" />
      </section>
    </div>
  );
}
