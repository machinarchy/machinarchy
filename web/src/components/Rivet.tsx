import { useQuiet } from "../quiet";

// Rivet, the mascot, ported from docs/brand/components. Only the pose a screen
// uses is here. Rivet appears in calm moments only: never next to an error, an
// approval or danger.
export function Rivet({ size = 120 }: { size?: number }) {
  const [quiet] = useQuiet();
  if (quiet) return null;
  return (
    <svg className="rivet" role="img" aria-label="Rivet holding a wrench" viewBox="14 70 140 146" width={size} height={Math.round((size * 146) / 140)}>
      {/* body */}
      <rect x="44" y="132" width="60" height="62" rx="16" fill="var(--iron)" />
      <rect x="60" y="148" width="28" height="18" rx="5" fill="var(--on-ember)" />
      <circle cx="68" cy="157" r="3" fill="var(--ember)" />
      <circle cx="80" cy="157" r="3" fill="var(--ok)" />
      {/* wrench and the arm holding it */}
      <g transform="rotate(-35 128 120)" fill="var(--steel)">
        <rect x="124" y="96" width="9" height="50" rx="3" />
        <path d="M118 82 a14 14 0 1 0 22 0 l-5 9 h-12 z" />
      </g>
      <rect x="100" y="132" width="30" height="12" rx="6" fill="var(--iron)" transform="rotate(-40 104 138)" />
      <circle cx="124" cy="122" r="7" fill="var(--line-strong)" />
      {/* other arm and legs */}
      <rect x="22" y="146" width="26" height="12" rx="6" fill="var(--iron)" transform="rotate(30 35 152)" />
      <rect x="52" y="192" width="14" height="18" rx="5" fill="var(--iron)" />
      <rect x="82" y="192" width="14" height="18" rx="5" fill="var(--iron)" />
      {/* head */}
      <line x1="74" y1="82" x2="74" y2="96" stroke="var(--line-strong)" strokeWidth="4" strokeLinecap="round" />
      <circle className="rivet-tip" cx="74" cy="80" r="5" fill="var(--ember)" />
      <rect x="38" y="94" width="72" height="44" rx="18" fill="var(--iron)" stroke="var(--line-strong)" strokeWidth="2.5" />
      <rect x="46" y="104" width="56" height="22" rx="11" fill="var(--on-ember)" />
      <g className="rivet-eyes">
        <circle cx="62" cy="115" r="6" fill="var(--ember)" />
        <circle cx="86" cy="115" r="6" fill="var(--ember)" />
        <circle cx="64" cy="113" r="1.8" fill="var(--ember-text)" />
        <circle cx="88" cy="113" r="1.8" fill="var(--ember-text)" />
      </g>
      <circle cx="102" cy="131" r="2.4" fill="var(--rust)" />
    </svg>
  );
}
