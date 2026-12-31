// What a person who opens the app for the first time has to understand, found in
// the walk through every page of 2026-12-25.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { cronWords } from "../schedules";
import { until } from "../status";

const HOSTS = "/api/v1/managed/hosts?limit=100";
const KEYS = "/api/v1/managed/access-profiles?limit=100";
const host = (id: string, name: string, environmentId: number) => ({
  metadata: { id, name, environmentId, labels: { role: "web" }, generation: 1, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
});
const target = (id: string, name: string, state = "Succeeded") => ({ spec: { hostId: id, displayName: name }, state });

let replies: Record<string, unknown>;
let posts: { path: string; body: unknown }[];

beforeEach(() => {
  posts = [];
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/members": [
      { id: 1, username: "maria", role: "owner", createdAt: new Date().toISOString() },
      { id: 2, username: "olena", role: "operator", createdAt: new Date().toISOString() },
    ],
    "/api/v1/environments": [
      { id: 1, name: "staging", protected: false },
      { id: 2, name: "production", protected: true },
    ],
    "/api/v1/managed/operations?limit=50": { items: [] },
    [HOSTS]: { items: [host("h1", "web-01", 2), host("h2", "stg-web-01", 1)] },
    [KEYS]: { items: [{ id: "k1", name: "deploy-key" }] },
    "/api/v1/managed/access-profiles/k1": { id: "k1", name: "deploy-key", spec: { connectorKind: "ssh", username: "deploy", authenticationMethod: "private-key" } },
  };
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") posts.push({ path, body: init.body ? JSON.parse(String(init.body)) : undefined });
    const reply = init?.method === "POST" ? replies[`POST ${path}`] : replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

const mount = (path: string) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );

async function addHost() {
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: "Add host" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Add a host" }));
  await userEvent.type(await dialog.findByLabelText(/^Name/), "web-02");
  await userEvent.type(dialog.getByLabelText(/^Address/), "10.0.1.2");
  return dialog;
}

test("a host is added with a key that exists, and the form says who it signs in as", async () => {
  const dialog = await addHost();
  expect(dialog.getByLabelText("Key")).toHaveValue("k1");
  expect(await dialog.findByText("deploy")).toBeInTheDocument();
  expect(dialog.getByText(/machinarchy hosts add web-02/)).toHaveTextContent("--access deploy-key");
});

test("a new key can be made although there is one, what was typed stays, and the new key is picked", async () => {
  const made = { id: "k2", name: "ops-key", publicKey: "ssh-ed25519 AAAA machinarchy-1", fingerprint: "SHA256:abc" };
  replies["POST /api/v1/managed/access-profiles"] = made;
  const dialog = await addHost();
  await userEvent.click(dialog.getByRole("button", { name: "New key" }));
  await userEvent.type(dialog.getByLabelText(/^User name/), "ops");
  expect(dialog.getByLabelText(/^Key name/)).toHaveValue("ops-key");
  await userEvent.click(dialog.getByRole("button", { name: "Create key" }));
  expect(await dialog.findByText(/authorized_keys/)).toBeInTheDocument();
  replies[KEYS] = { items: [{ id: "k1", name: "deploy-key" }, { id: "k2", name: "ops-key" }] };
  replies["/api/v1/managed/access-profiles/k2"] = made;
  await userEvent.click(dialog.getByRole("button", { name: "Continue to add the host" }));
  await waitFor(() => expect(dialog.getByLabelText("Key")).toHaveValue("k2"));
  expect(dialog.getByLabelText(/^Name/)).toHaveValue("web-02");
  expect(posts.map((p) => p.path)).toEqual(["/api/v1/managed/access-profiles"]);
});

test("a key of your own goes in through the terminal, never the browser, and is picked when it is there", async () => {
  const dialog = await addHost();
  await userEvent.click(dialog.getByRole("button", { name: "New key" }));
  await userEvent.click(dialog.getByRole("radio", { name: /Use a key you already have/ }));
  await userEvent.type(dialog.getByLabelText(/^User name/), "ops");
  expect(dialog.getByText("machinarchy access add ops-key --how ssh-key --user ops --key-file ~/.ssh/id_ed25519")).toBeInTheDocument();
  expect(dialog.queryByRole("button", { name: "Create key" })).toBeNull();
  expect(document.querySelector("input[type=file], textarea")).toBeNull();
  replies[KEYS] = { items: [{ id: "k1", name: "deploy-key" }, { id: "k2", name: "ops-key" }] };
  await waitFor(() => expect(dialog.getByLabelText("Key")).toHaveValue("k2"), { timeout: 4_500 });
  expect(posts).toEqual([]);
});

test("the guide tells an owner to add a second one on the first day, and why", async () => {
  mount("/start");
  const guide = within(await screen.findByRole("region", { name: "Start here" }));
  const step = (await guide.findByText("Invite someone who can say yes")).closest("li")!;
  expect(step).toHaveTextContent(/Do it today.*first day/);
  expect(screen.getByRole("list", { name: "How it works" })).toHaveTextContent(/You ask.*You see it first.*Someone says yes.*It runs/);
});

test("after the first day the guide says how long a new owner waits", async () => {
  replies["/api/v1/members"] = [{ id: 1, username: "maria", role: "owner", createdAt: "2026-01-01T00:00:00Z" }];
  mount("/start");
  expect(await screen.findByText(/can approve your changes in 7 days/)).toBeInTheDocument();
});

test("with a second owner the step is done, and an operator does not see it", async () => {
  replies["/api/v1/members"] = [
    { id: 1, username: "maria", role: "owner" },
    { id: 2, username: "olena", role: "owner" },
  ];
  const page = mount("/start");
  expect((await screen.findByText("Invite someone who can say yes")).closest("li")).toHaveTextContent("Done");
  page.unmount();
  replies["/api/v1/me"] = { id: 3, username: "omar", role: "operator" };
  mount("/start");
  await screen.findByRole("region", { name: "Start here" });
  expect(screen.queryByText("Invite someone who can say yes")).toBeNull();
});

test("a list of every environment says where each host is; one environment does not repeat it", async () => {
  mount("/hosts");
  const row = (await screen.findByRole("link", { name: "web-01" })).closest("tr")!;
  expect(row).toHaveTextContent("production (protected) · role=web");
  await userEvent.click(screen.getByRole("button", { name: /All environments/ }));
  await userEvent.click(screen.getByRole("button", { name: /^staging/ }));
  replies["/api/v1/managed/hosts?limit=100&environment=1"] = replies[HOSTS];
  await waitFor(() => expect(screen.queryByText(/production \(protected\) · /)).toBeNull());
});

test("one box picks every host that is shown", async () => {
  mount("/hosts");
  const all = await screen.findByRole("checkbox", { name: "Select all 2" });
  await userEvent.click(all);
  expect(screen.getByRole("button", { name: "Run on 2 hosts" })).toBeInTheDocument();
  await userEvent.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  expect(all).toBePartiallyChecked();
  await userEvent.click(all);
  await userEvent.click(all);
  expect(screen.queryByRole("button", { name: /^Run on/ })).toBeNull();
});

const run = (more: object) => ({
  id: "op-1",
  createdAt: new Date().toISOString(),
  createdBy: { userId: 2 },
  spec: { task: { name: "exec.run", input: { argv: ["systemctl", "restart", "nginx"] }, timeoutSeconds: 60 } },
  status: { state: "Succeeded", targets: [target("h1", "web-01")] },
  ...more,
});

test("a finished run says who asked, who said yes and where", async () => {
  replies["/api/v1/managed/operations/op-1"] = run({
    status: { state: "Succeeded", approval: { expiresAt: "", decision: "approved", decidedByUserId: 1, decidedAt: new Date().toISOString() }, targets: [target("h1", "web-01")] },
  });
  mount("/runs/op-1");
  const line = (await screen.findByText("olena")).closest("p")!;
  await waitFor(() => expect(line).toHaveTextContent(/Asked by olena · approved by you .*1 host in production/));
});

test("an approval names the protected environment and how long is left", async () => {
  replies["/api/v1/managed/operations?limit=100&state=PendingApproval"] = {
    items: [{ id: "op-1", task: "exec.run", state: "PendingApproval", createdAt: "", createdBy: { userId: 2 }, targets: { Pending: 1 } }],
  };
  replies["/api/v1/managed/operations/op-1"] = run({
    status: { state: "PendingApproval", approval: { expiresAt: new Date(Date.now() + 40 * 60_000).toISOString() }, targets: [target("h1", "web-01", "Pending")] },
  });
  mount("/approvals");
  const card = within(await screen.findByRole("region", { name: "Run op-1" }));
  await waitFor(() => expect(card.getByText(/^1 host/)).toHaveTextContent("1 host in production (protected)"));
  expect(card.getByText("Cancelled in 40 min if nobody decides.")).toBeInTheDocument();
});

test("the server's own work has the server's name, not another member's", async () => {
  replies["/api/v1/managed/operations?limit=50"] = {
    items: [{ id: "op-1", task: "config.observe", state: "Succeeded", createdAt: "", createdBy: {}, targets: { Succeeded: 1 } }],
  };
  mount("/runs");
  expect(within(await screen.findByRole("table", { name: "Runs" })).getByText("Machinarchy")).toBeInTheDocument();
});

test("a plan never hides the hosts it could not look at", async () => {
  replies["/api/v1/managed/config-assignments?limit=100"] = { items: [{ id: "a1", name: "web-nginx" }] };
  replies["/api/v1/managed/config-plans/p1"] = {
    id: "p1",
    assignmentId: "a1",
    state: "complete",
    configurationId: "c1",
    revision: 1,
    hash: "sha256:x",
    hosts: [{ hostId: "h1", name: "web-01", state: "failed", errorClass: "privileged_executor_missing", items: [] }],
  };
  mount("/plans/p1");
  expect(await screen.findByRole("heading", { name: "Plan for web-nginx" })).toBeInTheDocument();
  expect(screen.getByRole("region", { name: "Not checked" })).toHaveTextContent("1 of 1 host could not be checked. The host has no root service.");
  expect(screen.queryByText(/machinarchy assignments apply/)).toBeNull();
});

test("a template has a Run button that opens the window on it", async () => {
  replies["/api/v1/managed/run-templates?limit=100"] = {
    items: [
      { id: "t1", name: "restart", latestRevision: 1 },
      { id: "t2", name: "disk-space", latestRevision: 1 },
    ],
  };
  mount("/templates");
  await userEvent.click(await screen.findByRole("button", { name: "Run disk-space" }));
  const drawer = within(await screen.findByRole("dialog", { name: "Run on hosts" }));
  expect(await drawer.findByText("disk-space")).toBeInTheDocument();
  expect(drawer.getByText("template, revision 1")).toBeInTheDocument();
});

test("a policy says its rules in words", async () => {
  replies["/api/v1/managed/config-policies?limit=100"] = { items: [{ id: "c1", name: "limits", latestRevision: 1 }] };
  replies["/api/v1/managed/config-policies/c1/revisions/1"] = {
    policyId: "c1",
    number: 1,
    mode: "report",
    document: { rules: [{ id: "a", check: "forbidden_path", paths: ["/etc/ssh"] }, { id: "b", check: "max_targets", limit: 20 }, { id: "c", check: "later_check" }] },
  };
  mount("/policies");
  const rules = await screen.findByRole("list", { name: "Rules in words" });
  expect(rules).toHaveTextContent("No file or directory at or below /etc/ssh.");
  expect(rules).toHaveTextContent("An assignment reaches 20 hosts at most.");
  expect(rules).toHaveTextContent("later_check");
});

test.each([
  ["0 6 * * *", "Every day at 06:00"],
  ["30 22 * * 1-5", "Monday to Friday at 22:30"],
  ["5 4 * * 0", "Every Sunday at 04:05"],
  ["0 3 1 * *", "Day 1 of every month at 03:00"],
  ["*/15 * * * *", "Every 15 minutes"],
  ["7 * * * *", "Every hour at minute 7"],
  // Said wrongly is worse than not said: these keep their own notation.
  ["*/25 * * * *", ""],
  ["0 3 1 * 1", ""],
  ["0 */6 * * *", ""],
  ["0 3 * 1 *", ""],
  ["nonsense", ""],
])("the timetable %j reads as %j", (cron, words) => expect(cronWords(cron)).toBe(words));

test.each([
  [30, "in 1 min"],
  [10, "in less than a minute"],
  [40 * 60, "in 40 min"],
  [18 * 3600, "in 18 h"],
  [5 * 86400, "in 5 days"],
  [-120, ""],
])("%i s from now is %j", (seconds, words) => {
  const now = Date.parse("2026-12-25T12:00:00Z");
  expect(until(new Date(now + seconds * 1000).toISOString(), now)).toBe(words);
});

test("the page of words names every page once, links to it, and is in the account menu and the guide", async () => {
  mount("/start");
  await userEvent.click(await screen.findByRole("link", { name: "What do the words here mean?" }));
  expect(await screen.findByRole("heading", { name: "The words used here" })).toBeInTheDocument();
  for (const word of ["Host", "Run", "Approval", "Template", "Group", "Schedule", "Workflow", "Configuration", "Assignment", "Plan", "Rollout", "Policy", "Compliance"]) {
    expect(screen.getAllByRole("link", { name: word })).toHaveLength(1);
  }
  await userEvent.click(screen.getByRole("button", { name: "Your account" }));
  expect(screen.getByRole("link", { name: "The words used here" })).toHaveAttribute("href", "/words");
});

test("somebody at a new server's sign-in finds out which account is the first", async () => {
  delete replies["/api/v1/me"];
  vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ error: "sign in" }), { status: 401 }));
  mount("/");
  await userEvent.click(await screen.findByText("Is this a new server?"));
  expect(screen.getByText(/The first account is/)).toHaveTextContent("admin");
});
