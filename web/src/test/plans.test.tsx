// Plans, applies and rollouts are read only: lists, a plan, a rollout, and no write.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/workflows?limit=50": { items: [] },
    "/api/v1/managed/config-assignments?limit=500": { items: [] },
    "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { items: [] },
    "/api/v1/managed/config-assignments?limit=100": {
      items: [{ id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "detect", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 }],
    },
    "/api/v1/managed/config-plans?limit=50": {
      items: [
        { id: "p-1", assignmentId: "a1", configurationId: "c1", revision: 2, createdAt: when, createdBy: { userId: 3 }, items: 4, hosts: 3, applied: false },
        { id: "p-2", assignmentId: "a1", configurationId: "c1", revision: 1, createdAt: when, createdBy: { userId: 3 }, items: 2, hosts: 5, applied: true },
      ],
    },
    "/api/v1/managed/config-plans/p-1": {
      id: "p-1",
      state: "complete",
      configurationId: "c1",
      revision: 2,
      hash: "abc",
      createdAt: when,
      hosts: [{ hostId: "h1", name: "web-01", items: [{ id: "conf", type: "file", status: "drifted", changes: [{ property: "mode", from: "0755", to: "<b>0750</b>" }] }] }],
      impact: { relationships: [{ id: "r1", from: { hostId: "h9", name: "lb-01" }, to: { hostId: "h1", name: "web-01" }, distance: 1 }] },
    },
    "/api/v1/managed/config-plans/p-1/provenance": { revision: { number: 2 }, plan: { id: "p-1" }, applies: [] },
    "/api/v1/managed/config-rollouts?limit=50": {
      items: [
        { id: "ro-1", assignmentId: "a1", planId: "p-1", state: "paused", reason: "2 hosts failed", hosts: 6, releasedBatch: 2, totalFailures: 2, actor: { userId: 3 }, createdAt: when },
        { id: "ro-2", assignmentId: "a1", planId: "p-2", state: "completed", hosts: 3, releasedBatch: 1, totalFailures: 0, actor: { userId: 3 }, createdAt: when },
      ],
    },
    "/api/v1/managed/config-rollouts/ro-1": {
      id: "ro-1",
      assignmentId: "a1",
      planId: "p-1",
      state: "paused",
      batchSize: 3,
      failureThreshold: 1,
      canarySize: 1,
      actor: { userId: 3 },
      createdAt: when,
      batches: [
        { number: 1, state: "finished", hosts: 1, succeeded: 1, failed: 0 },
        { number: 2, state: "finished", hosts: 2, succeeded: 0, failed: 2 },
      ],
      hosts: [
        { hostId: "h1", name: "web-01", batch: 1, state: "succeeded" },
        { hostId: "h2", name: "web-02", batch: 2, state: "failed", errorClass: "ConnectionFailed" },
        { hostId: "h3", name: "web-03", batch: 2, state: "failed" },
      ],
    },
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

test("plans list names the assignment and whether each was applied, and filters", async () => {
  mount("/plans");
  const table = within(await screen.findByRole("table", { name: "Plans" }));
  expect(table.getByRole("link", { name: "p-1" })).toBeInTheDocument();
  expect(table.getAllByText("base r2").length).toBe(1);
  await userEvent.click(screen.getByRole("button", { name: "Applied" }));
  expect(within(screen.getByRole("table", { name: "Plans" })).queryByRole("link", { name: "p-1" })).toBeNull();
  expect(screen.getByRole("link", { name: "p-2" })).toBeInTheDocument();
});

test("a plan shows what changes as text, who else is affected, and the apply command", async () => {
  mount("/plans/p-1");
  expect(await screen.findByRole("heading", { name: /Plan p-1/ })).toBeInTheDocument();
  // A changed value is text, never markup.
  expect(await screen.findByText(/<b>0750<\/b>/)).toBeInTheDocument();
  expect(document.querySelector("main b")).toBeNull();
  expect(screen.getByText("lb-01 depends on web-01")).toBeInTheDocument();
  expect(await screen.findByText("This plan has not been applied.")).toBeInTheDocument();
  expect(screen.getByText("machinarchy assignments apply p-1")).toBeInTheDocument();
});

test("a failed plan read is shown, not hidden", async () => {
  delete replies["/api/v1/managed/config-plans/p-1"];
  mount("/plans/p-1");
  expect(await screen.findByText("Couldn't load the plan")).toBeInTheDocument();
});

test("rollouts list states, and filters finished ones", async () => {
  mount("/rollouts");
  const table = within(await screen.findByRole("table", { name: "Rollouts" }));
  expect(table.getByText("Paused")).toBeInTheDocument();
  expect(table.getByText("Done")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Finished" }));
  expect(within(screen.getByRole("table", { name: "Rollouts" })).queryByRole("link", { name: "ro-1" })).toBeNull();
});

test("a rollout shows its batches and hosts, with pause and abort as commands", async () => {
  mount("/rollouts/ro-1");
  expect(await screen.findByRole("heading", { name: /Rollout ro-1/ })).toBeInTheDocument();
  expect(within(await screen.findByLabelText("Batch 1")).getByText(/canary/)).toBeInTheDocument();
  expect(within(screen.getByLabelText("Batch 2")).getByText("Failed")).toBeInTheDocument();
  expect(screen.getByText("machinarchy assignments rollout abort ro-1")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /Pause|Abort|Resume/ })).toBeNull();
});

test("plans and rollouts send no write", async () => {
  mount("/plans");
  await userEvent.click(await screen.findByRole("link", { name: "p-1" }));
  await screen.findByRole("heading", { name: /Plan p-1/ });
  mount("/rollouts/ro-1");
  await screen.findAllByRole("heading", { name: /Rollout ro-1/ });
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});
