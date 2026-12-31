import type { Condition, Explanation } from "../api";
import { explain } from "../status";

const ran = { yes: "yes", no: "no, it did not start", unknown: "unknown, it may have run" };

// Their message says something the catalogue cannot: which setting, which machines.
const ownWords = ["TargetNotAllowed", "AgentOnTwoMachines", "AgentClockWrong"];

/** Why a host needs somebody, the same on its page and in the Run window. */
export function HostProblem({ problem }: { problem: Condition }) {
  if (!problem.explanation) return <p>{explain(problem)}</p>;
  return <Explained explanation={problem.explanation} message={ownWords.includes(problem.reason) ? problem.message : undefined} />;
}

/** What an error code or a host reason means, and the next step. */
export function Explained({ explanation, message }: { explanation: Explanation; message?: string }) {
  return (
    <div className="explained small">
      <p>
        {explanation.summary} <span className="muted">{explanation.why}</span>
      </p>
      {message && <p className="muted">{message}</p>}
      {explanation.ran && (
        <p>
          <strong>Did it run?</strong> {ran[explanation.ran] ?? explanation.ran}
        </p>
      )}
      <p>
        <strong>Next:</strong> {explanation.next}
      </p>
      {explanation.command && <code>{explanation.command}</code>}
    </div>
  );
}
