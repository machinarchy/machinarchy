import { useQuiet } from "../quiet";

// Rivet, the mascot, ported from docs/brand/components. Only the poses a screen
// uses are here. Rivet appears in calm moments only: never next to an error, an
// approval or danger.
const POSES = {
  wrench: { label: "Rivet holding a wrench", view: [14, 70, 140, 146] },
  banner: { label: "Rivet holding the Machinarchy banner", view: [10, 4, 186, 212] },
  rest: { label: "Rivet resting on a crate", view: [14, 46, 140, 172] },
} as const;

// The banner's emblem is the small logo (ADR-109): the M in its gear ring.
const EMBLEM_RING =
  "M91.26 28.50 L93.25 16.26 L106.75 16.26 L108.74 28.50 L117.61 30.07 L123.66 19.24 L136.35 23.86 L134.03 36.04 L141.84 40.55 L151.23 32.45 L161.57 41.13 L155.22 51.78 L161.01 58.69 L172.61 54.28 L179.36 65.98 L169.75 73.82 L172.83 82.29 L185.24 82.12 L187.58 95.41 L175.87 99.49 L175.87 108.51 L187.58 112.59 L185.24 125.88 L172.83 125.71 L169.75 134.18 L179.36 142.02 L172.61 153.72 L161.01 149.31 L155.22 156.22 L161.57 166.87 L151.23 175.55 L141.84 167.45 L134.03 171.96 L136.35 184.14 L123.66 188.76 L117.61 177.93 L108.74 179.50 L106.75 191.74 L93.25 191.74 L91.26 179.50 L82.39 177.93 L76.34 188.76 L63.65 184.14 L65.97 171.96 L58.16 167.45 L48.77 175.55 L38.43 166.87 L44.78 156.22 L38.99 149.31 L27.39 153.72 L20.64 142.02 L30.25 134.18 L27.17 125.71 L14.76 125.88 L12.42 112.59 L24.13 108.51 L24.13 99.49 L12.42 95.41 L14.76 82.12 L27.17 82.29 L30.25 73.82 L20.64 65.98 L27.39 54.28 L38.99 58.69 L44.78 51.78 L38.43 41.13 L48.77 32.45 L58.16 40.55 L65.97 36.04 L63.65 23.86 L76.34 19.24 L82.39 30.07 Z M160.00 104.00 A60.0 60.0 0 1 0 40.00 104.00 A60.0 60.0 0 1 0 160.00 104.00 Z";
const EMBLEM_M = "M48.00 190.00 L48.00 14.00 L70.00 14.00 L100.00 88.00 L130.00 14.00 L152.00 14.00 L152.00 190.00 L132.00 190.00 L132.00 72.00 L108.00 134.00 L92.00 134.00 L68.00 72.00 L68.00 190.00 Z";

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
          <g transform="translate(164,64) scale(0.1) translate(-100,-104)">
            <path fill="var(--steel)" fillRule="evenodd" d={EMBLEM_RING} />
            <path fill="var(--ember)" stroke="var(--rust)" strokeWidth="16" strokeLinejoin="round" paintOrder="stroke" d={EMBLEM_M} />
          </g>
        </>
      )}
      {/* Resting, he sits on a crate: body and head lie higher. */}
      {pose === "rest" && (
        <>
          <rect x="26" y="176" width="96" height="40" rx="3" fill="var(--rust-deep)" />
          <path d="M26 189 H122 M26 202 H122" stroke="var(--on-ember)" strokeWidth="2" />
        </>
      )}
      <g transform={pose === "rest" ? "translate(0,-26)" : undefined}>
        {/* body */}
        <rect x="44" y="132" width="60" height="62" rx="16" fill="var(--iron)" />
        <rect x="60" y="148" width="28" height="18" rx="5" fill="var(--on-ember)" />
        <circle cx="68" cy="157" r="3" fill="var(--ember)" />
        <circle cx="80" cy="157" r="3" fill="var(--ok)" />
        {pose === "rest" ? (
          <rect x="100" y="146" width="26" height="12" rx="6" fill="var(--iron)" transform="rotate(-30 113 152)" />
        ) : pose === "banner" ? (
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
        {pose !== "rest" && (
          <>
            <rect x="52" y="192" width="14" height="18" rx="5" fill="var(--iron)" />
            <rect x="82" y="192" width="14" height="18" rx="5" fill="var(--iron)" />
          </>
        )}
        {/* head */}
        <line x1="74" y1="82" x2="74" y2="96" stroke="var(--line-strong)" strokeWidth="4" strokeLinecap="round" />
        <circle className="rivet-tip" cx="74" cy="80" r="5" fill="var(--ember)" />
        <rect x="38" y="94" width="72" height="44" rx="18" fill="var(--iron)" stroke="var(--line-strong)" strokeWidth="2.5" />
        <rect x="46" y="104" width="56" height="22" rx="11" fill="var(--on-ember)" />
        {pose === "rest" ? (
          <path d="M56 116 q6 4 12 0 M80 116 q6 4 12 0" fill="none" stroke="var(--ember)" strokeWidth="3" strokeLinecap="round" />
        ) : (
          <g className="rivet-eyes">
            <circle cx="62" cy="115" r="6" fill="var(--ember)" />
            <circle cx="86" cy="115" r="6" fill="var(--ember)" />
            <circle cx="64" cy="113" r="1.8" fill="var(--ember-text)" />
            <circle cx="88" cy="113" r="1.8" fill="var(--ember-text)" />
          </g>
        )}
        <circle cx="102" cy="131" r="2.4" fill="var(--rust)" />
      </g>
      {pose === "rest" && (
        <>
          <rect x="52" y="166" width="14" height="16" rx="5" fill="var(--iron)" />
          <rect x="82" y="166" width="14" height="16" rx="5" fill="var(--iron)" />
          <g fill="var(--steel)" fontFamily="var(--font-display)" fontWeight="600">
            <text x="118" y="92" fontSize="16">z</text>
            <text x="132" y="74" fontSize="22">z</text>
          </g>
        </>
      )}
    </svg>
  );
}
