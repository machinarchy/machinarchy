import { useId } from "react";

/** A setting that applies at once. The hint says what changes. */
export function Switch({ label, hint, checked, onChange }: {
  label: string;
  hint?: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  const id = useId();
  return (
    <label className="mx-switch">
      <span className="mx-switch-words">
        <span id={`${id}-label`}>{label}</span>
        {hint && <span className="mx-hint" id={`${id}-hint`}>{hint}</span>}
      </span>
      <input
        type="checkbox"
        role="switch"
        className="mx-switch-track"
        aria-labelledby={`${id}-label`}
        aria-describedby={hint ? `${id}-hint` : undefined}
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
    </label>
  );
}
