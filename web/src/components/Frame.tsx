import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useRef, useState } from "react";
import { Link, Outlet, useLocation } from "react-router";
import { api, type Environment, type Host, type Me } from "../api";
import { useHostEvents } from "../live";
import { AddHost } from "../pages/AddHost";
import { TrustKey } from "../pages/TrustKey";
import { usePreference } from "../prefs";
import { useQuiet } from "../quiet";
import { forgetHosts } from "../recent";
import type { StartCommand } from "../run/command";
import { RunDrawer } from "../run/RunDrawer";
import { useWaiting } from "../run/waiting";
import { hostState } from "../status";
import { Bell } from "./Bell";
import { EnvironmentPicker } from "./EnvironmentPicker";
import { Icon, type IconName } from "./Icon";
import { Palette } from "./Palette";
import { Segmented } from "./Segmented";
import { Sidebar, type Section } from "./Sidebar";
import { SideExtras } from "./SideExtras";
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
  { id: "operate", to: "/hosts", name: "Operate", icon: "hosts" },
  { id: "configuration", to: "/configurations", name: "Configuration", icon: "configuration" },
  { id: "settings", to: "/settings", name: "Settings", icon: "settings" },
];

export function Frame({ me }: { me: Me }) {
  useHostEvents();
  const { pathname } = useLocation();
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
  const bellButton = useRef<HTMLButtonElement>(null);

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
  // The bell counts both kinds of waiting: approvals, and hosts (key checks).
  const waiting = needsYou + held;
  // Only a list that was read whole may say that nothing waits.
  const { runs, rollouts, workflows, enforcement } = waitingNow;
  const nothingWaits =
    waiting === 0 &&
    !hosts.error &&
    [runs, rollouts, workflows, enforcement].every((q) => q.data !== undefined && !q.error) &&
    !workflows.data?.truncated &&
    !enforcement.data?.truncated;
  // An address that is no section's (Not found) keeps the Operate sidebar, as the design does.
  const configuration = pathname.startsWith("/configurations") || pathname.startsWith("/assignments") || pathname.startsWith("/policies") || pathname.startsWith("/compliance") || pathname.startsWith("/plans") || pathname.startsWith("/rollouts");
  const settings = pathname.startsWith("/settings");
  const section: Section = configuration ? "configuration" : settings ? "settings" : "operate";

  useEffect(() => {
    const dark = window.matchMedia?.("(prefers-color-scheme: dark)");
    const apply = () => {
      document.documentElement.dataset.theme = theme === "system" ? (dark?.matches === false ? "light" : "dark") : theme;
    };
    apply();
    dark?.addEventListener("change", apply);
    return () => dark?.removeEventListener("change", apply);
  }, [theme]);

  const toggleSidebar = () => setCollapsed(collapsed === "open" ? "closed" : "open");

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPalette(true);
        return;
      }
      const typing = (e.target as HTMLElement).closest("input,textarea,select,[role=dialog]");
      if (e.key === "[" && !typing && !e.metaKey && !e.ctrlKey) toggleSidebar();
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
      if (menu === "bell") bellButton.current?.focus();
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
                ref={bellButton}
                className="icon-button"
                aria-label={waiting ? `Needs you: ${waiting} waiting` : "Needs you: nothing waiting"}
                aria-expanded={menu === "bell"}
                onClick={() => setMenu(menu === "bell" ? null : "bell")}
              >
                <Icon name="bell" />
                {waiting > 0 && <span className="badge">{waiting}</span>}
              </button>
              {menu === "bell" && (
                <Bell me={me} hosts={list} hostsQuery={hosts} waiting={waitingNow} onTrust={setTrusting} onClose={() => setMenu(null)} />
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
                    <button
                      type="button"
                      className="mx-menu-item"
                      onClick={() => {
                        forgetHosts();
                        void api.logout().finally(() => window.location.assign("/"));
                      }}
                    >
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
          <Sidebar
            key={section}
            section={section}
            counts={{ hosts: list.length, needsYou, unreachable: count("danger"), working: count("working"), held }}
            closed={closed}
            onToggle={toggleSidebar}
          >
            <SideExtras
              hosts={hosts.error ? undefined : hosts.data}
              nothingWaits={nothingWaits}
              operate={section === "operate"}
              closed={closed}
            />
          </Sidebar>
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
