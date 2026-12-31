import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";
import { Navigate, Route, Routes, useLocation, useNavigate } from "react-router";
import { api, ApiError, type PreviousSignIn } from "./api";
import { Frame } from "./components/Frame";
import { LastSignIn } from "./components/LastSignIn";
import { AddHostSteps } from "./pages/AddHostSteps";
import { Spinner } from "./components/Spinner";
import { Approvals } from "./pages/Approvals";
import { Plans } from "./pages/Plans";
import { PlanPage } from "./pages/PlanPage";
import { Rollouts } from "./pages/Rollouts";
import { RolloutPage } from "./pages/RolloutPage";
import { AssignmentPage } from "./pages/AssignmentPage";
import { Assignments } from "./pages/Assignments";
import { Account } from "./pages/Account";
import { Compliance } from "./pages/Compliance";
import { Workflows } from "./pages/Workflows";
import { MustSetUp, TwoFactor } from "./pages/TwoFactor";
import { Templates } from "./pages/Templates";
import { Schedules } from "./pages/Schedules";
import { Groups } from "./pages/Groups";
import { SettingsServer, SettingsWorkspace } from "./pages/Settings";
import { Policies } from "./pages/Policies";
import { Configurations } from "./pages/Configurations";
import { NotFound } from "./pages/NotFound";
import { HostDetail } from "./pages/HostDetail";
import { Hosts } from "./pages/Hosts";
import { FilePage } from "./pages/FilePage";
import { Files } from "./pages/Files";
import { ImportFile } from "./pages/ImportFile";
import { ImportBack, ImportNumberPage, ImportPage, ImportRemove } from "./pages/ImportPage";
import { Imports } from "./pages/Imports";
import { Join } from "./pages/Join";
import { Members } from "./pages/Members";
import { RunPage } from "./pages/RunPage";
import { Runs } from "./pages/Runs";
import { ServerDown } from "./pages/ServerDown";
import { SignIn } from "./pages/SignIn";
import { StartHere } from "./pages/StartHere";
import { Words } from "./pages/Words";
import { firstDay } from "./people";
import { usePreference } from "./prefs";
import { QuietContext, Voice } from "./quiet";
import { may } from "./may";

const signedOut = (error: unknown) => error instanceof ApiError && error.status === 401;

export function App() {
  const [quiet, setQuiet] = usePreference("quiet", "off");
  useEffect(() => {
    document.documentElement.classList.toggle("quiet", quiet === "on");
  }, [quiet]);
  return (
    <QuietContext.Provider value={[quiet === "on", (on) => setQuiet(on ? "on" : "off")]}>
      <Session />
    </QuietContext.Provider>
  );
}

function Session() {
  const queries = useQueryClient();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  // Set once the password was changed: the server ended this session with it.
  const [notice, setNotice] = useState("");
  const me = useQuery({
    queryKey: ["me"],
    queryFn: api.me,
    retry: false,
    refetchInterval: (query) => (query.state.error && !signedOut(query.state.error) ? 10_000 : false),
  });
  // A retry without data reads as pending again. Keeping the last error keeps
  // the page that shows it (and what was typed there) in place meanwhile.
  const [failed, setFailed] = useState<Error | null>(null);
  if (me.error && me.error !== failed) setFailed(me.error);
  if (me.isSuccess && failed) setFailed(null);
  const error = me.error ?? (me.isPending ? failed : null);

  // Once begun, the setup stays until its recovery codes are put away: the server
  // no longer asks for it as soon as the first code was right.
  const [settingUp, setSettingUp] = useState(false);
  if (me.data?.secondFactorSetupRequired && !settingUp) setSettingUp(true);
  // Set by a sign-in on this page, so a reload asks nothing.
  const [arrived, setArrived] = useState(false);
  const [previous, setPrevious] = useState<PreviousSignIn>();
  const closePrevious = useCallback(() => setPrevious(undefined), []);
  const signedIn = (before?: PreviousSignIn) => {
    setArrived(true);
    setPrevious(before);
    void queries.resetQueries();
    void navigate("/hosts", { replace: true });
    setNotice("");
  };
  // An invited person has no session, and the page keeps what it read from the link.
  if (pathname === "/join") return <Join me={me.data} onJoined={signedIn} />;
  if (notice) return <SignIn notice={notice} onSignedIn={signedIn} />;
  if (error && signedOut(error))
    return (
      <SignIn
        onSignedIn={(before) => {
          setArrived(true);
          setPrevious(before);
          void queries.resetQueries();
        }}
      />
    );
  // A refetch that fails once signed in keeps the page, and what is typed or
  // running on it.
  if (!me.data) {
    if (error) return <ServerDown error={error} onRetry={() => void me.refetch()} />;
    return (
      <main className="splash">
        <Spinner size="lg" label="Starting up…" />
        <Voice>Waking the machines…</Voice>
      </main>
    );
  }
  if (settingUp) return <MustSetUp me={me.data} onDone={() => (setSettingUp(false), void queries.resetQueries())} />;
  return (
    <>
    {arrived && may(me.data).owner && <AskForFactor id={me.data.id} onAsked={() => setArrived(false)} />}
    <Routes>
      <Route element={<Frame me={me.data} notice={previous && <LastSignIn previous={previous} onClose={closePrevious} />} />}>
        <Route index element={<Navigate to="/hosts" replace />} />
        <Route path="start" element={<StartHere />} />
        <Route path="words" element={<Words />} />
        <Route path="hosts" element={<Hosts />} />
        {/* The frame opens "Get the CLI" over it. */}
        <Route path="cli" element={<Hosts />} />
        <Route path="hosts/new" element={<AddHostSteps />} />
        <Route path="hosts/:id" element={<HostDetail />} />
        <Route path="runs" element={<Runs />} />
        <Route path="runs/:id" element={<RunPage />} />
        <Route path="approvals" element={<Approvals />} />
        <Route path="configurations" element={<Configurations />} />
        <Route path="configurations/:name" element={<Configurations />} />
        <Route path="files" element={<Files />} />
        <Route path="files/show" element={<FilePage />} />
        <Route path="imports" element={<Imports />} />
        <Route path="imports/new" element={<ImportFile />} />
        <Route path="imports/:name" element={<ImportPage />} />
        <Route path="imports/:name/numbers/:number" element={<ImportNumberPage />} />
        <Route path="imports/:name/back/:number" element={<ImportBack />} />
        <Route path="imports/:name/remove" element={<ImportRemove />} />
        <Route path="policies" element={<Policies />} />
        <Route path="policies/:name" element={<Policies />} />
        <Route path="compliance" element={<Compliance />} />
        <Route path="assignments" element={<Assignments />} />
        <Route path="assignments/:name" element={<AssignmentPage />} />
        <Route path="plans" element={<Plans />} />
        <Route path="plans/:id" element={<PlanPage />} />
        <Route path="rollouts" element={<Rollouts />} />
        <Route path="rollouts/:id" element={<RolloutPage />} />
        <Route path="workflows" element={<Workflows />} />
        <Route path="workflows/:name" element={<Workflows />} />
        <Route path="templates" element={<Templates />} />
        <Route path="schedules" element={<Schedules />} />
        <Route path="groups" element={<Groups />} />
        <Route path="account" element={<Account onSignedOut={setNotice} />} />
        <Route path="account/password" element={<Navigate to="/account" replace />} />
        <Route path="account/two-factor" element={<TwoFactor />} />
        <Route path="settings" element={<SettingsWorkspace />} />
        <Route path="settings/members" element={<Members />} />
        <Route path="settings/server" element={<SettingsServer />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
    </>
  );
}

/** A new server asks its owner for a second factor at the first sign-in (ADR-123 §3). "Not now" is remembered in this browser. */
function AskForFactor({ id, onAsked }: { id: number; onAsked: () => void }) {
  const [asked] = usePreference("two-factor", "ask");
  const members = useQuery({ queryKey: ["members"], queryFn: api.members, retry: false });
  const mine = members.data?.find((m) => m.id === id);
  const navigate = useNavigate();
  const read = members.isFetched;
  const ask = asked === "ask" && mine?.secondFactor === false && firstDay(members.data);
  useEffect(() => {
    if (!read) return;
    if (ask) void navigate("/account/two-factor", { replace: true });
    // Once per sign-in, whatever the person does next.
    onAsked();
  }, [read, ask, navigate, onAsked]);
  return null;
}
