// Two gears turning in tandem, the only loading sign. Ported from
// docs/brand/components. The words are required: a wait always says what for.
const GEAR =
  "M-1.16 -7.11 L-0.99 -8.95 L0.99 -8.95 L1.16 -7.11 L2.55 -6.74 L3.62 -8.24 L5.33 -7.25 L4.56 -5.57 L5.57 -4.56 L7.25 -5.33 L8.24 -3.62 L6.74 -2.55 L7.11 -1.16 L8.95 -0.99 L8.95 0.99 L7.11 1.16 L6.74 2.55 L8.24 3.62 L7.25 5.33 L5.57 4.56 L4.56 5.57 L5.33 7.25 L3.62 8.24 L2.55 6.74 L1.16 7.11 L0.99 8.95 L-0.99 8.95 L-1.16 7.11 L-2.55 6.74 L-3.62 8.24 L-5.33 7.25 L-4.56 5.57 L-5.57 4.56 L-7.25 5.33 L-8.24 3.62 L-6.74 2.55 L-7.11 1.16 L-8.95 0.99 L-8.95 -0.99 L-7.11 -1.16 L-6.74 -2.55 L-8.24 -3.62 L-7.25 -5.33 L-5.57 -4.56 L-4.56 -5.57 L-5.33 -7.25 L-3.62 -8.24 L-2.55 -6.74 Z";

const sizes = { sm: 16, md: 24, lg: 40 };

export function Spinner({ label, size = "md" }: { label: string; size?: keyof typeof sizes }) {
  return (
    <span className="spinner" role="status">
      <svg viewBox="0 0 40 40" width={sizes[size]} height={sizes[size]} aria-hidden="true">
        <g transform="translate(15 16) scale(1.35)">
          <path className="gear-a" d={GEAR} fill="var(--steel)" />
        </g>
        <g transform="translate(28.6 27.4) scale(.95)">
          <path className="gear-b" d={GEAR} fill="var(--ember)" />
        </g>
        <circle cx="15" cy="16" r="3" fill="var(--ground)" />
        <circle cx="28.6" cy="27.4" r="2.2" fill="var(--ground)" />
      </svg>
      <span>{label}</span>
    </span>
  );
}
