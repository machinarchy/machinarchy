import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { api } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { useShell } from "../components/Frame";
import { Icon, type IconName } from "../components/Icon";
import { Rivet } from "../components/Rivet";
import { usePreference } from "../prefs";
import { quote, useCanRun } from "../run/shared";
import { hostState, keyPending } from "../status";
import { AddHostButton } from "./AddHost";
import { FirstSuccess, firstSuccess, useRuns } from "./FirstSuccess";

const DAY = 24 * 60 * 60 * 1000;

// What the product does, before anything is asked of the person.
const how: { icon: IconName; title: string; text: string }[] = [
  { icon: "runs", title: "You ask", text: "For a command or a change, here or in the terminal." },
  { icon: "search", title: "You see it first", text: "The exact command and every host, before it starts." },
  { icon: "approvals", title: "Someone says yes", text: "Where your rules ask for it. Nobody approves their own request." },
  { icon: "check", title: "It runs", text: "And it is written down: who asked, who said yes, what each host answered." },
];

// The setup guide: where a new server's Hosts page starts. A step is done when
// the server shows it, not when a button was pressed.
export function StartHere({ onSkip }: { onSkip?: () => void }) {
  const { hosts, me, openRun, openTrust } = useShell();
  const navigate = useNavigate();
  const canRun = useCanRun();
  const owner = me.role === "owner";
  const [guide, setGuide] = usePreference("guide", "on");
  const runs = useRuns();
  const first = guide === "on" ? firstSuccess(runs.data) : undefined;
  const succeeded = runs.data?.items?.some((run) => run.state === "Succeeded") ?? false;
  // Only an owner may read who the members are, and only an owner adds one.
  const members = useQuery({ queryKey: ["members"], queryFn: api.members, enabled: owner, retry: false });
  const owners = members.data?.filter((m) => m.role === "owner").length ?? 0;
  // ADR-122 §4: people set up within a day of the first account never wait for each other.
  const oldest = Math.min(...(members.data ?? []).map((m) => Date.parse(m.createdAt ?? "")).filter((t) => !Number.isNaN(t)));
  const firstDay = Date.now() - oldest < DAY;

  const ready = hosts.filter((h) => hostState(h).lamp === "ok");
  const waiting = hosts.find(keyPending);
  const skip = () => {
    setGuide("skipped");
    // Inside the Hosts page it is that page's copy of the choice that shows.
    if (onSkip) onSkip();
    else navigate("/hosts");
  };

  const steps: { title: string; text: ReactNode; done: boolean; action?: ReactNode; more?: ReactNode; shown?: boolean }[] = [
    {
      title: "Add your first host",
      text: "A name, an address and a key. Nothing is installed and nothing changes on the machine.",
      done: hosts.length > 0,
      action: <AddHostButton primary={hosts.length === 0} />,
    },
    {
      title: "Check its key",
      text: "The first time a host answers, compare its key once, so no other machine can pretend to be it.",
      done: ready.length > 0,
      action: waiting ? (
        owner ? (
          <button type="button" className={ready.length > 0 ? "btn" : "btn btn-primary"} onClick={() => openTrust(waiting.metadata.id)}>
            Check the key
          </button>
        ) : (
          <span className="small muted">An owner checks host keys.</span>
        )
      ) : undefined,
      more: waiting && <CopyCommand label="In the terminal:" command={`machinarchy hosts trust ${quote(waiting.metadata.name)}`} />,
    },
    {
      title: "Run a read-only check",
      text: (
        <>
          <span className="mono">uptime</span> says how long the machine has been on and how busy it is. You see it before it runs.
        </>
      ),
      done: succeeded,
      action: (
        <>
          <button
            type="button"
            className={ready.length > 0 && !succeeded ? "btn btn-primary" : "btn"}
            disabled={!canRun || ready.length === 0}
            onClick={() => openRun(ready.map((h) => h.metadata.id), { argv: ["uptime"] })}
          >
            Run uptime
          </button>
          {!canRun && <span className="small muted">An operator or owner can run.</span>}
        </>
      ),
    },
  ];
  if (owner && members.data) {
    steps.push({
      title: "Invite someone who can say yes",
      text: (
        <>
          Approving needs a second owner.{" "}
          {owners < 2 &&
            (firstDay
              ? "Do it today: people added on a server's first day can approve each other's changes at once. Later each new one waits 7 days."
              : "Someone you add now can approve your changes in 7 days.")}
        </>
      ),
      done: owners > 1,
      more: owners < 2 && (
        <>
          <CopyCommand label="Give them an account:" command="machinarchy members add NAME --role operator" />
          <CopyCommand label="When they have signed in, make them an owner:" command="machinarchy members role NAME owner" />
          <p className="small muted">
            Nothing waits for a yes until you say what should.{" "}
            <a href="https://github.com/machinarchy/machinarchy/blob/main/docs/operator/execution.md#run-approval" target="_blank" rel="noreferrer">
              Choose what needs one
            </a>
          </p>
        </>
      ),
    });
  }
  const done = steps.filter((s) => s.done).length;
  const next = steps.findIndex((s) => !s.done);

  return (
    <div className="page">
      <header className="page-head welcome">
        <div>
          <h1 className="title">Welcome to Machinarchy</h1>
          <p className="small muted">
            {next < 0 ? "All set. You know the whole way now." : "Changes to your servers that ask first. A few short steps and you have done it once."}
          </p>
        </div>
        {/* One of him on a page: the first success brings its own. */}
        {!first && <Rivet pose={next < 0 ? "cheer" : "wave"} size={88} />}
      </header>
      <ol className="how" aria-label="How it works">
        {how.map(({ icon, title, text }, i) => (
          <li key={title} className="card">
            <Icon name={icon} size={20} />
            <strong>
              {i + 1}. {title}
            </strong>
            <span className="small muted">{text}</span>
          </li>
        ))}
      </ol>
      {first && <FirstSuccess run={first} onDismiss={skip} />}
      <section className="card" aria-label="Start here">
        <div className="guide-head">
          <h2 className="heading">Start here</h2>
          <span className="small muted">
            {done} of {steps.length} done
          </span>
          <span className="guide-bar" aria-hidden="true">
            {steps.map((s) => (
              <span key={s.title} className={s.done ? "on" : undefined} />
            ))}
          </span>
          <button type="button" className="btn btn-ghost btn-sm" onClick={skip}>
            {next < 0 ? "Close the guide" : "Skip the guide"}
          </button>
        </div>
        <ol className="guide">
          {steps.map((step, i) => (
            <li key={step.title} className={step.done ? "done" : i === next ? "now" : "later"} aria-current={i === next ? "step" : undefined}>
              <span className="guide-mark" aria-hidden="true">
                {step.done ? <Icon name="check" size={14} /> : i + 1}
              </span>
              <div>
                <strong>{step.title}</strong>
                {step.done && <span className="small muted"> · Done</span>}
                <p className="small muted">{step.text}</p>
                {step.more && !step.done && <div className="guide-more">{step.more}</div>}
              </div>
              {step.action ? <div className="chips">{step.action}</div> : !step.done && i > next && <span className="small muted">After step {i}</span>}
            </li>
          ))}
        </ol>
      </section>
      <div className="chips">
        <CopyCommand label="Prefer the terminal? It asks for the same things:" command="machinarchy hosts add" />
        <span className="grow" />
        <Link to="/words" className="small">
          What do the words here mean?
        </Link>
      </div>
    </div>
  );
}
