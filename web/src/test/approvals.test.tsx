// The Approvals page: what is shown before a decision, and who may decide.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { shortReason } from "../status";

const LIST = "/api/v1/managed/operations?limit=100&state=PendingApproval";
const RUN = "/api/v1/managed/operations/op-1";
const WORKFLOWS = "/api/v1/managed/workflows?limit=50";
const ASSIGNMENTS = "/api/v1/managed/config-assignments?limit=500";
const ROLLOUTS = "/api/v1/managed/config-rollouts?limit=100&state=pending_approval";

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
let bodies: unknown[];
let codes: (string | null)[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/managed/schedules?limit=100": { items: [] },
    [WORKFLOWS]: { items: [] },
    [ASSIGNMENTS]: { items: [] },
    [ROLLOUTS]: { items: [] },
    [LIST]: { items: [{ id: "op-1", task: "exec.run", state: "PendingApproval", createdAt: new Date().toISOString(), targets: {} }] },
    [RUN]: held(exec),
    [`POST ${RUN}/approve`]: held(exec),
    [`POST ${RUN}/reject`]: held(exec),
  };
  statuses = {};
  posted = [];
  bodies = [];
  codes = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const key = `${init?.method ?? "GET"} ${path}`;
    if (init?.method === "POST") {
      posted.push(path);
      const code = new Headers(init.headers).get("Machinarchy-Code");
      if (code) codes.push(code);
    }
    if (init?.body) bodies.push(JSON.parse(init.body as string));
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
  expect((await card()).getAllByText("web-01")[0]).toBeInTheDocument();
  expect((await card()).getByText("Careful.").closest("p")).toHaveTextContent("Careful. This deletes data on web-01. It cannot be undone.");
  await userEvent.click(await button("Approve run"));
  expect(posted).toEqual([`${RUN}/approve`]);
});

test("the owner reads how often a command can run on each host before they say yes", async () => {
  const run = held(exec);
  replies[RUN] = { ...run, spec: { ...run.spec, retry: { maxAttempts: 5, backoffSeconds: 5 } } };
  mount();
  expect(await (await card()).findByText("up to 5 times")).toBeInTheDocument();
  expect((await card()).getByText(/A host that fails is tried again/)).toHaveTextContent("this can run up to 5 times on each host.");
});

test("a run without retries says nothing of them", async () => {
  mount();
  await (await card()).findByLabelText("What would run");
  expect((await card()).queryByText(/tried again/)).toBeNull();
});

test("hosts prepare shows every line of every host before Approve", async () => {
  const run = held({
    name: "executor.prepare",
    timeoutSeconds: 300,
    input: {
      profile: "p-2",
      access: { name: "sudo-admin", user: "admin\u3164", revision: 7 },
      assignments: [{ id: "a", name: "web-nginx", revision: 4 }],
      lists: [
        {
          hosts: ["1"],
          login: { user: "deploy\u200b", revision: 3 },
          service: true,
          keep: [{ line: "executor.probe", from: "hand" }],
          add: [
            { line: "config.apply file /etc/motd\u202e", from: "assignment" },
            { line: "config.apply group sudo", from: "allow", root: true },
          ],
          drop: ["config.apply file /etc/old"],
          afterSha256: "aa",
        },
      ],
    },
  });
  replies[RUN] = run;
  replies[LIST] = { items: [{ id: "op-1", task: "executor.prepare", state: "PendingApproval", createdAt: new Date().toISOString(), targets: {} }] };
  mount();
  const list = within(await screen.findByRole("region", { name: "List of web-01" }));
  expect(list.getByRole("list", { name: "Stays" })).toHaveTextContent("executor.probe written by hand");
  expect(list.getByText(/^Login/)).toHaveTextContent("Login deploy\\u{200b} may use the root service (access entry of the host, revision 3)");
  const added = within(list.getByRole("list", { name: "Is added" })).getAllByRole("listitem");
  expect(added).toHaveLength(2);
  expect(added[0]).not.toHaveTextContent("\u202e");
  expect(added[1]).toHaveTextContent("config.apply group sudo with --allow amounts to root");
  expect(list.getByRole("list", { name: "Is taken out" })).toHaveTextContent("config.apply file /etc/old");
  expect(screen.getByText("For web-nginx, revision 4")).toBeInTheDocument();
  expect(screen.getByText(/signs in once/)).toHaveTextContent("with the access entry sudo-admin, login admin\\u{3164}, revision 7, which has sudo");
  expect(screen.getByRole("button", { name: "Approve run" })).toBeEnabled();
});

test("hosts prepare cannot be approved while its lines are not shown", async () => {
  replies[RUN] = held({ name: "executor.prepare", timeoutSeconds: 300 });
  mount();
  expect(await screen.findByRole("button", { name: "Approve run" })).toBeDisabled();
});

test("a run card links to its page as View details", async () => {
  mount();
  expect((await card()).getByRole("link", { name: "View details" })).toHaveAttribute("href", "/runs/op-1");
});

test("the page says what waits and marks each card with its kind", async () => {
  mount();
  expect(await screen.findByText(/1 is waiting\. Nothing runs until someone says yes/)).toBeInTheDocument();
  expect((await card()).getByText("Run · waiting for you")).toBeInTheDocument();
  expect(screen.getByText("You can't approve your own requests.")).toBeInTheDocument();
});

test("a run you asked for is under Your requests, with no Approve button", async () => {
  const now = new Date().toISOString();
  replies[LIST] = {
    items: [
      { id: "op-1", task: "exec.run", state: "PendingApproval", createdAt: now, createdBy: { userId: 2 }, targets: {} },
      { id: "op-2", task: "exec.run", state: "PendingApproval", createdAt: now, createdBy: { userId: 1 }, targets: {} },
    ],
  };
  mount();
  expect(await screen.findByRole("button", { name: "Waiting for you 1" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByRole("button", { name: "Your requests 1" })).toBeInTheDocument();
  expect(await card()).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Run op-2" })).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Your requests 1" }));
  const mine = within(await screen.findByRole("region", { name: "Run op-2" }));
  expect(mine.getByText("Waiting for someone else to approve it.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Approve run" })).not.toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "Run op-1" })).not.toBeInTheDocument();
});

test("a rollout you started is under Your requests", async () => {
  replies[LIST] = { items: [] };
  replies[ROLLOUTS] = { items: [{ id: "ro-1", createdAt: new Date().toISOString(), actor: { userId: 1 } }] };
  mount();
  await userEvent.click(await screen.findByRole("button", { name: "Your requests 1" }));
  expect(await screen.findByRole("region", { name: "Rollout ro-1" })).toHaveTextContent("your request");
  expect(screen.getByRole("button", { name: "Waiting for you 0" })).toBeInTheDocument();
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
  const approve = await button("Approve run");
  replies[LIST] = { items: [] };
  await userEvent.click(approve);
  expect(await screen.findByRole("alert")).toHaveTextContent("op-1: the run is not waiting for approval");
  expect(await screen.findByText("Nothing waiting")).toBeInTheDocument();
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
  expect((await card()).getByText("1 host").closest("p")?.textContent?.startsWith("Asked by you · ")).toBe(startedBy === 1);
  expect(await button("Approve run")).toBeDisabled();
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
  await waitFor(async () => expect(await button("Approve changes")).toBeEnabled());
});

test("an apply whose changes can't be shown can only be rejected", async () => {
  replies[RUN] = held(apply);
  replies[`${RUN}/provenance`] = { revision: { number: 3 }, plan: { id: "plan-1" }, applies: [] };
  replies["/api/v1/managed/config-plans/plan-1"] = plan("expired");
  mount();
  expect(await (await card()).findByRole("alert")).toHaveTextContent("can't be approved here");
  expect(await button("Approve changes")).toBeDisabled();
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
  const menu = within(await screen.findByRole("region", { name: "Notifications" }));
  expect(menu.getByRole("button", { name: "Check the key of web-14" })).toBeInTheDocument();
  expect(menu.getByRole("link", { name: "See all 1 host" })).toHaveAttribute("href", "/hosts?view=needs");
  await userEvent.click(menu.getByRole("link", { name: "See all 1 approval" }));
  expect(await screen.findByRole("region", { name: "Run op-1" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "1 host also needs you" })).toHaveAttribute("href", "/hosts?view=needs");
});

const HOSTS = "/api/v1/managed/hosts?limit=100";
const host = (name: string, reason: string, id = name) => ({
  metadata: { id, name, generation: 1, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Ready", conditions: [{ type: "Ready", status: "False", reason }], lastObservedAt: new Date().toISOString() },
});

async function openBell(label: string) {
  await userEvent.click(await screen.findByRole("button", { name: label }));
  return within(await screen.findByRole("region", { name: "Notifications" }));
}

test("a row of the bell says why, and only an owner is offered the key check", async () => {
  replies["/api/v1/me"] = { id: 1, username: "maria", role: "operator" };
  replies[HOSTS] = { items: [host("web-14", "HostKeyPendingApproval"), host("web\u202e09", "ConnectionRefused", "9")] };
  replies[LIST] = {
    items: [{ id: "op-1", task: "exec.run", state: "PendingApproval", createdAt: new Date().toISOString(), targets: { Pending: 3 } }],
  };
  mount("/hosts");
  const menu = await openBell("Needs you: 3 waiting");
  expect(menu.getByText("First SSH key, compare it once")).toBeInTheDocument();
  expect(menu.getByRole("link", { name: "Open web-14" })).toHaveAttribute("href", "/hosts/web-14");
  expect(menu.queryByRole("button", { name: /Check the key/ })).toBeNull();
  expect(menu.getByText("Refused the connection", { exact: false })).toHaveTextContent("Refused the connection · just now");
  // A character that could reorder the name is spelled out.
  expect(menu.getByText("web\\u{202e}09")).toBeInTheDocument();
  expect(menu.getByText("Run a program on 3 hosts")).toBeInTheDocument();
  expect(menu.getByRole("link", { name: "Review" })).toHaveAttribute("href", "/approvals");
});

test("a group of the bell shows five rows and says how many there are", async () => {
  replies[LIST] = { items: [] };
  replies[HOSTS] = { items: Array.from({ length: 7 }, (_, i) => host(`web-0${i}`, "ConnectionRefused")) };
  mount("/hosts");
  const menu = await openBell("Needs you: 7 waiting");
  expect(menu.getAllByRole("link", { name: /See how to fix it/ })).toHaveLength(5);
  expect(menu.getByRole("link", { name: "See all 7 hosts" })).toHaveTextContent("See all 7");
  expect(menu.queryByRole("region", { name: "Approvals" })).toBeNull();
});

test("an empty bell says so, and Escape gives the focus back", async () => {
  replies[LIST] = { items: [] };
  mount("/hosts");
  const menu = await openBell("Needs you: nothing waiting");
  expect(await menu.findByText("Nothing is waiting for you")).toBeInTheDocument();
  expect(menu.queryByRole("region")).toBeNull();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("region", { name: "Notifications" })).toBeNull();
  expect(screen.getByRole("button", { name: "Needs you: nothing waiting" })).toHaveFocus();
});

test("a list that failed to load is said in the bell, never that nothing waits", async () => {
  delete replies[LIST];
  mount("/hosts");
  const menu = await openBell("Needs you: nothing waiting");
  expect(await menu.findByRole("alert")).toHaveTextContent("Couldn't load runs");
  expect(menu.getByRole("button", { name: "Retry runs" })).toBeInTheDocument();
  expect(menu.queryByText("Nothing is waiting for you")).toBeNull();
});

test("approving takes the run off the bell", async () => {
  mount();
  const approve = await button("Approve run");
  expect(screen.getByRole("button", { name: "Needs you: 1 waiting" })).toBeInTheDocument();
  replies[LIST] = { items: [] };
  await userEvent.click(approve);
  expect(await screen.findByRole("button", { name: "Needs you: nothing waiting" })).toBeInTheDocument();
});

const RUNS = "/api/v1/managed/workflows/wf-1/runs?limit=100";
const WF_RUN = "/api/v1/managed/workflow-runs/wr-1";
const workflowRun = (more: object = {}) => ({
  id: "wr-1",
  workflowId: "wf-1",
  workflowName: "restart-web",
  workflowVersion: 2,
  state: "pending_approval",
  batchSize: 1,
  failureThreshold: 1,
  actor: { userId: 2 },
  createdByUserId: 2,
  approval: { expiresAt: "2099-01-01T00:00:00Z" },
  waitingStep: "",
  hosts: [{ hostId: "1", name: "web-01", batch: 1 }],
  ...more,
});
const version = (...steps: object[]) => ({ document: { stages: steps.map((step) => ({ steps: [step] })) } });
const restart = { id: "restart", kind: "run", argv: ["systemctl", "restart", "nginx"], timeoutSeconds: 60 };

function workflow(run: object = workflowRun(), document: object = version(restart)) {
  replies[WORKFLOWS] = { items: [{ id: "wf-1", name: "restart-web" }] };
  replies[RUNS] = { items: [{ id: "wr-1", state: "pending_approval", createdAt: new Date().toISOString() }] };
  replies[LIST] = { items: [] };
  replies[WF_RUN] = run;
  replies["/api/v1/managed/workflows/wf-1/versions/2"] = document;
  replies[`POST ${WF_RUN}/approve`] = run;
  replies[`POST ${WF_RUN}/reject`] = run;
}
const workflowCard = async () => within(await screen.findByRole("region", { name: "Workflow run wr-1" }));
const workflowButton = async (name: string) => (await workflowCard()).findByRole("button", { name });

test("a step of a waiting workflow run says when its command cuts the connection", async () => {
  const picky = { id: "picky", kind: "run", argv: ["shutdown", "-h", "now"], when: { hostMatches: { selector: "role=web" } } };
  const undo = { id: "undo", kind: "capability", task: "service.control", input: { service: "ssh.service", action: "stop" } };
  workflow(workflowRun({ hosts: ["web-01", "web-02"].map((name, i) => ({ hostId: String(i + 1), name, batch: 1 })) }), version({ id: "restart", kind: "run", argv: ["sudo", "reboot"] }, picky, { ...restart, id: "nginx", compensate: [undo] }));
  mount();
  const step = async (id: string) => (await workflowCard()).findByRole("group", { name: `Step ${id}` });
  expect(await step("restart")).toHaveTextContent("Careful. This restarts 2 hosts. The connection ends with it");
  // Which hosts match is worked out when the step starts.
  expect(await step("picky")).toHaveTextContent("Careful. This turns off the hosts.");
  expect(await step("undo")).toHaveTextContent("Careful. This can cut the connection to 2 hosts.");
  expect((await workflowCard()).getAllByText("Careful.")).toHaveLength(3);
  expect(await workflowButton("Approve step")).toBeEnabled();
});

test("an owner sees every step of a waiting workflow run and approves it", async () => {
  workflow();
  mount();
  expect(await (await workflowCard()).findByLabelText("Step restart runs")).toHaveTextContent("systemctl restart nginx");
  expect(screen.getByRole("button", { name: "Needs you: 1 waiting" })).toBeInTheDocument();
  await userEvent.click(await workflowButton("Approve step"));
  expect(posted).toEqual([`${WF_RUN}/approve`]);
  expect(bodies).toEqual([{}]);
});

test("a decision on an approval step names it", async () => {
  workflow(workflowRun({ waitingStep: "gate", approval: undefined, stepApprovals: [{ stepId: "gate", approval: { expiresAt: "2099-01-01T00:00:00Z" } }] }),
    version({ id: "gate", kind: "approval" }, restart));
  mount();
  await userEvent.click(await workflowButton("Reject"));
  expect(posted).toEqual([`${WF_RUN}/reject`]);
  expect(bodies).toEqual([{ stepId: "gate" }]);
});

test.each([
  ["operator", workflowRun()],
  ["owner", workflowRun({ createdByUserId: 1 })],
  ["owner", workflowRun({ actor: { userId: 1 } })],
])("a %s who may not decide a workflow run cannot", async (role, run) => {
  replies["/api/v1/me"] = { id: 1, username: "maria", role };
  workflow(run);
  mount();
  expect(await workflowButton("Approve step")).toBeDisabled();
  expect(await workflowButton("Reject")).toBeDisabled();
});

const applying = workflowRun({ plans: [{ stepId: "motd", planId: "plan-1", hash: "h1" }] });
const applyStep = version({ id: "motd", kind: "apply", assignment: "web-motd" });
const revision = { document: { items: apply.input.items } };

test("an apply step shows its items and the plan it acts on", async () => {
  workflow(applying, applyStep);
  replies["/api/v1/managed/config-plans/plan-1"] = { ...plan("complete"), configurationId: "c-1", revision: 3, hash: "h1" };
  replies["/api/v1/managed/configurations/c-1/revisions/3"] = revision;
  mount();
  expect(await (await workflowCard()).findByRole("group", { name: "Changes on web-01" })).toHaveTextContent("<b>old</b> → new");
  expect(await workflowButton("Approve step")).toBeEnabled();
});

test("a workflow run whose plan is gone or different can only be rejected", async () => {
  workflow(applying, applyStep);
  replies["/api/v1/managed/config-plans/plan-1"] = { ...plan("complete"), configurationId: "c-1", revision: 3, hash: "other" };
  replies["/api/v1/managed/configurations/c-1/revisions/3"] = revision;
  mount();
  expect(await (await workflowCard()).findByRole("alert")).toHaveTextContent("can't be approved here");
  expect(await workflowButton("Approve step")).toBeDisabled();
  expect(await workflowButton("Reject")).toBeEnabled();
});

const assignment = (more: object = {}) => ({
  id: "a-1",
  name: "web-motd",
  configurationId: "c-1",
  revision: 3,
  mode: "enforce",
  targets: { all: true },
  maxTargets: 5,
  resourceVersion: 7,
  updatedBy: 2,
  enforcement: { state: "awaiting_approval", message: "needs an owner" },
  ...more,
});

function enforcement(found: object) {
  replies[LIST] = { items: [] };
  replies[ASSIGNMENTS] = { items: [{ id: "a-1", mode: "enforce" }, { id: "a-2" }] };
  replies["/api/v1/managed/config-assignments/a-1"] = found;
  replies["/api/v1/managed/configurations/c-1/revisions/3"] = revision;
  replies["POST /api/v1/managed/operations/preview"] = { hosts: [{ metadata: { id: "1", name: "web-01", environmentId: 1 } }] };
  replies["/api/v1/environments"] = [{ id: 1, name: "production", protected: true }];
  replies["POST /api/v1/managed/config-assignments/a-1/approval"] = found;
}
const enforcementCard = async () => within(await screen.findByRole("region", { name: "Enforcement of web-motd" }));

test("an owner sees what would be enforced and approves the version shown", async () => {
  enforcement(assignment());
  mount();
  expect(await (await enforcementCard()).findByLabelText("Desired motd")).toHaveTextContent("<img src=x>");
  expect((await enforcementCard()).getByText("web-01 (protected)")).toBeInTheDocument();
  expect((await enforcementCard()).queryByRole("button", { name: "Reject" })).toBeNull();
  await userEvent.click((await enforcementCard()).getByRole("button", { name: "Approve enforcement" }));
  expect(posted).toContain("/api/v1/managed/config-assignments/a-1/approval");
  expect(bodies).toContainEqual({ expectedResourceVersion: 7 });
});

test("enforcement you changed last is under Your requests, with no Approve button", async () => {
  enforcement(assignment({ updatedBy: 1 }));
  mount();
  await userEvent.click(await screen.findByRole("button", { name: "Your requests 1" }));
  expect(screen.getByRole("button", { name: "Waiting for you 0" })).toBeInTheDocument();
  const mine = await enforcementCard();
  expect(mine.getByText("Waiting for someone else to approve it.")).toBeInTheDocument();
  expect(mine.queryByRole("button")).toBeNull();
  expect(screen.getByRole("button", { name: "Needs you: nothing waiting" })).toBeInTheDocument();
});

test.each([
  ["started", 1, 1],
  ["started and somebody else resumed", 1, 2],
  ["resumed", 2, 1],
])("a workflow run you %s is under Your requests, and the bell does not count it", async (_, createdByUserId, userId) => {
  workflow(workflowRun({ createdByUserId, actor: { userId } }));
  replies[RUNS] = { items: [{ id: "wr-1", state: "pending_approval", createdAt: new Date().toISOString(), createdByUserId, actor: { userId } }] };
  mount();
  await userEvent.click(await screen.findByRole("button", { name: "Your requests 1" }));
  expect(screen.getByRole("button", { name: "Waiting for you 0" })).toBeInTheDocument();
  const mine = within(await screen.findByRole("region", { name: "Workflow run wr-1" }));
  expect(mine.getByText("Waiting for someone else to approve it.")).toBeInTheDocument();
  expect(mine.queryByRole("button")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Needs you: nothing waiting" }));
  const menu = within(await screen.findByRole("region", { name: "Notifications" }));
  expect(menu.getByText("Nothing is waiting for you")).toBeInTheDocument();
});

test("enforcement that already acts does not wait", async () => {
  enforcement(assignment({ enforcement: { state: "active" } }));
  mount();
  expect(await screen.findByText("Nothing waiting")).toBeInTheDocument();
});

test("a list that was not read to the end says so instead of nothing waiting", async () => {
  replies[LIST] = { items: [] };
  replies[WORKFLOWS] = { items: [], nextCursor: "more" };
  mount();
  expect(await screen.findByText(/Not every workflow run was checked/)).toBeInTheDocument();
  expect(screen.queryByText("Nothing waiting")).toBeNull();
});

const RO = "/api/v1/managed/config-rollouts/ro-1";
const rollout = (more: object = {}) => ({
  id: "ro-1",
  assignmentId: "a-1",
  planId: "plan-1",
  state: "pending_approval",
  batchSize: 1,
  failureThreshold: 1,
  actor: { userId: 2 },
  approval: { expiresAt: "2099-01-01T00:00:00Z" },
  batches: [{ number: 1, succeeded: 0, failed: 0 }],
  hosts: [{ hostId: "1", name: "web-01", batch: 1 }],
  ...more,
});

function rolling(found: object = rollout(), state = "complete") {
  replies[LIST] = { items: [] };
  replies[ROLLOUTS] = { items: [{ id: "ro-1", createdAt: new Date().toISOString() }] };
  replies[RO] = found;
  replies["/api/v1/managed/config-assignments/a-1"] = assignment({ mode: "manual", enforcement: undefined });
  replies["/api/v1/managed/config-plans/plan-1"] = { ...plan(state), configurationId: "c-1", revision: 3 };
  replies["/api/v1/managed/configurations/c-1/revisions/3"] = revision;
  replies[`POST ${RO}/approve`] = found;
  replies[`POST ${RO}/reject`] = found;
}
const rolloutCard = async () => within(await screen.findByRole("region", { name: "Rollout ro-1" }));
const rolloutButton = async (name: string) => (await rolloutCard()).findByRole("button", { name });

test("an owner sees what a waiting rollout would change and approves it", async () => {
  rolling();
  mount();
  expect(await (await rolloutCard()).findByRole("group", { name: "Changes on web-01" })).toHaveTextContent("<b>old</b> → new");
  expect((await rolloutCard()).getByLabelText("Desired motd")).toHaveTextContent("<img src=x>");
  expect((await rolloutCard()).getByText(/web-motd · 1 host/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Needs you: 1 waiting" })).toBeInTheDocument();
  await waitFor(async () => expect(await rolloutButton("Approve rollout")).toBeEnabled());
  replies[ROLLOUTS] = { items: [] };
  await userEvent.click(await rolloutButton("Approve rollout"));
  expect(posted).toEqual([`${RO}/approve`]);
  expect(bodies).toEqual([{ stage: 1 }]);
  expect(await screen.findByRole("button", { name: "Needs you: nothing waiting" })).toBeInTheDocument();
});

test("the second stage of a rollout is named and can be rejected", async () => {
  rolling(
    rollout({
      twoStages: true,
      canarySize: 1,
      secondApproval: { expiresAt: "2099-01-01T00:00:00Z" },
      batches: [{ number: 1, succeeded: 1, failed: 0 }],
    }),
  );
  mount();
  expect(await (await rolloutCard()).findByText(/Stage 2 of 2/)).toBeInTheDocument();
  expect((await rolloutCard()).getByText(/the canary hosts stay changed/)).toBeInTheDocument();
  expect((await rolloutCard()).getByText(/1 succeeded, 0 failed/)).toBeInTheDocument();
  await userEvent.click(await rolloutButton("Reject"));
  expect(posted).toEqual([`${RO}/reject`]);
  expect(bodies).toEqual([{ stage: 2 }]);
});

test.each([
  ["reader", 2],
  ["operator", 2],
  ["owner", 1],
])("a %s (rollout started by user %i) cannot decide it", async (role, startedBy) => {
  replies["/api/v1/me"] = { id: 1, username: "maria", role };
  rolling(rollout({ actor: { userId: startedBy } }));
  mount();
  expect(await rolloutButton("Approve rollout")).toBeDisabled();
  expect(await rolloutButton("Reject")).toBeDisabled();
});

test("a rollout whose plan expired can only be rejected", async () => {
  rolling(rollout(), "expired");
  mount();
  expect(await (await rolloutCard()).findByRole("alert")).toHaveTextContent("can't be approved here");
  expect(await rolloutButton("Approve rollout")).toBeDisabled();
  expect(await rolloutButton("Reject")).toBeEnabled();
});

test("a rollout with a host the plan doesn't show can't be approved", async () => {
  rolling(rollout({ hosts: [{ hostId: "9", name: "web-09", batch: 1 }] }));
  mount();
  expect(await (await rolloutCard()).findByRole("alert")).toHaveTextContent("can't be approved here");
  expect(await rolloutButton("Approve rollout")).toBeDisabled();
});

test("a refused rollout decision is shown", async () => {
  rolling();
  replies[`POST ${RO}/approve`] = { detail: "it waits for approval of stage 2, not 1" };
  statuses[`POST ${RO}/approve`] = 409;
  mount();
  await waitFor(async () => expect(await rolloutButton("Approve rollout")).toBeEnabled());
  await userEvent.click(await rolloutButton("Approve rollout"));
  expect(await (await rolloutCard()).findByRole("alert")).toHaveTextContent("it waits for approval of stage 2, not 1");
});

// The server's own words, which hold the reason and the day (ADR-122).
const ONE_PERSON =
  "you and the person who asked count as one person for now: maria set up ben on 2026-12-24. Another owner can approve this; you can from 2026-12-31 09:15 UTC";

test.each([
  ["run", "Approve run", `${RUN}/approve`, `${RUN}/reject`, () => {}, card],
  ["rollout", "Approve rollout", `${RO}/approve`, `${RO}/reject`, () => rolling(), rolloutCard],
  ["workflow run", "Approve step", `${WF_RUN}/approve`, `${WF_RUN}/reject`, () => workflow(), workflowCard],
  ["enforcement", "Approve enforcement", "/api/v1/managed/config-assignments/a-1/approval", "", () => enforcement(assignment()), enforcementCard],
])("a refused approval of a %s says why on its card, and Reject still works", async (_kind, approve, approval, rejection, arrange, find) => {
  arrange();
  replies[`POST ${approval}`] = { error: ONE_PERSON, code: "permission_denied" };
  statuses[`POST ${approval}`] = 403;
  mount();
  const name = { name: approve };
  await waitFor(async () => expect((await find()).getByRole("button", name)).toBeEnabled());
  await userEvent.click((await find()).getByRole("button", name));
  expect(await (await find()).findByRole("alert")).toHaveTextContent(ONE_PERSON);
  // Said once, and not as a role that is too low.
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(screen.queryByText(/permission/i)).toBeNull();
  if (!rejection) return;
  await waitFor(async () => expect((await find()).getByRole("button", { name: "Reject" })).toBeEnabled());
  await userEvent.click((await find()).getByRole("button", { name: "Reject" }));
  expect(posted).toContain(rejection);
  await waitFor(() => expect(screen.queryByText(ONE_PERSON)).toBeNull());
});

test("a refusal is said on the card it belongs to, not on another", async () => {
  const row = (id: string) => ({ id, task: "exec.run", state: "PendingApproval", createdAt: new Date().toISOString(), targets: {} });
  replies[LIST] = { items: [row("op-1"), row("op-2")] };
  replies["/api/v1/managed/operations/op-2"] = { ...held(exec), id: "op-2" };
  replies[`POST ${RUN}/approve`] = { error: ONE_PERSON };
  statuses[`POST ${RUN}/approve`] = 403;
  mount();
  await userEvent.click(await button("Approve run"));
  expect(await (await card()).findByRole("alert")).toHaveTextContent(ONE_PERSON);
  expect(within(screen.getByRole("region", { name: "Run op-2" })).queryByRole("alert")).toBeNull();
});

test("the page of a held run says why its approval was refused, once", async () => {
  replies[`POST ${RUN}/approve`] = { error: ONE_PERSON };
  statuses[`POST ${RUN}/approve`] = 403;
  vi.stubGlobal("EventSource", class { addEventListener() {} close() {} });
  mount("/runs/op-1");
  await userEvent.click(await screen.findByRole("button", { name: "Approve run" }));
  expect(await within(screen.getByRole("region", { name: "Approval" })).findByText(ONE_PERSON)).toBeInTheDocument();
  expect(screen.getAllByText(ONE_PERSON)).toHaveLength(1);
  expect(screen.getByRole("button", { name: "Reject" })).toBeEnabled();
});

const ownRun = (task = "exec.run") => ({ items: [{ id: "op-1", task, state: "PendingApproval", createdAt: new Date().toISOString(), createdBy: { userId: 1 }, targets: {} }] });

const prepared = (hosts: number) => {
  const names = Array.from({ length: hosts }, (_, i) => `web-${String(i + 1).padStart(2, "0")}`);
  const run = held(
    {
      name: "executor.prepare",
      timeoutSeconds: 300,
      input: {
        profile: "p-2",
        lists: [{ hosts: names, login: { user: "deploy", revision: 1 }, service: true, keep: [], add: [], drop: [], afterSha256: "aa" }],
      },
    },
    1,
  );
  run.status.targets = names.map((name) => ({ spec: { hostId: name, displayName: name }, state: "Pending" }));
  return run;
};

test("the only owner confirms a preparation by naming the host, with a code", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }, { role: "operator" }];
  replies[RUN] = prepared(1);
  replies[LIST] = ownRun("executor.prepare");
  mount();
  const shown = await card();
  const send = await shown.findByRole("button", { name: "Confirm and run" });
  await userEvent.type(shown.getByLabelText("Code from your authenticator app"), "123456");
  expect(send).toBeDisabled();
  await userEvent.type(shown.getByLabelText("Type web-01 to confirm"), "web-0");
  expect(send).toBeDisabled();
  await userEvent.type(shown.getByLabelText("Type web-01 to confirm"), "1");
  await userEvent.click(send);
  await waitFor(() => expect(codes).toEqual(["123456"]));
});

test("the only owner cannot confirm the preparation of 11 hosts", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }];
  replies[RUN] = prepared(11);
  replies[LIST] = ownRun("executor.prepare");
  mount();
  expect(await screen.findByText(/confirms at most 10 hosts at once/)).toBeInTheDocument();
  expect(screen.queryByLabelText("Code from your authenticator app")).toBeNull();
  expect(screen.getByRole("button", { name: "Approve run" })).toBeDisabled();
});

test("the only owner confirms their own run with a code", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }, { role: "operator" }];
  replies[RUN] = held(exec, 1);
  replies[LIST] = ownRun();
  mount();
  const shown = await card();
  const send = await shown.findByRole("button", { name: "Confirm and run" });
  expect(shown.getByText("Run · waiting for you")).toBeInTheDocument();
  expect(shown.queryByRole("button", { name: "Approve run" })).toBeNull();
  expect(shown.getByText("confirmed by the only owner")).toBeInTheDocument();
  expect(screen.queryByText("You can't approve your own requests.")).toBeNull();
  expect(send).toBeDisabled();

  replies[`POST ${RUN}/approve`] = { error: "wrong", code: "second_factor_invalid" };
  statuses[`POST ${RUN}/approve`] = 403;
  await userEvent.type(shown.getByLabelText("Code from your authenticator app"), "111111");
  await userEvent.click(send);
  expect(await shown.findByRole("alert")).toHaveTextContent("That code is wrong or was already used.");
  expect(shown.getByLabelText("Code from your authenticator app")).toHaveValue("");

  statuses[`POST ${RUN}/approve`] = 200;
  await userEvent.type(shown.getByLabelText("Code from your authenticator app"), "123456");
  await userEvent.click(send);
  await waitFor(() => expect(posted).toEqual([`${RUN}/approve`, `${RUN}/approve`]));
  expect(codes).toEqual(["111111", "123456"]);
});

test.each([
  ["rollout", "Approve rollout", "Confirm and run", `${RO}/approve`, () => rolling(), rolloutCard],
  ["workflow run", "Approve step", "Confirm and run", `${WF_RUN}/approve`, () => workflow(), workflowCard],
  ["enforcement", "Approve enforcement", "Confirm enforcement", "/api/v1/managed/config-assignments/a-1/approval", () => enforcement(assignment()), enforcementCard],
])("a %s is confirmed with a code too", async (_kind, approve, confirm, approval, arrange, find) => {
  arrange();
  replies["/api/v1/members"] = [{ role: "owner" }];
  replies[`POST ${approval}`] = { error: "needs a code", code: "fresh_code_required" };
  statuses[`POST ${approval}`] = 403;
  mount();
  await waitFor(async () => expect((await find()).getByRole("button", { name: approve })).toBeEnabled());
  await userEvent.click((await find()).getByRole("button", { name: approve }));
  await userEvent.type(await (await find()).findByLabelText("Code from your authenticator app"), "123456");
  await userEvent.click((await find()).getByRole("button", { name: confirm }));
  await waitFor(() => expect(codes).toEqual(["123456"]));
  expect(posted.filter((path) => path === approval)).toHaveLength(2);
});

test("the only owner can cancel their request instead", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }];
  replies[RUN] = held(exec, 1);
  replies[LIST] = ownRun();
  replies[`POST ${RUN}/cancel`] = held(exec, 1);
  mount();
  await userEvent.click(await button("Cancel the request"));
  expect(posted).toEqual([`${RUN}/cancel`]);
});

test("the only owner is asked for a code when the change of an account they set up is theirs to confirm", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }, { role: "operator" }];
  replies[`POST ${RUN}/approve`] = { error: "needs a code", code: "fresh_code_required" };
  statuses[`POST ${RUN}/approve`] = 403;
  mount();
  await userEvent.click(await button("Approve run"));
  const field = await (await card()).findByLabelText("Code from your authenticator app");
  expect((await card()).queryByRole("alert")).toBeNull();
  // Another refusal is said once, and the form stays.
  replies[`POST ${RUN}/approve`] = { error: "you cannot confirm this alone. You can from tomorrow", code: "permission_denied" };
  await userEvent.type(field, "123456");
  await userEvent.click(await button("Confirm and run"));
  expect(await screen.findAllByText(/You can from tomorrow/)).toHaveLength(1);
  await userEvent.click(await button("Reject"));
  expect(posted.at(-1)).toBe(`${RUN}/reject`);
});

test("the only owner without a second factor is sent to set one up", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }];
  replies[RUN] = held(exec, 1);
  replies[LIST] = ownRun();
  replies[`POST ${RUN}/approve`] = { error: "set one up", code: "fresh_code_needs_second_factor" };
  statuses[`POST ${RUN}/approve`] = 403;
  mount();
  const send = await button("Confirm and run");
  await userEvent.type((await card()).getByLabelText("Code from your authenticator app"), "123456");
  await userEvent.click(send);
  expect(await screen.findByRole("link", { name: "Set it up" })).toHaveAttribute("href", "/account/two-factor");
});

test("the history of a confirmed run says confirmed, and why", async () => {
  const run = held(exec, 1);
  Object.assign(run.status, { state: "Succeeded" });
  Object.assign(run.status.approval, { decision: "confirmed", decidedByUserId: 1, decidedAt: "2026-01-01T00:00:00Z", note: "confirmed by the only owner, who also asked for it" });
  replies[RUN] = run;
  vi.stubGlobal("EventSource", class { addEventListener() {} close() {} });
  mount("/runs/op-1");
  expect(await screen.findByText(/\(confirmed by the only owner, who also asked for it\)/)).toBeInTheDocument();
  expect(screen.queryByText(/approved by/)).toBeNull();
});

test("no warning when a second owner exists", async () => {
  replies["/api/v1/members"] = [{ role: "owner" }, { role: "owner" }];
  replies[RUN] = held(exec, 1);
  mount();
  expect(await screen.findByText("You started this, so another owner must decide it.")).toBeInTheDocument();
  expect(screen.queryByText(/has one owner/)).toBeNull();
});

test("the owner who started a held run copies its link for the other owner", async () => {
  const user = userEvent.setup();
  replies["/api/v1/members"] = [{ role: "owner" }, { role: "owner" }];
  replies[RUN] = held(exec, 1);
  mount();
  await user.click(await screen.findByRole("button", { name: "Copy the link" }));
  expect(await screen.findByText("Copied")).toBeInTheDocument();
  expect(await navigator.clipboard.readText()).toBe(`${window.location.origin}/runs/op-1`);
});

test("without a clipboard the link of a held run is there to select", async () => {
  const user = userEvent.setup();
  replies["/api/v1/members"] = [{ role: "owner" }, { role: "owner" }];
  replies[RUN] = held(exec, 1);
  mount();
  const button = await screen.findByRole("button", { name: "Copy the link" });
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValueOnce(new Error("denied"));
  await user.click(button);
  expect(await screen.findByText(`${window.location.origin}/runs/op-1`)).toBeInTheDocument();
});

// Every reason a host that is not ready can carry (internal/hostaccess,
// internal/controlmanager), except those that only say a check is running.
test.each([
  "AccessProfileDisabled",
  "AccessProfileRequired",
  "AccessProfileUnavailable",
  "AccessUnavailable",
  "AgentBindingUnavailable",
  "AgentDisconnected",
  "AgentClockWrong",
  "AgentGatewayDisabled",
  "AgentNotEnrolled",
  "AgentOnTwoMachines",
  "AuthenticationFailed",
  "ConnectionFailed",
  "ConnectionRefused",
  "ConnectionTimedOut",
  "ConnectorAtCapacity",
  "ConnectorUnavailable",
  "HostKeyChanged",
  "HostKeyNotTrusted",
  "HostKeyRejected",
  "HostKeyTrusting",
  "HostNameNotResolved",
  "ProbeOverdue",
  "TargetNotAllowed",
])("the bell has words for %s", (reason) => {
  expect(shortReason(reason)).toBeTruthy();
});

test("the bell lists a rollout someone else started, not your own", async () => {
  replies[LIST] = { items: [] };
  const createdAt = new Date().toISOString();
  replies[ROLLOUTS] = {
    items: [
      { id: "ro-1", createdAt, actor: { userId: 2 } },
      { id: "ro-2", createdAt, actor: { userId: 1 } },
    ],
  };
  mount("/hosts");
  const menu = await openBell("Needs you: 1 waiting");
  expect(menu.getAllByText("Rollout")).toHaveLength(1);
  expect(menu.getByRole("link", { name: "See all 1 approval" })).toBeInTheDocument();
});

test("the bell names a waiting workflow run", async () => {
  workflow();
  mount("/hosts");
  const menu = await openBell("Needs you: 1 waiting");
  expect(menu.getByText("Workflow restart-web")).toBeInTheDocument();
});

test("the bell names an assignment that waits to be enforced", async () => {
  enforcement(assignment());
  mount("/hosts");
  const menu = await openBell("Needs you: 1 waiting");
  expect(menu.getByText("Enforcement of web-motd")).toBeInTheDocument();
});

test("the bell says when a list was not read to the end", async () => {
  replies[LIST] = { items: [] };
  replies[WORKFLOWS] = { items: [], nextCursor: "more" };
  mount("/hosts");
  const menu = await openBell("Needs you: nothing waiting");
  expect(await menu.findByText(/Not everything was checked/)).toBeInTheDocument();
  expect(menu.queryByText("Nothing is waiting for you")).toBeNull();
});

test("hosts that failed to load are said in the bell, and Retry reads them again", async () => {
  replies[LIST] = { items: [] };
  delete replies[HOSTS];
  mount("/hosts");
  const menu = await openBell("Needs you: nothing waiting");
  expect(await menu.findByRole("alert")).toHaveTextContent("Couldn't load hosts");
  expect(menu.queryByText("Nothing is waiting for you")).toBeNull();
  replies[HOSTS] = { items: [host("web-09", "ConnectionRefused")] };
  await userEvent.click(menu.getByRole("button", { name: "Retry hosts" }));
  expect(await menu.findByText("web-09")).toBeInTheDocument();
  expect(menu.queryByRole("alert")).toBeNull();
});
