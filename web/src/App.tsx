import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, Route, Routes } from "react-router";
import { api, ApiError } from "./api";
import { Frame } from "./components/Frame";
import { ComingSoon } from "./pages/ComingSoon";
import { HostDetail } from "./pages/HostDetail";
import { Hosts } from "./pages/Hosts";
import { SignIn } from "./pages/SignIn";

export function App() {
  const queries = useQueryClient();
  const me = useQuery({ queryKey: ["me"], queryFn: api.me, retry: false });

  if (me.isPending) return <p className="page muted">Loading…</p>;
  if (me.error) {
    if (me.error instanceof ApiError && me.error.status === 401) {
      return <SignIn onSignedIn={() => void queries.resetQueries()} />;
    }
    return (
      <p className="page alert" role="alert">
        Couldn't reach the server: {me.error.message}
      </p>
    );
  }
  return (
    <Routes>
      <Route element={<Frame me={me.data} />}>
        <Route index element={<Navigate to="/hosts" replace />} />
        <Route path="hosts" element={<Hosts />} />
        <Route path="hosts/:id" element={<HostDetail />} />
        <Route path="runs" element={<ComingSoon title="Runs" />} />
        <Route path="approvals" element={<ComingSoon title="Approvals" />} />
        <Route path="configuration" element={<ComingSoon title="Configuration" />} />
        <Route path="automation" element={<ComingSoon title="Automation" />} />
        <Route path="settings" element={<ComingSoon title="Settings" />} />
        <Route path="*" element={<ComingSoon title="Page not found" />} />
      </Route>
    </Routes>
  );
}
