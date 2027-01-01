import { Switch } from "../components/Switch";
import { ATTACHED_MAX_SECONDS } from "./shared";

// The CLI's default for a run whose output comes at the end, and the most the
// server takes for each kind of run. A run that shows its output while it runs
// is detached and works on all its hosts at once unless the number says otherwise.
const ATTACHED_CONCURRENCY = 5;
const MAX_ATTACHED_CONCURRENCY = 20;
const MAX_DETACHED_CONCURRENCY = 200;
const MAX_SECONDS = 86_400;

/** How many hosts at once when nobody says a number. */
export const usualConcurrency = (detach: boolean) => (detach ? MAX_DETACHED_CONCURRENCY : ATTACHED_CONCURRENCY);

/** What was typed; undefined is the usual value. */
export interface How {
  seconds?: string;
  atOnce: string;
  watch?: boolean;
}

/** The usual values: the template's own, or those of the CLI. */
export interface Usual {
  seconds: number;
  concurrency?: number;
  /** How often a template tries a host. A watched run cannot. */
  attempts?: number;
}

const whole = (text: string, most: number) => /^\d+$/.test(text.trim()) && Number(text) >= 1 && Number(text) <= most;

export function settle(how: How, usual: Usual, hosts: number) {
  const seconds = how.seconds ?? String(usual.seconds);
  const timeout = Number(seconds);
  // Only a detached run may take longer, and only its output is readable while it runs.
  const forced = timeout > ATTACHED_MAX_SECONDS;
  const detach = forced || (how.watch ?? !usual.attempts);
  const most = detach ? MAX_DETACHED_CONCURRENCY : MAX_ATTACHED_CONCURRENCY;
  const standard = Math.min(usual.concurrency ?? usualConcurrency(detach), most);
  const validAtOnce = how.atOnce === "" || whole(how.atOnce, most);
  const chosen = how.atOnce !== "" && validAtOnce ? Number(how.atOnce) : undefined;
  return {
    seconds,
    timeout,
    forced,
    detach,
    most,
    chosen,
    validAtOnce,
    validSeconds: whole(seconds, MAX_SECONDS),
    usualAtOnce: Math.max(1, Math.min(hosts, standard)),
    concurrency: Math.min(hosts, chosen ?? standard),
  };
}

/** How a run goes, as one sentence, and the fields to change it. */
export function HowToRun({ how, onChange, usual, hosts, open, onOpen, withheld }: { how: How; onChange: (how: How) => void; usual: Usual; hosts: number; open: boolean; onOpen: (open: boolean) => void; /** The output is not for this person. */ withheld?: boolean }) {
  const s = settle(how, usual, hosts);
  const pace = hosts <= 1 ? "Up" : s.concurrency >= hosts ? "All at once, up" : s.concurrency === 1 ? "One host after another, up" : `${s.concurrency} hosts at a time, up`;
  const retries = usual.attempts && !s.detach ? ` A host that fails is tried up to ${usual.attempts} times.` : "";
  return (
    <section className="run-part" aria-label="How to run it">
      <div className="run-part-head">
        <h3>How</h3>
        <button type="button" className="run-change" aria-expanded={open} aria-label={open ? "Done with how it runs" : "Change how it runs"} onClick={() => onOpen(!open)}>
          {open ? "Done" : "Change"}
        </button>
      </div>
      {!open ? (
        <p className="muted">
          {pace} to {s.timeout} {s.timeout === 1 ? "second" : "seconds"}{hosts > 1 && " on each"}. {withheld ? "" : s.detach ? "You see the output as it comes." : "You see the output at the end."}
          {retries}
        </p>
      ) : (
        <div className="run-how">
          <label>
            <span>
              Hosts at once <span className="small muted">At most {s.most}</span>
            </span>
            <input
              className="field mono"
              inputMode="numeric"
              autoComplete="off"
              placeholder={String(s.usualAtOnce)}
              value={how.atOnce}
              aria-invalid={!s.validAtOnce}
              onChange={(e) => onChange({ ...how, atOnce: e.target.value })}
            />
            <span className="run-unit muted">hosts</span>
          </label>
          <label>
            <span>Stop on a host after</span>
            <input className="field mono" inputMode="numeric" autoComplete="off" value={s.seconds} aria-invalid={!s.validSeconds} onChange={(e) => onChange({ ...how, seconds: e.target.value })} />
            <span className="run-unit muted">seconds</span>
          </label>
          {!withheld && <Switch
            label="Show the output while it runs"
            hint={
              s.forced
                ? `Always on for more than ${ATTACHED_MAX_SECONDS} seconds.`
                : usual.attempts
                  ? `This template tries a failed host up to ${usual.attempts} times, only when this is off.`
                  : undefined
            }
            checked={s.detach}
            disabled={s.forced}
            onChange={(watch) => onChange({ ...how, watch })}
          />}
        </div>
      )}
    </section>
  );
}
