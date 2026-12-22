import { useRef } from "react";
import type { Environment } from "../api";
import { Icon } from "./Icon";

// The environment pill in the top bar. A protected environment's lamp glows.
export function EnvironmentPicker({
  environments,
  selected,
  open,
  onOpen,
  onSelect,
}: {
  environments: Environment[];
  selected?: Environment;
  open: boolean;
  onOpen: (open: boolean) => void;
  onSelect: (id: string) => void;
}) {
  const pill = useRef<HTMLButtonElement>(null);
  // With one environment, the pill names it, as the design shows; "All environments" has no design screen.
  const only = !selected && environments.length === 1 ? environments[0] : undefined;
  const shown = selected ?? only;
  const name = shown?.name ?? "All environments";
  const close = () => {
    onOpen(false);
    pill.current?.focus();
  };
  const option = (id: string, label: string, guarded: boolean) => (
    <button
      key={id}
      type="button"
      className="side-item"
      aria-pressed={id === String(selected?.id ?? "")}
      onClick={() => {
        onSelect(id);
        close();
      }}
    >
      <span className={guarded ? "dot dot-protected" : "dot"} aria-hidden="true" />
      {label}
    </button>
  );
  return (
    <div className="menu-slot" onKeyDown={(e) => e.key === "Escape" && open && close()}>
      <button
        ref={pill}
        type="button"
        className="btn btn-sm env-pill"
        aria-label={`Environment: ${name}`}
        aria-expanded={open}
        onClick={() => onOpen(!open)}
      >
        <span className={shown?.protected ? "dot dot-protected" : "dot"} aria-hidden="true" />
        <span className="env-name">{name}</span>
        <Icon name="chevron" size={12} />
      </button>
      {open && (
        <div className="menu env-menu" role="group" aria-label="Environments">
          {option("", "All environments", false)}
          {environments.map((e) => option(String(e.id), e.name, e.protected))}
        </div>
      )}
    </div>
  );
}
