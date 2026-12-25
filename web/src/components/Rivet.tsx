import type { ReactNode } from "react";
import { useQuiet } from "../quiet";

// Rivet, the mascot, from the design system (docs/brand/components). Every pose
// shares one body and one face, so he is the same robot everywhere. He appears
// in calm moments only: never next to an error, an approval or danger.
const POSES = {
  wave: { label: "Rivet waving", view: [14, 70, 130, 146] },
  banner: { label: "Rivet holding the Machinarchy banner", view: [10, 4, 186, 212] },
  cheer: { label: "Rivet raising the banner", view: [10, -8, 186, 224] },
  rest: { label: "Rivet resting on a crate", view: [14, 46, 140, 172] },
  wrench: { label: "Rivet holding a wrench", view: [14, 70, 140, 146] },
  server: { label: "Rivet carrying a server", view: [14, 70, 120, 146] },
  key: { label: "Rivet holding a key", view: [14, 70, 140, 146] },
  list: { label: "Rivet holding a checklist", view: [14, 70, 148, 146] },
  clock: { label: "Rivet holding a clock", view: [14, 70, 146, 146] },
  look: { label: "Rivet looking through a magnifier", view: [14, 70, 130, 146] },
} as const;

export type RivetPose = keyof typeof POSES;

// The banner's emblem is the small logo (ADR-109): the M in its gear ring.
const EMBLEM_RING =
  "M91.26 28.50 L93.25 16.26 L106.75 16.26 L108.74 28.50 L117.61 30.07 L123.66 19.24 L136.35 23.86 L134.03 36.04 L141.84 40.55 L151.23 32.45 L161.57 41.13 L155.22 51.78 L161.01 58.69 L172.61 54.28 L179.36 65.98 L169.75 73.82 L172.83 82.29 L185.24 82.12 L187.58 95.41 L175.87 99.49 L175.87 108.51 L187.58 112.59 L185.24 125.88 L172.83 125.71 L169.75 134.18 L179.36 142.02 L172.61 153.72 L161.01 149.31 L155.22 156.22 L161.57 166.87 L151.23 175.55 L141.84 167.45 L134.03 171.96 L136.35 184.14 L123.66 188.76 L117.61 177.93 L108.74 179.50 L106.75 191.74 L93.25 191.74 L91.26 179.50 L82.39 177.93 L76.34 188.76 L63.65 184.14 L65.97 171.96 L58.16 167.45 L48.77 175.55 L38.43 166.87 L44.78 156.22 L38.99 149.31 L27.39 153.72 L20.64 142.02 L30.25 134.18 L27.17 125.71 L14.76 125.88 L12.42 112.59 L24.13 108.51 L24.13 99.49 L12.42 95.41 L14.76 82.12 L27.17 82.29 L30.25 73.82 L20.64 65.98 L27.39 54.28 L38.99 58.69 L44.78 51.78 L38.43 41.13 L48.77 32.45 L58.16 40.55 L65.97 36.04 L63.65 23.86 L76.34 19.24 L82.39 30.07 Z M160.00 104.00 A60.0 60.0 0 1 0 40.00 104.00 A60.0 60.0 0 1 0 160.00 104.00 Z";
const EMBLEM_M = "M48.00 190.00 L48.00 14.00 L70.00 14.00 L100.00 88.00 L130.00 14.00 L152.00 14.00 L152.00 190.00 L132.00 190.00 L132.00 72.00 L108.00 134.00 L92.00 134.00 L68.00 72.00 L68.00 190.00 Z";

const Line = ({ d, color, width }: { d: string; color: string; width: number }) => (
  <path d={d} fill="none" stroke={`var(--${color})`} strokeWidth={width} strokeLinecap="round" strokeLinejoin="round" />
);
const Hand = ({ at: [x, y] }: { at: [number, number] }) => <circle cx={x} cy={y} r="7.5" fill="var(--line-strong)" />;
const Arm = ({ from, to }: { from: string; to: string }) => <Line d={`M${from} L${to}`} color="iron" width={12} />;
const Lamps = ({ x, y }: { x: number; y: number }) => (
  <>
    <rect x={x} y={y} width="15" height="8" rx="4" fill="var(--iron)" />
    <circle cx={x + 4.6} cy={y + 4} r="2.1" fill="var(--ok)" />
    <circle cx={x + 10.4} cy={y + 4} r="2.1" fill="var(--ok)" />
  </>
);

const leftArm = (
  <>
    <Arm from="46 146" to="28 159" />
    <Hand at={[28, 159]} />
  </>
);
const legs = (
  <>
    <rect x="52" y="192" width="14" height="18" rx="5" fill="var(--iron)" />
    <rect x="82" y="192" width="14" height="18" rx="5" fill="var(--iron)" />
  </>
);

function Body({ panel = true }: { panel?: boolean }) {
  return (
    <>
      <rect x="44" y="132" width="60" height="62" rx="16" fill="var(--iron)" stroke="var(--line-strong)" strokeWidth="2.5" />
      {panel && (
        <>
          <rect x="60" y="148" width="28" height="18" rx="5" fill="var(--on-ember)" />
          <circle cx="68" cy="157" r="3" fill="var(--ember)" />
          <circle cx="80" cy="157" r="3" fill="var(--ok)" />
          <Line d="M50 178 q3 8 13 9.5" color="rust" width={3} />
        </>
      )}
    </>
  );
}

function Head({ eyes = "open" }: { eyes?: "open" | "aside" | "happy" | "shut" }) {
  const aside = eyes === "aside" ? 3 : 0;
  return (
    <>
      <Line d="M74 82 V96" color="line-strong" width={4} />
      <circle className="rivet-tip" cx="74" cy="80" r="5" fill="var(--ember)" />
      <rect x="38" y="94" width="72" height="44" rx="18" fill="var(--iron)" stroke="var(--line-strong)" strokeWidth="2.5" />
      <Line d="M93 96.6 q9 1.4 12.6 8.4" color="rust" width={3} />
      <rect x="46" y="104" width="56" height="22" rx="11" fill="var(--on-ember)" />
      {eyes === "shut" ? (
        <Line d="M56 116 q6 4 12 0 M80 116 q6 4 12 0" color="ember" width={3} />
      ) : eyes === "happy" ? (
        <Line d="M56 117 q6 -8 12 0 M80 117 q6 -8 12 0" color="ember" width={3.6} />
      ) : (
        <g className="rivet-eyes">
          <circle cx={62 + aside} cy="115" r="6" fill="var(--ember)" />
          <circle cx={86 + aside} cy="115" r="6" fill="var(--ember)" />
          <circle cx={64 + aside} cy="113" r="1.8" className="rivet-shine" />
          <circle cx={88 + aside} cy="113" r="1.8" className="rivet-shine" />
        </g>
      )}
      <Line d="M68 131 q6 3.4 12 0" color="line-strong" width={2.6} />
      <circle cx="47" cy="131" r="2.3" fill="var(--line-strong)" />
      <circle cx="101" cy="131" r="2.4" fill="var(--rust)" />
    </>
  );
}

const banner = (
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
);

const dark = { fill: "var(--on-ember)", stroke: "var(--steel)" };

const drawings: Record<RivetPose, ReactNode> = {
  wave: (
    <>
      {legs}
      {leftArm}
      <Arm from="102 142" to="126 112" />
      <Hand at={[126, 112]} />
      <Body />
      <Head />
    </>
  ),
  banner: (
    <>
      {banner}
      {legs}
      {leftArm}
      <Body />
      <Arm from="104 146" to="136 146" />
      <Hand at={[140, 146]} />
      <Head />
    </>
  ),
  cheer: (
    <>
      <g transform="translate(0,-14)">{banner}</g>
      {legs}
      <Arm from="46 142" to="26 120" />
      <Hand at={[26, 120]} />
      <Body />
      <Arm from="102 142" to="136 122" />
      <Hand at={[140, 119]} />
      <Head eyes="happy" />
    </>
  ),
  // He stands on a crate: body and head lie higher.
  rest: (
    <>
      <rect x="26" y="176" width="96" height="40" rx="3" fill="var(--rust-deep)" />
      <path d="M26 189 H122 M26 202 H122" stroke="var(--on-ember)" strokeWidth="2" />
      <g transform="translate(0,-26)">
        {leftArm}
        <Arm from="102 146" to="120 159" />
        <Hand at={[120, 159]} />
        <Body />
        <Head eyes="shut" />
      </g>
      <rect x="52" y="166" width="14" height="16" rx="5" fill="var(--iron)" />
      <rect x="82" y="166" width="14" height="16" rx="5" fill="var(--iron)" />
      <g fill="var(--steel)" fontFamily="var(--font-display)" fontWeight="600">
        <text x="118" y="92" fontSize="16">
          z
        </text>
        <text x="132" y="74" fontSize="22">
          z
        </text>
      </g>
    </>
  ),
  wrench: (
    <>
      {legs}
      {leftArm}
      <Arm from="102 143" to="122 128" />
      <Body />
      <g transform="rotate(-35 128 120)" fill="var(--steel)">
        <rect x="124" y="96" width="9" height="50" rx="3" />
        <path d="M118 82 a14 14 0 1 0 22 0 l-5 9 h-12 z" />
      </g>
      <Hand at={[124, 124]} />
      <Head />
    </>
  ),
  server: (
    <>
      {legs}
      <Arm from="46 148" to="32 170" />
      <Arm from="102 148" to="116 170" />
      <Body panel={false} />
      {[160, 177].map((y) => (
        <g key={y}>
          <rect x="36" y={y} width="76" height="16" rx="4" {...dark} strokeWidth="3" />
          <Lamps x={43} y={y + 4} />
          <Line d={`M82 ${y + 8} h22`} color="steel" width={2.6} />
        </g>
      ))}
      <Hand at={[34, 177]} />
      <Hand at={[114, 177]} />
      <Head />
    </>
  ),
  key: (
    <>
      {legs}
      {leftArm}
      <Arm from="102 143" to="124 128" />
      <Body />
      <g transform="rotate(16 128 120)">
        <circle cx="128" cy="92" r="11" {...dark} strokeWidth="6" />
        <Line d="M128 105 V142 M128 141 h9 M128 132 h7" color="steel" width={6} />
      </g>
      <Hand at={[126, 126]} />
      <Head eyes="aside" />
    </>
  ),
  list: (
    <>
      {legs}
      {leftArm}
      <Arm from="102 146" to="116 152" />
      <Body />
      <g transform="rotate(7 133 130)">
        <rect x="114" y="100" width="40" height="54" rx="5" {...dark} strokeWidth="3.5" />
        <rect x="126" y="95" width="16" height="9" rx="3" fill="var(--steel)" />
        <Line d="M121 114.5 l2.6 2.6 4.6 -5 M121 127.5 l2.6 2.6 4.6 -5" color="ok" width={2.8} />
        <Line d="M134 115 h12 M134 128 h12 M122 141 h5 M134 141 h8" color="steel" width={2.8} />
      </g>
      <Hand at={[117, 151]} />
      <Head eyes="aside" />
    </>
  ),
  clock: (
    <>
      {legs}
      {leftArm}
      <Arm from="102 144" to="122 140" />
      <Body />
      <circle cx="133" cy="122" r="20" {...dark} strokeWidth="5" />
      <Line d="M133 110 V122 L141 127" color="ember" width={3.6} />
      <Line d="M133 105.5 v1 M133 137.5 v1 M116.5 122 h1 M148.5 122 h1" color="steel" width={2.6} />
      <Hand at={[121, 143]} />
      <Head eyes="aside" />
    </>
  ),
  look: (
    <>
      {legs}
      {leftArm}
      <Arm from="102 148" to="118 150" />
      <Body />
      <Head />
      <Line d="M104 130 L117 146" color="steel" width={7} />
      <circle cx="90" cy="115" r="18" {...dark} strokeWidth="5" />
      <circle cx="90" cy="115" r="10" fill="var(--ember)" />
      <circle cx="93.5" cy="111.5" r="3" className="rivet-shine" />
      <Hand at={[118, 148]} />
    </>
  ),
};

export function Rivet({ pose = "wave", size = 120 }: { pose?: RivetPose; size?: number }) {
  const [quiet] = useQuiet();
  if (quiet) return null;
  const { label, view } = POSES[pose];
  const [, , width, height] = view;
  return (
    <svg className="rivet" role="img" aria-label={label} viewBox={view.join(" ")} width={size} height={Math.round((size * height) / width)}>
      {drawings[pose]}
    </svg>
  );
}
