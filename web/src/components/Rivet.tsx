import { useQuiet } from "../quiet";

// Rivet, the mascot, ported from docs/brand/components. Only the poses a screen
// uses are here. Rivet appears in calm moments only: never next to an error, an
// approval or danger.
const POSES = {
  wrench: { label: "Rivet holding a wrench", view: [14, 70, 140, 146] },
  banner: { label: "Rivet holding the Machinarchy banner", view: [10, 4, 186, 212] },
} as const;

// The banner's emblem: the gear with the crown cut out of it.
const EMBLEM =
  "M-1.16 -7.11 L-0.99 -8.95 L0.99 -8.95 L1.16 -7.11 L2.55 -6.74 L3.62 -8.24 L5.33 -7.25 L4.56 -5.57 L5.57 -4.56 L7.25 -5.33 L8.24 -3.62 L6.74 -2.55 L7.11 -1.16 L8.95 -0.99 L8.95 0.99 L7.11 1.16 L6.74 2.55 L8.24 3.62 L7.25 5.33 L5.57 4.56 L4.56 5.57 L5.33 7.25 L3.62 8.24 L2.55 6.74 L1.16 7.11 L0.99 8.95 L-0.99 8.95 L-1.16 7.11 L-2.55 6.74 L-3.62 8.24 L-5.33 7.25 L-4.56 5.57 L-5.57 4.56 L-7.25 5.33 L-8.24 3.62 L-6.74 2.55 L-7.11 1.16 L-8.95 0.99 L-8.95 -0.99 L-7.11 -1.16 L-6.74 -2.55 L-8.24 -3.62 L-7.25 -5.33 L-5.57 -4.56 L-4.56 -5.57 L-5.33 -7.25 L-3.62 -8.24 L-2.55 -6.74 Z M-4.6 2.8 L-5 -2.4 L-2.4 -0.4 L0 -4 L2.4 -0.4 L5 -2.4 L4.6 2.8 Z";

export function Rivet({ pose = "wrench", size = 120 }: { pose?: keyof typeof POSES; size?: number }) {
  const [quiet] = useQuiet();
  if (quiet) return null;
  const { label, view } = POSES[pose];
  const [, , width, height] = view;
  return (
    <svg className="rivet" role="img" aria-label={label} viewBox={view.join(" ")} width={size} height={Math.round((size * height) / width)}>
      {pose === "banner" && (
        <>
          <line x1="140" y1="18" x2="140" y2="206" stroke="var(--steel)" strokeWidth="5" strokeLinecap="round" />
          <circle cx="140" cy="16" r="5" fill="var(--ember)" />
          <path d="M140 30 H188 V112 L164 98 L140 112 Z" fill="var(--rust)" />
          <path d="M140 30 H188 V36 H140 Z" fill="var(--rust-deep)" />
          <path transform="translate(164,64)" fill="var(--ember)" fillRule="evenodd" d={EMBLEM} />
        </>
      )}
      {/* body */}
      <rect x="44" y="132" width="60" height="62" rx="16" fill="var(--iron)" />
      <rect x="60" y="148" width="28" height="18" rx="5" fill="var(--on-ember)" />
      <circle cx="68" cy="157" r="3" fill="var(--ember)" />
      <circle cx="80" cy="157" r="3" fill="var(--ok)" />
      {pose === "banner" ? (
        <>
          <rect x="104" y="140" width="40" height="12" rx="6" fill="var(--iron)" />
          <circle cx="140" cy="146" r="8" fill="var(--line-strong)" />
        </>
      ) : (
        <>
          {/* wrench and the arm holding it */}
          <g transform="rotate(-35 128 120)" fill="var(--steel)">
            <rect x="124" y="96" width="9" height="50" rx="3" />
            <path d="M118 82 a14 14 0 1 0 22 0 l-5 9 h-12 z" />
          </g>
          <rect x="100" y="132" width="30" height="12" rx="6" fill="var(--iron)" transform="rotate(-40 104 138)" />
          <circle cx="124" cy="122" r="7" fill="var(--line-strong)" />
        </>
      )}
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
