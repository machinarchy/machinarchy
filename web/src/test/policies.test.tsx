// Policies, decisions and compliance only read.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const when = "2026-12-01T10:00:00Z";
const assignment = { id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "enforce", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 };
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
    "/api/v1/managed/config-policies?limit=100": { items: [{ id: "p1", name: "no-root-ssh", latestRevision: 2, createdAt: when }] },
    "/api/v1/managed/config-policies/p1/revisions?limit=100": {
      items: [{ policyId: "p1", number: 2, mode: "enforce", sha256: "x", createdAt: when }, { policyId: "p1", number: 1, mode: "audit", sha256: "y", createdAt: when }],
    },
    "/api/v1/managed/config-policies/p1/revisions/2": { policyId: "p1", number: 2, mode: "enforce", sha256: "x", createdAt: when, document: { rules: [{ id: "<b>r1</b>" }] } },
    "/api/v1/managed/config-policies/p1/revisions/1": { policyId: "p1", number: 1, mode: "audit", sha256: "y", createdAt: when, document: { rules: [] } },
    "/api/v1/managed/config-assignments/base": assignment,
    "/api/v1/managed/config-assignments/base/drift": { assignmentId: "a1", name: "base", state: "compliant", hosts: [], history: [], suspended: [], pauses: [], local: [] },
    "/api/v1/managed/config-assignments/base/decisions": [
      {
        id: "d1",
        assignmentVersion: 1,
        path: "manual_apply",
        outcome: "blocked",
        decidedAt: when,
        policies: [],
        violations: [{ name: "no-root-ssh", revision: 2, ruleId: "r1", check: "item", itemId: "sshd" }],
        totalViolations: 1,
        hosts: [{ hostId: "1", name: "db-primary", blocked: true }],
      },
    ],
    "/api/v1/managed/compliance-packs": { items: [{ name: "debian-base", title: "Debian baseline", checks: [] }] },
    "/api/v1/managed/compliance-report?pack=debian-base&limit=50": {
      pack: "debian-base",
      generatedAt: when,
      incomplete: true,
      incompleteReasons: ["one drift check is stale"],
      environments: [{ environmentId: 1, name: "production", hosts: 2, checks: [{ checkId: "ssh", pass: 1, fail: 1, unknown: 0 }] }],
      hosts: [{ hostId: "1", name: "db-primary", checks: [{ checkId: "ssh", title: "SSH hardened", doesNotProve: "that keys are strong", result: "fail", reason: "PermitRootLogin differs", items: [] }] }],
      nextCursor: "n2",
    },
    "/api/v1/managed/compliance-report?pack=debian-base&limit=50&cursor=n2": {
      pack: "debian-base",
      generatedAt: when,
      incomplete: false,
      environments: [],
      hosts: [{ hostId: "2", name: "web-01", checks: [{ checkId: "ssh", title: "SSH hardened", doesNotProve: "", result: "pass", items: [] }] }],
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

test("a policy shows its rules as text, its revisions and the CLI line", async () => {
  mount("/policies");
  expect(await screen.findByRole("heading", { name: /no-root-ssh/ })).toBeInTheDocument();
  expect(await screen.findByLabelText("Rules")).toHaveTextContent("<b>r1</b>");
  expect(document.querySelector("main b")).toBeNull();
  expect(screen.getByText("machinarchy policies create NAME --file FILE")).toBeInTheDocument();
  await userEvent.click(await screen.findByRole("button", { name: /r1/ }));
  expect(await screen.findByRole("heading", { name: /r1/ })).toBeInTheDocument();
});

test("an unknown policy says so", async () => {
  mount("/policies/missing");
  expect(await screen.findByText(/No policy is named missing/)).toBeInTheDocument();
});

test("an assignment lists what the policies decided", async () => {
  mount("/assignments/base");
  const table = within(await screen.findByRole("table", { name: "Decisions" }));
  expect(table.getByText("Stopped")).toBeInTheDocument();
  expect(table.getByText("db-primary")).toBeInTheDocument();
  expect(table.getByText(/no-root-ssh r2: r1 \(sshd\)/)).toBeInTheDocument();
  expect(screen.getByText("machinarchy assignments decisions base")).toBeInTheDocument();
});

test("the compliance report shows results, says when it is incomplete, and reads more hosts on request", async () => {
  mount("/compliance");
  const hosts = within(await screen.findByRole("table", { name: "Hosts" }));
  expect(hosts.getByText("db-primary")).toBeInTheDocument();
  expect(hosts.getByText("Fail")).toBeInTheDocument();
  expect(screen.getByRole("status")).toHaveTextContent("one drift check is stale");
  expect(screen.getByText("machinarchy compliance report debian-base")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Show more hosts" }));
  // Only what fails is shown at first.
  await userEvent.click(await screen.findByRole("button", { name: /^All/ }));
  expect(await within(await screen.findByRole("table", { name: "Hosts" })).findByText("web-01")).toBeInTheDocument();
});

test("no policy or compliance page sends a write", async () => {
  for (const path of ["/policies", "/assignments/base", "/compliance"]) {
    const view = mount(path);
    await screen.findAllByText(/./);
    await new Promise((resolve) => setTimeout(resolve, 20));
    view.unmount();
  }
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});
