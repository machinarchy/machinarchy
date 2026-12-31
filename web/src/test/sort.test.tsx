// Hosts and Runs sorted by a column (137.1): the order is in the address, and a
// list that is loaded only in part says so.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const ready = (status: string, reason: string) => [{ type: "Ready", status, reason }];
const host = (name: string, seen: string | undefined, conditions: unknown, agent = false) => ({
  metadata: { id: name, name },
  spec: agent ? {} : { accessTarget: { endpoint: "10.0.0.1:22" } },
  status: { conditions, lastObservedAt: seen },
});
const hosts = [
  host("alpha", "2026-12-01T00:00:00Z", ready("True", "SSHVerified")),
  host("bravo", undefined, ready("Unknown", "ProbePending")),
  host("delta", "2026-12-03T00:00:00Z", ready("False", "ConnectionRefused"), true),
  host("zulu", "2026-12-02T00:00:00Z", ready("True", "SSHVerified"), true),
];
const run = (id: string, title: string, state: string, day: number, count: number, seconds?: number) => ({
  id,
  task: "exec.run",
  title,
  state,
  createdAt: `2026-12-0${day}T00:00:00Z`,
  startedAt: seconds === undefined ? undefined : `2026-12-0${day}T00:00:00Z`,
  finishedAt: seconds === undefined ? undefined : new Date(Date.UTC(2026, 11, day) + seconds * 1000).toISOString(),
  targets: { Succeeded: count },
  createdBy: { userId: 1 },
});
const newest = [run("r4", "uptime", "PendingApproval", 9, 1), run("r3", "df -h", "Succeeded", 8, 5, 9), run("r2", "free -m", "Failed", 7, 2, 100)];
const older = [run("r1", "apt update", "Succeeded", 6, 9, 50)];

let more: boolean;
let list: unknown[];
let at = "";

beforeEach(() => {
  more = false;
  list = hosts;
  localStorage.setItem("machinarchy.guide", "skipped");
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    const reply = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });
    if (path === "/api/v1/me") return reply({ id: 1, username: "maria", role: "owner" });
    if (path === "/api/v1/environments") return reply([]);
    if (path.startsWith("/api/v1/managed/hosts?limit=100")) return reply({ items: list });
    if (path.startsWith("/api/v1/managed/operations?limit=50")) {
      if (path.includes("cursor=")) return reply({ items: older });
      return reply({ items: newest, nextCursor: more ? "c" : undefined });
    }
    return new Response("{}", { status: 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function Where() {
  const location = useLocation();
  at = location.pathname + location.search;
  return null;
}

async function open(path: string, name: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
        <Where />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  const table = within(await screen.findByRole("table", { name }));
  return {
    rows: () => table.getAllByRole("link").map((link) => link.textContent!.split(" ")[0]),
    press: (column: string) => userEvent.click(within(table.getByRole("columnheader", { name: column })).getByRole("button")),
    order: (column: string) => table.getByRole("columnheader", { name: column }).getAttribute("aria-sort"),
    sorted: () => table.getAllByRole("columnheader").filter((th) => th.hasAttribute("aria-sort")).map((th) => th.textContent),
  };
}

test("Hosts starts with who needs you; a column sorts it one way, the other way, and back", async () => {
  const { rows, press, order, sorted } = await open("/hosts", "Hosts");
  expect(rows()).toEqual(["delta", "alpha", "bravo", "zulu"]);
  expect(sorted()).toEqual([]);

  await press("Host");
  expect(rows()).toEqual(["alpha", "bravo", "delta", "zulu"]);
  expect(order("Host")).toBe("ascending");
  expect(at).toBe("/hosts?sort=host");

  await press("Host");
  expect(rows()).toEqual(["zulu", "delta", "bravo", "alpha"]);
  expect(order("Host")).toBe("descending");
  expect(at).toBe("/hosts?sort=-host");

  await press("Host");
  expect(rows()).toEqual(["delta", "alpha", "bravo", "zulu"]);
  expect(at).toBe("/hosts");
});

test("a host that was never seen is last both ways, and only one column says that it is sorted", async () => {
  const { rows, press, sorted } = await open("/hosts?sort=host", "Hosts");
  await press("Last seen");
  expect(rows()).toEqual(["delta", "zulu", "alpha", "bravo"]);
  expect(sorted()).toEqual(["Last seen"]);
  await press("Last seen");
  expect(rows()).toEqual(["alpha", "zulu", "delta", "bravo"]);
});

test("equal hosts keep the order of the start, and the state goes from who needs you to healthy", async () => {
  const { rows, press } = await open("/hosts?sort=via", "Hosts");
  expect(rows()).toEqual(["delta", "zulu", "alpha", "bravo"]);
  await press("State");
  expect(rows()).toEqual(["delta", "bravo", "alpha", "zulu"]);
});

test("the order stays with a filter, when it is cleared, and in a copied link", async () => {
  const { rows } = await open("/hosts?sort=-host&view=agent", "Hosts");
  expect(rows()).toEqual(["zulu", "delta"]);
  await userEvent.click(screen.getByRole("button", { name: /^Needs you \d/ }));
  expect(at).toBe("/hosts?sort=-host&view=needs");
  await userEvent.type(screen.getByLabelText("Filter hosts"), "nothing");
  await userEvent.click(screen.getByRole("button", { name: "Clear filter" }));
  expect(at).toBe("/hosts?sort=-host");
  expect(rows()).toEqual(["zulu", "delta", "bravo", "alpha"]);
  await userEvent.click(screen.getByRole("button", { name: "Needs you first" }));
  expect(at).toBe("/hosts");
});

test("an order that does not exist is the start", async () => {
  const { rows, sorted } = await open("/hosts?sort=constructor", "Hosts");
  expect(rows()).toEqual(["delta", "alpha", "bravo", "zulu"]);
  expect(sorted()).toEqual([]);
});

test("a list of hosts that was cut says that only those are sorted", async () => {
  list = Array.from({ length: 2000 }, (_, n) => host(`h${n}`, undefined, ready("True", "SSHVerified")));
  // One answer with all of them stands for the 20 pages that the list reads at most.
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts?q=h1999&sort=host"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText(/Only the first 2000 hosts are loaded/)).toBeInTheDocument();
});

test("Runs starts with the newest, says so, and sorts by what each column shows", async () => {
  const { rows, press, sorted, order } = await open("/runs", "Runs");
  expect(rows()).toEqual(["uptime", "df", "free"]);
  expect(order("Started")).toBe("descending");
  expect(screen.getByText(/newest first/)).toBeInTheDocument();

  await press("Hosts");
  expect(rows()).toEqual(["df", "free", "uptime"]);
  expect(at).toBe("/runs?sort=-hosts");
  expect(sorted()).toEqual(["Hosts"]);
  expect(screen.queryByText(/ran or will run, newest first/)).toBeNull();

  await press("Took");
  expect(rows()).toEqual(["free", "df", "uptime"]);
  await press("Result");
  expect(rows()).toEqual(["uptime", "free", "df"]);

  await press("Started");
  expect(at).toBe("/runs");
  await press("Started");
  expect(rows()).toEqual(["free", "df", "uptime"]);
  expect(at).toBe("/runs?sort=started");
  await press("Started");
  expect(at).toBe("/runs");
});

test("Runs that are loaded only in part say so, until all are there", async () => {
  more = true;
  const { rows, press } = await open("/runs", "Runs");
  expect(screen.queryByText(/are sorted/)).toBeNull();
  await press("Run");
  expect(rows()).toEqual(["df", "free", "uptime"]);
  expect(screen.getByText("Only the newest 3 are loaded and sorted. Older runs are not in this order yet.")).toBeInTheDocument();

  await userEvent.click(screen.getByRole("button", { name: "Show older runs" }));
  await waitFor(() => expect(rows()).toEqual(["apt", "df", "free", "uptime"]));
  expect(screen.queryByText(/are loaded and sorted/)).toBeNull();
});

test("clearing the filters of Runs keeps the order", async () => {
  await open("/runs?view=failed&sort=-took", "Runs");
  await userEvent.click(screen.getByRole("button", { name: "Clear filters" }));
  expect(at).toBe("/runs?sort=-took");
});

test("on a phone one field has every order, also of the columns that are not shown", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
  const { rows } = await open("/hosts", "Hosts");
  const field = screen.getByLabelText("Sort");
  expect(field).toHaveDisplayValue("Needs you first, then by name");
  expect(within(field).getAllByRole("option")).toHaveLength(9);
  await userEvent.selectOptions(field, "Last seen, newest first");
  expect(rows()).toEqual(["delta", "zulu", "alpha", "bravo"]);
  expect(at).toBe("/hosts?sort=-seen");
  await userEvent.selectOptions(field, "Needs you first, then by name");
  expect(at).toBe("/hosts");
});

test("on a phone the field of Runs starts with the newest, once", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
  const { rows } = await open("/runs?sort=-took", "Runs");
  const field = screen.getByLabelText("Sort");
  expect(field).toHaveDisplayValue("Took, longest first");
  expect(rows()).toEqual(["free", "df", "uptime"]);
  expect(within(field).getAllByRole("option")).toHaveLength(12);
  await userEvent.selectOptions(field, "Newest first");
  expect(at).toBe("/runs");
});

test("on a wide screen the heads sort, and there is no field", async () => {
  await open("/hosts", "Hosts");
  expect(screen.queryByLabelText("Sort")).toBeNull();
});
