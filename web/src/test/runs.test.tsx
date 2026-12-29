// The Runs list and one run's page.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

class FakeEventSource {
  static readonly CLOSED = 2;
  static all: FakeEventSource[] = [];
  readyState = 1;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  private listeners: Record<string, (event: { data: string }) => void> = {};

  constructor(readonly url: string) {
    FakeEventSource.all.push(this);
  }
  addEventListener(name: string, listener: (event: { data: string }) => void) {
    this.listeners[name] = listener;
  }
  close() {
    this.readyState = FakeEventSource.CLOSED;
  }
  emit(name: string, data: unknown = {}) {
    act(() => this.listeners[name]?.({ data: JSON.stringify(data) }));
  }
}

const summary = (id: string, state: string, targets: Record<string, number>) => ({
  id,
  task: "ssh.run",
  state,
  createdAt: new Date().toISOString(),
  targets,
});
const target = (hostId: string, name: string, state: string, exitCode?: number) => ({
  spec: { hostId, displayName: name },
  state,
  result: exitCode === undefined ? undefined : { exitCode },
});
const run = (state: string, ...targets: ReturnType<typeof target>[]) => ({ id: "op-1", status: { state, targets } });
const RUNS = "/api/v1/managed/operations?limit=50";

let replies: Record<string, unknown>;
let posted: string[];
let bodies: Record<string, unknown>[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "operator" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    [RUNS]: { items: [summary("op-1", "Running", { Running: 1, Failed: 1 })], nextCursor: "c1" },
    [`${RUNS}&cursor=c1`]: { items: [summary("op-0", "Succeeded", { Succeeded: 2 })] },
    "/api/v1/managed/operations/op-1": run("Running", target("1", "web-01", "Running"), target("2", "db-01", "Pending")),
  };
  posted = [];
  bodies = [];
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") posted.push(path);
    if (init?.body) bodies.push(JSON.parse(init.body as string) as Record<string, unknown>);
    const reply = replies[`${init?.method ?? "GET"} ${path}`] ?? replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
const stream = () => FakeEventSource.all.find((s) => s.url.endsWith("/operations/op-1/events"))!;
const host = (name: string) => within(screen.getByRole("region", { name }));

test("the list narrows to a state with chips and opens the Run panel", async () => {
  replies[RUNS] = { items: [summary("op-1", "Running", { Running: 1 }), summary("op-2", "PendingApproval", { Pending: 2 }), summary("op-3", "Failed", { Failed: 1 })] };
  replies[`${RUNS}&state=Failed&state=PartiallySucceeded&state=TimedOut&state=Interrupted`] = { items: [summary("op-3", "Failed", { Failed: 1 })] };
  replies[`${RUNS}&state=PendingApproval`] = { items: [summary("op-2", "PendingApproval", { Pending: 2 })] };
  mount("/runs");
  await screen.findByRole("table", { name: "Runs" });
  expect(screen.getByRole("button", { name: "Waiting 1" })).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Failed 1" }));
  expect(await screen.findByRole("link", { name: /op-3$/ })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: /op-1$/ })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Waiting 1" }));
  expect((await screen.findByRole("link", { name: /op-2$/ })).closest("tr")).toHaveClass("needs");
  await userEvent.click(screen.getByRole("button", { name: "Run on hosts" }));
  expect(await screen.findByRole("dialog")).toBeInTheDocument();
});

test("the list shows each run's hosts, reads older runs and opens one", async () => {
  mount("/runs");
  const table = await screen.findByRole("table", { name: "Runs" });
  expect(table).toHaveTextContent("1 running · 1 failed");
  await userEvent.click(screen.getByRole("button", { name: "Show older runs" }));
  expect(await screen.findByRole("link", { name: /op-0$/ })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Show older runs" })).toBeNull();

  await userEvent.click(screen.getByRole("link", { name: /op-1$/ }));
  expect(await screen.findByRole("region", { name: "web-01" })).toBeInTheDocument();
});

test("a run page keeps each host's state and output apart, live", async () => {
  mount("/runs/op-1");
  await screen.findByRole("region", { name: "web-01" });
  stream().emit("output", { hostId: "1", stream: "stdout", text: "up 3 days", truncated: false });
  stream().emit("output", { hostId: "2", stream: "stderr", text: "uptime: not found", truncated: true });
  stream().emit(
    "operation",
    run("PartiallySucceeded", target("1", "web-01", "Succeeded", 0), target("2", "db-01", "Failed", 127)),
  );
  stream().emit("done");

  expect(screen.getByText("Partly failed")).toBeInTheDocument();
  // The failed host opened by itself; the other one is one press away.
  expect(host("db-01").getByLabelText("Errors from db-01")).toHaveTextContent("uptime: not found");
  expect(host("db-01").getByText("Failed · exit 127")).toBeInTheDocument();
  expect(host("db-01").getByText("Part of the output was not kept.")).toBeInTheDocument();
  expect(screen.queryByText("up 3 days")).toBeNull();
  await userEvent.click(host("Hosts in this run").getByRole("button", { name: /^web-01/ }));
  expect(host("web-01").getByLabelText("Output from web-01")).toHaveTextContent("up 3 days");
  expect(host("web-01").getByText("Done")).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "db-01" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Cancel run" })).toBeNull();
});

test("a run can be cancelled from its page", async () => {
  mount("/runs/op-1");
  await userEvent.click(await screen.findByRole("button", { name: "Cancel run" }));
  expect(posted).toContain("/api/v1/managed/operations/op-1/cancel");
});

test("a reader sees states but is told why there is no output", async () => {
  replies["/api/v1/me"] = { id: 2, username: "rita", role: "reader" };
  mount("/runs/op-1");
  expect(await screen.findByText("Output is shown to operators and owners.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Cancel run" })).toBeNull();
});

test("a run that does not exist says so", async () => {
  mount("/runs/nope");
  expect(await screen.findByText("There is no run with this ID. A finished run is deleted after its retention.")).toBeInTheDocument();
});

// A finished run with one host in each kind of outcome.
function finished() {
  replies["/api/v1/managed/operations/op-1"] = {
    ...run(
      "PartiallySucceeded",
      target("1", "web-01", "Succeeded", 0),
      target("2", "db-01", "Failed", 1),
      target("3", "db-02", "TimedOut"),
      target("4", "db-03", "Lost"),
      target("5", "db-04", "Cancelled"),
      target("6", "old-01", "Failed", 1),
    ),
    spec: {
      task: { name: "exec.run", input: { argv: ["uptime"], detach: true }, timeoutSeconds: 60 },
      concurrency: 2,
    },
  };
  const managed = (id: string, name: string) => ({ metadata: { id, name } });
  replies["/api/v1/managed/operations/preview"] = {
    hosts: [managed("2", "db-01"), managed("3", "db-02")],
    unknownIncludes: ["6"],
    targetsHash: "h1",
  };
  replies["POST /api/v1/managed/operations"] = { id: "op-2", status: { state: "Queued", targets: [] } };
  replies["/api/v1/managed/operations/op-2"] = {
    id: "op-2",
    spec: { retryOf: "op-1" },
    status: { state: "Queued", targets: [] },
  };
}

test("retrying runs the failed and timed-out hosts again and links the two runs", async () => {
  finished();
  mount("/runs/op-1");
  await userEvent.click(await screen.findByRole("button", { name: "Retry failed hosts" }));
  const dialog = within(screen.getByRole("dialog", { name: "Retry failed hosts" }));
  expect(await dialog.findByLabelText("Hosts to retry")).toHaveTextContent("db-01, db-02");
  expect(dialog.getByText(/outcome unknown/)).toHaveTextContent("db-03");
  expect(dialog.getByText(/Not retried, cancelled/)).toHaveTextContent("db-04");
  expect(dialog.getByText(/No longer managed/)).toHaveTextContent("old-01");
  expect(posted).not.toContain("/api/v1/managed/operations");

  await userEvent.click(dialog.getByRole("button", { name: "Run on 2 hosts" }));
  expect(await screen.findByRole("link", { name: /op-1$/ })).toBeInTheDocument();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(bodies.at(-1)).toEqual({
    targets: { include: ["2", "3"] },
    expectTargetsHash: "h1",
    task: { name: "exec.run", input: { argv: ["uptime"], detach: true }, timeoutSeconds: 60 },
    concurrency: 2,
    retryOf: "op-1",
  });
});

test("a retried run links its retries", async () => {
  finished();
  replies["/api/v1/managed/operations?limit=100&retryOf=op-1"] = { items: [summary("op-2", "Queued", {})] };
  mount("/runs/op-1");
  expect(await screen.findByRole("link", { name: /op-2$/ })).toHaveAttribute("href", "/runs/op-2");
});

test("a reader is told who can retry", async () => {
  finished();
  replies["/api/v1/me"] = { id: 2, username: "rita", role: "reader" };
  mount("/runs/op-1");
  expect(await screen.findByRole("button", { name: "Retry failed hosts" })).toBeDisabled();
  expect(screen.getByText(/An operator or owner can retry/)).toBeInTheDocument();
});

test("a finished run shows the command, a result bar, what failed and Run again", async () => {
  finished();
  mount("/runs/op-1");
  expect(await screen.findByRole("heading", { name: "Run uptime" })).toBeInTheDocument();
  expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toHaveTextContent("Runs / op-1");
  expect(screen.getByRole("img", { name: "1 of 6 hosts done, 4 failed" })).toBeInTheDocument();
  // It opens on the first host that failed.
  expect(host("db-01").getByText("Failed · exit 1")).toBeInTheDocument();
  expect(screen.getByText(/^No shell, up to 60 s on each host · 2 hosts at a time/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Copy CLI" })).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Run again" }));
  expect(await screen.findByRole("dialog")).toBeInTheDocument();
});

test("a run that is still going has no Retry or Run again", async () => {
  mount("/runs/op-1");
  await screen.findByRole("region", { name: "web-01" });
  expect(screen.queryByRole("button", { name: /^Retry/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Run again" })).toBeNull();
});

test("selected hosts are listed in the order of the Hosts table", async () => {
  const listed = (id: string, name: string) => ({ metadata: { id, name, createdAt: "", updatedAt: "" }, spec: {}, status: { phase: "Ready" } });
  replies["/api/v1/managed/hosts?limit=100"] = { items: [listed("3", "web-03"), listed("1", "web-01"), listed("2", "web-02")] };
  mount("/hosts");
  await userEvent.click(await screen.findByRole("checkbox", { name: /web-03/ }));
  await userEvent.click(screen.getByRole("checkbox", { name: /web-01/ }));
  expect(screen.getByText("web-01, web-03")).toBeInTheDocument();

  await userEvent.click(screen.getByRole("button", { name: "Run on 2 hosts" }));
  const dialog = within(screen.getByRole("dialog"));
  const names = () => dialog.getAllByRole("button", { name: /^Remove / }).map((chip) => chip.getAttribute("aria-label"));
  const rows = () => within(dialog.getByRole("table", { name: /Will run on/ })).getAllByRole<HTMLTableRowElement>("row").map((row) => row.cells[0].textContent);
  expect(names()).toEqual(["Remove web-01", "Remove web-03"]);
  expect(rows()).toEqual(["web-01", "web-03"]);

  // A host added in the window takes its place, not the last one.
  const add = dialog.getByRole("combobox", { name: "Add a host" });
  await userEvent.selectOptions(add, "2");
  expect(rows()).toEqual(["web-01", "web-02", "web-03"]);
});

// A role in one environment turns the buttons on (ADR-131 §3); the server
// decides for the hosts that are chosen.
const stagingOperator = {
  id: 2,
  username: "rita",
  role: "reader",
  environmentRoles: [{ environmentId: 2, environment: "staging", role: "operator" }],
};

test("a reader who is operator in staging can retry, and sees the output of staging hosts", async () => {
  finished();
  replies["/api/v1/me"] = stagingOperator;
  replies["/api/v1/managed/hosts?limit=100"] = {
    items: ["1", "2", "3", "4", "5", "6"].map((id) => ({ metadata: { id, name: `host-${id}`, environmentId: 2 }, spec: {}, status: {} })),
  };
  mount("/runs/op-1");
  expect(await screen.findByRole("button", { name: "Retry failed hosts" })).toBeEnabled();
  expect(screen.queryByText(/An operator or owner can retry/)).toBeNull();
  expect(screen.queryByText("Output is shown to operators and owners.")).toBeNull();
});

test("a reader who is operator in staging sees no output of hosts elsewhere", async () => {
  replies["/api/v1/me"] = stagingOperator;
  replies["/api/v1/managed/hosts?limit=100"] = {
    items: ["1", "2"].map((id) => ({ metadata: { id, name: `host-${id}`, environmentId: 1 }, spec: {}, status: {} })),
  };
  mount("/runs/op-1");
  expect(await screen.findByText("Output is shown to operators and owners.")).toBeInTheDocument();
});
