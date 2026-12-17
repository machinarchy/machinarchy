// The Configuration section reads only: configurations, revisions, assignments, drift and explain.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const when = "2026-12-01T10:00:00Z";
const drift = {
  assignmentId: "a1",
  name: "base",
  state: "drift",
  checkedAt: when,
  hosts: [
    { hostId: "1", name: "db-primary", state: "drift", driftedItems: ["ssh"] },
    { hostId: "2", name: "web-01", state: "compliant" },
    { hostId: "3", name: "edge", state: "error", errorClass: "ConnectionFailed" },
  ],
  history: [],
  suspended: [{ hostId: "1", itemId: "ssh", attempts: 3, since: when, reason: "kept drifting" }],
  pauses: [{ id: "p-31", kind: "suppression", hostId: "3", startsAt: when, endsAt: "2099-01-01T00:00:00Z", reason: "maintenance <b>window</b>" }],
  local: [],
};
const explanation = {
  entries: [
    {
      hostId: "1",
      hostName: "db-primary",
      assignment: { name: "base", mode: "detect" },
      revision: { number: 2 },
      matched: true,
      desired: [{ id: "ssh", type: "service", spec: { state: "running" } }],
      lastPlan: { host: { items: [{ id: "ssh", status: "drifted", changes: [{ property: "state", from: "stopped", to: "running" }] }] } },
      reasons: [{ source: "check", itemId: "ssh", class: "drifted" }],
    },
  ],
};
let replies: Record<string, unknown>;
let requests: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "reader" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/workflows?limit=50": { items: [] },
    "/api/v1/managed/config-assignments?limit=500": { items: [] },
    "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { items: [] },
    "/api/v1/managed/configurations?limit=100": {
      items: [{ id: "c1", name: "base-hardening", latestRevision: 2, createdAt: when }, { id: "c2", name: "nginx", latestRevision: 1, createdAt: when }],
    },
    "/api/v1/managed/configurations/c1/revisions/2": {
      number: 2,
      source: { repository: "https://git.example/x", commit: "a3f9c21deadbeef", path: "base.yaml" },
      document: { items: [{ id: "fail2ban", type: "package", spec: { state: "installed" } }, { id: "motd", type: "file", spec: { content: "<img src=x onerror=alert(1)>" } }] },
    },
    "/api/v1/managed/configurations/c1/revisions/1": { number: 1, document: { items: [] } },
    "/api/v1/managed/configurations/c1/revisions?limit=100": {
      items: [{ number: 2, createdAt: when, source: { repository: "r", commit: "a3f9c21deadbeef", path: "p" } }, { number: 1, createdAt: when }],
    },
    "/api/v1/managed/config-assignments?limit=100": {
      items: [{ id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "detect", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 }],
    },
    "/api/v1/managed/config-assignments/base": { id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "detect", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 },
    "/api/v1/managed/config-assignments/a1/drift": drift,
    "/api/v1/managed/config-assignments/base/drift": drift,
    "/api/v1/managed/config-assignments/base/items/ssh/explain": explanation,
  };
  requests = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    requests.push(`${init?.method ?? "GET"} ${path}`);
    const reply = replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("configurations list items of the latest revision as text, and the CLI line", async () => {
  mount("/configurations");
  expect(await screen.findByRole("heading", { name: /base-hardening/ })).toBeInTheDocument();
  const items = within(await screen.findByRole("table", { name: "Items" }));
  expect(items.getByText("fail2ban")).toBeInTheDocument();
  // File content is shown as text, never as markup.
  expect(items.getByText(/<img src=x/)).toBeInTheDocument();
  expect(document.querySelector("main img")).toBeNull();
  expect(screen.getAllByText("machinarchy configs show base-hardening").length).toBeGreaterThan(0);
  expect(screen.getByRole("heading", { name: /from Git a3f9c21/ })).toBeInTheDocument();
});

test("a revision is picked from the Revisions tab", async () => {
  mount("/configurations/base-hardening");
  await userEvent.click(await screen.findByRole("tab", { name: /Revisions/ }));
  await userEvent.click(await screen.findByRole("button", { name: /r1/ }));
  expect(await screen.findByRole("heading", { name: /r1/ })).toBeInTheDocument();
});

test("an unknown configuration says so", async () => {
  mount("/configurations/missing");
  expect(await screen.findByText(/No configuration is named missing/)).toBeInTheDocument();
});

test("assignments show their drift state", async () => {
  mount("/assignments");
  const row = within(await screen.findByRole("row", { name: /base/ }));
  expect(await row.findByText("Differs")).toBeInTheDocument();
});

test("an assignment shows hosts, explains a differing item, and lists pauses with the resume command", async () => {
  mount("/assignments/base");
  expect(await screen.findByRole("heading", { name: /base r2/ })).toBeInTheDocument();
  await userEvent.click(await screen.findByRole("button", { name: "ssh" }));
  const panel = within(await screen.findByRole("complementary", { name: "Explain ssh on db-primary" }));
  expect(await panel.findByText("state: running")).toBeInTheDocument();
  expect(panel.getByText(/machinarchy assignments pause base --host db-primary/)).toBeInTheDocument();
  const pauses = within(screen.getByRole("region", { name: "Pauses" }));
  expect(pauses.getByText("maintenance <b>window</b>")).toBeInTheDocument();
  expect(pauses.getByText("machinarchy assignments resume base p-31")).toBeInTheDocument();
  expect(screen.getByText("kept drifting")).toBeInTheDocument();
});

test("a failed drift read is shown, not hidden", async () => {
  delete replies["/api/v1/managed/config-assignments/base/drift"];
  mount("/assignments/base");
  expect(await screen.findByText("Couldn't load the drift")).toBeInTheDocument();
});

test("the Configuration pages send no write", async () => {
  mount("/configurations");
  await screen.findByRole("table", { name: "Items" });
  await userEvent.click(screen.getByRole("tab", { name: /Assigned/ }));
  await userEvent.click(within(await screen.findByRole("list", { name: "Assigned" })).getByRole("link"));
  await screen.findByRole("heading", { name: /base r2/ });
  await userEvent.click(await screen.findByRole("button", { name: "ssh" }));
  await screen.findByRole("complementary");
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});
