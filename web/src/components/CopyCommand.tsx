import { useContext, useState } from "react";
import { ShellContext } from "./Frame";
import { Icon } from "./Icon";

// The same thing in the terminal: one line that looks alike on every page.
export function CopyCommand({ command, label }: { command: string; label?: string }) {
  const [result, setResult] = useState("");
  const shell = useContext(ShellContext);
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
      {label && <span className="small muted">{label}</span>}
      <span className="copy-line">
        <Icon name="terminal" size={14} />
        <code className="cli">{command}</code>
        <button type="button" className="btn btn-ghost btn-sm" onClick={() => void copy()}>
          Copy
        </button>
      </span>
      <span className="small muted" aria-live="polite">
        {result}
      </span>
      {/* The line a page offers for what it cannot do itself. */}
      {shell && label && command.startsWith("machinarchy ") && (
        <button type="button" className="link small" onClick={shell.openCli}>
          Get the CLI
        </button>
      )}
    </div>
  );
}
