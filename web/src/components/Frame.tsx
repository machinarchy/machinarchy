import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useRef, useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router";
import { api, type Environment, type Host, type Me } from "../api";
import { useHostEvents } from "../live";
import { AddHost } from "../pages/AddHost";
import { TrustKey } from "../pages/TrustKey";
import { usePreference } from "../prefs";
import { useQuiet } from "../quiet";
import type { StartCommand } from "../run/command";
import { RunDrawer } from "../run/RunDrawer";
import { taskName } from "../run/states";
import { useWaiting } from "../run/waiting";
import { hostState } from "../status";
import { EnvironmentPicker } from "./EnvironmentPicker";
import { Icon, type IconName } from "./Icon";
import { Palette } from "./Palette";
import { Segmented } from "./Segmented";
import { ServerStatus } from "./ServerStatus";
import { Switch } from "./Switch";

const themes = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

const roleLine: Record<string, string> = {
  owner: "Owner of this server",
  operator: "Operator on this server",
  reader: "Reader on this server",
};

export interface Shell {
  me: Me;
  hosts: Host[];
  hostsLoading: boolean;
  /** The list has been read at least once, so it can be shown. */
  hostsLoaded: boolean;
  hostsError: Error | null;
  retryHosts: () => void;
  environment?: Environment;
  environments: Environment[];
  /** Opens the Run drawer with these host IDs picked, and a command filled in. */
  openRun: (hostIds: string[], command?: StartCommand) => void;
  openAddHost: () => void;
  /** Opens the host key check. */
  openTrust: (hostId: string) => void;
}

export const ShellContext = createContext<Shell | null>(null);

export function useShell(): Shell {
  const shell = useContext(ShellContext);
  if (!shell) throw new Error("useShell needs the frame");
  return shell;
}

// Only sections that have pages; an address without a page shows Not found.
const tabs: { id: "operate" | "configuration" | "settings"; to: string; name: string; icon: IconName }[] = [
  { id: "operate", to: "/hosts", name: "Operate", icon: "operate" },
  { id: "configuration", to: "/configurations", name: "Configuration", icon: "configuration" },
  { id: "settings", to: "/settings", name: "Settings", icon: "settings" },
];

export function Frame({ me }: { me: Me }) {
  useHostEvents();
  const { pathname, search } = useLocation();
  const [environmentId, setEnvironmentId] = usePreference("environment", "");
  const [collapsed, setCollapsed] = usePreference("sidebar", "open");
  const [theme, setTheme] = usePreference("theme", "system");
  const [run, setRun] = useState<{ hostIds: string[]; command?: StartCommand } | null>(null);
  const [palette, setPalette] = useState(false);
  const [adding, setAdding] = useState(false);
  const [menu, setMenu] = useState<"account" | "environment" | "bell" | null>(null);
  const [trusting, setTrusting] = useState<string | null>(null);
  const [quiet, setQuiet] = useQuiet();
  const accountButton = useRef<HTMLButtonElement>(null);

  const environments = useQuery({
    queryKey: ["environments"],
    queryFn: api.environments,
  });
  const environment = environments.data?.find((e) => String(e.id) === environmentId);
  const hosts = useQuery({
    queryKey: ["hosts", environment?.id ?? 0],
    queryFn: () => api.hosts(environment?.id),
  });
  const list = hosts.data ?? [];
  const states = list.map(hostState);
  const needsYou = states.filter((s) => s.needsYou).length;
  // Shared with the Approvals page.
  const waitingNow = useWaiting(me.id);
  const held = waitingNow.forYou;
  const heldRuns = waitingNow.runsForYou;
  const keyChecks = list.filter((h) => hostState(h).needsYou);
  // The bell counts both kinds of waiting: approvals, and hosts (key checks).
  const waiting = needsYou + held;
  // An address that is no section's (Not found) keeps the Operate sidebar, as the design does.
  const configuration = pathname.startsWith("/configurations") || pathname.startsWith("/assignments") || pathname.startsWith("/policies") || pathname.startsWith("/compliance") || pathname.startsWith("/plans") || pathname.startsWith("/rollouts");
  const settings = pathname.startsWith("/settings");
  const operate = !configuration && !settings;
  const section = configuration ? "configuration" : settings ? "settings" : "operate";

  useEffect(() => {
    const dark = window.matchMedia?.("(prefers-color-scheme: dark)");
    const apply = () => {
      document.documentElement.dataset.theme = theme === "system" ? (dark?.matches === false ? "light" : "dark") : theme;
    };
    apply();
    dark?.addEventListener("change", apply);
    return () => dark?.removeEventListener("change", apply);
  }, [theme]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPalette(true);
        return;
      }
      const typing = (e.target as HTMLElement).closest("input,textarea,select,[role=dialog]");
      if (e.key === "[" && !typing && !e.metaKey && !e.ctrlKey) setCollapsed(collapsed === "open" ? "closed" : "open");
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [collapsed, setCollapsed]);

  useEffect(() => {
    if (!menu) return;
    const onDown = (e: PointerEvent) => {
      if (!(e.target as HTMLElement).closest(".menu-slot")) setMenu(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setMenu(null);
      if (menu === "account") accountButton.current?.focus();
    };
    window.addEventListener("pointerdown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("pointerdown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [menu]);

  const shell: Shell = {
    me,
    hosts: list,
    hostsLoading: hosts.isPending,
    hostsLoaded: hosts.data !== undefined,
    hostsError: hosts.error,
    retryHosts: () => void hosts.refetch(),
    environment,
    environments: environments.data ?? [],
    openRun: (hostIds, command) => setRun({ hostIds, command }),
    openAddHost: () => setAdding(true),
    openTrust: setTrusting,
  };
  const closed = collapsed === "closed";
  const count = (lamp: string) => states.filter((s) => s.lamp === lamp).length;

  return (
    <ShellContext.Provider value={shell}>
      <div className={run ? "app drawer-open" : "app"}>
        <header className="topbar">
          <div className="topbar-row">
            <Link to="/hosts" className="logo" aria-label="Machinarchy home">
              <img src="/favicon.svg" alt="" width={28} height={28} />
              <span>MACHINARCHY</span>
            </Link>
            <span className="slash" aria-hidden="true">
              /
            </span>
            {/* The slot a workspace picker takes when there are several (ADR-104). */}
            <EnvironmentPicker
              environments={environments.data ?? []}
              selected={environment}
              open={menu === "environment"}
              onOpen={(open) => setMenu(open ? "environment" : null)}
              onSelect={setEnvironmentId}
            />
            <div className="search-slot">
              <button type="button" className="search" onClick={() => setPalette(true)} aria-label="Search or jump to (⌘K)">
                <Icon name="search" size={15} />
                <span>Search or jump to…</span>
                <kbd>⌘K</kbd>
              </button>
            </div>
            <button type="button" className="btn run-button" onClick={() => setRun({ hostIds: [] })}>
              <span className="run-icon">
                <Icon name="play" size={14} filled />
              </span>
              Run
            </button>
            <div className="menu-slot">
              <button
                type="button"
                className="icon-button"
                aria-label={waiting ? `Needs you: ${waiting} waiting` : "Needs you: nothing waiting"}
                aria-expanded={menu === "bell"}
                onClick={() => setMenu(menu === "bell" ? null : "bell")}
              >
                <Icon name="bell" />
                {waiting > 0 && <span className="badge">{waiting}</span>}
              </button>
              {menu === "bell" && (
                <div className="menu bell-menu" role="region" aria-label="Notifications">
                  <h2 className="bell-title">
                    Needs you {waiting > 0 && <span className="count count-attention">{waiting}</span>}
                  </h2>
                  {waiting === 0 && <p className="small muted">Nothing is waiting for you.</p>}
                  {heldRuns.map((r) => (
                    <Link key={r.id} to="/approvals" className="bell-item" onClick={() => setMenu(null)}>
                      <span className="small attention-text">Approval</span>
                      <span>{taskName(r.task)}</span>
                    </Link>
                  ))}
                  {held - heldRuns.length > 0 && (
                    <Link to="/approvals" className="bell-item" onClick={() => setMenu(null)}>
                      <span className="small attention-text">Approval</span>
                      <span>
                        {held - heldRuns.length} more{" "}
                        {held - heldRuns.length === 1 ? "change waits" : "changes wait"} for a second person
                      </span>
                    </Link>
                  )}
                  {keyChecks.map((h) => (
                    <Link key={h.metadata.id} to={`/hosts/${h.metadata.id}`} className="bell-item" onClick={() => setMenu(null)}>
                      <span className="small attention-text">{hostState(h).label}</span>
                      <span className="mono">{h.metadata.name}</span>
                    </Link>
                  ))}
                  <Link to="/approvals" className="small" onClick={() => setMenu(null)}>
                    See all approvals
                  </Link>
                </div>
              )}
            </div>
            <div className="menu-slot">
              <button
                type="button"
                ref={accountButton}
                className="avatar"
                aria-label="Your account"
                aria-expanded={menu === "account"}
                onClick={() => setMenu(menu === "account" ? null : "account")}
              >
                {me.username.slice(0, 1).toUpperCase()}
              </button>
              {menu === "account" && (
                <div className="menu account-menu" role="region" aria-label="Your account">
                  <div className="mx-menu-head">
                    <span className="mx-menu-avatar" aria-hidden="true">
                      {me.username.slice(0, 1).toUpperCase()}
                    </span>
                    <div className="mx-menu-who">
                      <div className="mx-menu-name">{me.username}</div>
                      {me.role && <div className="mx-hint">{roleLine[me.role] ?? me.role}</div>}
                    </div>
                  </div>
                  <div className="mx-menu-group">
                    <div className="mx-menu-set">
                      <span className="mx-hint" aria-hidden="true">
                        Theme
                      </span>
                      <Segmented label="Theme" options={themes} value={theme} onChange={setTheme} />
                    </div>
                    <div className="mx-menu-set">
                      <Switch label="Quiet mode" hint="Hides Rivet and the friendly lines" checked={quiet} onChange={setQuiet} />
                    </div>
                  </div>
                  <div className="mx-menu-group">
                    <Link to="/start" className="mx-menu-item" onClick={() => setMenu(null)}>
                      <Icon name="guide" size={18} />
                      <span>Setup guide</span>
                    </Link>
                  </div>
                  <div className="mx-menu-group">
                    <button type="button" className="mx-menu-item" onClick={() => void api.logout().finally(() => window.location.assign("/"))}>
                      <Icon name="signOut" size={18} />
                      <span>Sign out</span>
                    </button>
                  </div>
                </div>
              )}
            </div>
          </div>
          <nav className="tabs" aria-label="Sections">
            {tabs.map((tab) => (
              <Link
                key={tab.to}
                to={tab.to}
                className={tab.id === section ? "tab active" : "tab"}
                aria-current={tab.id === section ? "true" : undefined}
              >
                <Icon name={tab.icon} />
                <span>{tab.name}</span>
              </Link>
            ))}
          </nav>
        </header>
        <div className="body">
          {operate && (
            <nav className={closed ? "sidebar collapsed" : "sidebar"} aria-label="Operate">
              <Link to="/hosts" className={sideClass(pathname.startsWith("/hosts") && !search)} title="Hosts">
                <Icon name="hosts" />
                <span className="side-label">Hosts</span>
                {list.length > 0 && <span className="count">{list.length}</span>}
                {closed && needsYou > 0 && <span className="side-dot" aria-hidden="true" />}
              </Link>
              {/* Nothing to sort while there is no host; collapsed, the dot on Hosts stands for them. */}
              {!closed && list.length > 0 && (
                <>
                  <SideView view="needs" name="Needs you" lamp="attention" count={needsYou} />
                  <SideView view="unreachable" name="Unreachable" lamp="danger" count={count("danger")} />
                  <SideView view="working" name="Working" lamp="working" count={count("working")} />
                </>
              )}
              <NavLink to="/runs" className={({ isActive }) => sideClass(isActive)} title="Runs">
                <Icon name="runs" />
                <span className="side-label">Runs</span>
              </NavLink>
              <NavLink to="/approvals" className={({ isActive }) => sideClass(isActive)} title="Approvals">
                <Icon name="approvals" />
                <span className="side-label">Approvals</span>
                {held > 0 && !closed && <span className="count count-attention">{held}</span>}
                {held > 0 && closed && <span className="side-num" aria-hidden="true">{held}</span>}
              </NavLink>
              <NavLink to="/workflows" className={({ isActive }) => sideClass(isActive)} title="Workflows">
                <Icon name="automation" />
                <span className="side-label">Workflows</span>
              </NavLink>
              <NavLink to="/templates" className={({ isActive }) => sideClass(isActive)} title="Templates">
                <Icon name="runs" />
                <span className="side-label">Templates</span>
              </NavLink>
              <NavLink to="/schedules" className={({ isActive }) => sideClass(isActive)} title="Schedules">
                <Icon name="automation" />
                <span className="side-label">Schedules</span>
              </NavLink>
              <NavLink to="/groups" className={({ isActive }) => sideClass(isActive)} title="Groups">
                <Icon name="hosts" />
                <span className="side-label">Groups</span>
              </NavLink>
              <div className="side-foot">
                <ServerStatus />
                <button
                  type="button"
                  className="side-item"
                  aria-label={closed ? "Expand sidebar" : "Collapse sidebar"}
                  title="Toggle sidebar ( [ )"
                  onClick={() => setCollapsed(closed ? "open" : "closed")}
                >
                  <Icon name={closed ? "expand" : "collapse"} />
                  <span className="side-label">Collapse</span>
                  <kbd className="side-label">[</kbd>
                </button>
              </div>
            </nav>
          )}
          {configuration && (
            <nav className={closed ? "sidebar collapsed" : "sidebar"} aria-label="Configuration">
              <NavLink to="/configurations" className={({ isActive }) => sideClass(isActive)} title="Configurations">
                <Icon name="configuration" />
                <span className="side-label">Configurations</span>
              </NavLink>
              <NavLink to="/assignments" className={({ isActive }) => sideClass(isActive)} title="Assignments">
                <Icon name="automation" />
                <span className="side-label">Assignments</span>
              </NavLink>
              <NavLink to="/plans" className={({ isActive }) => sideClass(isActive)} title="Plans and applies">
                <Icon name="runs" />
                <span className="side-label">Plans</span>
              </NavLink>
              <NavLink to="/rollouts" className={({ isActive }) => sideClass(isActive)} title="Rollouts">
                <Icon name="runs" />
                <span className="side-label">Rollouts</span>
              </NavLink>
              <NavLink to="/policies" className={({ isActive }) => sideClass(isActive)} title="Policies">
                <Icon name="approvals" />
                <span className="side-label">Policies</span>
              </NavLink>
              <NavLink to="/compliance" className={({ isActive }) => sideClass(isActive)} title="Compliance">
                <Icon name="hosts" />
                <span className="side-label">Compliance</span>
              </NavLink>
              <div className="side-foot">
                <ServerStatus />
                <button
                  type="button"
                  className="side-item"
                  aria-label={closed ? "Expand sidebar" : "Collapse sidebar"}
                  title="Toggle sidebar ( [ )"
                  onClick={() => setCollapsed(closed ? "open" : "closed")}
                >
                  <Icon name={closed ? "expand" : "collapse"} />
                  <span className="side-label">Collapse</span>
                  <kbd className="side-label">[</kbd>
                </button>
              </div>
            </nav>
          )}
          {settings && (
            <nav className={closed ? "sidebar collapsed" : "sidebar"} aria-label="Settings">
              <NavLink to="/settings" end className={({ isActive }) => sideClass(isActive)} title="Workspace">
                <Icon name="settings" />
                <span className="side-label">Workspace</span>
              </NavLink>
              <NavLink to="/settings/server" className={({ isActive }) => sideClass(isActive)} title="Server">
                <Icon name="operate" />
                <span className="side-label">Server</span>
              </NavLink>
              <div className="side-foot">
                <ServerStatus />
                <button
                  type="button"
                  className="side-item"
                  aria-label={closed ? "Expand sidebar" : "Collapse sidebar"}
                  title="Toggle sidebar ( [ )"
                  onClick={() => setCollapsed(closed ? "open" : "closed")}
                >
                  <Icon name={closed ? "expand" : "collapse"} />
                  <span className="side-label">Collapse</span>
                  <kbd className="side-label">[</kbd>
                </button>
              </div>
            </nav>
          )}
          <main>
            <Outlet />
          </main>
        </div>
        {run && <RunDrawer initialHostIds={run.hostIds} command={run.command} onClose={() => setRun(null)} />}
        {adding && <AddHost onClose={() => setAdding(false)} />}
        {trusting && <TrustKey id={trusting} onClose={() => setTrusting(null)} />}
        {palette && <Palette hosts={list} onClose={() => setPalette(false)} />}
      </div>
    </ShellContext.Provider>
  );
}

function sideClass(active: boolean): string {
  return active ? "side-item active" : "side-item";
}

function SideView({ view, name, lamp, count }: { view: string; name: string; lamp: string; count: number }) {
  const { search, pathname } = useLocation();
  const active = pathname === "/hosts" && new URLSearchParams(search).get("view") === view;
  return (
    <Link to={`/hosts?view=${view}`} className={`${sideClass(active)} side-view`} title={name}>
      <span className={`lamp lamp-${lamp}`} aria-hidden="true">
        <span className="eyes">
          <span className="eye" />
          <span className="eye" />
        </span>
      </span>
      <span className="side-label">{name}</span>
      {count > 0 && <span className={lamp === "attention" ? "count count-attention" : "count"}>{count}</span>}
    </Link>
  );
}
