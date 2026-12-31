// The page of one host: how it is, what ran on it, what is meant for it, and
// what it said about itself (ADR-110 §2: the UI only shows what the server says).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const GIB = 1024 ** 3;
const now = () => new Date().toISOString();
const makeHost = (reason = "", more: Record<string, unknown> = {}, endpoint = "10.0.0.5") => ({
  metadata: { id: "h-1", name: "db-01", generation: 1, environmentId: 1, labels: { role: "db" }, createdAt: now(), updatedAt: now() },
  spec: endpoint ? { accessTarget: { endpoint } } : {},
  status: { phase: "Active", lastObservedAt: now(), conditions: [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified", ...more }] },
});
const facts = {
  collectedAt: now(),
  osPlatform: "linux",
  osName: "Ubuntu",
  osVersion: "24.04",
  architecture: "amd64",
  logicalCpus: 4,
  memory: { totalBytes: 8 * GIB, availableBytes: 4 * GIB },
  disks: [
    { mount: "/", totalBytes: 100 * GIB, availableBytes: 50 * GIB },
    { mount: "/var/lib/postgresql", totalBytes: 200 * GIB, availableBytes: 50 * GIB },
  ],
  interfaces: [
    { name: "lo", up: true, addresses: ["127.0.0.1/8"] },
    { name: "eth0", up: true, addresses: ["10.0.0.5/24", "fe80::1/64"] },
    { name: "eth1", up: false, addresses: ["10.9.9.9/24"] },
  ],
  custom: { rack: "b12" },
};
const run = (id: string, state: string, more: Record<string, unknown> = {}) => ({ id, task: "exec.run", state, createdAt: now(), title: "uptime", targets: { Succeeded: 1 }, ...more });

let role: string;
let host: Record<string, unknown>;
let runs: unknown[];
let agents: unknown[];
let agentServer: unknown;
let drift: { status: number; body: unknown };
let answer: { status: number; body: unknown };
let sent: { path: string; body: unknown }[];

class FakeEvents {
  static all: FakeEvents[] = [];
  listeners: Record<string, ((event: { data: string }) => void)[]> = {};
  onopen?: () => void;
  onerror?: () => void;
  readyState = 1;
  constructor(public url: string) {
    FakeEvents.all.push(this);
  }
  addEventListener(name: string, listener: (event: { data: string }) => void) {
    (this.listeners[name] ??= []).push(listener);
  }
  close() {
    this.readyState = 2;
  }
  say(name: string, data: unknown) {
    this.listeners[name]?.forEach((listener) => listener({ data: JSON.stringify(data) }));
  }
}

beforeEach(() => {
  role = "owner";
  host = makeHost();
  runs = [];
  agents = [];
  agentServer = { publicKeys: ["k"] };
  drift = { status: 200, body: { state: "unknown", assignments: [] } };
  answer = { status: 202, body: operation("Running") };
  sent = [];
  FakeEvents.all = [];
  vi.stubGlobal("EventSource", Object.assign(FakeEvents, { CLOSED: 2, OPEN: 1, CONNECTING: 0 }));
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (init?.method === "POST") {
      sent.push({ path, body: init.body ? JSON.parse(String(init.body)) : undefined });
      return json(answer.body, answer.status);
    }
    if (path === "/api/v1/managed/hosts/h-1/drift") return json(drift.body, drift.status);
    const replies: Record<string, unknown> = {
      "/api/v1/agents?limit=100": { items: agents },
      "/api/v1/agents/controller-key": agentServer,
      "/api/v1/me": { id: 1, username: "maria", role },
      "/api/v1/environments": [
        { id: 1, name: "production", protected: true },
        { id: 2, name: "lab", protected: false },
      ],
      "/api/v1/managed/hosts?limit=100": { items: [host] },
      "/api/v1/managed/hosts/h-1": host,
      "/api/v1/managed/operations?host=h-1&limit=5": { items: runs },
      "/api/v1/managed/operations?limit=50": { items: [] },
    };
    return path in replies ? json(replies[path]) : json({ error: "not found" }, 404);
  });
});
afterEach(() => vi.unstubAllGlobals());

const operation = (state: string) => ({ id: "r-1", resourceVersion: 1, createdAt: now(), status: { state, targets: [] } });
const mount = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts/h-1"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
const region = async (name: string) => within(await screen.findByRole("region", { name }));

test("a ready host says so, and runs are the main thing to do", async () => {
  mount();
  const says = await region("How it is");
  expect(says.getByRole("heading", { name: "db-01 is working" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Run a command" })).toHaveClass("btn-primary");
  const chips = within(screen.getByRole("list", { name: "Environment and labels" }));
  expect(chips.getByText("production")).toBeInTheDocument();
  expect(chips.getByText("role=db")).toBeInTheDocument();
});

test("a problem comes with why, what to do, and checking again as the main thing", async () => {
  host = makeHost("ConnectionRefused", { explanation: { summary: "The host refused the connection.", why: "Nothing listens on the port.", next: "Start SSH on the host.", command: "sudo systemctl enable --now ssh" } });
  answer = { status: 200, body: { ready: false, steps: [] } };
  mount();
  const says = await region("How it is");
  expect(says.getByRole("heading", { name: "Refused the connection" })).toBeInTheDocument();
  expect(says.getByText("sudo systemctl enable --now ssh")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Check now" })).toBeNull();
  expect(screen.getByRole("button", { name: "Run a command" })).not.toHaveClass("btn-primary");
  // Nothing to collect from a host that does not answer.
  expect(screen.queryByRole("button", { name: "Collect details" })).toBeNull();
  await userEvent.click(says.getByRole("button", { name: "Check again" }));
  expect(sent.map((s) => s.path)).toEqual(["/api/v1/managed/hosts/h-1/check"]);
});

test("what differs from a configuration is named, with a way to it", async () => {
  drift.body = {
    state: "drift",
    assignments: [
      { assignmentId: "a-1", assignmentName: "base", state: "drift", checkedAt: now(), driftedItems: ["ssh.service"] },
      { assignmentId: "a-2", assignmentName: "postgres", state: "compliant", checkedAt: now() },
      { assignmentId: "a-3", assignmentName: "users", state: "error", errorClass: "connection" },
    ],
  };
  mount();
  const says = await region("How it is");
  expect(await says.findByText("1 item differs")).toBeInTheDocument();
  expect(says.getByRole("link", { name: "See how it differs from base" })).toHaveAttribute("href", "/assignments/base");
  const list = await region("Configurations on this host");
  expect(list.getByText("Differs")).toBeInTheDocument();
  expect(list.getByText("Matches")).toBeInTheDocument();
  expect(list.getByText("Could not check")).toBeInTheDocument();
});

test("somebody who may not read configurations sees no empty box about them", async () => {
  role = "reader";
  drift = { status: 403, body: { error: "forbidden" } };
  mount();
  await region("Details");
  await waitFor(() => expect(screen.queryByRole("region", { name: "Configurations on this host" })).toBeNull());
});

test("the last runs lead to their pages, and say when the state is that of more hosts", async () => {
  runs = [run("r-9", "PartiallySucceeded", { targets: { Succeeded: 2, Failed: 1 } }), run("r-8", "Succeeded", { title: "df -h" })];
  mount();
  const last = await region("Last runs on this host");
  expect(await last.findByRole("link", { name: "uptime" })).toHaveAttribute("href", "/runs/r-9");
  expect(last.getByText("on 3 hosts")).toBeInTheDocument();
  expect(last.getAllByText(/^on /)).toHaveLength(1);
  expect(last.getByRole("link", { name: "All runs on db-01" })).toHaveAttribute("href", "/runs?host=h-1");
});

test("the details show every disk and address it reported, and what it did not", async () => {
  Object.assign(host, { facts });
  mount();
  const details = await region("Details");
  const value = (term: string) => details.getByText(term).nextElementSibling?.textContent;
  expect(value("Disk /")).toBe("50% of 100.0 GiB");
  expect(value("Disk /var/lib/postgresql")).toBe("75% of 200.0 GiB");
  expect(value("Address (eth0)")).toBe("10.0.0.5");
  expect(value("rack")).toBe("b12");
  expect(value("Kernel")).toBe("not reported");
  expect(details.queryByText(/lo\)|eth1/)).toBeNull();
});

test("collecting asks first, names the protected environment, and shows the answer when it is there", async () => {
  mount();
  const details = await region("Details");
  expect(details.getByText(/not known yet/)).toBeInTheDocument();
  await userEvent.click(details.getByRole("button", { name: "Collect details" }));
  const dialog = within(screen.getByRole("dialog", { name: "Collect the details of db-01" }));
  // It is the one thing that is put on an SSH host.
  expect(dialog.getByText(/copies it there first/)).toBeInTheDocument();
  expect(dialog.getByRole("button", { name: "Collect details" })).toBeDisabled();
  await userEvent.type(dialog.getByLabelText(/Type the protected environment/), "production");
  await userEvent.click(dialog.getByRole("button", { name: "Collect details" }));
  expect(sent).toEqual([
    { path: "/api/v1/managed/operations", body: { targets: { include: ["db-01"] }, task: { name: "system.facts" }, confirmEnvironment: ["production"] } },
  ]);
  expect(await dialog.findByText("Running")).toBeInTheDocument();

  Object.assign(host, { facts });
  const events = FakeEvents.all.find((e) => e.url.includes("/operations/r-1/events"))!;
  events.close();
  events.onerror?.();
  expect(await dialog.findByRole("alert")).toHaveTextContent("Live updates are paused");
  events.say("operation", operation("Succeeded"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await details.findByText("Ubuntu 24.04")).toBeInTheDocument();
});

test("a run that waits or fails says so instead of the details", async () => {
  answer.body = operation("PendingApproval");
  host = makeHost("", {}, "");
  mount();
  await userEvent.click((await region("Details")).getByRole("button", { name: "Collect details" }));
  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.queryByText(/copies it there first/)).toBeNull();
  await userEvent.type(dialog.getByLabelText(/Type the protected environment/), "production");
  await userEvent.click(dialog.getByRole("button", { name: "Collect details" }));
  expect(await dialog.findByText(/An owner has to say yes first/)).toBeInTheDocument();
  FakeEvents.all.find((e) => e.url.includes("/operations/r-1/events"))!.say("operation", operation("Failed"));
  expect(await dialog.findByRole("link", { name: "See what went wrong" })).toHaveAttribute("href", "/runs/r-1");
});

test("a reader sees who can collect them", async () => {
  role = "reader";
  mount();
  const button = (await region("Details")).getByRole("button", { name: "Collect details" });
  expect(button).toBeDisabled();
  expect(button).toHaveAttribute("title", "An operator or owner can collect them");
});

// ADR-134 §3: the owner sees who would go on, and types the name of the host.
test("an owner settles which machine a host is, by typing its name", async () => {
  Object.assign(host, makeHost("AgentOnTwoMachines"), { metadata: { id: "h-1", name: "db-01", generation: 1, revision: 4, environmentId: 2 } });
  agents = [{ id: "agent-a", hostname: "db-01", hostId: "h-1", sharedSince: now(), address: "198.51.100.1", otherAddress: "203.0.113.9", canSettle: true }];
  answer = { status: 200, body: host };
  mount();
  const says = await region("How it is");
  expect(await says.findByText("198.51.100.1")).toBeInTheDocument();
  expect(says.getByText("203.0.113.9")).toBeInTheDocument();
  const go = says.getByRole("button", { name: "Let it go on" });
  expect(go).toBeDisabled();
  await userEvent.type(says.getByLabelText(/Type db-01/), "db-01");
  await userEvent.click(go);
  expect(sent).toEqual([{ path: "/api/v1/managed/hosts/h-1/trust-agent", body: { expectedRevision: 4, agentId: "agent-a", expectedAddress: "198.51.100.1" } }]);
});

test("while both machines report, neither is offered", async () => {
  Object.assign(host, makeHost("AgentOnTwoMachines"), { metadata: { id: "h-1", name: "db-01", generation: 1, revision: 4, environmentId: 2 } });
  agents = [{ id: "agent-a", hostname: "db-01", hostId: "h-1", sharedSince: now(), address: "198.51.100.1", otherAddress: "203.0.113.9" }];
  mount();
  const says = await region("How it is");
  expect(await says.findByText(/Two addresses still report/)).toBeInTheDocument();
  expect(says.queryByRole("button", { name: "Let it go on" })).not.toBeInTheDocument();
});

test("a refusal to settle says which addresses are still there, and others are told who can", async () => {
  Object.assign(host, makeHost("AgentOnTwoMachines"), { metadata: { id: "h-1", name: "db-01", generation: 1, revision: 4, environmentId: 2 } });
  agents = [{ id: "agent-a", hostname: "db-01", hostId: "h-1", sharedSince: now(), address: "198.51.100.1", otherAddress: "203.0.113.9", canSettle: true }];
  answer = { status: 409, body: { error: "renewals still came from both", code: "agent_on_two_machines" } };
  mount();
  const says = await region("How it is");
  await userEvent.type(await says.findByLabelText(/Type db-01/), "db-01");
  await userEvent.click(says.getByRole("button", { name: "Let it go on" }));
  expect(await says.findByRole("alert")).toHaveTextContent("renewals still came from both");
});

test("somebody who is not an owner is told who settles it", async () => {
  role = "operator";
  host = makeHost("AgentOnTwoMachines");
  mount();
  const says = await region("How it is");
  expect(says.getByText("An owner says which machine is this host.")).toBeInTheDocument();
  expect(says.queryByRole("button", { name: "Let it go on" })).toBeNull();
});

const agentHost = () => ({ ...makeHost("", {}, ""), status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "AgentConnected" }] } });

test("an agent that is behind says so, with the command that updates it", async () => {
  host = agentHost();
  agents = [
    { id: "gone", hostname: "db-01", hostId: "h-1", agentVersion: "v0.1.0", revokedAt: now() },
    { id: "a-1", hostname: "db-01", hostId: "h-1", agentVersion: "v0.14.0", availableVersion: "0.15.0" },
  ];
  mount();
  const details = await region("Details");
  expect(await details.findByText("0.15.0 is available")).toBeInTheDocument();
  expect(details.getByText("0.14.0")).toBeInTheDocument();
  expect(details.getByText(/^\(d=\$\(mktemp -d\) && trap 'rm -rf "\$d"' EXIT INT && cd "\$d" && curl .*releases\/download\/v0\.15\.0\/install\.sh && sudo bash install\.sh\)$/)).toBeInTheDocument();
  expect(details.queryByText("0.1.0")).toBeNull();
});

test("a server that hands out its installer updates the agent with it", async () => {
  host = agentHost();
  agents = [{ id: "a-1", hostname: "db-01", hostId: "h-1", agentVersion: "v0.14.0", availableVersion: "0.15.0" }];
  agentServer = { publicKeys: ["k"], installUrl: "https://ops.example.com/install/agent.sh", installSha256: "a".repeat(64) };
  mount();
  const details = await region("Details");
  expect(await details.findByText("curl -fsS https://ops.example.com/install/agent.sh | sudo bash")).toBeInTheDocument();
  expect(details.queryByText(/github\.com/)).toBeNull();
});

test("a current agent has its version and nothing to do", async () => {
  host = agentHost();
  agents = [{ id: "a-1", hostname: "db-01", hostId: "h-1", agentVersion: "v0.15.0" }];
  mount();
  const details = await region("Details");
  expect(await details.findByText("0.15.0")).toBeInTheDocument();
  expect(details.queryByText(/is available/)).toBeNull();
  expect(details.queryByText(/install\.sh/)).toBeNull();
});
