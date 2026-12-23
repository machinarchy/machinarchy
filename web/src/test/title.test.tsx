// The browser tab says what goes on, and nothing that was typed.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let replies: Record<string, unknown>;

const run = (state: string) => ({
  id: "b562fe8f-0c60-4c7e-906a-c7391ed80acd",
  createdBy: { userId: 2 },
  spec: { task: { name: "exec.run", input: { argv: ["cat", "/etc/app.conf"] }, timeoutSeconds: 60 }, reason: "ticket 42" },
  status: { state, targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Pending" }] },
});

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/managed/operations/b562fe8f-0c60-4c7e-906a-c7391ed80acd": run("Failed"),
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 }));
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  localStorage.setItem("machinarchy.guide", "skipped");
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("the title names the page", async () => {
  mount("/hosts");
  await waitFor(() => expect(document.title).toBe("Hosts · Machinarchy"));
});

test("the title counts what needs you, as the bell does", async () => {
  const broken = (name: string) => ({ id: name, name, enabled: true, status: { lastFiring: { scheduledFor: "2026-12-01T00:00:00Z", outcome: "refused", reason: "host_not_ready" } } });
  replies["/api/v1/managed/schedules?limit=100"] = { items: [broken("a"), broken("b")] };
  mount("/runs");
  await waitFor(() => expect(document.title).toBe("(2) Runs · Machinarchy"));
});

test("a run says how it ended, without its command or reason", async () => {
  mount("/runs/b562fe8f-0c60-4c7e-906a-c7391ed80acd");
  await waitFor(() => expect(document.title).toBe("Failed: r-b562fe8f · Machinarchy"));
});

test("a run that goes on has no outcome in the title, and leaving it drops the run", async () => {
  replies["/api/v1/managed/operations/b562fe8f-0c60-4c7e-906a-c7391ed80acd"] = run("Running");
  mount("/runs/b562fe8f-0c60-4c7e-906a-c7391ed80acd");
  await waitFor(() => expect(document.title).toBe("Run r-b562fe8f · Machinarchy"));
  await userEvent.click(screen.getAllByRole("link", { name: "Runs" })[0]);
  await waitFor(() => expect(document.title).toBe("Runs · Machinarchy"));
});
