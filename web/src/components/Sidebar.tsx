import { useEffect, useLayoutEffect, useRef, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { Icon, type IconName } from "./Icon";
import { ServerStatus } from "./ServerStatus";

export type Section = "operate" | "configuration" | "settings";

export interface Counts {
  hosts: number;
  needsYou: number;
  unreachable: number;
  working: number;
  /** Approvals that wait for this person. */
  held: number;
}

type Item = { to: string; name: string; icon: IconName; exact?: boolean } | { head: string };

const sections: Record<Section, { name: string; items: Item[] }> = {
  operate: {
    name: "Operate",
    items: [
      { to: "/hosts", name: "Hosts", icon: "hosts" },
      { to: "/runs", name: "Runs", icon: "runs" },
      { to: "/approvals", name: "Approvals", icon: "approvals" },
      { head: "Automation" },
      { to: "/templates", name: "Templates", icon: "templates" },
      { to: "/workflows", name: "Workflows", icon: "workflows" },
      { to: "/schedules", name: "Schedules", icon: "schedules" },
      { to: "/groups", name: "Groups", icon: "groups" },
    ],
  },
  configuration: {
    name: "Configuration",
    items: [
      { to: "/configurations", name: "Configurations", icon: "configuration" },
      { to: "/assignments", name: "Assignments", icon: "assignments" },
      { head: "Changes" },
      { to: "/plans", name: "Plans", icon: "plans" },
      { to: "/rollouts", name: "Rollouts", icon: "rollouts" },
      { head: "Rules" },
      { to: "/policies", name: "Policies", icon: "policies" },
      { to: "/compliance", name: "Compliance", icon: "compliance" },
    ],
  },
  settings: {
    name: "Settings",
    items: [
      { to: "/settings", name: "Workspace", icon: "settings", exact: true },
      { to: "/settings/server", name: "Server", icon: "server" },
    ],
  },
};

interface Props {
  section: Section;
  counts: Counts;
  closed: boolean;
  onToggle: () => void;
  /** Shown above the foot, where there is room. */
  children?: ReactNode;
}

export function Sidebar({ section, counts, closed, onToggle, children }: Props) {
  const { pathname, search } = useLocation();
  const view = pathname === "/hosts" ? new URLSearchParams(search).get("view") : null;
  const { name, items } = sections[section];
  // Only what there is to see: a state at 0 has no row.
  const views = [
    { view: "needs", lamp: "attention", count: counts.needsYou, text: `${counts.needsYou} need${counts.needsYou === 1 ? "s" : ""} you` },
    { view: "unreachable", lamp: "danger", count: counts.unreachable, text: `${counts.unreachable} unreachable` },
    { view: "working", lamp: "working", count: counts.working, text: `${counts.working} working` },
  ].filter((v) => v.count > 0);
  // Collapsed there are no views, so Hosts is the current row for all of them.
  const inView = !closed && views.some((v) => v.view === view);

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
      light.style.top = `${row.offsetTop}px`;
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
      const parts = [".side-rest", ".side-recent", ".side-now"].flatMap((name) => extras.current!.querySelector<HTMLElement>(name) ?? []);
      for (const part of parts) part.hidden = false;
      const end = rows.current!.getBoundingClientRect().bottom + window.scrollY;
      for (const part of parts) {
        if (end + bottom.current!.offsetHeight <= window.innerHeight) break;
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

  return (
    <nav className={closed ? "sidebar collapsed" : "sidebar"} aria-label={name}>
      <div className="side-rows" ref={rows}>
        <span className="side-glow" ref={glow} aria-hidden="true" hidden />
        {items.map((item) => {
          if ("head" in item) {
            return (
              <span key={item.head} className="side-head">
                {item.head}
              </span>
            );
          }
          const active = pathname === item.to || (!item.exact && pathname.startsWith(`${item.to}/`));
          const hosts = item.to === "/hosts";
          return [
            <Link
              key={item.to}
              to={item.to}
              className={active ? "side-item active" : "side-item"}
              aria-current={active && !(hosts && inView) ? "page" : undefined}
              title={item.name}
            >
              <Icon name={item.icon} size={20} />
              <span className="side-label">{item.name}</span>
              {hosts && counts.hosts > 0 && <span className="side-total">{counts.hosts}</span>}
              {hosts && closed && counts.needsYou > 0 && (
                <span className="side-dot">
                  <span className="sr-only">{views[0].text}</span>
                </span>
              )}
              {item.to === "/approvals" && counts.held > 0 && <span className="side-num">{counts.held}</span>}
            </Link>,
            hosts && !closed && views.length > 0 && (
              <div key="views" className="side-views">
                {views.map((v) => (
                  <Link
                    key={v.view}
                    to={`/hosts?view=${v.view}`}
                    className="side-view"
                    aria-current={view === v.view ? "page" : undefined}
                    title={v.text}
                  >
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
        })}
      </div>
      <div className="side-bottom" ref={bottom}>
        <div className="side-extras" ref={extras}>
          {children}
        </div>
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
      </div>
    </nav>
  );
}
