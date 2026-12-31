import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { usePreference } from "../prefs";
import { Icon, type IconName } from "./Icon";
import { ServerStatus } from "./ServerStatus";

export interface Counts {
  hosts: number;
  needsYou: number;
  unreachable: number;
  working: number;
  /** Approvals that wait for this person. */
  held: number;
}

interface Page {
  to: string;
  name: string;
  icon: IconName;
}

interface Group {
  id: string;
  name: string;
  icon: IconName;
  pages: Omit<Page, "icon">[];
}

// The one menu (ADR-113): everyday pages, then the groups. A new area is a new
// group. Settings is not here: the gear leads to it.
const pages: Page[] = [
  { to: "/hosts", name: "Hosts", icon: "hosts" },
  { to: "/runs", name: "Runs", icon: "runs" },
  { to: "/approvals", name: "Approvals", icon: "approvals" },
];
const groups: Group[] = [
  {
    id: "automation",
    name: "Automation",
    icon: "workflows",
    pages: [
      { to: "/templates", name: "Templates" },
      { to: "/workflows", name: "Workflows" },
      { to: "/schedules", name: "Schedules" },
      { to: "/groups", name: "Groups" },
    ],
  },
  {
    id: "configuration",
    name: "Configuration",
    icon: "configuration",
    pages: [
      { to: "/configurations", name: "Configurations" },
      { to: "/files", name: "Files" },
      { to: "/assignments", name: "Assignments" },
      { to: "/plans", name: "Plans" },
      { to: "/rollouts", name: "Rollouts" },
      { to: "/policies", name: "Policies" },
      { to: "/compliance", name: "Compliance" },
      { to: "/imports", name: "Imports" },
    ],
  },
];

interface Props {
  /** A page of Settings is open: the menu lists only those, and the way back. */
  settings: boolean;
  /** A phone shows the menu in a dialog, with the account and the gear at its foot. */
  phone: boolean;
  /** The account row of a phone and what it opens. */
  account: { name: string; role?: string; panel: ReactNode };
  counts: Counts;
  closed: boolean;
  onToggle: () => void;
  /** Shown above the foot, where there is room. */
  children?: ReactNode;
}

export function Sidebar({ settings: here, phone, counts, closed, onToggle, account, children }: Props) {
  // On a phone the gear only swaps the list: the page changes when one is picked.
  const [picked, setPicked] = useState(here);
  const settings = phone ? picked : here;
  const { pathname, search } = useLocation();
  const within = (to: string) => pathname === to || pathname.startsWith(`${to}/`);
  const view = pathname === "/hosts" ? new URLSearchParams(search).get("view") : null;
  // Only what there is to see: a state at 0 has no row.
  const views = [
    { view: "needs", lamp: "attention", count: counts.needsYou, text: `${counts.needsYou} need${counts.needsYou === 1 ? "s" : ""} you` },
    { view: "unreachable", lamp: "danger", count: counts.unreachable, text: `${counts.unreachable} unreachable` },
    { view: "working", lamp: "working", count: counts.working, text: `${counts.working} working` },
  ].filter((v) => v.count > 0);
  // A phone's menu has no views: the chips on the page have them. Without views,
  // Hosts is the current row for all of them.
  const listed = !closed && !phone;
  const inView = listed && views.some((v) => v.view === view);

  // The group of the page is open; on a page outside every group, Automation is.
  // What a person opened stays open in this browser; closing the group of the
  // page lasts until another group's page is opened.
  const auto = groups.find((g) => g.pages.some((p) => within(p.to)))?.id ?? "automation";
  const [stored, setStored] = usePreference("menu", "");
  const opened = stored.split(",").filter(Boolean);
  const [shut, setShut] = useState<string | null>(null);
  if (shut && shut !== auto) setShut(null);
  const isOpen = (id: string) => (id === auto ? shut !== id : opened.includes(id));
  const toggle = (id: string) => {
    const open = !isOpen(id);
    setStored((open ? [...opened.filter((o) => o !== id), id] : opened.filter((o) => o !== id)).join(","));
    if (id === auto) setShut(open ? null : id);
  };

  // The highlight lies behind the current row and slides to the next one. The
  // row is measured, because headings and views differ in height.
  const rows = useRef<HTMLDivElement>(null);
  const glow = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const place = () => {
      const light = glow.current!;
      const row = rows.current!.querySelector<HTMLElement>(".side-item.active");
      if (!row) {
        light.hidden = true;
        return;
      }
      // A highlight that was not shown appears in place; it does not slide there.
      const appears = light.hidden;
      if (appears) light.style.transition = "none";
      light.hidden = false;
      // The rows of a phone's menu scroll, and the highlight with them.
      light.style.top = `${row.getBoundingClientRect().top - rows.current!.getBoundingClientRect().top + rows.current!.scrollTop}px`;
      light.style.height = `${row.offsetHeight}px`;
      if (appears) {
        void light.offsetHeight;
        light.style.transition = "";
      }
    };
    place();
    // The phone layout changes the heights above a row.
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  });

  // The foot stays at the bottom of the window. What lies above it gives way,
  // part by part, before it would cover a row of the menu.
  const bottom = useRef<HTMLDivElement>(null);
  const extras = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const fit = () => {
      const parts = [".side-rest", ".side-now"].flatMap((name) => extras.current!.querySelector<HTMLElement>(name) ?? []);
      for (const part of parts) part.hidden = false;
      const list = rows.current!;
      // A phone's rows scroll in their own box; a wide screen's end in the window.
      const fits = () =>
        phone
          ? list.scrollHeight <= list.clientHeight
          : list.getBoundingClientRect().bottom + window.scrollY + bottom.current!.offsetHeight <= window.innerHeight;
      for (const part of parts) {
        if (fits()) break;
        part.hidden = true;
      }
    };
    fit();
    // The parts change by themselves, when a list they read arrives.
    const changes = new MutationObserver(fit);
    changes.observe(extras.current!, { childList: true, subtree: true });
    window.addEventListener("resize", fit);
    return () => {
      changes.disconnect();
      window.removeEventListener("resize", fit);
    };
  });

  const row = (to: string, name: string, icon: IconName, active: boolean, more?: ReactNode, current = active) => (
    <Link
      key={to}
      to={to}
      className={active ? "side-item active" : "side-item"}
      aria-current={current ? "page" : undefined}
      title={name}
    >
      <Icon name={icon} size={20} />
      <span className="side-label">{name}</span>
      {more}
    </Link>
  );

  const everyday = pages.map(({ to, name, icon }) => {
    const active = within(to);
    if (to !== "/hosts") {
      const held = to === "/approvals" && counts.held > 0 && <span className="side-num">{counts.held}</span>;
      return row(to, name, icon, active, held);
    }
    return [
      row(
        to,
        name,
        icon,
        active,
        <>
          {counts.hosts > 0 && <span className="side-total">{counts.hosts}</span>}
          {closed && counts.needsYou > 0 && (
            <span className="side-dot">
              <span className="sr-only">{views[0].text}</span>
            </span>
          )}
        </>,
        active && !inView,
      ),
      active && listed && views.length > 0 && (
        <div key="views" className="side-views">
          {views.map((v) => (
            <Link key={v.view} to={`/hosts?view=${v.view}`} className="side-view" aria-current={view === v.view ? "page" : undefined} title={v.text}>
              <span className={`lamp lamp-${v.lamp}`} aria-hidden="true">
                <span className="eyes">
                  <span className="eye" />
                  <span className="eye" />
                </span>
              </span>
              <span className="side-label">{v.text}</span>
            </Link>
          ))}
        </div>
      ),
    ];
  });

  const grouped = groups.map((group) => {
    const here = group.pages.some((p) => within(p.to));
    if (closed) return <IconGroup key={group.id} group={group} here={here} within={within} />;
    const open = isOpen(group.id);
    return [
      <button
        key={group.id}
        type="button"
        // A closed group stands for the page inside it.
        className={here && !open ? "side-item side-group-head active" : "side-item side-group-head"}
        aria-expanded={open}
        aria-current={here && !open ? "true" : undefined}
        onClick={() => toggle(group.id)}
      >
        <Icon name={group.icon} size={20} />
        <span className="side-label">{group.name}</span>
        <span className="side-turn">
          <Icon name="chevron" size={14} />
        </span>
      </button>,
      open &&
        group.pages.map((p) => (
          <Link key={p.to} to={p.to} className={within(p.to) ? "side-item side-kid active" : "side-item side-kid"} aria-current={within(p.to) ? "page" : undefined} title={p.name}>
            <span className="side-label">{p.name}</span>
          </Link>
        )),
    ];
  });

  return (
    <nav className={phone ? "sidebar in-phone" : closed ? "sidebar collapsed" : "sidebar"} aria-label={settings ? "Settings" : "Main"}>
      <div className="side-rows" ref={rows}>
        <span className="side-glow" ref={glow} aria-hidden="true" hidden />
        {settings ? (
          <>
            {phone ? (
              <button type="button" className="side-item" onClick={() => setPicked(false)}>
                <Icon name="back" size={20} />
                <span className="side-label">Back to the menu</span>
              </button>
            ) : (
              row("/hosts", "Back to Hosts", "back", false)
            )}
            <span className="side-line" aria-hidden="true" />
            {row("/settings", "Workspace", "settings", pathname === "/settings")}
            {account.role === "owner" && row("/settings/members", "Members", "members", within("/settings/members"))}
            {row("/settings/server", "Server", "server", within("/settings/server"))}
          </>
        ) : (
          <>
            {everyday}
            {grouped}
          </>
        )}
      </div>
      <div className="side-bottom" ref={bottom}>
        <div className="side-extras" ref={extras}>
          {children}
        </div>
        {phone ? (
          <>
            <PhoneAccount {...account}>
              <button
                type="button"
                className="icon-button gear"
                aria-label="Settings"
                aria-pressed={settings}
                onClick={() => setPicked(!settings)}
              >
                <Icon name="settings" size={20} />
              </button>
            </PhoneAccount>
            <ServerStatus />
          </>
        ) : (
          <div className="side-foot">
            <ServerStatus />
            <button
              type="button"
              className="side-toggle"
              aria-label={closed ? "Expand sidebar" : "Collapse sidebar"}
              aria-expanded={!closed}
              title={`${closed ? "Expand" : "Collapse"} sidebar  [`}
              onClick={onToggle}
            >
              <Icon name="sidebar" size={18} />
            </button>
          </div>
        )}
      </div>
    </nav>
  );
}

// The account row of a phone's menu. Its panel opens above the row, and Escape
// closes the panel before it closes the menu.
function PhoneAccount({ name, role, panel, children }: Props["account"] & { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  return (
    <div
      className="side-who"
      onKeyDown={(e) => {
        if (e.key !== "Escape" || !open) return;
        e.stopPropagation();
        setOpen(false);
        button.current?.focus();
      }}
    >
      {open && panel}
      <button ref={button} type="button" className="side-account" aria-label="Your account" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="mx-menu-avatar" aria-hidden="true">
          {name.slice(0, 1).toUpperCase()}
        </span>
        <span className="mx-menu-who">
          <span className="mx-menu-name">{name}</span>
          <span className="mx-hint">{role ? `${role[0].toUpperCase()}${role.slice(1)} · your account` : "Your account"}</span>
        </span>
      </button>
      {children}
    </div>
  );
}

// Collapsed, a group is one icon that opens its first page. Its pages are in a
// small menu beside the icon, shown while the pointer or the keyboard is on it.
function IconGroup({ group, here, within }: { group: Group; here: boolean; within: (to: string) => boolean }) {
  const [dismissed, setDismissed] = useState(false);
  return (
    <div
      className={dismissed ? "side-group dismissed" : "side-group"}
      onKeyDown={(e) => e.key === "Escape" && setDismissed(true)}
      onMouseLeave={() => setDismissed(false)}
      onBlur={(e) => !e.currentTarget.contains(e.relatedTarget) && setDismissed(false)}
    >
      <Link to={group.pages[0].to} className={here ? "side-item active" : "side-item"} aria-current={here ? "true" : undefined} aria-label={group.name}>
        <Icon name={group.icon} size={20} />
      </Link>
      <div className="side-fly" role="group" aria-label={`${group.name} pages`}>
        <span className="side-fly-head" aria-hidden="true">
          {group.name}
        </span>
        {group.pages.map((p) => (
          <Link key={p.to} to={p.to} className="side-fly-item" aria-current={within(p.to) ? "page" : undefined} onClick={() => setDismissed(true)}>
            {p.name}
          </Link>
        ))}
      </div>
    </div>
  );
}
