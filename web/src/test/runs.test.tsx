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
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") posted.push(path);
    const reply = replies[path];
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

test("the list shows each run's hosts, reads older runs and opens one", async () => {
  mount("/runs");
  const table = await screen.findByRole("table", { name: "Runs" });
  expect(table).toHaveTextContent("1 running · 1 failed");
  await userEvent.click(screen.getByRole("button", { name: "Show older runs" }));
  expect(await screen.findByRole("link", { name: "op-0" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Show older runs" })).toBeNull();

  await userEvent.click(screen.getByRole("link", { name: "op-1" }));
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
  expect(host("web-01").getByLabelText("Output from web-01")).toHaveTextContent("up 3 days");
  expect(host("web-01").getByText("Done")).toBeInTheDocument();
  expect(host("db-01").getByLabelText("Errors from db-01")).toHaveTextContent("uptime: not found");
  expect(host("db-01").getByText("Failed")).toBeInTheDocument();
  expect(host("db-01").getByText("Part of the output was not kept.")).toBeInTheDocument();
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
  expect(await screen.findByText("There is no run with this ID.")).toBeInTheDocument();
});
