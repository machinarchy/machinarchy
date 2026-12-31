// A program goes to hosts that can run one: the others are named and left out
// only when the person says so.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const REASON = "reached through an agent, which runs capabilities, not programs";
const host = (id: string, name: string, endpoint?: string) => ({
  metadata: { id, name, createdAt: "", updatedAt: "" },
  spec: endpoint ? { accessTarget: { endpoint } } : {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
});
const template = { id: "t1", name: "uptime", description: "", latestRevision: 1 };
const revision = { number: 1, spec: { program: "uptime", targets: { all: true }, timeoutSeconds: 60 } };
const PREVIEW = "/api/v1/managed/operations/preview";

let replies: Record<string, unknown>;
let previews: unknown[];
let posted: unknown;

beforeEach(() => {
  posted = undefined;
  previews = [];
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [host("1", "web-01", "10.0.0.1:22"), host("2", "edge-01")] },
    [PREVIEW]: {
      hosts: [host("1", "web-01", "10.0.0.1:22")],
      leftOut: [{ hostId: "2", displayName: "edge-01", reason: REASON }],
      targetsHash: "h-split",
    },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (path === PREVIEW) previews.push(JSON.parse(String(init?.body)));
    else if (init?.method === "POST") {
      posted = JSON.parse(String(init.body));
      return new Response(JSON.stringify({ error: "program is not allowed" }), { status: 403 });
    }
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});

function mount(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function pick(...names: string[]) {
  mount("/hosts");
  await screen.findByRole("link", { name: names[0] });
  for (const name of names) await userEvent.click(screen.getByRole("checkbox", { name: `Select ${name}` }));
  await userEvent.click(screen.getByRole("button", { name: `Run on ${names.length} ${names.length === 1 ? "host" : "hosts"}` }));
  return within(screen.getByRole("dialog", { name: "Run on hosts" }));
}

test("a host that cannot run a program is named, and left out only when the person says so", async () => {
  const drawer = await pick("web-01", "edge-01");
  await userEvent.type(await drawer.findByLabelText("Command or template"), "uptime");

  expect(await drawer.findByText(REASON, { exact: false })).toHaveTextContent("edge-01");
  expect(previews).toContainEqual({ targets: { include: ["2", "1"] }, task: "exec.run" });
  const run = drawer.getByRole("button", { name: "Run on 1 host" });
  expect(run).toBeDisabled();
  expect(drawer.getByText("web-01")).toHaveClass("run-hosts-names");

  await userEvent.click(drawer.getByRole("checkbox", { name: "Leave 1 host out and run on 1" }));
  expect(drawer.getByRole("button", { name: "Copy as CLI" })).toHaveAttribute("title", expect.stringContaining("--skip-unsupported"));
  await userEvent.click(run);
  await drawer.findByRole("alert");
  expect(posted).toEqual({
    targets: { include: ["2", "1"] },
    expectTargetsHash: "h-split",
    skipUnsupported: true,
    concurrency: 1,
    task: { name: "exec.run", input: { argv: ["uptime"], detach: true }, timeoutSeconds: 60 },
  });
});

test("with no host that can run a program there is nothing to agree to", async () => {
  replies[PREVIEW] = { hosts: [], leftOut: [{ hostId: "2", displayName: "edge-01", reason: REASON }], targetsHash: "h-none" };
  const drawer = await pick("edge-01");
  await userEvent.type(await drawer.findByLabelText("Command or template"), "uptime");

  expect(await drawer.findByText("None of these hosts can run a program.")).toBeInTheDocument();
  expect(drawer.queryByRole("checkbox", { name: /Leave/ })).toBeNull();
  expect(drawer.getByRole("button", { name: "Run on 0 hosts" })).toBeDisabled();
});

test("a template's default hosts name what they leave out", async () => {
  replies["/api/v1/managed/run-templates?limit=100"] = { items: [template] };
  replies["/api/v1/managed/run-templates/t1/revisions/1"] = revision;
  mount("/hosts");
  await screen.findByRole("link", { name: "web-01" });
  await userEvent.click(screen.getByRole("button", { name: "Run" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));

  await userEvent.click(await drawer.findByRole("option", { name: /^uptime template|^uptime$/ }));
  expect(await drawer.findByText(REASON, { exact: false })).toHaveTextContent("edge-01");
  expect(previews).toContainEqual({ targets: { all: true }, task: "exec.run" });
  const run = drawer.getByRole("button", { name: "Run on 1 host" });
  expect(run).toBeDisabled();
  await userEvent.click(drawer.getByRole("checkbox", { name: "Leave 1 host out and run on 1" }));
  await userEvent.click(run);
  await drawer.findByRole("alert");
  expect(posted).toMatchObject({ targets: { all: true }, expectTargetsHash: "h-split", skipUnsupported: true });
});

test("a picked host that is gone stops the run instead of being dropped", async () => {
  replies[PREVIEW] = { ...(replies[PREVIEW] as object), hosts: [], unknownIncludes: ["1"] };
  const drawer = await pick("web-01", "edge-01");
  await userEvent.type(await drawer.findByLabelText("Command or template"), "uptime");

  expect(await drawer.findByRole("alert")).toHaveTextContent("web-01 is no longer there");
  expect(drawer.queryByRole("checkbox", { name: /Leave/ })).toBeNull();
  expect(drawer.getByRole("button", { name: /^Run on/ })).toBeDisabled();
});

test("the page of a run names the hosts it left out", async () => {
  replies["/api/v1/managed/operations/op-1"] = {
    id: "op-1",
    spec: { task: { name: "exec.run", timeoutSeconds: 60 }, leftOut: [{ hostId: "2", displayName: "edge-01", reason: REASON }] },
    status: { state: "Succeeded", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Succeeded" }] },
  };
  mount("/runs/op-1");

  expect(await screen.findByText(REASON, { exact: false })).toHaveTextContent("Left out edge-01");
});
