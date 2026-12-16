import type { LampState } from "../status";

// A lamp is Rivet's two eyes and always carries a word.
export function Lamp({ state, label }: { state: LampState; label: string }) {
  return (
    <span className={`lamp lamp-${state}`}>
      <span className="eyes" aria-hidden="true">
        <span className="eye" />
        <span className="eye" />
      </span>
      {label}
    </span>
  );
}
