// The results of a run: which host is open, which hosts are one row, what is said when there is no output.
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Operation } from "../api";
import { ShellContext } from "../components/Frame";
import { factRows } from "../run/FactsTable";
import { RunResults, resultRows } from "../run/RunResults";

type Output = Record<string, { stdout: string; stderr: string; truncated: boolean }>;
const target = (n: number, state = "Succeeded", exitCode: number | undefined = 0) => ({
  spec: { hostId: `h${n}`, displayName: `web-${String(n).padStart(2, "0")}` },
  state,
  result: { exitCode },
});
const said = (stdout: string, stderr = "", truncated = false) => ({ stdout, stderr, truncated });
const operation = (targets: ReturnType<typeof target>[], state = "PartiallySucceeded", task = "exec.run") =>
  ({ id: "op-1", spec: { task: { name: task, timeoutSeconds: 60 } }, status: { state, targets } }) as unknown as Operation;

let address = "";
function Address() {
  address = useLocation().search;
  return null;
}
function show(op: Operation, output: Output, { role = "operator", at = "/runs/op-1", finished = true } = {}) {
  const view = (o: Operation, out: Output) => (
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={[at]}>
        <ShellContext value={{ me: { id: 1, username: "olena", role }, hosts: [] } as never}>
          <RunResults operation={o} progress={{ operation: o, output: out, finished, withheld: false, lost: false }} />
          <Address />
        </ShellContext>
      </MemoryRouter>
    </QueryClientProvider>
  );
  const page = render(view(op, output));
  return (o: Operation, out: Output) => act(() => page.rerender(view(o, out)));
}
const rows = () => within(screen.getByRole("region", { name: "Hosts in this run" })).getAllByRole("button", { name: /web-|hosts/ });

beforeEach(() => vi.stubGlobal("fetch", async () => new Response("{}")));
afterEach(() => vi.unstubAllGlobals());

test("50 hosts with equal answers are a few rows, what failed first, and a row opens to its hosts", async () => {
  const targets = Array.from({ length: 50 }, (_, i) => (i === 20 || i === 30 || i === 40 ? target(i + 1, "Failed", 1) : target(i + 1)));
  const output: Output = Object.fromEntries(targets.map((t) => [t.spec.hostId, t.state === "Failed" ? said("", "Permission denied\n") : said("ok\n")]));
  show(operation(targets), output);
  expect(rows().map((r) => r.textContent)).toEqual([
    "3 hostsFailed · exit 1web-21, web-31, web-41Permission denied",
    "47 hostsDoneweb-01, web-02, web-03 and 44 more",
  ]);
  const answer = within(screen.getByRole("region", { name: "3 hosts" }));
  expect(answer.getByLabelText("Errors from 3 hosts")).toHaveTextContent("Permission denied");
  expect(answer.getByRole("link", { name: "web-31" })).toHaveAttribute("href", "/hosts/h31");
  // Each host on its own again.
  await userEvent.click(screen.getByRole("button", { name: "Group same results" }));
  expect(rows()).toHaveLength(50);
});

test("only the same state, exit code and output make one row, and a cut output stays apart", () => {
  const targets = [target(1), target(2), target(3, "Succeeded", 3), target(4, "Failed", 0), target(5), target(6)];
  const output: Output = { h1: said("a"), h2: said("a"), h3: said("a"), h4: said("a"), h5: said("a", "", true), h6: said("b") };
  expect(resultRows(targets as never, output, true).map((row) => row.map((t) => t.spec.hostId))).toEqual([["h4"], ["h1", "h2"], ["h3"], ["h5"], ["h6"]]);
});

test("hosts that failed for different reasons are not one row", () => {
  const because = (n: number, why: string) => ({ ...target(n, "Failed", undefined), result: { errorClass: "connect", explanation: { summary: "No connection.", why, next: "Look." } } });
  const targets = [because(1, "Port 22 is closed."), because(2, "No route."), because(3, "No route.")] as never[];
  expect(resultRows(targets, {}, true).map((row) => row.length)).toEqual([1, 2]);
  // Without output the list names the reason.
  show(operation(targets, "Failed"), {});
  expect(rows()[0]).toHaveTextContent("No connection.");
});

test("a run with few hosts lists each one", () => {
  show(operation([target(1), target(2), target(3, "Failed", 1)]), { h1: said("ok"), h2: said("ok"), h3: said("", "no") });
  expect(rows().map((r) => r.querySelector("strong")!.textContent)).toEqual(["web-03", "web-01", "web-02"]);
  expect(screen.getByRole("region", { name: "web-03" })).toBeInTheDocument();
});

test("the open host stays while others finish, and moves only to one that fails", () => {
  const running = [target(1, "Running", undefined), target(2, "Running", undefined), target(3, "Pending", undefined)];
  const next = show(operation(running, "Running"), {}, { finished: false });
  const listed = () => rows().map((r) => r.querySelector("strong")!.textContent);
  expect(within(screen.getByRole("region", { name: "web-01" })).getByText("Nothing printed so far.")).toBeInTheDocument();
  next(operation([target(1), target(2, "Running", undefined), target(3, "Pending", undefined)], "Running"), { h1: said("ok") });
  expect(screen.getByRole("region", { name: "web-01" })).toBeInTheDocument();
  expect(listed()).toEqual(["web-01", "web-02", "web-03"]);
  next(operation([target(1), target(2, "Failed", 1), target(3, "Pending", undefined)], "Running"), { h1: said("ok") });
  expect(screen.getByRole("region", { name: "web-02" })).toBeInTheDocument();
});

test("the host whose error is being read stays open when one above it fails too", () => {
  const next = show(operation([target(1, "Running", undefined), target(2, "Failed", 1)], "Running"), {}, { finished: false });
  expect(screen.getByRole("region", { name: "web-02" })).toBeInTheDocument();
  next(operation([target(1, "Failed", 1), target(2, "Failed", 1)], "Failed"), {});
  expect(screen.getByRole("region", { name: "web-02" })).toBeInTheDocument();
});

test("the newest lines stay in view while a host prints, until somebody scrolls up", () => {
  const height = vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(500);
  const running = operation([target(1, "Running", undefined)], "Running");
  const next = show(running, { h1: said("a\n") }, { finished: false });
  const pre = screen.getByLabelText("Output from web-01");
  expect(pre.scrollTop).toBe(500);
  height.mockReturnValue(900);
  next(running, { h1: said("a\nb\n") });
  expect(pre.scrollTop).toBe(900);
  pre.scrollTop = 0;
  fireEvent.scroll(pre);
  height.mockReturnValue(1200);
  next(running, { h1: said("a\nb\nc\n") });
  expect(pre.scrollTop).toBe(0);
  height.mockRestore();
});

test("the address keeps the picked host, and the arrow keys go through the list", async () => {
  show(operation([target(1), target(2), target(3, "Failed", 1)]), {}, { at: "/runs/op-1?host=h2" });
  expect(screen.getByRole("region", { name: "web-02" })).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: /^web-03/ }));
  expect(address).toBe("?host=h3");
  await userEvent.keyboard("{ArrowDown}");
  expect(screen.getByRole("button", { name: /^web-01/ })).toHaveFocus();
  expect(screen.getByRole("region", { name: "web-01" })).toBeInTheDocument();
  expect(address).toBe("?host=h1");
});

test("a run on one host has no list beside its output", () => {
  show(operation([target(1)], "Succeeded"), { h1: said("ok") });
  expect(screen.queryByRole("region", { name: "Hosts in this run" })).toBeNull();
  expect(screen.getByLabelText("Output from web-01")).toHaveTextContent("ok");
});

test("without output it says why", () => {
  const next = show(operation([target(1)], "Succeeded"), {});
  expect(screen.getByText("It printed nothing.")).toBeInTheDocument();
  next(operation([target(1, "Pending", undefined)], "PendingApproval"), {});
  expect(screen.getByText("Nothing has run yet. It starts when the run is approved.")).toBeInTheDocument();
  next(operation([{ ...target(1), outputExpired: true } as never], "Succeeded"), {});
  expect(screen.getByText("The output is no longer kept.")).toBeInTheDocument();
  next(operation([target(1, "Cancelled", undefined)], "Cancelled"), {});
  expect(screen.getByText("Nothing was printed before it was cancelled.")).toBeInTheDocument();
  next(operation([target(1, "Lost", undefined)], "Lost"), {});
  expect(screen.getByText("No output came back.")).toBeInTheDocument();
  // It did not start, and the explanation says so.
  const explanation = { summary: "No connection.", ran: "no", why: "Port 22 is closed.", next: "Open it." };
  next(operation([{ ...target(1, "Failed", undefined), result: { explanation } } as never], "Failed"), {});
  expect(screen.getByText("No connection.")).toBeInTheDocument();
  expect(screen.queryByText("It printed nothing.")).toBeNull();
});

test("a finished run says nothing about missing output before all of it has arrived", () => {
  show(operation([target(1)], "Succeeded"), {}, { finished: false });
  expect(screen.queryByText("It printed nothing.")).toBeNull();
});

test("a reader is told why there is no output", () => {
  show(operation([target(1)], "Succeeded"), {}, { role: "reader" });
  expect(screen.getByText("Output is shown to operators and owners.")).toBeInTheDocument();
  expect(screen.queryByText("It printed nothing.")).toBeNull();
});

const facts = {
  hostname: "web-01",
  os: { platform: "linux", name: "Ubuntu 24.04 LTS", version: "24.04", kernel: "6.8.0" },
  architecture: "amd64",
  logical_cpus: 4,
  memory: { total_bytes: 8 * 1024 ** 3, available_bytes: 6 * 1024 ** 3 },
  uptime_seconds: 3_542_400,
  disks: [{ mount: "/", total_bytes: 100 * 1024 ** 3, available_bytes: 25 * 1024 ** 3 }],
  interfaces: [
    { name: "eth0", up: true, addresses: ["10.0.1.1/24"] },
    { name: "eth1", up: false, addresses: ["10.0.9.9/24"] },
  ],
};

test("the details of a host are a table, with what it sent folded away", () => {
  show(operation([target(1)], "Succeeded", "system.facts"), { h1: said(JSON.stringify(facts)) });
  const answer = within(screen.getByRole("region", { name: "web-01" }));
  expect(answer.getByText("Ubuntu 24.04 LTS")).toBeInTheDocument();
  expect(answer.getByText("75% of 100.0 GiB")).toBeInTheDocument();
  expect(answer.getByText("eth0 10.0.1.1/24")).toBeInTheDocument();
  expect(answer.getByText("41 days")).toBeInTheDocument();
  expect(answer.getByText("As the host sent it").closest("details")).not.toHaveAttribute("open");
});

test.each(["not json", "[]", "{}", "null", '{"os":3,"disks":7,"interfaces":[null,{"up":true,"addresses":"x"}],"memory":"much"}'])(
  "%s from a host does not break the page",
  (text) => {
    show(operation([target(1)], "Succeeded", "system.facts"), { h1: said(text) });
    expect(screen.getByRole("region", { name: "web-01" })).toBeInTheDocument();
    expect(factRows(text)?.length ?? 0).toBe(0);
  },
);

test("what a host prints is text, never markup", () => {
  show(operation([target(1, "Failed", 1), target(2)]), { h1: said("", "<img src=x>\nmore") });
  expect(document.querySelector("img")).toBeNull();
  expect(rows()[0]).toHaveTextContent("<img src=x>");
});
