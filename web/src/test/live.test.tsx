// What happens while a page is open: event streams, and reads that fail after
// the first one succeeded.
import { focusManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

class FakeEventSource {
  static readonly CLOSED = 2;
  static all: FakeEventSource[] = [];
  static at = (part: string) => FakeEventSource.all.filter((s) => s.url.includes(part));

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
  /** The connection broke; the browser connects again by itself. */
  drop() {
    this.readyState = 0;
    act(() => this.onerror?.());
  }
  refuse() {
    this.readyState = FakeEventSource.CLOSED;
    act(() => this.onerror?.());
  }
}

const host = (id: string, name: string) => ({
  metadata: { id, name, labels: {}, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
});
const HOSTS = "/api/v1/managed/hosts?limit=100";
const operation = (state: string, target: string) => ({
  id: "op-1",
  status: { state, targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: target }] },
});

let replies: Record<string, unknown>;
let asked: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [{ id: 1, name: "production", protected: false }],
    [HOSTS]: { items: [host("1", "web-01"), host("2", "db-01")] },
    "/api/v1/managed/hosts/1": host("1", "web-01"),
    "/api/v1/managed/hosts/2": host("2", "db-01"),
  };
  asked = [];
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  // A number is a failing status.
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    asked.push(path);
    if (init?.method === "POST") return new Response(JSON.stringify(operation("Queued", "Pending")), { status: 202 });
    const reply = replies[path];
    if (typeof reply === "number") return new Response(JSON.stringify({ error: "database is locked" }), { status: reply });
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
const link = (name: string) => screen.findByRole("link", { name });
const hostsStream = () => FakeEventSource.at("/hosts/events").at(-1)!;

test("a hosts event reads the list again, and a refused stream is opened again", async () => {
  mount();
  await link("web-01");
  replies[HOSTS] = { items: [host("1", "web-01"), host("3", "web-03")] };
  hostsStream().emit("hosts");
  expect(await link("web-03")).toBeInTheDocument();

  hostsStream().refuse();
  await waitFor(() => expect(FakeEventSource.at("/hosts/events")).toHaveLength(2), { timeout: 3000 });
});

test("a failed refetch keeps what was already loaded", async () => {
  mount();
  await link("web-01");
  replies[HOSTS] = 500;
  hostsStream().emit("hosts");
  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't load hosts");
  expect(screen.getByRole("link", { name: "web-01" })).toBeInTheDocument();
});

test("a failed refetch keeps a host's page", async () => {
  mount("/hosts/1");
  await screen.findByRole("button", { name: "Run a command" });
  replies["/api/v1/managed/hosts/1"] = 500;
  hostsStream().emit("hosts");
  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't refresh this host");
  expect(screen.getByRole("button", { name: "Run a command" })).toBeInTheDocument();
});

test("a failed /me refetch keeps the page and what was typed", async () => {
  mount();
  await link("web-01");
  await userEvent.click(screen.getByRole("button", { name: "Run" }));
  await userEvent.type(screen.getByLabelText("Command or template"), "uptime");
  replies["/api/v1/me"] = 502;
  const before = asked.filter((p) => p === "/api/v1/me").length;
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
  await waitFor(() => expect(asked.filter((p) => p === "/api/v1/me").length).toBeGreaterThan(before));
  await act(() => new Promise((done) => setTimeout(done, 50)));
  expect(screen.queryByRole("heading", { name: "Server not reachable" })).toBeNull();
  expect(screen.getByLabelText("Command or template")).toHaveValue("uptime");
  focusManager.setFocused(undefined);
});

test("a host outside the picked environment can still be run on", async () => {
  localStorage.setItem("machinarchy.environment", "1");
  replies[`${HOSTS}&environment=1`] = { items: [host("1", "web-01")] };
  mount("/hosts/2");
  await userEvent.click(await screen.findByRole("button", { name: "Run a command" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  expect(await drawer.findByRole("button", { name: "Run on 1 host" })).toBeInTheDocument();
  expect(drawer.getByText("db-01")).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Change the hosts" }));
  expect(drawer.getByRole("checkbox", { name: /^db-01/ })).toBeChecked();
  expect(drawer.getByRole("checkbox", { name: /^web-01/ })).not.toBeChecked();
});

test("a run shows its output as it arrives, and Escape still closes the panel", async () => {
  mount("/hosts/1");
  await userEvent.click(await screen.findByRole("button", { name: "Run a command" }));
  await userEvent.type(screen.getByLabelText("Command or template"), "uptime");
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  await screen.findByRole("button", { name: "Cancel the run" });

  const run = FakeEventSource.at("/operations/op-1/events")[0];
  run.emit("operation", operation("Running", "Running"));
  run.emit("output", { hostId: "1", stream: "stdout", text: "up 3 days", truncated: false });
  expect(screen.getByLabelText("Output from web-01")).toHaveTextContent("up 3 days");
  run.emit("operation", operation("Succeeded", "Succeeded"));
  run.emit("done");
  expect(run.readyState).toBe(FakeEventSource.CLOSED);
  expect(screen.queryByRole("button", { name: "Cancel the run" })).toBeNull();

  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("dialog", { name: "Run on hosts" })).toBeNull();
});

test("a refused run stream says so, is opened again and goes on", async () => {
  replies["/api/v1/managed/operations/op-1"] = operation("Running", "Running");
  mount("/runs/op-1");
  const streams = () => FakeEventSource.at("/operations/op-1/events");
  await waitFor(() => expect(streams()).toHaveLength(1));
  await screen.findByRole("region", { name: "web-01" });
  streams()[0].refuse();
  expect(await screen.findByText(/Live updates are paused/)).toBeInTheDocument();

  await waitFor(() => expect(streams()).toHaveLength(2), { timeout: 3000 });
  act(() => streams()[1].onopen?.());
  expect(screen.queryByText(/Live updates are paused/)).toBeNull();
  streams()[1].emit("output", { hostId: "1", stream: "stdout", text: "up 3 days", truncated: false });
  expect(screen.getByLabelText("Output from web-01")).toHaveTextContent("up 3 days");
});

test("a run keeps its output when the stream reconnects and sends none again", async () => {
  replies["/api/v1/managed/operations/op-1"] = operation("Running", "Running");
  mount("/runs/op-1");
  const streams = () => FakeEventSource.at("/operations/op-1/events");
  await waitFor(() => expect(streams()).toHaveLength(1));
  streams()[0].emit("output", { hostId: "1", stream: "stdout", text: "up 3 days", truncated: false });
  // The browser reconnects by itself: the same source opens again.
  act(() => streams()[0].onopen?.());
  streams()[0].emit("operation", operation("Succeeded", "Succeeded"));
  streams()[0].emit("done");
  expect(streams()).toHaveLength(1);
  expect(screen.getByLabelText("Output from web-01")).toHaveTextContent("up 3 days");
});

test("a connection that stays away is said, one that is soon back is not", async () => {
  replies["/api/v1/managed/operations/op-1"] = operation("Running", "Running");
  mount("/runs/op-1");
  const run = () => FakeEventSource.at("/operations/op-1/events")[0];
  await waitFor(() => expect(run()).toBeDefined());
  await screen.findByRole("region", { name: "web-01" });
  const signedIn = () => asked.filter((p) => p === "/api/v1/me").length;
  const before = signedIn();
  vi.useFakeTimers();
  const paused = () => screen.queryByText(/Live updates are paused/);
  const pass = (ms: number) => act(() => vi.advanceTimersByTime(ms));
  try {
    // Each stream ends after a while, and the browser is back a second later.
    run().drop();
    pass(1500);
    act(() => run().onopen?.());
    pass(20_000);
    expect(paused()).toBeNull();

    // The server is gone: every new try of the browser fails too.
    run().drop();
    hostsStream().drop();
    for (let i = 0; i < 3; i++) {
      pass(1500);
      run().drop();
    }
    expect(paused()).toBeNull();
    pass(1000);
    expect(paused()).toBeInTheDocument();
    expect(FakeEventSource.at("/operations/op-1/events")).toHaveLength(1);
    expect(signedIn()).toBe(before);

    act(() => run().onopen?.());
    expect(paused()).toBeNull();
    pass(20_000);
    expect(paused()).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

test("a page that was left does not open its refused run stream again", async () => {
  replies["/api/v1/managed/operations/op-1"] = operation("Running", "Running");
  const page = mount("/runs/op-1");
  const streams = () => FakeEventSource.at("/operations/op-1/events");
  await waitFor(() => expect(streams()).toHaveLength(1));
  streams()[0].refuse();
  page.unmount();
  await new Promise((done) => setTimeout(done, 1200));
  expect(streams()).toHaveLength(1);
});
