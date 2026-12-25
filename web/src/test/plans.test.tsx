// Plans, applies and rollouts read; an owner or operator makes a plan and applies it (ADR-110 §4), and nothing else here writes.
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
      hosts: [{ hostId: "h1", name: "web-01", state: "observed", items: [{ id: "conf", type: "file", status: "drifted", changes: [{ property: "mode", from: "0755", to: "<b>0750</b>" }] }] }],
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
  expect(table.getByRole("link", { name: "base r2 p-1" })).toBeInTheDocument();
  expect(table.getAllByText("base r2").length).toBe(1);
  await userEvent.click(screen.getByRole("button", { name: "Applied" }));
  expect(within(screen.getByRole("table", { name: "Plans" })).queryByRole("link", { name: /p-1$/ })).toBeNull();
  expect(screen.getByRole("link", { name: /p-2$/ })).toBeInTheDocument();
});

test("a plan shows what changes as text, who else is affected, and the apply command", async () => {
  mount("/plans/p-1");
  expect(await screen.findByRole("heading", { name: /Plan p-1/ })).toBeInTheDocument();
  // A changed value is text, never markup.
  expect(await screen.findByText(/<b>0750<\/b>/)).toBeInTheDocument();
  expect(document.querySelector("main b")).toBeNull();
  expect(screen.getByText("1 to change · 0 already right, on 1 host.")).toBeInTheDocument();
  expect(screen.getByText("lb-01 depends on web-01")).toBeInTheDocument();
  expect(await screen.findByText(/Nothing has changed yet/)).toBeInTheDocument();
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
  expect(await screen.findByRole("heading", { name: "Rollout of base" })).toBeInTheDocument();
  expect(within(await screen.findByLabelText("Batch 1")).getByText(/canary/)).toBeInTheDocument();
  expect(within(screen.getByLabelText("Batch 2")).getByText("Failed")).toBeInTheDocument();
  // It is paused: what can be done with it is to go on or to end it.
  expect(screen.getByText("machinarchy assignments rollout resume ro-1")).toBeInTheDocument();
  expect(screen.getByText("machinarchy assignments rollout abort ro-1")).toBeInTheDocument();
  expect(screen.queryByText("machinarchy assignments rollout pause ro-1")).toBeNull();
  expect(screen.queryByRole("button", { name: /Pause|Abort|Resume/ })).toBeNull();
});

test("a reader sees no plan or apply to start, and the pages send no write", async () => {
  mount("/plans");
  await userEvent.click(await screen.findByRole("link", { name: /p-1$/ }));
  await screen.findByRole("heading", { name: /Plan p-1/ });
  mount("/rollouts/ro-1");
  await screen.findAllByRole("heading", { name: "Rollout of base" });
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});

test("only these writes: a plan, and an apply naming the plan hash", async () => {
  replies["/api/v1/me"] = { id: 2, username: "omar", role: "operator" };
  replies["/api/v1/managed/config-assignments/base"] = { id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "detect", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 };
  replies["/api/v1/managed/config-assignments/base/drift"] = { assignmentId: "a1", name: "base", state: "ok", hosts: [], history: [], pauses: [], suspended: [], local: [] };
  replies["/api/v1/managed/config-assignments/base/plans"] = { id: "p-1", state: "pending", configurationId: "c1", revision: 2, hosts: [] };
  replies["/api/v1/managed/config-plans/p-1/apply"] = { planId: "p-1", state: "pending", createdBy: { userId: 2 }, hosts: [{ hostId: "h1", name: "web-01", operationId: "op-1", state: "pending" }] };
  const bodies: unknown[] = [];
  const get = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") bodies.push(init.body ? JSON.parse(String(init.body)) : null);
    return get(path, init);
  });
  mount("/assignments/base");
  await userEvent.click(await screen.findByRole("button", { name: "Make a plan" }));
  // The new plan is read, and its Apply button offers the counts the CLI asks with.
  await userEvent.click(await screen.findByRole("button", { name: "Apply…" }));
  expect(screen.getByText("Change 1 item on 1 host?")).toBeInTheDocument();
  expect(screen.getAllByText("machinarchy assignments apply p-1").length).toBeGreaterThan(0);
  await userEvent.click(screen.getByRole("button", { name: "Apply" }));
  await vi.waitFor(() => expect(requests.filter((r) => r.startsWith("POST "))).toEqual(["POST /api/v1/managed/config-assignments/base/plans", "POST /api/v1/managed/config-plans/p-1/apply"]));
  expect(bodies).toEqual([null, { hash: "abc" }]);
  expect(requests.filter((r) => !r.startsWith("GET ") && !r.startsWith("POST "))).toEqual([]);
});

test("a held apply says who decides and where", async () => {
  replies["/api/v1/me"] = { id: 2, username: "omar", role: "operator" };
  replies["/api/v1/managed/config-plans/p-1/provenance"] = { revision: { number: 2 }, plan: { id: "p-1" }, applies: [{ operations: [{ id: "op-1" }] }] };
  replies["/api/v1/managed/config-plans/p-1/apply"] = { planId: "p-1", state: "pending", createdBy: { userId: 2 }, hosts: [{ hostId: "h1", name: "web-01", operationId: "op-1", state: "pending" }] };
  replies["/api/v1/managed/operations?limit=100&state=PendingApproval"] = { items: [{ id: "op-1", task: "config.apply", state: "PendingApproval", createdAt: when, targets: {} }] };
  mount("/plans/p-1");
  expect(await screen.findByText(/Waiting for approval: an owner other than/)).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Approvals" })).toBeInTheDocument();
  expect(within(screen.getByRole("group", { name: "Latest apply" })).getByText("Waiting for approval")).toBeInTheDocument();
});

test("a plan keeps what is already right out of the way, and an apply says which item failed", async () => {
  replies["/api/v1/managed/config-plans/p-1"] = {
    ...(replies["/api/v1/managed/config-plans/p-1"] as object),
    hosts: [
      { hostId: "h1", name: "web-01", items: [{ id: "conf", type: "file", status: "drifted", changes: [] }, { id: "nginx", type: "service", status: "compliant" }] },
      { hostId: "h2", name: "web-02", items: [{ id: "conf", type: "file", status: "compliant" }] },
    ],
  };
  replies["/api/v1/managed/config-plans/p-1/provenance"] = { revision: { number: 2 }, plan: { id: "p-1" }, applies: [{ operations: [{ id: "op-1", state: "Failed" }] }] };
  replies["/api/v1/managed/config-plans/p-1/apply"] = {
    planId: "p-1",
    state: "complete",
    hosts: [
      { hostId: "h1", name: "web-01", operationId: "op-1", state: "applied", items: [{ id: "conf", type: "file", status: "changed" }, { id: "nginx", type: "service", status: "failed", error: { message: "did not start" } }] },
    ],
  };
  mount("/plans/p-1");
  const table = within(await screen.findByRole("table", { name: "What would change" }));
  expect(table.getAllByRole("row")).toHaveLength(2);
  expect(screen.getByText("2 items are already right").closest("details")).not.toHaveAttribute("open");
  const apply = within(await screen.findByRole("group", { name: "Latest apply" }));
  expect(apply.getByText("Not everything worked")).toBeInTheDocument();
  expect(apply.getByText("service nginx: did not start")).toBeInTheDocument();
});

test("a protected environment asks to be typed, then the apply carries it", async () => {
  replies["/api/v1/me"] = { id: 2, username: "omar", role: "operator" };
  const sent: unknown[] = [];
  const get = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      sent.push(JSON.parse(String(init.body)));
      return sent.length === 1
        ? new Response(JSON.stringify({ code: "protected_environment_confirmation_required", detail: "confirm production" }), { status: 409 })
        : new Response(JSON.stringify({ planId: "p-1", state: "pending", hosts: [] }), { status: 201 });
    }
    return get(path, init);
  });
  mount("/plans/p-1");
  await userEvent.click(await screen.findByRole("button", { name: "Apply…" }));
  await userEvent.click(screen.getByRole("button", { name: "Apply" }));
  await userEvent.type(await screen.findByLabelText(/Type the protected environment/), "production");
  await userEvent.click(screen.getByRole("button", { name: "Apply" }));
  await vi.waitFor(() => expect(sent).toEqual([{ hash: "abc" }, { hash: "abc", confirmEnvironment: ["production"] }]));
});

test("a reader cannot make a plan or apply one", async () => {
  mount("/plans/p-1");
  expect(await screen.findByText("An owner or an operator can apply a plan.")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Apply…" })).toBeDisabled();
});
