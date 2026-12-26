import { useShell } from "./Frame";
import { CopyCommand } from "./CopyCommand";

// The commands that do the same as the buttons above, folded away: they are for
// a person who wants to script it, not for the one who decides now.
export function InTerminal({ commands, label = "In the terminal" }: { commands: string[]; label?: string }) {
  const { openCli } = useShell();
  return (
    <details className="in-terminal for-terminal">
      <summary>{label}</summary>
      {commands.map((command) => (
        <CopyCommand key={command} command={command} />
      ))}
      <button type="button" className="link small" onClick={openCli}>
        Get the CLI
      </button>
    </details>
  );
}
