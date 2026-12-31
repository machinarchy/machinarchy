// The way from signing in to a first command on a host, and the mistakes the
// UI review of 2026-12-22 found on it.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { splitCommand } from "../run/command";

const FINGERPRINT = `SHA256:${"a".repeat(35)}m4kX2fQa`;
const HOSTS = "/api/v1/managed/hosts?limit=100";

const host = (id: string, name: string, reason = "", more: { env?: number; message?: string; trust?: string[] } = {}) => ({
  metadata: { id, name, environmentId: more.env ?? 1, generation: 1, createdAt: "", updatedAt: "" },
  spec: { accessTarget: { endpoint: "10.0.1.1:22", trust: more.trust } },
  status: {
    phase: "Active",
    conditions: [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified", message: more.message }],
    observedHostKeys: [{ algorithm: "ssh-ed25519", fingerprint: FINGERPRINT }],
  },
});

let replies: Record<string, unknown>;
let posts: { path: string; body: Record<string, unknown> }[];

beforeEach(() => {
  posts = [];
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [
      { id: 1, name: "default", protected: false },
      { id: 2, name: "production", protected: true },
    ],
    "/api/v1/managed/operations?limit=50": { items: [] },
    [HOSTS]: { items: [host("1", "web-01")] },
  };
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST" && !path.endsWith("/preview")) posts.push({ path, body: init.body ? JSON.parse(String(init.body)) : {} });
    const reply = replies[`${init?.method ?? "GET"} ${path}`] ?? (init?.method === "POST" ? undefined : replies[path]);
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path = "/hosts") {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
const drawer = async () => within(await screen.findByRole("dialog", { name: "Run on hosts" }));
async function pick(name: string) {
  await userEvent.click(await screen.findByRole("checkbox", { name: `Select ${name}` }));
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  return drawer();
}

test.each([
  ["df -h /var", ["df", "-h", "/var"], false],
  ["  uptime ", ["uptime"], false],
  [`echo "a b" 'c d' e\\ f ""`, ["echo", "a b", "c d", "e f", ""], false],
  [`grep "a|b" /etc/hosts`, ["grep", "a|b", "/etc/hosts"], false],
  [`echo "a`, ["echo", "a"], true],
  ["", [], false],
])("a typed command %j becomes its arguments", (text, words, open) => {
  expect(splitCommand(text)).toEqual({ words, open });
});

test("a whole command typed in the box is sent as a program and its arguments", async () => {
  mount();
  const panel = await pick("web-01");
  await userEvent.type(await panel.findByLabelText("Command or template"), "df -h /var");
  await userEvent.click(panel.getByRole("button", { name: "Run on 1 host" }));
  expect(posts[0].body).toMatchObject({ task: { input: { argv: ["df", "-h", "/var"] } } });
});

test("a pipe is said to be plain text, and an open quote cannot be sent", async () => {
  mount();
  const panel = await pick("web-01");
  const box = await panel.findByLabelText("Command or template");
  await userEvent.type(box, "ps aux | grep nginx");
  expect(panel.getByText(/No shell runs here/)).toBeInTheDocument();
  await userEvent.clear(box);
  await userEvent.type(box, 'echo "a');
  expect(panel.getByRole("button", { name: "Run on 1 host" })).toBeDisabled();
  expect(panel.getByText(/quote is still open/)).toBeInTheDocument();
});

test("a safe command is one click away", async () => {
  mount();
  const panel = await pick("web-01");
  await userEvent.click(await panel.findByRole("option", { name: /^df -h/ }));
  expect(panel.getByRole("group", { name: "Exactly what will run" })).toHaveTextContent("Runsdf-hon 1 host");
  await userEvent.click(panel.getByRole("button", { name: "Run on 1 host" }));
  expect(posts[0].body).toMatchObject({ task: { input: { argv: ["df", "-h"] } } });
});

test("the guide's check is ready to run uptime, also when there are templates", async () => {
  replies["/api/v1/managed/run-templates?limit=100"] = { items: [{ id: "t1", name: "restart", latestRevision: 1 }] };
  mount("/start");
  const start = await screen.findByRole("button", { name: "Run uptime" });
  await vi.waitFor(() => expect(start).toBeEnabled());
  await userEvent.click(start);
  const panel = await drawer();
  expect(panel.getByLabelText("Command or template")).toHaveValue("uptime");
  expect(panel.getByRole("button", { name: "Run on 1 host" })).toBeEnabled();
});

test("Run again repeats the same command, not the first template", async () => {
  replies["/api/v1/managed/run-templates?limit=100"] = { items: [{ id: "t1", name: "restart", latestRevision: 1 }] };
  replies["/api/v1/managed/operations/op-1"] = {
    id: "op-1",
    spec: { task: { name: "exec.run", input: { argv: ["df", "-h", "a b"], detach: true }, timeoutSeconds: 90 }, concurrency: 1 },
    status: { state: "Succeeded", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Succeeded" }] },
  };
  mount("/runs/op-1");
  await userEvent.click(await screen.findByRole("button", { name: "Run again" }));
  const panel = await drawer();
  await userEvent.click(await panel.findByRole("button", { name: "Run on 1 host" }));
  expect(posts[0].body).toMatchObject({
    hostIds: ["1"],
    task: { name: "exec.run", input: { argv: ["df", "-h", "a b"], detach: true }, timeoutSeconds: 90 },
  });
});

test("a run that is not a program has no Run again", async () => {
  replies["/api/v1/managed/operations/op-1"] = {
    id: "op-1",
    spec: { task: { name: "system.facts", input: {}, timeoutSeconds: 60 } },
    status: { state: "Succeeded", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Succeeded" }] },
  };
  mount("/runs/op-1");
  await screen.findByRole("region", { name: "web-01" });
  expect(screen.queryByRole("button", { name: "Run again" })).toBeNull();
});

test("a protected environment is named before the run is sent", async () => {
  replies[HOSTS] = { items: [host("1", "db-01", "", { env: 2 })] };
  mount();
  const panel = await pick("db-01");
  await userEvent.type(await panel.findByLabelText("Command or template"), "uptime");
  const run = panel.getByRole("button", { name: "Run on 1 host" });
  expect(run).toBeDisabled();
  await userEvent.type(panel.getByLabelText(/Type the protected environment's name/), "production");
  await userEvent.click(run);
  expect(posts[0].body).toMatchObject({ confirmEnvironment: ["production"] });
});

const pending = `an owner must approve the host keys: machinarchy hosts trust web-01 (${FINGERPRINT})`;

test.each(["/hosts", "/hosts/1"])("%s never shows the end of a fingerprint that a person must read on the machine", async (path) => {
  const waiting = host("1", "web-01", "HostKeyPendingApproval", { message: pending });
  replies[HOSTS] = { items: [waiting] };
  replies["/api/v1/managed/hosts/1"] = waiting;
  mount(path);
  await screen.findByRole("button", { name: "Check the key" });
  expect(document.body.textContent).not.toContain("m4kX2fQa");
});

test("the connection test does not give the fingerprint away either", async () => {
  const added = host("1", "web-01", "HostKeyPendingApproval", { message: pending });
  replies["/api/v1/managed/access-profiles?limit=100"] = { items: [{ id: "p1", name: "deploy-key" }] };
  replies["POST /api/v1/managed/hosts"] = added;
  replies["POST /api/v1/managed/hosts/1/check"] = { hostId: "1", ready: false, reachable: true, reason: "HostKeyPendingApproval", message: pending };
  mount();
  await userEvent.click(await screen.findByRole("button", { name: "Add host" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Add a host" }));
  await userEvent.type(await dialog.findByLabelText(/^Name/), "web-01");
  await userEvent.type(dialog.getByLabelText(/^Address/), "10.0.1.1");
  await userEvent.click(dialog.getByRole("button", { name: "Add and test connection" }));
  expect(await dialog.findByText("Its host key needs your check")).toBeInTheDocument();
  expect(document.body.textContent).not.toContain("m4kX2fQa");
});

test("every count of hosts that need you agrees, and each says why", async () => {
  const refused = host("3", "db-01", "ConnectionRefused");
  Object.assign(refused.status.conditions[0], { explanation: { summary: "The connection was refused.", why: "Nothing listens there.", next: "Check the port." } });
  replies[HOSTS] = { items: [host("1", "web-01"), host("2", "web-02", "HostKeyPendingApproval"), refused] };
  mount();
  const panel = within(await screen.findByRole("region", { name: "Needs you" }));
  expect(panel.getByText("2")).toBeInTheDocument();
  expect(panel.getByText(/The connection was refused/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Needs you 2" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Needs you: 2 waiting" })).toBeInTheDocument();
  const sidebar = within(screen.getByRole("navigation", { name: "Main" }));
  expect(sidebar.getByRole("link", { name: "2 need you" })).toBeInTheDocument();
});

test("your own request does not count as waiting for you", async () => {
  replies["/api/v1/managed/operations?limit=100&state=PendingApproval"] = {
    items: [
      { id: "op-1", task: "exec.run", state: "PendingApproval", createdAt: "", createdBy: { userId: 1 }, targets: {} },
      { id: "op-2", task: "exec.run", state: "PendingApproval", createdAt: "", createdBy: { userId: 2 }, targets: {} },
    ],
  };
  mount();
  expect(await screen.findByRole("button", { name: "Needs you: 1 waiting" })).toBeInTheDocument();
});
