// A page that lost the server says so, and how old what it shows is.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

class FakeEventSource {
  static readonly CLOSED = 2;
  static all: FakeEventSource[] = [];
  readyState = 1;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(readonly url: string) {
    FakeEventSource.all.push(this);
  }
  addEventListener() {}
  close() {
    this.readyState = FakeEventSource.CLOSED;
  }
  refuse() {
    this.readyState = FakeEventSource.CLOSED;
    act(() => this.onerror?.());
  }
}

const HOSTS = "/api/v1/managed/hosts?limit=100";
const host = (name: string) => ({
  metadata: { id: name, name, labels: {}, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
});

let down: false | "gone" | "proxy" | "database";
let hosts: unknown[];
/** Holds the next answer with the hosts until it is called. */
let hold: Promise<void> | undefined;

beforeEach(() => {
  down = false;
  hosts = [host("web-01")];
  hold = undefined;
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal("fetch", async (path: string) => {
    const answer = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (down === "gone") throw new TypeError("Failed to fetch");
    if (down === "proxy") return answer({}, 502);
    if (path === "/healthz/ready") return answer({}, down === "database" ? 503 : 200);
    if (path === "/api/v1/version") return answer({ version: "0.67.0" });
    if (down === "database") return answer({ error: "database is gone" }, 500);
    if (path === "/api/v1/me") return answer({ id: 1, username: "maria", role: "owner" });
    if (path === "/api/v1/environments") return answer([]);
    if (path === HOSTS) {
      const now = hosts;
      await hold;
      return answer({ items: now });
    }
    return answer({}, 404);
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function open() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("link", { name: "web-01" });
  await screen.findByText("Server ok");
}
const stream = () => FakeEventSource.all.filter((s) => s.url.includes("/hosts/events")).at(-1)!;
const notice = () => screen.queryByRole("region", { name: "Connection" });
const check = () => act(() => void window.dispatchEvent(new Event("offline")));

test.each([
  ["gone", "No connection to the server"],
  ["proxy", "No connection to the server"],
  ["database", "The server is not ready"],
] as const)("a server that is %s: the page says so and since when nothing is new", async (how, says) => {
  await open();
  expect(notice()).toBeNull();
  down = how;
  stream().refuse();
  await waitFor(() => expect(notice()).toHaveTextContent(says));
  expect(notice()).toHaveTextContent(/What you see is from .+ or earlier/);
  expect(notice()!.querySelector("time")).toHaveAttribute("datetime");
  // What was read stays.
  expect(screen.getByRole("link", { name: "web-01" })).toBeInTheDocument();
});

test("the notice goes by itself, and only after the page was read again", async () => {
  await open();
  down = "gone";
  stream().refuse();
  await waitFor(() => expect(notice()).not.toBeNull());

  down = false;
  hosts = [host("web-02")];
  let release = () => {};
  hold = new Promise((done) => (release = done));
  // Nobody does anything: the next try finds the server.
  await screen.findByText("Server ok", undefined, { timeout: 8000 });
  expect(screen.getByRole("link", { name: "web-01" })).toBeInTheDocument();
  expect(notice()).not.toBeNull();

  act(release);
  await waitFor(() => expect(notice()).toBeNull());
  expect(screen.getByRole("link", { name: "web-02" })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "web-01" })).toBeNull();
}, 15_000);

test("a computer that goes offline is noticed at once", async () => {
  await open();
  down = "gone";
  const online = vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
  check();
  await waitFor(() => expect(notice()).not.toBeNull());
  expect(screen.getByText("Server not reachable")).toBeInTheDocument();
  down = false;
  online.mockReturnValue(true);
  act(() => void window.dispatchEvent(new Event("online")));
  await waitFor(() => expect(notice()).toBeNull());
});

test("without the stream alone there is no notice, and the hosts are read again", async () => {
  await open();
  hosts = [host("web-03")];
  stream().refuse();
  expect(await screen.findByRole("link", { name: "web-03" })).toBeInTheDocument();
  expect(notice()).toBeNull();
});

test("a server that does not answer at all counts as gone", async () => {
  await open();
  const answers = globalThis.fetch;
  vi.stubGlobal("fetch", (path: string, init?: RequestInit) =>
    path === "/healthz/ready"
      ? new Promise((_, refuse) => init?.signal?.addEventListener("abort", () => refuse(new DOMException("timed out", "TimeoutError"))))
      : answers(path, init),
  );
  stream().refuse();
  await waitFor(() => expect(notice()).not.toBeNull(), { timeout: 14_000 });
}, 20_000);
