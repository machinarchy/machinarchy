import type { Explanation } from "../api";

const ran = { yes: "yes", no: "no, it did not start", unknown: "unknown, it may have run" };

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
