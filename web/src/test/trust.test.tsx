import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "../App";

const ED = `SHA256:${"a".repeat(37)}kX2fQa`;
const RSA = `SHA256:${"b".repeat(37)}Zz9+/1`;

interface Options {
  role?: string;
  reason?: string;
  keys?: { algorithm: string; fingerprint: string }[];
  trust?: string[];
  refuse?: { status: number; body: unknown }[];
  runs?: unknown[];
}

// serve is a server with one host, web-14. It keeps every write.
function serve({
  role = "owner",
  reason = "HostKeyPendingApproval",
  keys = [{ algorithm: "ssh-ed25519", fingerprint: ED }],
  trust,
  refuse = [],
  runs = [],
}: Options = {}) {
  const writes: { path: string; body?: unknown }[] = [];
  const host = {
    metadata: { id: "h1", name: "web-14", generation: 3, createdAt: "", updatedAt: "" },
    spec: { accessTarget: { endpoint: "10.0.1.14:22", trust } },
    status: {
      phase: "Unreachable",
      conditions: [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified" }],
      observedHostKeys: keys,
    },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (init?.method === "POST") {
      writes.push({ path, body: JSON.parse(String(init.body)) });
      const refusal = refuse.shift();
      return refusal ? json(refusal.body, refusal.status) : json(host);
    }
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role },
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [host] },
      "/api/v1/managed/hosts/h1": host,
      "/api/v1/managed/operations?limit=50": { items: runs },
    };
    return path in replies ? json(replies[path]) : json({}, 404);
  });
  return writes;
}

function mount(path = "/hosts/h1") {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function openCheck() {
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: "Check the key" }));
  const dialog = within(screen.getByRole("dialog", { name: "Check the host key" }));
  return { user, dialog };
}

const fields = (dialog: ReturnType<typeof within>) => dialog.findAllByLabelText(/Type the last 6 characters/);

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

test("the key is trusted only after its last characters are typed", async () => {
  const writes = serve();
  const { user, dialog } = await openCheck();
  expect(await dialog.findByText("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub")).toBeInTheDocument();
  const [field] = await fields(dialog);
  const trust = dialog.getByRole("button", { name: "Trust key" });
  expect(trust).toBeDisabled();
  await user.type(field, "kx2fqa");
  expect(dialog.getByText("Does not match")).toBeInTheDocument();
  expect(trust).toBeDisabled();
  await user.type(field, "{Enter}");
  expect(writes).toEqual([]);
  await user.clear(field);
  await user.type(field, "kX2fQa");
  await user.click(trust);
  expect(await dialog.findByText(/The key is trusted/)).toBeInTheDocument();
  expect(writes).toEqual([{ path: "/api/v1/managed/hosts/h1/trust", body: { generation: 3, fingerprints: [ED] } }]);
});

test("every key the server saw is compared before they are trusted together", async () => {
  const writes = serve({
    keys: [
      { algorithm: "ssh-ed25519", fingerprint: ED },
      { algorithm: "ssh-rsa", fingerprint: RSA },
    ],
  });
  const { user, dialog } = await openCheck();
  const [ed, rsa] = await fields(dialog);
  const trust = dialog.getByRole("button", { name: "Trust key" });
  await user.type(ed, "kX2fQa");
  expect(trust).toBeDisabled();
  await user.type(rsa, "Zz9+/1");
  await user.click(trust);
  expect(writes[0].body).toEqual({ generation: 3, fingerprints: [ED, RSA] });
});

test("a key that does not match is left untrusted", async () => {
  const writes = serve();
  const { user, dialog } = await openCheck();
  await fields(dialog);
  await user.click(dialog.getByRole("button", { name: "The key doesn't match" }));
  expect(dialog.getByRole("alert")).toHaveTextContent("Nothing was trusted");
  expect(dialog.queryByRole("button", { name: "Trust key" })).toBeNull();
  expect(writes).toEqual([]);
});

test("a protected environment is confirmed by name", async () => {
  const writes = serve({
    refuse: [{ status: 409, body: { error: "confirm production", code: "protected_environment_confirmation_required" } }],
  });
  const { user, dialog } = await openCheck();
  const [field] = await fields(dialog);
  await user.type(field, "kX2fQa");
  await user.click(dialog.getByRole("button", { name: "Trust key" }));
  await user.type(await dialog.findByLabelText(/protected environment/), "production");
  await user.click(dialog.getByRole("button", { name: "Trust key" }));
  expect(await dialog.findByText(/The key is trusted/)).toBeInTheDocument();
  expect(writes[1].body).toEqual({ generation: 3, fingerprints: [ED], confirmEnvironment: ["production"] });
});

test("a changed key is not replaced from the browser", async () => {
  const writes = serve({ reason: "HostKeyChanged", trust: [RSA] });
  mount();
  expect(await screen.findByText("machinarchy hosts trust web-14 --replace")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Check the key" })).toBeNull();
  expect(writes).toEqual([]);
});

test("a malformed fingerprint cannot be trusted", async () => {
  serve({ keys: [{ algorithm: "ssh-ed25519", fingerprint: "SHA256:short" }] });
  const { dialog } = await openCheck();
  expect(await dialog.findByRole("alert")).toHaveTextContent("cannot be trusted");
  expect(dialog.queryByRole("button", { name: "Trust key" })).toBeNull();
});

test("an operator is told an owner checks keys", async () => {
  serve({ role: "operator" });
  mount();
  expect(await screen.findByText("An owner checks host keys.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Check the key" })).toBeNull();
});

const run = { id: "op1", task: "exec.run", state: "succeeded", createdAt: "", targets: { succeeded: 1 } };

test("the first successful run is marked, and Quiet mode keeps only the facts", async () => {
  serve({ reason: "", runs: [run] });
  const user = userEvent.setup();
  mount("/hosts");
  const card = within(await screen.findByRole("region", { name: "First check passed" }));
  expect(card.getByText("Welcome to the order.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Your account" }));
  await user.click(screen.getByRole("switch", { name: "Quiet mode" }));
  expect(card.queryByText("Welcome to the order.")).toBeNull();
  expect(card.queryByRole("img")).toBeNull();
  expect(card.getByRole("link", { name: "See the run" })).toHaveAttribute("href", "/runs/op1");
  await user.click(card.getByRole("button", { name: "Got it" }));
  expect(screen.queryByRole("region", { name: "First check passed" })).toBeNull();
});

test("a later success is not the first one", async () => {
  serve({ reason: "", runs: [run, { ...run, id: "op2" }] });
  mount("/hosts");
  await screen.findByRole("link", { name: "web-14" });
  await new Promise((done) => setTimeout(done, 20));
  expect(screen.queryByRole("region", { name: "First check passed" })).toBeNull();
});
