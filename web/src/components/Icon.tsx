// The pages have their own icons (docs/brand/README.md, "Iconography"): `line`
// is stroked, `fill` is filled. A plain string is all stroked.
const paths = {
  hosts: { line: "M3 6h15l3 3v9H6l-3-3z", fill: "M7.4 12a1.6 1.6 0 1 0 3.2 0a1.6 1.6 0 1 0 -3.2 0zM13.4 12a1.6 1.6 0 1 0 3.2 0a1.6 1.6 0 1 0 -3.2 0z" },
  runs: { line: "M7.6 4h8.8L21 12l-4.6 8H7.6L3 12z", fill: "M10 8.6l5.6 3.4L10 15.4z" },
  approvals: "M5 21V3.5M5 4h15l-2.6 5L20 14H5M9 9.1l1.9 1.9 3.3-3.6",
  configuration: { line: "M5 3h10l4 4v14H5zM9.2 13h5.6M9.2 17h3.6", fill: "M8.700000000000001 8.4a1.2 1.2 0 1 0 2.4 0a1.2 1.2 0 1 0 -2.4 0z" },
  workflows: "M4 4h6v6H4zM14 14h6v6h-6zM10 7h4l3 3v4",
  templates: "M8 8h9l3 3v9H8zM4 16V4h11",
  schedules: "M8.3 3h7.4L21 8.3v7.4L15.7 21H8.3L3 15.7V8.3zM12 7.6V12l3 2.2",
  groups: "M9.4 7.5h5.2M8.3 9.8l2.2 4.4M15.7 9.8l-2.2 4.4M4.0 7.5a2.7 2.7 0 1 0 5.4 0a2.7 2.7 0 1 0 -5.4 0zM14.600000000000001 7.5a2.7 2.7 0 1 0 5.4 0a2.7 2.7 0 1 0 -5.4 0zM9.3 16.8a2.7 2.7 0 1 0 5.4 0a2.7 2.7 0 1 0 -5.4 0z",
  assignments: { line: "M12 3v7.4M8.9 7.6L12 10.6l3.1-3M3 14h15l3 3v4H3z", fill: "M7.3999999999999995 17.5a1.2 1.2 0 1 0 2.4 0a1.2 1.2 0 1 0 -2.4 0zM11.8 17.5a1.2 1.2 0 1 0 2.4 0a1.2 1.2 0 1 0 -2.4 0z" },
  plans: "M5 3h10l4 4v14H5zM9.2 10h5.6M12 7.2v5.6M9.2 17h5.6",
  rollouts: "M3 20h5v-5h5v-5h5V5h3",
  policies: "M12 3l8 3v7l-8 8-8-8V6z",
  compliance: "M12 3l8 3v7l-8 8-8-8V6zM8.7 11.4l2.4 2.4 4.3-4.8",
  server: { line: "M3 4h15l3 3v4H3zM3 13.5h18V21H6l-3-3z", fill: "M6.2 7.5a1.2 1.2 0 1 0 2.4 0a1.2 1.2 0 1 0 -2.4 0zM6.2 17.2a1.2 1.2 0 1 0 2.4 0a1.2 1.2 0 1 0 -2.4 0z" },
  settings: "M10.40 5.08L10.57 2.51L13.43 2.51L13.60 5.08L15.76 5.98L17.70 4.28L19.72 6.30L18.02 8.24L18.92 10.40L21.49 10.57L21.49 13.43L18.92 13.60L18.02 15.76L19.72 17.70L17.70 19.72L15.76 18.02L13.60 18.92L13.43 21.49L10.57 21.49L10.40 18.92L8.24 18.02L6.30 19.72L4.28 17.70L5.98 15.76L5.08 13.60L2.51 13.43L2.51 10.57L5.08 10.40L5.98 8.24L4.28 6.30L6.30 4.28L8.24 5.98ZM9.1 12a2.9 2.9 0 1 0 5.8 0a2.9 2.9 0 1 0 -5.8 0z",
  // Small controls.
  search: "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM20 20l-3.5-3.5",
  bell: "M6 16V11a6 6 0 0 1 12 0v5l1.5 2h-15zM10 20a2 2 0 0 0 4 0",
  play: "M7 4l13 8-13 8z",
  chevron: "M6 9l6 6 6-6",
  check: "M5 12.5l4.5 4.5L19 7.5",
  lock: "M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3",
  sliders: "M4 7h9M17 7h3M4 17h3M11 17h9M15 5v4M9 15v4",
  back: "M10 6l-6 6 6 6M4 12h16",
  sidebar: "M4 5h13l3 3v11H4zM9.5 5v14",
  prompt: "M5 7l5 5-5 5M12.5 17H19",
  eye: "M3 12s3.5-6 9-6 9 6 9 6-3.5 6-9 6-9-6-9-6zM12 14.2a2.2 2.2 0 1 0 0-4.4 2.2 2.2 0 0 0 0 4.4z",
  close: "M6 6l12 12M18 6L6 18",
  menu: "M4 7h16M4 12h16M4 17h11",
  members: "M9 11a3.5 3.5 0 1 0 0-7a3.5 3.5 0 0 0 0 7zM2.5 20a6.5 6.5 0 0 1 13 0M16 4.3a3.5 3.5 0 0 1 0 6.4M18.5 14a6.5 6.5 0 0 1 3 6",
  download: "M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14",
  copy: "M9 9h11v11H9zM5 15V5a2 2 0 0 1 2-2h10",
  terminal: "M8 9l3 3-3 3M13 15h3M3 6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z",
  refresh: "M20 11A8.1 8.1 0 0 0 4.5 9M4 5v4h4M4 13a8.1 8.1 0 0 0 15.5 2M20 19v-4h-4",
  plus: "M12 5v14M5 12h14",
  words: "M4 5a2 2 0 0 1 2-2h13v15H6a2 2 0 0 0-2 2zM4 20a1.5 1.5 0 0 0 1.5 1.5H19V18M8.5 7.5h6M8.5 11h4",
  guide: "M4 6h2M4 12h2M4 18h2M9 6h11M9 12h11M9 18h11",
  news: "M16 6h3a1 1 0 0 1 1 1v11a2 2 0 0 1-4 0V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v12a3 3 0 0 0 3 3h11M8 8h4M8 12h4M8 16h4",
  report: "M18 4a3 3 0 0 1 3 3v8a3 3 0 0 1-3 3h-5l-5 3v-3H6a3 3 0 0 1-3-3V7a3 3 0 0 1 3-3zM12 8v3M12 14v.01",
  signOut: "M14 8V5H5v14h9v-3M10 12h11M18 9l3 3-3 3",
};

export type IconName = keyof typeof paths;

export function Icon({ name, size = 16, filled = false }: { name: IconName; size?: number; filled?: boolean }) {
  const path: string | { line: string; fill: string } = paths[name];
  const { line, fill } = typeof path === "string" ? { line: path, fill: "" } : path;
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill={filled ? "currentColor" : "none"}
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={line} />
      {fill && <path d={fill} fill="currentColor" stroke="none" />}
    </svg>
  );
}
