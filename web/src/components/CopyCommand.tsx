import { useState } from "react";

export function CopyCommand({ command }: { command: string }) {
  const [result, setResult] = useState("");
  // The clipboard exists only over HTTPS or on localhost.
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(command))
      .then(
        () => setResult("Copied"),
        () => setResult("Couldn't copy. Select the command instead."),
      );
  return (
    <div className="copy-command">
      <code className="cli">{command}</code>
      <button type="button" className="btn btn-ghost btn-sm" onClick={() => void copy()}>
        Copy
      </button>
      <span className="small muted" aria-live="polite">
        {result}
      </span>
    </div>
  );
}
