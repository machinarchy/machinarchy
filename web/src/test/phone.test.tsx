// What is different on a phone, and rows that say one thing for many hosts.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { ConfigPlan, Me, Operation } from "../api";
import { App } from "../App";
import { ShellContext } from "../components/Frame";
import { Table } from "../components/Table";
import { PlanChanges } from "../config/PlanChanges";
import type { RunProgress } from "../live";
import { Items } from "../run/Approval";
import { RunResults } from "../run/RunResults";

const phone = (is = true) => vi.stubGlobal("matchMedia", (query: string) => ({ matches: is && query.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
const scrolled = vi.fn();
beforeEach(() => vi.stubGlobal("scrollBy", scrolled));
afterEach(() => {
  scrolled.mockClear();
  vi.unstubAllGlobals();
});

test("each cell of a table carries the name of its column", () => {
  const rows = (state: string) => (
    <Table label="Things">
      <thead>
        <tr>
          <th>Name</th>
          <th>State</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td>a</td>
          <td>{state}</td>
        </tr>
      </tbody>
    </Table>
  );
  const { rerender } = render(rows("on"));
  rerender(rows("off"));
  expect(within(screen.getByRole("table", { name: "Things" })).getByText("off")).toHaveAttribute("data-column", "State");
});

const target = (id: string, state: string) => ({ spec: { hostId: id, displayName: `web-0${id}` }, state });
const operation = (state: string, ...targets: ReturnType<typeof target>[]) => ({ id: "op-1", status: { state, targets }, spec: { task: { name: "exec.run", input: { argv: ["uptime"] }, timeoutSeconds: 60 } } }) as unknown as Operation;
const output = { "1": { stdout: "", stderr: "no such unit", truncated: false }, "2": { stdout: "all fine", stderr: "", truncated: false } };
function results(op: Operation) {
  const me = { id: 1, username: "olena", role: "operator" } as Me;
  render(
    <ShellContext.Provider value={{ me } as never}>
      <MemoryRouter>
        <RunResults operation={op} progress={{ output, lost: false, finished: true } as unknown as RunProgress} />
      </MemoryRouter>
    </ShellContext.Provider>,
  );
}

test("on a phone the answer opens under its host, and a second tap closes it", async () => {
  phone();
  results(operation("PartiallySucceeded", target("1", "Failed"), target("2", "Succeeded")));
  const user = userEvent.setup();
  const row = (name: RegExp) => screen.getByRole("button", { name });
  // What failed is open from the start.
  expect(row(/^web-01/)).toHaveAttribute("aria-expanded", "true");
  expect(within(row(/^web-01/).closest("li")!).getByText("no such unit")).toBeInTheDocument();
  expect(screen.queryByText("all fine")).toBeNull();

  await user.click(row(/^web-02/));
  expect(row(/^web-01/)).toHaveAttribute("aria-expanded", "false");
  const second = within(row(/^web-02/).closest("li")!);
  expect(second.getByText("all fine")).toBeInTheDocument();
  // The row says the name and the state, so the answer has only the way to the host.
  expect(second.getByRole("link", { name: "Open web-02" })).toHaveAttribute("href", "/hosts/2");
  // The tapped host stays where it was on the screen.
  expect(scrolled).toHaveBeenCalledTimes(1);

  await user.click(row(/^web-02/));
  expect(row(/^web-02/)).toHaveAttribute("aria-expanded", "false");
  expect(screen.queryByText("all fine")).toBeNull();
});

test("on a phone a run that waits for approval has no list of hosts without answers", () => {
  phone();
  results(operation("PendingApproval", target("1", "Pending"), target("2", "Pending")));
  expect(screen.queryByRole("region", { name: "Hosts in this run" })).toBeNull();
});

test("on a phone the host and the days of the Runs list are folded away until one is chosen", async () => {
  phone();
  const run = { id: "op-1", task: "exec.run", state: "Succeeded", createdAt: new Date().toISOString(), targets: { Succeeded: 1 } };
  vi.stubGlobal("fetch", async (path: string) => {
    const reply = path === "/api/v1/me" ? { id: 1, username: "maria", role: "owner" } : path === "/api/v1/environments" || path === "/api/v1/members" ? [] : path.includes("/operations?limit") ? { items: [run] } : { items: [] };
    return new Response(JSON.stringify(reply));
  });
  const open = (path: string) =>
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[path]}>
          <App />
        </MemoryRouter>
      </QueryClientProvider>,
    );
  const first = open("/runs");
  expect((await screen.findByText("Host and days")).closest("details")).not.toHaveAttribute("open");
  first.unmount();
  open("/runs?from=2026-12-01");
  expect((await screen.findByText("Host and days")).closest("details")).toHaveAttribute("open");
});

type Host = ConfigPlan["hosts"][number];
const file = (changes: object[]) => ({ id: "site", type: "file", status: "drifted", changes }) as NonNullable<Host["items"]>[number];
const pkg = (status: string, more = {}) => ({ id: "nginx", type: "package", status, ...more }) as NonNullable<Host["items"]>[number];
const planned = (name: string, ...items: NonNullable<Host["items"]>): Host => ({ hostId: name, name, state: "observed", items });
const mode = { property: "mode", from: "0600", to: "0644" };

test("the same change on many hosts is one row of a plan, in the order of the configuration", () => {
  const many = Array.from({ length: 50 }, (_, i) => planned(`web-${i + 1}`, pkg(i < 2 ? "drifted" : "compliant", i < 2 ? { changes: [{ property: "state", from: "absent", to: "present" }] } : {}), file([{ property: "content" }, mode])));
  // The first host already has the package, so it does not decide the order.
  render(<PlanChanges hosts={[...many.slice(2), ...many.slice(0, 2)]} />);
  const [, first, second, ...more] = within(screen.getByRole("table", { name: "What would change" })).getAllByRole("row");
  expect(more).toHaveLength(0);
  expect(first).toHaveTextContent("package nginxstate: absent → presentweb-1, web-2");
  expect(second).toHaveTextContent("file sitecontent: differentmode: 0600 → 0644all 50 hosts");
  expect(within(second).getByText("all 50 hosts").closest("details")).not.toHaveAttribute("open");
  // The server never says what a file holds, and the page says why.
  expect(screen.getByText(/not shown, because it can be a secret/)).toBeInTheDocument();
});

test("a plan says why an item could not be checked and who else manages it", () => {
  render(<PlanChanges hosts={[planned("web-1", pkg("failed", { error: { class: "permission_denied", message: "needs root\u202e" }, conflicts: [{ assignmentName: "base", otherItemId: "web-server" }] }), file([mode]))]} />);
  const [, first] = screen.getAllByRole("row");
  expect(first).toHaveTextContent("Could not be checked: needs root\\u{202e}");
  expect(first).toHaveTextContent("also in assignment base, item web-server");
  expect(screen.queryByText(/not shown, because/)).toBeNull();
});

test("an approval names once what is the same on several hosts, and what is right already last", () => {
  const hosts = [planned("web-1", pkg("compliant")), planned("web-2", pkg("drifted", { changes: [{ property: "content" }] })), planned("web-3", pkg("drifted", { changes: [{ property: "content" }] }))];
  render(<Items items={[{ id: "nginx", type: "package", spec: {} }]} hosts={hosts.map((h) => ({ hostId: h.hostId, displayName: h.name }))} plan={{ id: "p", state: "complete", configurationId: "c", revision: 1, hosts }} />);
  const [first, second, ...more] = screen.getAllByRole("group", { name: /^Changes on/ });
  expect(more).toHaveLength(0);
  expect(first).toHaveTextContent("Would change: web-2, web-3content: different");
  expect(second).toHaveTextContent("Already right: web-1");
});
