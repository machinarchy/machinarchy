// The foot of the sidebar: what runs now and Rivet on a good day (124.3); the
// hosts opened last are in the search window (126.5).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "../App";

const HOSTS = "/api/v1/managed/hosts?limit=100";
const RUNNING = "/api/v1/managed/operations?limit=100&state=Running";

const host = (id: string, name: string, reason = "") => ({
  metadata: { id, name, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified" }] },
});
const run = (id: string, targets: Record<string, number>, task = "exec.run") => ({
  id,
  task,
  state: "Running",
  createdAt: new Date(Date.now() - 60_000).toISOString(),
  startedAt: new Date(Date.now() - 12_000).toISOString(),
  targets,
});

interface Server {
  hosts?: unknown[];
  running?: unknown[];
  /** Paths that answer 500. */
  broken?: string[];
  quiet?: boolean;
}

function serve({ hosts = [host("1", "web-01")], running = [], broken = [] }: Server = {}) {
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/version": { version: "0.50.0" },
    "/api/v1/environments": [],
    "/api/v1/managed/operations?limit=50": { items: [] },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/config-rollouts?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/workflows?limit=100": { items: [] },
    "/api/v1/managed/config-assignments?limit=100": { items: [] },
    [RUNNING]: { items: running },
    [HOSTS]: { items: hosts },
  };
  for (const h of hosts as ReturnType<typeof host>[]) replies[`/api/v1/managed/hosts/${h.metadata.id}`] = h;
  const asked: string[] = [];
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    if (path === "/healthz/ready") return new Response("{}");
    if (broken.some((b) => path.startsWith(b))) return new Response("{}", { status: 500 });
    const known = path in replies;
    return new Response(JSON.stringify(known ? replies[path] : { items: [] }), { status: 200 });
  });
  return { replies, asked };
}

function open(at = "/hosts") {
  localStorage.setItem("machinarchy.guide", "skipped");
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[at]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
const sidebar = () => within(screen.getByRole("navigation", { name: "Main" }));
const now = () => sidebar().queryByRole("link", { name: /^Running now/ });
const calm = () => sidebar().queryByText("Nothing needs you.");
/** The lists were read: the run list is the last one the foot needs. */
const settled = async (asked: string[]) => {
  await screen.findByRole("navigation", { name: "Main" });
  await waitFor(() => expect(asked).toContain(RUNNING));
  await new Promise((resolve) => setTimeout(resolve, 50));
};

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

test("one run: its kind, its time, a piece per host and how many are done", async () => {
  serve({ running: [run("r1", { Succeeded: 1, Failed: 1, Running: 1 })] });
  open();
  await waitFor(() => expect(now()).toBeInTheDocument());
  const card = now()!;
  expect(card).toHaveAttribute("href", "/runs/r1");
  expect(card).toHaveAccessibleName("Running now: Run a program, 2 of 3 hosts done, 1 failed");
  // Counted from the start (12 s ago), not from when it was asked for (60 s ago).
  expect(card).toHaveTextContent(/Running now[1-5]\d s/);
  expect([...card.querySelectorAll(".side-bar > span")].map((s) => s.className)).toEqual(["done", "danger", "working"]);
  expect(sidebar().queryByRole("link", { name: /more/ })).toBeNull();
  expect(calm()).toBeNull();
});

test("over 10 hosts one bar is filled by share", async () => {
  serve({ running: [run("r1", { Succeeded: 9, Running: 3 })] });
  open();
  await waitFor(() => expect(now()).toBeInTheDocument());
  const pieces = [...now()!.querySelectorAll<HTMLElement>(".side-bar.share > span")];
  expect(pieces.map((p) => [p.className, p.style.flexGrow])).toEqual([
    ["done", "9"],
    ["working", "3"],
  ]);
});

test("several runs: the newest and how many more", async () => {
  serve({ running: [run("r3", { Running: 1 }), run("r2", { Running: 1 }), run("r1", { Running: 1 })] });
  open();
  await waitFor(() => expect(now()).toHaveAttribute("href", "/runs/r3"));
  expect(sidebar().getByRole("link", { name: "and 2 more" })).toHaveAttribute("href", "/runs");
});

test("the kind of a run is text, its control characters spelled out", async () => {
  serve({ running: [run("r1", { Running: 1 }, "a‮b")] });
  open();
  await waitFor(() => expect(now()).toHaveTextContent("a\\u{202e}b"));
});

test("it is on every page, and small when the sidebar is collapsed", async () => {
  serve({ running: [run("r1", { Succeeded: 2, Running: 1 })] });
  localStorage.setItem("machinarchy.sidebar", "closed");
  open("/settings");
  const nav = within(await screen.findByRole("navigation", { name: "Settings" }));
  const card = await nav.findByRole("link", { name: /^Running now/ });
  expect(card).toHaveTextContent(/^2\/3$/);
  expect(card).toHaveAttribute("title", "Running now: Run a program");
});

test("on a good day Rivet says nothing needs you", async () => {
  const { asked } = serve();
  open();
  await settled(asked);
  await waitFor(() => expect(calm()).toBeInTheDocument());
  expect(sidebar().getByRole("img", { name: "Rivet resting on a crate" })).toHaveTextContent("zz");
  expect(now()).toBeNull();
});

test.each([
  ["a host needs the person", { hosts: [host("1", "web-01", "ConnectionRefused")] }],
  ["there are no hosts", { hosts: [] }],
  ["the hosts failed to load", { broken: [HOSTS] }],
  ["the running list failed to load", { broken: [RUNNING] }],
  ["an approval list failed to load", { broken: ["/api/v1/managed/config-rollouts"] }],
  ["something runs", { running: [run("r1", { Running: 1 })] }],
])("Rivet says nothing when %s", async (_name, server: Server) => {
  const { asked } = serve(server);
  open();
  await settled(asked);
  expect(calm()).toBeNull();
});

test("Quiet mode has no Rivet in the sidebar", async () => {
  localStorage.setItem("machinarchy.quiet", "on");
  const { asked } = serve();
  open();
  await settled(asked);
  expect(calm()).toBeNull();
});

test("a failed list of runs shows no run", async () => {
  const { asked } = serve({ broken: [RUNNING], running: [run("r1", { Running: 1 })] });
  open();
  await settled(asked);
  expect(now()).toBeNull();
});

const openSearch = async () => {
  await userEvent.click(await screen.findByRole("button", { name: /Search or jump to/ }));
  return within(screen.getByRole("dialog", { name: "Search or jump to" }));
};
const hostRows = (search: Awaited<ReturnType<typeof openSearch>>) =>
  search
    .getAllByRole("button")
    .map((b: HTMLElement) => b.textContent)
    .filter((text: string | null) => !text!.endsWith("Page"));

test("the sidebar lists no hosts", async () => {
  const { asked } = serve();
  localStorage.setItem("machinarchy.recent", "1");
  open();
  await settled(asked);
  expect(sidebar().queryByText("Recently opened")).toBeNull();
  expect(sidebar().queryByRole("link", { name: /web-01/ })).toBeNull();
  await waitFor(() => expect(calm()).toBeInTheDocument());
});

test("with nothing typed the search lists the hosts opened last, newest first, then the pages", async () => {
  const hosts = [host("1", "web-01"), host("2", "web-02", "HostKeyPendingApproval"), host("3", "db-1"), host("4", "db-2")];
  const { replies } = serve({ hosts });
  replies["/api/v1/managed/operations?limit=50"] = { items: [run("r9", { Running: 1 }, "shell.exec")] };
  localStorage.setItem("machinarchy.recent", "1,3,4");
  open("/hosts/2");
  await waitFor(() => expect(localStorage.getItem("machinarchy.recent")).toBe("2,1,3"));
  const search = await openSearch();
  await waitFor(() =>
    expect(hostRows(search)).toEqual(["web-02Waiting for key check", "web-01Healthy", "db-1Healthy"]),
  );
  const groups = () => [...screen.getByRole("dialog").querySelectorAll(".palette-group")].map((g) => g.textContent);
  expect(groups()).toEqual(["Recently opened", "Pages"]);
  // Every page fits after them.
  expect(search.getByRole("button", { name: /^Settings: Server/ })).toBeInTheDocument();

  await userEvent.type(search.getByRole("textbox"), "w");
  expect(groups()).not.toContain("Recently opened");
  expect(groups()).toContain("Hosts");
  expect(search.getAllByRole("button", { name: /web-01/ })).toHaveLength(1);
  expect(search.getByRole("button", { name: /db-2|web-02/ })).toBeInTheDocument();
});

test("Enter goes back to the last host, and the arrows cross the groups", async () => {
  serve({ hosts: [host("1", "web-01"), host("2", "db-1")] });
  localStorage.setItem("machinarchy.recent", "2");
  open("/runs");
  const user = userEvent.setup();
  let search = await openSearch();
  await waitFor(() => expect(search.getByRole("button", { name: /db-1/ })).toHaveClass("selected"));
  await user.keyboard("{ArrowDown}");
  expect(search.getByRole("button", { name: /^Hosts/ })).toHaveClass("selected");
  await user.keyboard("{ArrowUp}{Enter}");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(await screen.findByRole("heading", { level: 1, name: /db-1/ })).toBeInTheDocument();
  search = await openSearch();
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("a host the person can no longer see is not listed, and without any the search is as before", async () => {
  serve({ hosts: [host("1", "web-01")] });
  localStorage.setItem("machinarchy.recent", "9");
  open();
  const search = await openSearch();
  await waitFor(() => expect(search.getByRole("button", { name: /web-01/ })).toBeInTheDocument());
  expect(search.queryByText("Recently opened")).toBeNull();
  expect(search.getByText("Hosts", { selector: "p" })).toBeInTheDocument();
});

test("signing out forgets the opened hosts", async () => {
  serve();
  localStorage.setItem("machinarchy.recent", "1");
  const assign = vi.fn();
  vi.stubGlobal("location", { ...window.location, assign });
  open();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Your account" }));
  await user.click(screen.getByRole("button", { name: "Sign out" }));
  await waitFor(() => expect(assign).toHaveBeenCalled());
  expect(localStorage.getItem("machinarchy.recent")).toBeNull();
});
