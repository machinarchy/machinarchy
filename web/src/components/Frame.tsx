import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { Link, Outlet, useLocation, useNavigate } from "react-router";
import { api, type Environment, type Host, type Me } from "../api";
import { useHostEvents } from "../live";
import { AddHost } from "../pages/AddHost";
import { TrustKey } from "../pages/TrustKey";
import { usePreference } from "../prefs";
import { usePhone } from "../phone";
import { useQuiet } from "../quiet";
import { forgetHosts } from "../recent";
import type { StartCommand } from "../run/command";
import { RunDrawer } from "../run/RunDrawer";
import { useWaiting } from "../run/waiting";
import { scheduleProblem } from "../schedules";
import { hostState } from "../status";
import { pageTitle } from "../title";
import { Bell } from "./Bell";
import { Broken } from "./Broken";
import { Dialog } from "./Dialog";
import { EnvironmentPicker } from "./EnvironmentPicker";
import { GetCli } from "./GetCli";
import { Icon } from "./Icon";
import { Keys } from "./Keys";
import { Palette } from "./Palette";
import { ReportProblem } from "./ReportProblem";
import { Segmented } from "./Segmented";
import { ConnectionLost } from "./ServerStatus";
import { Sidebar } from "./Sidebar";
import { SideExtras } from "./SideExtras";
import { Switch } from "./Switch";
import { WhatsNew } from "./WhatsNew";
import { rolesInWords } from "../may";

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
  /** Opens the Run drawer on this template. */
  openTemplate: (templateId: string) => void;
  openAddHost: () => void;
  /** Opens the host key check. */
  openTrust: (hostId: string) => void;
  /** Opens "Get the CLI". */
  openCli: () => void;
  /** What the open page says about itself in the browser tab. */
  setOwnTitle: (title?: string) => void;
}

// The fields that a key is typed into. A checkbox is not one of them.
const TYPING = "input:not([type=checkbox],[type=radio]),textarea,select";

export const ShellContext = createContext<Shell | null>(null);

export function useShell(): Shell {
  const shell = useContext(ShellContext);
  if (!shell) throw new Error("useShell needs the frame");
  return shell;
}

export function Frame({ me, notice }: { me: Me; /** A line above every page. */ notice?: ReactNode }) {
  const lost = useHostEvents();
  const { pathname, search } = useLocation();
  const navigate = useNavigate();
  const [environmentId, setEnvironmentId] = usePreference("environment", "");
  const [collapsed, setCollapsed] = usePreference("sidebar", "open");
  const [theme, setTheme] = usePreference("theme", "system");
  const [run, setRun] = useState<{ hostIds: string[]; command?: StartCommand; templateId?: string } | null>(null);
  const [palette, setPalette] = useState(false);
  const [keys, setKeys] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const [adding, setAdding] = useState(false);
  const [menu, setMenu] = useState<"account" | "environment" | "bell" | null>(null);
  const [trusting, setTrusting] = useState<string | null>(null);
  const [news, setNews] = useState(false);
  const [reporting, setReporting] = useState(false);
  const [cli, setCli] = useState(false);
  const [ownTitle, setOwnTitle] = useState<string>();
  const [quiet, setQuiet] = useQuiet();
  const page = useRef<HTMLElement>(null);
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
  const waitingNow = useWaiting(me);
  const held = waitingNow.forYou;
  const schedules = useQuery({ queryKey: ["schedules"], queryFn: api.schedules, refetchInterval: 60_000 });
  const brokenSchedules = (schedules.data ?? []).filter(scheduleProblem).length;
  // The bell counts what waits for a person: approvals, hosts and schedules.
  const waiting = needsYou + held + brokenSchedules;
  // Only a list that was read whole may say that nothing waits.
  const { runs, rollouts, workflows, enforcement } = waitingNow;
  const nothingWaits =
    waiting === 0 &&
    !hosts.error &&
    schedules.data !== undefined &&
    !schedules.error &&
    [runs, rollouts, workflows, enforcement].every((q) => q.data !== undefined && !q.error) &&
    !workflows.data?.truncated &&
    !enforcement.data?.truncated;
  const settings = pathname === "/settings" || pathname.startsWith("/settings/");
  const phone = usePhone();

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
    document.title = pageTitle(pathname, waiting, ownTitle);
  }, [pathname, waiting, ownTitle]);
  // Signed out, nothing waits and no page is open.
  useEffect(() => () => void (document.title = "Machinarchy"), []);

  const toggleSidebar = () => setCollapsed(collapsed === "open" ? "closed" : "open");

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setDrawer(false);
        setPalette(true);
        return;
      }
      // An open window has its own keys.
      if (e.metaKey || e.ctrlKey || (e.target as HTMLElement).closest(TYPING) || document.querySelector("[role=dialog]")) return;
      if (e.key === "[" && !phone) toggleSidebar();
      if (e.key === "?") {
        setMenu(null);
        setKeys(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [collapsed, setCollapsed, phone]);

  // The page can take the focus until the next click: a click beside a button
  // would give it to the page too.
  const skip = (e: MouseEvent) => {
    e.preventDefault();
    const main = page.current!;
    main.tabIndex = -1;
    main.addEventListener("pointerdown", () => main.removeAttribute("tabindex"), { once: true });
    main.focus({ preventScroll: true });
    main.scrollIntoView?.();
  };

  // The phone's menu is shut by another page, and by a screen turned wide.
  useEffect(() => setDrawer(false), [pathname, search, phone]);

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
    openTemplate: (templateId) => setRun({ hostIds: [], templateId }),
    openAddHost: () => setAdding(true),
    openTrust: setTrusting,
    openCli: () => setCli(true),
    setOwnTitle,
  };
  const closed = !phone && collapsed === "closed";
  const count = (lamp: string) => states.filter((s) => s.lamp === lamp).length;

  const leaveMenu = (then: () => void) => {
    setMenu(null);
    setDrawer(false);
    then();
  };
  // Under the round button, and on a phone under the account row of the menu.
  const accountPanel = (
    <div className="menu account-menu" role="region" aria-label="Your account">
      <div className="mx-menu-head">
        <span className="mx-menu-avatar" aria-hidden="true">
          {me.username.slice(0, 1).toUpperCase()}
        </span>
        <div className="mx-menu-who">
          <div className="mx-menu-name">{me.username}</div>
          {me.role && <div className="mx-hint">{(me.environmentRoles?.length ? rolesInWords(me) : roleLine[me.role]) ?? me.role}</div>}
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
        <Link to="/words" className="mx-menu-item" onClick={() => setMenu(null)}>
          <Icon name="words" size={18} />
          <span>The words used here</span>
        </Link>
        <button type="button" className="mx-menu-item" onClick={() => leaveMenu(() => setNews(true))}>
          <Icon name="news" size={18} />
          <span>What's new</span>
        </button>
        <button type="button" className="mx-menu-item" onClick={() => leaveMenu(() => setReporting(true))}>
          <Icon name="report" size={18} />
          <span>Report a problem</span>
        </button>
        <button type="button" className="mx-menu-item" onClick={() => leaveMenu(() => setCli(true))}>
          <Icon name="terminal" size={18} />
          <span>Get the CLI</span>
        </button>
        <Link to="/account" className="mx-menu-item" onClick={() => setMenu(null)}>
          <Icon name="lock" size={18} />
          <span>Your account</span>
        </Link>
        <Link to="/account/two-factor" className="mx-menu-item" onClick={() => setMenu(null)}>
          <Icon name="policies" size={18} />
          <span>Two-factor sign-in</span>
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
  );
  const logo = (
    <Link to="/hosts" className="logo" aria-label="Machinarchy home">
      <img src={`${import.meta.env.BASE_URL}favicon.svg`} alt="" width={28} height={28} />
      <span>MACHINARCHY</span>
    </Link>
  );
  const sidebar = (
    <Sidebar
      settings={settings}
      phone={phone}
      counts={{ hosts: list.length, needsYou, unreachable: count("danger"), working: count("working"), held }}
      closed={closed}
      onToggle={toggleSidebar}
      account={{ name: me.username, role: me.role, panel: accountPanel }}
    >
      <SideExtras hosts={hosts.error ? undefined : hosts.data} nothingWaits={nothingWaits} onlyRunning={settings || phone} closed={closed} />
    </Sidebar>
  );

  return (
    <ShellContext.Provider value={shell}>
      <div className={run ? "app drawer-open" : "app"}>
        <a className="btn skip" href="#page" onClick={skip}>
          Skip to the page
        </a>
        <header className="topbar">
          <div className="topbar-row">
            {phone ? (
              <button type="button" className="icon-button" aria-label="Menu" aria-haspopup="dialog" aria-expanded={drawer} onClick={() => setDrawer(true)}>
                <Icon name="menu" size={22} />
              </button>
            ) : (
              logo
            )}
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
                <Bell me={me} hosts={list} hostsQuery={hosts} waiting={waitingNow} schedulesQuery={schedules} onTrust={setTrusting} onClose={() => setMenu(null)} />
              )}
            </div>
            {!phone && (
              <Link to="/settings" className="icon-button gear" aria-label="Settings" aria-current={settings ? "true" : undefined} title="Settings">
                <Icon name="settings" />
              </Link>
            )}
            {!phone && (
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
                {menu === "account" && accountPanel}
              </div>
            )}
          </div>
          {lost && <ConnectionLost lost={lost} />}
        </header>
        <div className="body">
          {!phone && sidebar}
          <main id="page" ref={page}>
            {notice}
            <WhatsNew asked={news} onClose={() => setNews(false)} />
            <Broken path={pathname}>
              <Outlet />
            </Broken>
          </main>
        </div>
        {run && <RunDrawer initialHostIds={run.hostIds} command={run.command} templateId={run.templateId} onClose={() => setRun(null)} />}
        {adding && <AddHost onClose={() => setAdding(false)} />}
        {reporting && <ReportProblem onClose={() => setReporting(false)} />}
        {(cli || pathname === "/cli") && (
          <GetCli
            onClose={() => {
              setCli(false);
              if (pathname === "/cli") navigate("/hosts", { replace: true });
            }}
          />
        )}
        {trusting && <TrustKey id={trusting} onClose={() => setTrusting(null)} />}
        {phone && drawer && (
          <Dialog label="Menu" className="phone-menu" onClose={() => setDrawer(false)}>
            {/* A link leads away, so the menu closes, also for the page that is open. */}
            <div className="phone-menu-in" onClick={(e) => (e.target as HTMLElement).closest("a") && setDrawer(false)}>
              <div className="phone-menu-head">
                {logo}
                <button type="button" className="icon-button" aria-label="Close the menu" onClick={() => setDrawer(false)}>
                  <Icon name="close" size={20} />
                </button>
              </div>
              {sidebar}
            </div>
          </Dialog>
        )}
        {keys && <Keys phone={phone} onClose={() => setKeys(false)} />}
        {palette && <Palette hosts={list} phone={phone} onClose={() => setPalette(false)} />}
      </div>
    </ShellContext.Provider>
  );
}
