// What is said before a command that can cut the connection or cannot be undone.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readFileSync } from "node:fs";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import list from "../../../internal/cli/commands/shared/caution.json";
import { caution, commandOf } from "../run/caution";

test("the web UI says what the CLI says about a command", () => {
  // The same file is read by internal/cli/commands/shared/caution_test.go.
  const { cases } = JSON.parse(readFileSync("../internal/cli/commands/shared/testdata/caution-cases.json", "utf8")) as { cases: Record<string, string[][]> };
  const kinds: Record<string, { what: string } | undefined> = list.kinds;
  for (const [kind, commands] of Object.entries(cases)) {
    for (const argv of commands) expect(caution(argv)?.what, JSON.stringify(argv)).toBe(kinds[kind]?.what);
  }
});

test("a command made long on purpose does not hold up whoever approves it", () => {
  const long = "r".repeat(200_000);
  expect(caution(["rm", `-${long}!`])).toBeUndefined();
  expect(caution(["find", "-exec", `${"/".repeat(200_000)}x`])).toBeUndefined();
  expect(caution(["sh", "-c", ";a".repeat(50_000)])).toBeUndefined();
  expect(caution([...Array<string>(100_000).fill("sudo"), "reboot"])).toBeDefined();
});

test("the capability that controls a service counts as systemctl", () => {
  expect(caution(commandOf({ name: "service.control", input: { action: "stop", service: "ssh.service" } }))).toBeDefined();
  expect(caution(commandOf({ name: "service.control", input: { action: "stop", service: "nginx.service" } }))).toBeUndefined();
  expect(caution(commandOf({ name: "system.facts" }))).toBeUndefined();
  expect(caution(commandOf(undefined))).toBeUndefined();
});

const host = (id: string, name: string, environmentId?: number) => ({
  metadata: { id, name, environmentId, labels: {}, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
});
const held = (argv: string[], also: string[]) => ({
  id: "op-1",
  createdBy: { userId: 2 },
  createdAt: "2026-12-25T10:00:00Z",
  spec: { task: { name: "exec.run", input: { argv }, timeoutSeconds: 60 } },
  status: { state: "PendingApproval", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Pending" }, { spec: { hostId: "3", displayName: "stg-01" }, state: "Pending" }, ...also.map((hostId) => ({ spec: { hostId, displayName: "lone-01" }, state: "Pending" }))] },
});
let role = "owner";
let also: string[] = [];
let posted: unknown;
const replies = (): Record<string, unknown> => ({
  "/api/v1/me": { id: 1, username: "maria", role },
  "/api/v1/environments": [
    { id: 1, name: "production", protected: true },
    { id: 2, name: "staging", protected: false },
  ],
  "/api/v1/managed/hosts?limit=100": { items: [host("1", "web-01", 1), host("2", "web-02", 1), host("3", "stg-01", 2), host("4", "lone-01")] },
  "/api/v1/managed/run-templates?limit=100": { items: [] },
  "/api/v1/managed/operations/op-1": held(["reboot"], also),
});
beforeEach(() => {
  role = "owner";
  also = [];
  posted = undefined;
  vi.stubGlobal("EventSource", class { addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST" && !path.endsWith("/preview")) {
      posted = JSON.parse(String(init.body));
      return new Response(JSON.stringify({ error: "no" }), { status: 403 });
    }
    const reply = replies()[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply ? 200 : 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
async function openRunWindow(...names: string[]) {
  mount("/hosts");
  await screen.findByRole("link", { name: "web-01" });
  for (const name of names) await userEvent.click(screen.getByRole("checkbox", { name: `Select ${name}` }));
  await userEvent.click(screen.getByRole("button", { name: /^Run on/ }));
  return within(screen.getByRole("dialog", { name: "Run on hosts" }));
}

test("the Run window says what a restart does and where, and lets it start", async () => {
  const drawer = await openRunWindow("web-01", "web-02");
  const program = await drawer.findByLabelText("Command or template");
  await userEvent.type(program, "sudo reboot");
  expect(drawer.getByText(/^Careful\.$/).closest("p")).toHaveTextContent(
    "Careful. This restarts 2 hosts in production (protected). The connection ends with it, so the run cannot always say how it went.",
  );
  await userEvent.type(drawer.getByLabelText(/Type the protected environment/), "production");
  await userEvent.click(drawer.getByRole("button", { name: "Run on 2 hosts" }));
  expect(posted).toMatchObject({ task: { input: { argv: ["sudo", "reboot"] } } });

  await userEvent.clear(program);
  await userEvent.type(program, "rm /tmp/one-file");
  expect(drawer.queryByText(/Careful/)).toBeNull();
});

test("other commands get the hosts and the environment beside the button, and no promise", async () => {
  const drawer = await openRunWindow("stg-01");
  await userEvent.type(await drawer.findByLabelText("Command or template"), "my-script");
  expect(drawer.getByRole("group", { name: "Exactly what will run" })).toHaveTextContent(/on 1 host in staging$/);
  expect(drawer.queryByText(/Careful/)).toBeNull();
});

test("who approves a run is told too, on every host it is for", async () => {
  mount("/runs/op-1");
  const card = within(await screen.findByRole("region", { name: "Approval" }));
  expect(card.getByText(/^Careful\.$/).closest("p")).toHaveTextContent("Careful. This restarts 2 hosts in production (protected) and staging.");
  expect(card.getByRole("button", { name: "Approve run" })).toBeEnabled();
});

test("a host without an environment is not counted as one of an environment", async () => {
  also = ["4"];
  mount("/runs/op-1");
  const card = within(await screen.findByRole("region", { name: "Approval" }));
  expect(card.getByText(/^Careful\.$/).closest("p")).toHaveTextContent("This restarts 3 hosts in production (protected), staging and no environment.");
});

test("the Run window says it too", async () => {
  const drawer = await openRunWindow("stg-01", "lone-01");
  await userEvent.type(await drawer.findByLabelText("Command or template"), "my-script");
  expect(drawer.getByRole("group", { name: "Exactly what will run" })).toHaveTextContent(/on 2 hosts in staging and no environment$/);
});

test("a reader does not learn the command from it", async () => {
  role = "reader";
  mount("/runs/op-1");
  await screen.findByRole("region", { name: "Approval" });
  expect(screen.queryByText(/Careful/)).toBeNull();
});
