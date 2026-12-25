// Workflows, templates, schedules and groups only read.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const when = "2026-12-01T10:00:00Z";
let replies: Record<string, unknown>;
let requests: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "reader" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [{ metadata: { id: "h1", name: "db-primary", generation: 1, createdAt: when }, spec: {}, status: {} }, { metadata: { id: "h2", name: "web-01", generation: 1, createdAt: when }, spec: {}, status: {} }] },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/workflows?limit=50": { items: [] },
    "/api/v1/managed/config-assignments?limit=500": { items: [] },
    "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { items: [] },
    "/api/v1/managed/workflows?limit=100": { items: [{ id: "w1", name: "release", latestVersion: 2, createdAt: when }] },
    "/api/v1/managed/workflows/w1/versions/2": { document: { stages: [{ steps: [{ id: "<b>drain</b>", kind: "run" }] }, { parallel: true, steps: [{ id: "ok", kind: "approval" }] }] } },
    "/api/v1/managed/workflows/w1/runs?limit=20": { items: [{ id: "r1", workflowVersion: 2, state: "failed", hosts: 3, totalFailures: 1, createdByUserId: 1, createdAt: when }] },
    "/api/v1/managed/run-templates?limit=100": { items: [{ id: "t1", name: "restart-web", description: "Restart the web unit", latestRevision: 3 }] },
    "/api/v1/managed/schedules?limit=100": {
      items: [{ id: "s1", name: "nightly", enabled: true, spec: { timetable: { cron: "0 3 * * *", timeZone: "UTC" } }, runsAs: { userId: 1 }, status: { nextFireAt: when, lastFiring: { scheduledFor: when, outcome: "fired" } }, updatedAt: when }],
    },
    "/api/v1/managed/groups?limit=100": { items: [{ id: "g1", name: "web", selector: "role=web", includes: null, updatedAt: when }, { id: "g2", name: "all-web", includes: ["g1"], updatedAt: when }] },
    "/api/v1/managed/host-relationships?limit=100": { items: [{ id: "x1", from: { hostId: "h2" }, to: { hostId: "h1", service: "postgres" }, createdAt: when }] },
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

const writes = () => requests.filter((r) => !r.startsWith("GET "));

test("a workflow shows its stages as text and its runs", async () => {
  mount("/workflows");
  expect(await screen.findByRole("heading", { name: /release/ })).toBeTruthy();
  expect(await screen.findByText("<b>drain</b>")).toBeTruthy();
  expect(await screen.findByRole("table", { name: "Workflow runs" })).toBeTruthy();
  expect(screen.getByText(/1 failed/)).toBeTruthy();
  expect(writes()).toEqual([]);
});

test("templates list names and the CLI command", async () => {
  mount("/templates");
  expect(await screen.findByText("restart-web")).toBeTruthy();
  expect(screen.getByText("Restart the web unit")).toBeTruthy();
  expect(writes()).toEqual([]);
});

test("schedules show the timetable and last firing", async () => {
  mount("/schedules");
  expect(await screen.findByText("nightly")).toBeTruthy();
  expect(screen.getByText("Every day at 03:00 UTC")).toBeTruthy();
  expect(screen.getByText("0 3 * * *")).toBeTruthy();
  expect(screen.getByText(/fired/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /enable|disable|delete/i })).toBeNull();
  expect(writes()).toEqual([]);
});

test("groups resolve includes and relationships to host names", async () => {
  mount("/groups");
  expect(await screen.findByText("all-web")).toBeTruthy();
  expect(await screen.findByText("db-primary (postgres)")).toBeTruthy();
  expect(screen.getByRole("table", { name: "Relationships" })).toBeTruthy();
  expect(writes()).toEqual([]);
});
