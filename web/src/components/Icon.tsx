const paths = {
  operate: "M4 6h16v5H4zM4 13h16v5H4zM8 8.5h.01M8 15.5h.01",
  configuration: "M6 3h9l4 4v14H6zM14 3v5h5M9 13h7M9 17h5",
  automation: "M5 5h5v5H5zM14 14h5v5h-5zM10 7.5h4v9",
  settings:
    "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9L7 7M17 17l2.1 2.1M4.9 19.1L7 17M17 7l2.1-2.1",
  search: "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM20 20l-3.5-3.5",
  bell: "M6 16V11a6 6 0 0 1 12 0v5l1.5 2h-15zM10 20a2 2 0 0 0 4 0",
  play: "M7 4l13 8-13 8z",
  hosts: "M4 5h16v6H4zM4 13h16v6H4zM8 8h.01M8 16h.01",
  runs: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM10 8.5l5 3.5-5 3.5z",
  approvals: "M6 21V4M6 4h11l-3 4 3 4H6",
  chevron: "M6 9l6 6 6-6",
  collapse: "M15 6l-6 6 6 6M5 5v14",
  expand: "M9 6l6 6-6 6M5 5v14",
  close: "M6 6l12 12M18 6L6 18",
  guide: "M4 6h2M4 12h2M4 18h2M9 6h11M9 12h11M9 18h11",
  signOut: "M14 8V5H5v14h9v-3M10 12h11M18 9l3 3-3 3",
};

export type IconName = keyof typeof paths;

export function Icon({ name, size = 16, filled = false }: { name: IconName; size?: number; filled?: boolean }) {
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
      <path d={paths[name]} />
    </svg>
  );
}
