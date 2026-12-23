// A schedule that needs a person is in the bell, on every page.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const when = "2026-12-01T03:00:00Z";
const schedule = (name: string, status: object, enabled = true) => ({
  id: name,
  name,
  enabled,
  spec: { timetable: { cron: "0 3 * * *" } },
  runsAs: { userId: 1 },
  status,
});
const fired = (operationId: string) => ({ scheduledFor: when, outcome: "fired", operationId });
let schedules: ReturnType<typeof schedule>[] | undefined;

beforeEach(() => {
  schedules = [];
  vi.stubGlobal("fetch", async (path: string) => {
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role: "reader" },
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [] },
      "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
      "/api/v1/managed/workflows?limit=50": { items: [] },
      "/api/v1/managed/config-assignments?limit=500": { items: [] },
      "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { items: [] },
      "/api/v1/managed/schedules?limit=100": schedules && { items: schedules },
    };
    const reply = replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path = "/schedules") {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function bell(name: RegExp) {
  fireEvent.click(await screen.findByRole("button", { name }));
  return within(screen.getByRole("region", { name: "Notifications" }));
}

test("a schedule that failed, was refused, missed or suspended needs you", async () => {
  schedules = [
    schedule("backup", { lastFiring: fired("op-2"), lastRun: { operationId: "op-1", state: "Failed" } }),
    schedule("report", { lastFiring: { scheduledFor: when, outcome: "refused", reason: "host_not_ready" } }),
    schedule("rotate", { lastFiring: { scheduledFor: when, outcome: "missed", reason: "starting_deadline" } }),
    schedule("purge", { suspendedReason: "member_removed" }, false),
    schedule("good", { lastFiring: fired("op-3"), lastRun: { operationId: "op-3", state: "Succeeded" } }),
    schedule("off", { lastRun: { operationId: "op-4", state: "Failed" } }, false),
  ];
  mount("/groups");
  const panel = await bell(/^Needs you: 4 waiting/);
  const group = within(panel.getByRole("region", { name: "Schedules" }));
  expect(group.getByRole("link", { name: "Open the failed run of backup" })).toHaveAttribute("href", "/runs/op-1");
  expect(group.getByText(/refused.*host_not_ready/i)).toBeTruthy();
  expect(group.getByText(/missed/i)).toBeTruthy();
  expect(group.getByText(/member_removed/)).toBeTruthy();
  expect(group.queryByText("good")).toBeNull();
  expect(group.queryByText("off")).toBeNull();
});

test("a later good run clears it", async () => {
  schedules = [schedule("backup", { lastFiring: fired("op-5"), lastRun: { operationId: "op-5", state: "Succeeded" } })];
  mount("/groups");
  const panel = await bell(/^Needs you: nothing waiting/);
  expect(await panel.findByText("Nothing is waiting for you")).toBeTruthy();
});

test("schedules that did not load are not all fine", async () => {
  schedules = undefined;
  mount("/groups");
  const panel = await bell(/^Needs you/);
  expect(await panel.findByText("Couldn't load schedules")).toBeTruthy();
  expect(panel.queryByText("Nothing is waiting for you")).toBeNull();
});

test("Last opens the run", async () => {
  schedules = [schedule("backup", { lastFiring: fired("op-2"), lastRun: { operationId: "op-1", state: "Failed" } })];
  mount();
  const table = within(await screen.findByRole("table", { name: "Schedules" }));
  expect(table.getByRole("link", { name: /^fired/ })).toHaveAttribute("href", "/runs/op-2");
  expect(table.getByRole("link", { name: "last finished run failed" })).toHaveAttribute("href", "/runs/op-1");
});
