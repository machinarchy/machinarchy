import { useId } from "react";

/** One choice out of two to four, all in sight. A radio group, so the arrow keys work by themselves. */
export function Segmented({ label, options, value, onChange }: {
  label: string;
  options: { value: string; label: string }[];
  value: string;
  onChange: (value: string) => void;
}) {
  const name = useId();
  return (
    <div className="mx-seg" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <label key={o.value} className="mx-seg-item">
          <input type="radio" name={name} value={o.value} checked={o.value === value} onChange={() => onChange(o.value)} />
          <span>{o.label}</span>
        </label>
      ))}
    </div>
  );
}
