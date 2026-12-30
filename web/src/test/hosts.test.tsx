import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { endpoint, parseLabels } from "../pages/AddHost";

const HOSTS = "/api/v1/managed/hosts?limit=100";
const PUBLIC_KEY = "ssh-ed25519 AAAAC3Nza machinarchy-sec1";
const PROFILES = "/api/v1/managed/access-profiles?limit=100";

// serve is a server with no hosts until one is posted. It keeps every write.
function serve({
  role = "owner",
  profiles = [{ id: "p1", name: "deploy-key" }],
  check = { ready: true, reachable: true, reason: "SSHVerified" } as Record<string, unknown> | number,
  create = 201,
  keyError = "",
  existing = true,
  agentUrl = "",
} = {}) {
  const writes: { path: string; body?: unknown }[] = [];
  const hosts: unknown[] = existing
    ? [{ metadata: { id: "h0", name: "old-01", createdAt: "", updatedAt: "" }, spec: {}, status: { phase: "Ready" } }]
    : [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (init?.method === "POST") {
      writes.push({ path, body: init.body ? JSON.parse(String(init.body)) : undefined });
      if (path.endsWith("/check")) {
        return typeof check === "number" ? json({ error: "a check is already running" }, check) : json(check);
      }
      if (path === "/api/v1/managed/access-profiles") {
        if (keyError) return json({ error: keyError }, 422);
        profiles = [...profiles, { id: "p9", name: "deploy-key" }];
        return json({ id: "p9", name: "deploy-key", publicKey: PUBLIC_KEY, fingerprint: "SHA256:abc" }, 201);
      }
      if (create !== 201) return json({ error: "a resource with this name already exists" }, create);
      const host = {
        metadata: { id: "h1", name: "web-01", createdAt: "", updatedAt: "" },
        spec: {},
        status: { phase: "Pending" },
      };
      hosts.push(host);
      return json(host, 201);
    }
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role },
      "/api/v1/environments": [],
      "/api/v1/managed/operations?limit=50": { items: [] },
      [HOSTS]: { items: hosts },
      [PROFILES]: { items: profiles },
      "/api/v1/agents/controller-key": { publicKey: "k", publicKeys: ["k"], agentUrl: agentUrl || undefined },
    };
    return path in replies ? json(replies[path]) : json({}, 404);
  });
  return writes;
}

function mount(path = "/hosts") {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function openForm() {
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: "Add host" }));
  return { user, dialog: within(screen.getByRole("dialog", { name: "Add a host" })) };
}

afterEach(() => vi.unstubAllGlobals());

test("an address gets the SSH port only when it names none", () => {
  expect(endpoint(" 10.0.1.1 ")).toBe("10.0.1.1:22");
  expect(endpoint("web.example.com:2222")).toBe("web.example.com:2222");
  expect(endpoint("fd00::1")).toBe("[fd00::1]:22");
  expect(endpoint("[fd00::1]")).toBe("[fd00::1]:22");
  expect(endpoint("[fd00::1]:2200")).toBe("[fd00::1]:2200");
  expect(parseLabels("role=web, env=production")).toEqual({ role: "web", env: "production" });
  expect(parseLabels("web")).toBeNull();
});

test("a new server opens on the guide, and skipping it leaves the empty list", async () => {
  serve({ existing: false });
  const user = userEvent.setup();
  mount();
  expect(await screen.findByRole("heading", { name: "Welcome to Machinarchy" })).toBeInTheDocument();
  expect(screen.getByText("0 of 3 done")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Run uptime" })).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "Skip the guide" }));
  expect(await screen.findByRole("heading", { name: "No hosts yet" })).toBeInTheDocument();
  await user.click(screen.getByRole("link", { name: "Show the setup guide" }));
  expect(await screen.findByRole("heading", { name: "Welcome to Machinarchy" })).toBeInTheDocument();
});

test("an owner adds a host and sees in words that it is ready", async () => {
  const writes = serve();
  const { user, dialog } = await openForm();
  await user.type(await dialog.findByLabelText(/^Name/), "web-01");
  await user.type(dialog.getByLabelText(/^Address/), "10.0.1.1");
  await user.type(dialog.getByLabelText(/^Labels/), "role=web");
  expect(dialog.getByText(/machinarchy hosts add/)).toHaveTextContent(
    "machinarchy hosts add web-01 10.0.1.1 --access deploy-key --tag role=web",
  );
  await user.click(dialog.getByRole("button", { name: "Add and test connection" }));
  expect(await dialog.findByText("Signed in. The host is ready.")).toBeInTheDocument();
  expect(writes).toEqual([
    {
      path: "/api/v1/managed/hosts",
      body: { name: "web-01", labels: { role: "web" }, spec: { accessProfileId: "p1", accessTarget: { endpoint: "10.0.1.1:22" } } },
    },
    { path: "/api/v1/managed/hosts/h1/check", body: undefined },
  ]);
});

async function add() {
  const { user, dialog } = await openForm();
  await user.type(await dialog.findByLabelText(/^Name/), "web-01");
  await user.type(dialog.getByLabelText(/^Address/), "10.0.1.1");
  await user.click(dialog.getByRole("button", { name: "Add and test connection" }));
  return { user, dialog };
}

test("an unapproved host key is not ready and names the command that approves it", async () => {
  serve({ check: { ready: false, reachable: true, reason: "HostKeyPendingApproval" } });
  const { dialog } = await add();
  expect(await dialog.findByText("Its host key needs your check")).toBeInTheDocument();
  expect(dialog.getByText("machinarchy hosts trust web-01")).toBeInTheDocument();
});

test("a changed host key is danger and offers no approval", async () => {
  serve({ check: { ready: false, reachable: true, reason: "HostKeyChanged" } });
  const { dialog } = await add();
  expect(await dialog.findByText("The host key was not accepted")).toBeInTheDocument();
  expect(dialog.queryByText(/hosts trust/)).toBeNull();
});

test("a test that fails can be run again without adding twice", async () => {
  const writes = serve({ check: 409 });
  const { user, dialog } = await add();
  expect(await dialog.findByRole("alert")).toHaveTextContent("a check is already running");
  await user.click(dialog.getByRole("button", { name: "Test again" }));
  await dialog.findByRole("alert");
  expect(writes.map((w) => w.path)).toEqual([
    "/api/v1/managed/hosts",
    "/api/v1/managed/hosts/h1/check",
    "/api/v1/managed/hosts/h1/check",
  ]);
});

test("a refused add keeps the form and tests nothing", async () => {
  const writes = serve({ create: 409 });
  const { dialog } = await add();
  expect(await dialog.findByRole("alert")).toHaveTextContent("already exists");
  expect(dialog.getByLabelText(/^Name/)).toHaveValue("web-01");
  expect(writes).toHaveLength(1);
});

test("with no access profile the CLI command is shown and nothing can be sent", async () => {
  const writes = serve({ profiles: [] });
  const { dialog } = await openForm();
  expect(await dialog.findByText(/machinarchy access add/)).toBeInTheDocument();
  expect(dialog.queryByRole("button", { name: "Add and test connection" })).toBeNull();
  expect(writes).toEqual([]);
});

test("with no access profile an owner generates a key and gets only the public half", async () => {
  const writes = serve({ profiles: [] });
  const { user, dialog } = await openForm();
  await user.type(await dialog.findByLabelText(/^User name/), "deploy");
  expect(dialog.getByText(/machinarchy access add/)).toHaveTextContent(
    "machinarchy access add deploy-key --how ssh-key --user deploy --generate-key",
  );
  await user.click(dialog.getByRole("button", { name: "Create key" }));
  expect(await dialog.findByText(`umask 077 && mkdir -p ~/.ssh && echo '${PUBLIC_KEY}' >> ~/.ssh/authorized_keys`)).toBeInTheDocument();
  expect(dialog.getByText("SHA256:abc")).toBeInTheDocument();
  // The same body the CLI sends: no credential, generateKey set.
  expect(writes).toEqual([
    {
      path: "/api/v1/managed/access-profiles",
      body: {
        name: "deploy-key",
        spec: { connectorKind: "ssh", enabled: true, username: "deploy", authenticationMethod: "private-key", hostKeyPolicy: "approve" },
        generateKey: true,
      },
    },
  ]);
  expect(document.body.textContent).not.toMatch(/PRIVATE KEY/);
});

test("a key the server refuses to make shows its error beside the form", async () => {
  serve({ profiles: [], keyError: "an access profile named deploy-key already exists" });
  const { user, dialog } = await openForm();
  await user.type(await dialog.findByLabelText(/^User name/), "deploy");
  await user.click(dialog.getByRole("button", { name: "Create key" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent("already exists");
});

test("a user name with a space cannot be sent", async () => {
  const writes = serve({ profiles: [] });
  const { user, dialog } = await openForm();
  await user.type(await dialog.findByLabelText(/^User name/), "de ploy");
  expect(dialog.getByRole("button", { name: "Create key" })).toBeDisabled();
  expect(writes).toEqual([]);
});

test.each(["operator", "reader"])("a %s sees who can add a host", async (role) => {
  serve({ role });
  mount("/start");
  expect(await screen.findByRole("button", { name: "Add host" })).toBeDisabled();
  expect(screen.getByText("An owner can add hosts.")).toBeInTheDocument();
});

// serveFleet answers with fixed hosts: one over SSH waiting for its key, one
// over SSH that refused the connection, one agent that is healthy.
function serveFleet() {
  const ready = (status: string, reason: string) => ({ conditions: [{ type: "Ready", status, reason }] });
  const host = (id: string, name: string, endpoint: string | undefined, status: object) => ({
    metadata: { id, name, createdAt: "", updatedAt: "" },
    spec: { accessTarget: endpoint ? { endpoint } : undefined },
    status: { phase: "Active", lastObservedAt: new Date().toISOString(), ...status },
  });
  const items = [
    host("1", "web-14", "10.0.0.14", ready("False", "HostKeyPendingApproval")),
    host("2", "web-09", "10.0.0.9", ready("False", "ConnectionRefused")),
    host("3", "db-primary", undefined, ready("True", "AgentConnected")),
  ];
  vi.stubGlobal("fetch", async (path: string) => {
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role: "owner" },
      "/api/v1/environments": [],
      "/api/v1/managed/operations?limit=50": { items: [] },
      [HOSTS]: { items },
    };
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
}

test("the Hosts page lists who needs you with a fix, says how each is reached and when it was checked", async () => {
  localStorage.setItem("machinarchy.guide", "skipped");
  serveFleet();
  mount();
  const panel = await screen.findByRole("region", { name: "Needs you" });
  expect(within(panel).getByRole("button", { name: "Check the key" })).toBeInTheDocument();
  expect(within(panel).getByRole("button", { name: "Test connection" })).toBeInTheDocument();
  expect(within(panel).getByText("web-14")).toBeInTheDocument();
  expect(within(panel).queryByText("db-primary")).toBeNull();
  expect(screen.getByText(/3 hosts/)).toHaveTextContent(/3 hosts · checked just now/);

  const table = screen.getByRole("table", { name: "Hosts" });
  expect(within(table).getByText("Agent")).toBeInTheDocument();
  expect(within(table).getAllByText("SSH")).toHaveLength(2);

  await userEvent.setup().click(screen.getByRole("button", { name: /^Agent/ }));
  expect(within(screen.getByRole("table", { name: "Hosts" })).queryByText("web-09")).toBeNull();
  expect(within(screen.getByRole("table", { name: "Hosts" })).getByText("db-primary")).toBeInTheDocument();
});

// The first host gets a page of its own; more hosts use the short dialog.
test("with no hosts, Add host opens the page and an owner makes a key, adds the host and tests it", async () => {
  const writes = serve({ existing: false, profiles: [] });
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: "Skip the guide" }));
  await user.click((await screen.findAllByRole("button", { name: "Add host" }))[0]);
  const summary = within(await screen.findByRole("form", { name: "Summary" }));
  expect(summary.getByText("Still needed: a name, an address, a key.")).toBeInTheDocument();
  await user.type(screen.getByLabelText(/^Name/), "web-01");
  await user.type(screen.getByLabelText(/^Address/), "10.0.1.1");
  const key = within(screen.getByRole("region", { name: "The key" }));
  await user.type(key.getByLabelText(/^User name/), "deploy");
  await user.click(key.getByRole("button", { name: "Create key" }));
  expect(await key.findByText(/authorized_keys/)).toBeInTheDocument();
  expect(summary.getByRole("button", { name: "Add the host" })).toBeDisabled();
  await user.click(key.getByRole("button", { name: "Continue to add the host" }));
  expect(await summary.findByText("deploy-key")).toBeInTheDocument();
  expect(summary.getByText("10.0.1.1:22")).toBeInTheDocument();
  await user.click(summary.getByRole("button", { name: "Add the host" }));
  expect(await screen.findByText("Signed in. The host is ready.")).toBeInTheDocument();
  expect(writes.map((w) => w.path)).toEqual([
    "/api/v1/managed/access-profiles",
    "/api/v1/managed/hosts",
    "/api/v1/managed/hosts/h1/check",
  ]);
  expect(document.body.textContent).not.toMatch(/PRIVATE KEY/);
});

test("the agent path shows the CLI command and sends nothing", async () => {
  const writes = serve({ existing: false });
  const user = userEvent.setup();
  mount("/hosts/new?how=agent");
  const steps = within(await screen.findByRole("list", { name: "Steps" }));
  await user.type(steps.getByLabelText(/^Name/), "edge-01");
  expect(steps.getByText("machinarchy hosts add edge-01 --agent")).toBeInTheDocument();
  expect(steps.getByText("The host appears here once the agent reports in.")).toBeInTheDocument();
  expect(writes).toEqual([]);
});

test("the agent path warns about an address that only the server's own machine reaches", async () => {
  serve({ existing: false, agentUrl: "https://localhost:9443" });
  mount("/hosts/new?how=agent");
  const warning = await screen.findByText(/only the machine it runs on can reach/);
  expect(warning).toHaveTextContent("https://localhost:9443");
  expect(warning).toHaveTextContent("MACHINARCHY_AGENT_GATEWAY_URL");
});

test("the agent path does not warn when the server names a reachable address", async () => {
  serve({ existing: false, agentUrl: "https://ops.example.com:9443" });
  mount("/hosts/new?how=agent");
  await screen.findByRole("list", { name: "Steps" });
  await vi.waitFor(() => expect(screen.queryByText(/only the machine it runs on can reach/)).toBeNull());
});

test("a reader on the page is told an owner can add hosts", async () => {
  serve({ role: "reader", existing: false });
  mount("/hosts/new");
  expect(await screen.findByText("An owner can add hosts.")).toBeInTheDocument();
  expect(screen.queryByRole("form", { name: "Summary" })).toBeNull();
});
