import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import type { Explanation } from "../api";
import { App } from "../App";

const ED = `SHA256:${"a".repeat(35)}m4kX2fQa`;
const RSA = `SHA256:${"b".repeat(35)}Lp7Zz9+1`;

interface Options {
  role?: string;
  name?: string;
  reason?: string;
  keys?: { algorithm: string; fingerprint: string }[];
  explanation?: Explanation;
  trust?: string[];
  refuse?: { status: number; body: unknown }[];
  runs?: unknown[];
}

const run = { id: "op1", task: "exec.run", state: "Succeeded", createdAt: "", targets: { Succeeded: 1 } };

// serve is a server with one host, web-14 unless named. It keeps every write.
function serve({
  role = "owner",
  name = "web-14",
  reason = "HostKeyPendingApproval",
  explanation,
  keys = [{ algorithm: "ssh-ed25519", fingerprint: ED }],
  trust,
  refuse = [],
  runs = [],
  onTrust,
}: Options & { onTrust?: (host: { metadata: { generation: number } }) => void } = {}) {
  const writes: { path: string; body?: unknown }[] = [];
  const host = {
    metadata: { id: "h1", name, generation: 3, createdAt: "", updatedAt: "" },
    spec: { accessTarget: { endpoint: "10.0.1.14:22", trust } },
    status: {
      phase: "Unreachable",
      conditions: [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified", explanation }],
      observedHostKeys: keys,
    },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (init?.method === "POST") {
      writes.push({ path, body: JSON.parse(String(init.body)) });
      onTrust?.(host);
      const refusal = refuse.shift();
      if (path === "/api/v1/managed/operations") return json({ id: "op1", status: { state: "Succeeded", targets: [] } });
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

function mount(path = "/hosts/h1", client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  return render(
    <QueryClientProvider client={client}>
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

const fields = (dialog: ReturnType<typeof within>) => dialog.findAllByLabelText(/Type the last 8 characters/);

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
  await user.type(field, "M4KX2FQA");
  expect(dialog.getByText("Does not match")).toBeInTheDocument();
  expect(trust).toBeDisabled();
  await user.type(field, "{Enter}");
  expect(writes).toEqual([]);
  await user.clear(field);
  await user.type(field, "m4kX2fQa");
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
  await user.type(ed, "m4kX2fQa");
  expect(trust).toBeDisabled();
  await user.type(rsa, "Lp7Zz9+1");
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
  await user.type(field, "m4kX2fQa");
  await user.click(dialog.getByRole("button", { name: "Trust key" }));
  await user.type(await dialog.findByLabelText(/protected environment/), "production");
  await user.click(dialog.getByRole("button", { name: "Trust key" }));
  expect(await dialog.findByText(/The key is trusted/)).toBeInTheDocument();
  expect(writes[1].body).toEqual({ generation: 3, fingerprints: [ED], confirmEnvironment: ["production"] });
});

test("a changed key is not replaced from the browser", async () => {
  const explanation = { summary: "It shows a different key.", why: "It was reinstalled.", next: "Ask first.", command: "machinarchy hosts trust web-14 --replace" };
  const writes = serve({ reason: "HostKeyChanged", trust: [RSA], explanation });
  mount();
  expect(await screen.findByText("It was reinstalled.")).toBeInTheDocument();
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

test("the end of the fingerprint is not on the page to be copied", async () => {
  serve();
  const { dialog } = await openCheck();
  await fields(dialog);
  expect(screen.getByRole("dialog").textContent).toContain("a".repeat(35));
  expect(screen.getByRole("dialog").textContent).not.toContain("m4kX2fQa");
});

test("a host that changed on the server starts the comparison again", async () => {
  const writes = serve({
    refuse: [{ status: 409, body: { error: "the resource changed" } }],
    onTrust: (host) => host.metadata.generation++,
  });
  const { user, dialog } = await openCheck();
  await user.type((await fields(dialog))[0], "m4kX2fQa");
  await user.click(dialog.getByRole("button", { name: "Trust key" }));
  expect(await dialog.findByText(/The host changed while you were checking/)).toBeInTheDocument();
  expect(dialog.queryByRole("button", { name: "Trust key" })).toBeNull();
  await user.click(dialog.getByRole("button", { name: "Check again" }));
  const [field] = await fields(dialog);
  expect(field).toHaveValue("");
  await user.type(field, "m4kX2fQa");
  await user.click(dialog.getByRole("button", { name: "Trust key" }));
  expect(writes[1].body).toEqual({ generation: 4, fingerprints: [ED] });
});

test("keys that change during the comparison are not trusted", async () => {
  const keys = [{ algorithm: "ssh-ed25519", fingerprint: ED }];
  const writes = serve({ keys });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const user = userEvent.setup();
  mount("/hosts/h1", client);
  await user.click(await screen.findByRole("button", { name: "Check the key" }));
  const dialog = within(screen.getByRole("dialog", { name: "Check the host key" }));
  await user.type((await fields(dialog))[0], "m4kX2fQa");
  keys[0] = { algorithm: "ssh-ed25519", fingerprint: RSA };
  await act(() => client.invalidateQueries({ queryKey: ["host", "h1"] }));
  expect(await dialog.findByText(/The host changed while you were checking/)).toBeInTheDocument();
  expect(dialog.queryByRole("button", { name: "Trust key" })).toBeNull();
  expect(writes).toEqual([]);
});

test("the guide quotes a host name in the command it offers", async () => {
  serve({ name: "web;reboot" });
  mount("/start");
  expect(await screen.findByText("machinarchy hosts trust 'web;reboot'")).toBeInTheDocument();
});

test.each([
  ["a later success", [{ state: "Succeeded" }, { state: "Succeeded" }]],
  ["a failed run", [{ state: "Failed" }]],
])("the guide after %s does not claim a first run", async (_, states) => {
  serve({ reason: "", runs: states.map((s, i) => ({ ...run, ...s, id: `op${i}` })) });
  mount("/start");
  await screen.findByRole("heading", { name: "Welcome to Machinarchy" });
  expect(await screen.findByText(/Run a read-only check/)).toBeInTheDocument();
  const done = states[0].state === "Succeeded";
  await vi.waitFor(() => expect(screen.getByText(done ? "3 of 3 done" : "2 of 3 done")).toBeInTheDocument());
  expect(screen.queryByRole("region", { name: "First check passed" })).toBeNull();
});

test("a run that succeeds after a failed one is marked without leaving the guide", async () => {
  const runs: unknown[] = [{ ...run, id: "op0", state: "Failed" }];
  serve({ reason: "", runs, onTrust: () => runs.unshift(run) });
  // The drawer follows the run it started; this test needs no events from it.
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  const user = userEvent.setup();
  mount("/start");
  await screen.findByText("2 of 3 done");
  await user.click(screen.getByRole("button", { name: "Run uptime" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await user.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(await screen.findByRole("region", { name: "First check passed" })).toBeInTheDocument();
});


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
