// The Approvals page: what is shown before a decision, and who may decide.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const LIST = "/api/v1/managed/operations?limit=100&state=PendingApproval";
const RUN = "/api/v1/managed/operations/op-1";

const held = (task: unknown, createdBy = 2) => ({
  id: "op-1",
  createdBy: { userId: createdBy },
  spec: { task },
  status: {
    state: "PendingApproval",
    approval: { expiresAt: "2099-01-01T00:00:00Z" },
    targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Pending" }],
  },
});
const exec = { name: "exec.run", input: { argv: ["rm", "-rf", "/tmp/old cache", "a\u202eb"] }, timeoutSeconds: 60 };
const apply = {
  name: "config.apply",
  input: { items: [{ id: "motd", type: "file", spec: { path: "/etc/motd", content: "<img src=x>" } }] },
  timeoutSeconds: 60,
};
const plan = (state: string) => ({
  id: "plan-1",
  state,
  hosts: [
    {
      hostId: "1",
      name: "web-01",
      items: [{ id: "motd", type: "file", status: "drifted", changes: [{ property: "content", from: "<b>old</b>", to: "new" }] }],
    },
  ],
});

let replies: Record<string, unknown>;
let statuses: Record<string, number>;
let posted: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    [LIST]: { items: [{ id: "op-1", task: "exec.run", state: "PendingApproval", createdAt: new Date().toISOString(), targets: {} }] },
    [RUN]: held(exec),
    [`POST ${RUN}/approve`]: held(exec),
    [`POST ${RUN}/reject`]: held(exec),
  };
  statuses = {};
  posted = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const key = `${init?.method ?? "GET"} ${path}`;
    if (init?.method === "POST") posted.push(path);
    const reply = replies[key] ?? (init?.method === "POST" ? undefined : replies[path]);
    return new Response(JSON.stringify(reply ?? {}), { status: statuses[key] ?? (reply === undefined ? 404 : 200) });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path = "/approvals") {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
const card = async () => within(await screen.findByRole("region", { name: "Run op-1" }));
const button = async (name: string) => (await card()).findByRole("button", { name });

test("an owner sees the command unambiguously and approves it", async () => {
  mount();
  const command = await (await card()).findByLabelText("What would run");
  expect(command).toHaveTextContent("rm -rf '/tmp/old cache' 'a\\u{202e}b'");
  expect((await card()).getByText("web-01")).toBeInTheDocument();
  await userEvent.click(await button("Approve"));
  expect(posted).toEqual([`${RUN}/approve`]);
});

test("an owner rejects a held run", async () => {
  mount();
  await userEvent.click(await button("Reject"));
  expect(posted).toEqual([`${RUN}/reject`]);
});

test("a run already decided is said and the list is read again", async () => {
  replies[`POST ${RUN}/approve`] = { detail: "the run is not waiting for approval" };
  statuses[`POST ${RUN}/approve`] = 409;
  mount();
  const approve = await button("Approve");
  replies[LIST] = { items: [] };
  await userEvent.click(approve);
  expect(await screen.findByRole("alert")).toHaveTextContent("op-1: the run is not waiting for approval");
  expect(await screen.findByText("Nothing waits for approval")).toBeInTheDocument();
});

test.each([
  ["operator", 2, "An owner who didn't start this can approve or reject it."],
  ["reader", 2, "An owner who didn't start this can approve or reject it."],
  ["owner", 1, "You started this, so another owner must decide it."],
])("a %s (started by user %i) cannot decide", async (role, startedBy, why) => {
  replies["/api/v1/me"] = { id: 1, username: "maria", role };
  replies[RUN] = held(exec, startedBy);
  mount();
  expect(await (await card()).findByText(why)).toBeInTheDocument();
  expect(await button("Approve")).toBeDisabled();
  expect(await button("Reject")).toBeDisabled();
});

test("a rejected run says nothing ran", async () => {
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  replies[RUN] = {
    ...held(exec),
    status: {
      state: "Cancelled",
      approval: { expiresAt: "2099-01-01T00:00:00Z", decision: "rejected" },
      targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Cancelled" }],
    },
  };
  mount("/runs/op-1");
  expect(await screen.findByText("Rejected: nothing ran.")).toBeInTheDocument();
  expect(screen.queryByText(/may have run/)).toBeNull();
});

test("a held apply shows its items and observed changes as text", async () => {
  replies[RUN] = held(apply);
  replies[`${RUN}/provenance`] = {
    revision: { number: 3 },
    plan: { id: "plan-1" },
    applies: [{ operations: [{ id: "op-1" }, { id: "op-2" }] }],
  };
  replies["/api/v1/managed/config-plans/plan-1"] = plan("complete");
  mount();
  const changes = await (await card()).findByRole("group", { name: "Changes on web-01" });
  expect(changes).toHaveTextContent("content: <b>old</b> → new");
  expect((await card()).getByLabelText("Desired motd")).toHaveTextContent("<img src=x>");
  expect((await card()).getByText(/one of 2 runs of this apply/)).toBeInTheDocument();
  expect(screen.getByRole("region", { name: "Run op-1" }).querySelector("b, img")).toBeNull();
  await waitFor(async () => expect(await button("Approve")).toBeEnabled());
});

test("an apply whose changes can't be shown can only be rejected", async () => {
  replies[RUN] = held(apply);
  replies[`${RUN}/provenance`] = { revision: { number: 3 }, plan: { id: "plan-1" }, applies: [] };
  replies["/api/v1/managed/config-plans/plan-1"] = plan("expired");
  mount();
  expect(await (await card()).findByRole("alert")).toHaveTextContent("can't be approved here");
  expect(await button("Approve")).toBeDisabled();
  expect(await button("Reject")).toBeEnabled();
});

test("the bell counts held runs with hosts waiting for a key check, and leads to both", async () => {
  replies["/api/v1/managed/hosts?limit=100"] = {
    items: [
      {
        metadata: { id: "2", name: "web-14", generation: 1, createdAt: "", updatedAt: "" },
        spec: {},
        status: { phase: "Ready", conditions: [{ type: "Ready", status: "False", reason: "HostKeyPendingApproval" }] },
      },
    ],
  };
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: "Needs you: 2 waiting" }));
  expect(await screen.findByRole("region", { name: "Run op-1" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "1 host also needs you" })).toHaveAttribute("href", "/hosts?view=needs");
});

test("approving takes the run off the bell", async () => {
  mount();
  const approve = await button("Approve");
  expect(screen.getByRole("button", { name: "Needs you: 1 waiting" })).toBeInTheDocument();
  replies[LIST] = { items: [] };
  await userEvent.click(approve);
  expect(await screen.findByRole("button", { name: "Needs you: nothing waiting" })).toBeInTheDocument();
});
