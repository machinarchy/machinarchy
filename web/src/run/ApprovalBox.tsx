import { Link } from "react-router";
import type { ApprovalReason, RunForecast } from "../api";
import { Info } from "../components/Info";
import { Lamp } from "../components/Lamp";
import { useMay } from "../may";
import { visible } from "../visible";
import type { Forecast } from "./forecast";
import { roleMissingIn, SEES } from "./asking";
import { AllowHint } from "./shared";

const span = (seconds = 3600) => {
  const [n, unit] = seconds % 3600 === 0 ? [seconds / 3600, "hour"] : [Math.max(1, Math.round(seconds / 60)), "minute"];
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
};

/** What a rule holds runs for: "A rule here asks for it for …". */
export function held(reason: ApprovalReason): string {
  switch (reason.code) {
    case "program":
      return visible(reason.program ?? "this program");
    case "hosts":
      return `more than ${reason.moreThan} ${reason.moreThan === 1 ? "host" : "hosts"}`;
    case "root":
      return "what gives root on a host";
    default:
      return "a command whose program it can't tell";
  }
}

const inWords = (forecast: RunForecast) => (forecast.reasons ?? []).map(held).join(", and for ");

/** The button asks for approval instead of running: by a rule, or by choice. */
export const asksFirst = (forecast: Forecast, ask: boolean) => ask || (forecast.state === "said" && forecast.run.needsApproval && forecast.run.approver !== "self");

/** The server would refuse it, or let it wait for nobody. */
export const isBlocked = (forecast: Forecast) =>
  forecast.state === "said" && (!forecast.run.allowed || (forecast.run.needsApproval && forecast.run.approver === "nobody"));

/** The one place that says whether a run needs a second person, and why. */
export function ApprovalBox({ forecast, ask, role, onAsk, onLeave }: { forecast: Forecast; ask: boolean; /** Where the run goes this person may only look. */ role: boolean; onAsk: (ask: boolean) => void; onLeave: () => void }) {
  const { owner } = useMay();
  const who = owner ? "Another owner" : "An owner";
  const said = forecast.state === "said" ? forecast.run : undefined;
  const decides = `${who} sees this exact command and these hosts, then says yes or no. Nothing starts before that, and no answer in ${span(said?.waitSeconds)} cancels it.`;

  if (forecast.state === "none") return null;
  if (said && !said.allowed) {
    return (
      <Gate tone="must" title="This server does not allow it" short={said.refusal && visible(said.refusal)}>
        <AllowHint message={said.refusal ?? ""} />
      </Gate>
    );
  }
  if (role && said?.approver !== "nobody") {
    const where = roleMissingIn(said?.reasons).map(visible);
    return (
      <Gate
        tone="must"
        title="Your role can look, not run"
        short={`Ask, and an owner can start this for you. ${SEES}`}
        why="Why you have to ask"
        full={[`${where.length > 0 ? `In ${where.join(" and ")} you` : "You"} see everything, but you can't start a run. You can still prepare one here and ask.`, decides]}
      />
    );
  }
  if (said?.needsApproval) {
    const rule = role ? "Your role can look, not run, so an owner has to say yes." : `This server has a rule: a run for ${inWords(said)} always needs a yes from a second person. It counts for everyone, owners too.`;
    if (said.approver === "nobody") {
      return (
        <Gate
          tone="must"
          title="Nobody can approve this"
          short={owner ? "It needs a yes from another owner, and nobody can give it now." : "It needs a yes from an owner, and nobody can give it now."}
          link={
            owner && (
              <Link to="/settings/members" onClick={onLeave}>
                Add a second owner
              </Link>
            )
          }
          why="Why this can't run"
          full={[rule, "You can't approve your own run, and an owner whom you added or changed in the last 7 days can't approve it either. Add a second owner, or take the rule out of the server's configuration."]}
        />
      );
    }
    if (said.approver === "self") {
      return (
        <Gate
          tone="must"
          title="Needs your code"
          short={`A rule here asks for it for ${inWords(said)}.`}
          why="Why this needs your code"
          full={[rule, `You are the only owner, so nobody else can say yes. You confirm it yourself with a fresh code on the page of the run. Nothing starts before that, and after ${span(said.waitSeconds)} it is cancelled.`]}
        />
      );
    }
    return <Gate tone="must" title="Needs approval" short={`A rule here asks for it for ${inWords(said)}.`} why="Why this needs approval" full={[rule, decides]} />;
  }
  // Once asked for, it stays asked for, whatever the server says meanwhile.
  if (ask || said?.approver === "other") {
    return (
      <Gate
        tone={ask ? "on" : ""}
        title="Ask for approval first"
        short={ask ? `It starts when ${who.toLowerCase()} says yes.` : "Optional. You may run this yourself."}
        why="What asking for approval does"
        full={["Turn this on when you want a second pair of eyes before anything happens.", decides, "You can't approve your own run."]}
        ask={ask}
        onAsk={onAsk}
      />
    );
  }
  if (said) return null;
  if (forecast.state === "checking") return <Gate title="Checking whether this needs approval…" short="You don't have to wait for it." />;
  return forecast.state === "unknown" && forecast.why === "role" ? (
    <Gate title="Your role may not reach all of these hosts" short="The server decides when you press the button." />
  ) : (
    <Gate title="Can't say whether this needs approval" short="The server decides when you press the button." />
  );
}

function Gate({
  tone = "",
  title,
  short,
  link,
  why,
  full,
  ask,
  onAsk,
  children,
}: {
  tone?: "" | "on" | "must";
  title: string;
  short?: string;
  link?: React.ReactNode;
  /** What the (i) says, under this title. */
  why?: string;
  full?: string[];
  ask?: boolean;
  onAsk?: (ask: boolean) => void;
  children?: React.ReactNode;
}) {
  return (
    <div className={`gate ${tone}`}>
      <Lamp state={tone ? "attention" : "idle"} label="" />
      <div className="gate-words">
        <div className="gate-title">
          <strong aria-hidden="true">{title}</strong>
          {why && (
            <Info title={why}>
              {full?.map((line) => (
                <p key={line}>{line}</p>
              ))}
            </Info>
          )}
        </div>
        {/* It stays while the answer changes, so that a new one is read out. */}
        <p className="small gate-short" role="status">
          <span className="sr">{title}. </span>
          {short} {link}
        </p>
        {children}
      </div>
      {onAsk && <input type="checkbox" role="switch" className="mx-switch-track" aria-label={title} checked={ask} onChange={(e) => onAsk(e.target.checked)} />}
    </div>
  );
}
