// What follows the button in the Run window: waiting, running, how it ended, and
// trying again where it failed.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Operation, RunForecast } from "../api";
import { App } from "../App";

const RUNS = "/api/v1/managed/operations";
const ID = "0d8d9e51-1111-4222-8333-444455556666";

class Stream {
  static readonly CLOSED = 2;
  static all: Stream[] = [];
  readyState = 1;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  private listeners: Record<string, (event: { data: string }) => void> = {};
  constructor(readonly url: string) {
    Stream.all.push(this);
  }
  addEventListener(name: string, listener: (event: { data: string }) => void) {
    this.listeners[name] = listener;
  }
  close() {
    this.readyState = Stream.CLOSED;
  }
  emit(name: string, data: unknown = {}) {
    act(() => this.listeners[name]?.({ data: JSON.stringify(data) }));
  }
  refuse() {
    this.readyState = Stream.CLOSED;
    act(() => this.onerror?.());
  }
}

type Target = Operation["status"]["targets"][number];
const host = (id: string, name: string, reason = "") => ({
  metadata: { id, name, labels: {}, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified" }] },
});
const target = (n: number, state: string, result?: Target["result"]): Target => ({ spec: { hostId: String(n), displayName: `web-0${n}` }, state, result });
const run = (state: string, targets: Target[], more: Partial<Operation["status"]> = {}): Operation => ({
  id: ID,
  createdAt: new Date().toISOString(),
  startedAt: ["PendingApproval", "Queued"].includes(state) || more.approval ? undefined : new Date(Date.now() - 4000).toISOString(),
  createdBy: { userId: 1 },
  spec: { task: { name: "exec.run", input: { argv: ["systemctl", "restart", "nginx"], detach: true }, timeoutSeconds: 30 }, concurrency: targets.length },
  status: { state, targets, ...more },
});

let hosts: ReturnType<typeof host>[];
let answer: Operation;
let afterCancel: Operation;
let forecast: RunForecast;
let gone: string[];
let sent: Record<string, unknown>[];
let cancelled: number;
let role: string;

beforeEach(() => {
  hosts = [1, 2, 3, 4, 5].map((n) => host(String(n), `web-0${n}`));
  answer = run("Queued", [target(1, "Pending"), target(2, "Pending")]);
  afterCancel = run("CancelRequested", []);
  forecast = { allowed: true, needsApproval: false, approver: "other", waitSeconds: 3600 };
  gone = [];
  sent = [];
  cancelled = 0;
  role = "owner";
  Stream.all = [];
  ahead = 0;
  const now = performance.now.bind(performance);
  vi.spyOn(performance, "now").mockImplementation(() => now() + ahead);
  vi.stubGlobal("EventSource", Stream);
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
    const body = init?.body && JSON.parse(String(init.body));
    if (path === `${RUNS}/preview`) {
      const ids: string[] = body.targets.include ?? [];
      return json(200, { hosts: hosts.filter((h) => ids.includes(h.metadata.id)), unknownIncludes: ids.filter((id) => gone.includes(id)), targetsHash: `hash-${ids.join()}`, run: body.run && forecast });
    }
    if (path === `${RUNS}/${ID}/cancel`) {
      cancelled++;
      return json(200, afterCancel);
    }
    if (init?.method === "POST") {
      sent.push(body);
      return json(202, answer);
    }
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role },
      "/api/v1/users": [{ id: 1, username: "maria", role: "owner" }, { id: 2, username: "olena", role: "owner" }],
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: hosts },
      "/api/v1/managed/run-templates?limit=100": { items: [] },
    };
    return json(path in replies ? 200 : 404, replies[path] ?? {});
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

let ahead: number;
/** A second later: what has just appeared takes clicks by then. */
const settled = () => void (ahead += 1000);
/** Somebody who looks first. */
const press = (button: HTMLElement) => {
  settled();
  return userEvent.click(button);
};
const stream = () => Stream.all.filter((s) => s.url.includes(`/operations/${ID}/`)).at(-1)!;
const output = (n: number, text: string, more = {}) => stream().emit("output", { hostId: String(n), stream: "stdout", text, truncated: false, ...more });

/** Sends "systemctl restart nginx" on the first hosts and gives the window. */
async function send(count = 2, button: string | RegExp = /^Run on/, before?: (drawer: ReturnType<typeof within>) => Promise<void>) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("link", { name: "web-01" });
  for (let n = 1; n <= count; n++) await userEvent.click(screen.getByRole("checkbox", { name: `Select web-0${n}` }));
  await userEvent.click(screen.getByRole("button", { name: /^Run on/ }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.type(drawer.getByRole("combobox", { name: "Command or template" }), "systemctl restart nginx");
  await before?.(drawer);
  await userEvent.click(await drawer.findByRole("button", { name: button }));
  await waitFor(() => expect(Stream.all.some((s) => s.url.includes(ID))).toBe(true));
  return drawer;
}
type Drawer = Awaited<ReturnType<typeof send>>;
const title = (drawer: Drawer) => drawer.getByRole("heading", { level: 2 }).textContent;
const card = (drawer: Drawer, name: string | RegExp) => within(drawer.getByRole("region", { name }));
const until = new Date(Date.now() + 3_600_000).toISOString();
const waiting = () => run("PendingApproval", [target(1, "Pending"), target(2, "Pending")], { approval: { expiresAt: until } });
const failure = { exitCode: 1 };

test("a waiting run says who decides and until when, and starts by itself once approved", async () => {
  answer = waiting();
  const drawer = await send();
  expect(title(drawer)).toBe("Waiting for approval");
  const approval = card(drawer, "Approval");
  expect(approval.getByText("Another owner has to say yes")).toBeInTheDocument();
  expect(approval.getByText(/Nothing has started/).querySelector("time")).toHaveAttribute("datetime", until);
  expect(approval.queryByText(/asked for this yourself/)).toBeNull();
  expect(approval.getByRole("button", { name: "Copy a link for them" })).toBeInTheDocument();
  expect(drawer.getAllByText("Not started")).toHaveLength(2);

  stream().emit("operation", run("Running", [target(1, "Running"), target(2, "Pending")]));
  expect(title(drawer)).toBe("Running on 2 hosts");
  expect(drawer.queryByRole("region", { name: "Approval" })).toBeNull();
  expect(drawer.getByText("You can close this. It keeps running.")).toBeInTheDocument();
});

test("a run held by choice says that it can be cancelled and run without asking", async () => {
  answer = waiting();
  const drawer = await send(2, "Ask for approval", async (d) => press(await d.findByRole("switch", { name: "Ask for approval first" })));
  expect(sent[0]).toMatchObject({ askApproval: true });
  expect(drawer.getByText(/you can cancel it and run without asking/)).toBeInTheDocument();
});

test.each([
  ["Rejected", { expiresAt: until, decision: "rejected", decidedByUserId: 2, note: "Not before 18:00" }, "Rejected: nothing ran.", /They wrote: Not before 18:00/],
  ["Nobody answered in time", { expiresAt: until, decision: "expired" }, "Nobody decided in time: nothing ran.", undefined],
  ["This run was cancelled", { expiresAt: until }, "Cancelled before it started: nothing ran.", undefined],
])("%s: the open window says so and leads back to the filled form", async (heading, approval, says, more) => {
  answer = waiting();
  const drawer = await send(2, /^Run on/, async (d) => userEvent.type(d.getByRole("textbox", { name: /Why/ }), "new certificate"));
  stream().emit("operation", run("Cancelled", [target(1, "Cancelled"), target(2, "Cancelled")], { approval }));
  stream().emit("done");
  expect(title(drawer)).toBe(heading);
  expect(drawer.getByText(says)).toBeInTheDocument();
  if (more) expect(drawer.getByText(more)).toBeInTheDocument();
  expect(drawer.getAllByText("Nothing ran")).toHaveLength(2);
  expect(drawer.queryByRole("button", { name: /^Retry/ })).toBeNull();
  await press(drawer.getByRole("button", { name: "Run something else" }));
  expect(drawer.getByRole("combobox", { name: "Command or template" })).toHaveValue("systemctl restart nginx");
  expect(drawer.getByRole("textbox", { name: /Why/ })).toHaveValue("new certificate");
});

test("cancelling a waiting run goes back to the form, and a running one stays until it ended", async () => {
  answer = waiting();
  afterCancel = run("Cancelled", [target(1, "Cancelled"), target(2, "Cancelled")], { approval: { expiresAt: until } });
  const drawer = await send();
  await press(drawer.getByRole("button", { name: "Cancel the run" }));
  expect(await drawer.findByRole("combobox", { name: "Command or template" })).toHaveValue("systemctl restart nginx");

  answer = run("Running", [target(1, "Running"), target(2, "Running")]);
  afterCancel = run("CancelRequested", [target(1, "Running"), target(2, "Running")]);
  await press(await drawer.findByRole("button", { name: "Run on 2 hosts" }));
  await press(await drawer.findByRole("button", { name: "Cancel the run" }));
  expect(cancelled).toBe(2);
  stream().emit("operation", afterCancel);
  expect(title(drawer)).toBe("Cancelling");
  expect(drawer.queryByRole("button", { name: "Cancel the run" })).toBeNull();
  stream().emit("operation", run("Cancelled", [target(1, "Succeeded", { exitCode: 0 }), target(2, "Cancelled")]));
  expect(title(drawer)).toBe("Cancelled on 1 of 2 hosts");
  expect(card(drawer, "Cancelled: web-02").getByText(/it may have run in part/)).toBeInTheDocument();
  expect(drawer.getByRole("button", { name: /Done on 1 host/ })).toBeInTheDocument();
});

test("a run approved just before it was cancelled is not taken for one that never ran", async () => {
  answer = waiting();
  afterCancel = run("CancelRequested", [target(1, "Running"), target(2, "Pending")]);
  const drawer = await send();
  await press(drawer.getByRole("button", { name: "Cancel the run" }));
  await waitFor(() => expect(cancelled).toBe(1));
  stream().emit("operation", afterCancel);
  expect(title(drawer)).toBe("Cancelling");
});

test("equal answers are one, and only when nothing about them differs", async () => {
  const drawer = await send(3);
  const done = [1, 2, 3].map((n) => target(n, "Succeeded", { exitCode: 0 }));
  for (const n of [1, 2]) output(n, "active\n");
  output(3, "active\n", { truncated: true });
  stream().emit("operation", run("Running", [1, 2, 3].map((n) => target(n, "Running"))));
  // Still printing: each host has its own place.
  expect(drawer.getAllByRole("region", { name: /^Answer of/ })).toHaveLength(3);
  stream().emit("operation", run("Succeeded", done));
  stream().emit("done");
  expect(title(drawer)).toBe("Done on 3 hosts");
  expect(drawer.getByText(/3 of 3 hosts done, none failed/)).toBeInTheDocument();
  expect(card(drawer, "Answer of web-01, web-02").getByText(/The same answer from 2 hosts/)).toBeInTheDocument();
  expect(card(drawer, "Answer of web-03").getByText("Part of the output was not kept.")).toBeInTheDocument();
});

test("hosts that printed nothing are named once, and only when everything has arrived", async () => {
  const drawer = await send();
  stream().emit("operation", run("Succeeded", [target(1, "Succeeded", { exitCode: 0 }), target(2, "Succeeded", { exitCode: 0 })]));
  expect(drawer.queryByText(/printed nothing/)).toBeNull();
  stream().emit("done");
  expect(drawer.getByText(/printed nothing/)).toHaveTextContent("web-01, web-02 printed nothing");
  expect(drawer.queryByRole("button", { name: /^Copy the output/ })).toBeNull();
});

test("what went wrong is counted and shown worst first, with errors before the output", async () => {
  const drawer = await send(5);
  output(2, "restarting\n");
  for (const n of [2, 3]) stream().emit("output", { hostId: String(n), stream: "stderr", text: "Job failed\n", truncated: false });
  output(3, "restarting\n");
  stream().emit(
    "operation",
    run("PartiallySucceeded", [target(1, "Succeeded", { exitCode: 0 }), target(5, "Lost", { errorClass: "new_class" }), target(2, "Failed", failure), target(3, "Failed", failure), target(4, "TimedOut")]),
  );
  stream().emit("done");
  expect(title(drawer)).toBe("Failed on 3 of 5 hosts");
  expect(drawer.getByText(/3 failed, 1 unknown, 1 done/)).toBeInTheDocument();
  const cards = drawer.getAllByRole("region").map((r) => r.getAttribute("aria-label"));
  expect(cards).toEqual(["Failed: web-02, web-03", "Timed out: web-04", "Result unknown: web-05"]);
  const both = card(drawer, "Failed: web-02, web-03");
  expect(both.getByText("The command ran and ended with an error. Both hosts said the same:")).toBeInTheDocument();
  const errors = both.getByLabelText("Errors from web-02, web-03");
  expect(errors.compareDocumentPosition(both.getByLabelText("Output from web-02, web-03"))).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(card(drawer, "Timed out: web-04").getByText(/still running after 30 seconds.*It printed nothing/)).toBeInTheDocument();
  expect(card(drawer, "Result unknown: web-05").getByText(/It may have run, or not/)).toBeInTheDocument();
  expect(drawer.getByText("Retry leaves out web-05.")).toBeInTheDocument();

  await press(both.getByRole("button", { name: "Run another command there" }));
  expect(drawer.getByRole("combobox", { name: "Command or template" })).toHaveValue("");
  expect(drawer.getByText("web-02, web-03")).toBeInTheDocument();
  expect(title(drawer)).toBe("Run on hosts");
});

test("a class without words is shown as it is, and the server's explanation in full", async () => {
  const drawer = await send();
  const explanation = { summary: "It took too long.", ran: "unknown" as const, why: "It was stopped.", next: "Look at the host.", command: "machinarchy run r-1 --host web-02" };
  stream().emit("operation", run("Failed", [target(1, "Failed", { errorClass: "new_class" }), target(2, "TimedOut", { errorClass: "timeout", explanation })]));
  expect(card(drawer, "Failed: web-01").getByText(/It failed: new_class/)).toBeInTheDocument();
  const region = drawer.getByRole("region", { name: "Timed out: web-02" });
  for (const text of ["It took too long.", "It was stopped.", "unknown, it may have run", "Look at the host.", "machinarchy run r-1 --host web-02"]) expect(region).toHaveTextContent(text);
});

test("Nothing started only when the server is sure that no host got the command", async () => {
  const drawer = await send();
  const refused = (ran: "no" | "unknown") => ({ errorClass: "x", explanation: { summary: "Refused.", ran, why: "", next: "" } });
  stream().emit("operation", run("Failed", [target(1, "Failed", refused("no")), target(2, "Failed", refused("unknown"))]));
  expect(title(drawer)).toBe("Failed on 2 of 2 hosts");
  stream().emit("operation", run("Failed", [target(1, "Failed", refused("no")), target(2, "Failed", refused("no"))]));
  expect(title(drawer)).toBe("Nothing started");
});

test.each([
  ["Failed", true],
  ["TimedOut", true],
  ["Interrupted", false],
  ["Lost", false],
  ["Cancelled", false],
])("a retry and a host that is %s: taken %s", async (state, taken) => {
  const drawer = await send();
  stream().emit("operation", run("PartiallySucceeded", [target(1, "Failed", failure), target(2, state)]));
  await press(drawer.getByRole("button", { name: taken ? "Retry on 2 hosts" : "Retry on web-01" }));
  expect(title(drawer)).toBe("Retry");
  expect(drawer.getByText("Again, only where it failed")).toBeInTheDocument();
  if (!taken) expect(drawer.getByText(/the command may have run there/)).toHaveTextContent("web-02");
  expect(await drawer.findByTitle(`machinarchy run r-0d8d9e51 --retry-failed`)).toBeInTheDocument();
  await press(await drawer.findByRole("button", { name: taken ? "Run on 2 hosts" : "Run on 1 host" }));
  expect(sent[1]).toEqual({
    targets: { include: taken ? ["1", "2"] : ["1"] },
    expectTargetsHash: taken ? "hash-1,2" : "hash-1",
    task: { name: "exec.run", input: { argv: ["systemctl", "restart", "nginx"], detach: true }, timeoutSeconds: 30 },
    concurrency: taken ? 2 : 1,
    retryOf: ID,
  });
});

test("only an unknown or a cancelled host leaves nothing to retry", async () => {
  const drawer = await send();
  stream().emit("operation", run("Interrupted", [target(1, "Lost"), target(2, "Cancelled")]));
  expect(title(drawer)).toBe("Result unknown on 1 of 2 hosts");
  expect(drawer.queryByRole("button", { name: /^Retry/ })).toBeNull();
});

test("a retry names a host that is gone, and takes one that is known not to answer", async () => {
  const drawer = await send();
  gone = ["2"];
  hosts = [host("1", "web-01", "ConnectionRefused"), ...hosts.slice(2)];
  Stream.all.find((s) => s.url.includes("hosts/events"))!.emit("hosts");
  stream().emit("operation", run("Failed", [target(1, "Failed", failure), target(2, "Failed", failure)]));
  await press(drawer.getByRole("button", { name: "Retry on 2 hosts" }));
  expect(await drawer.findByText(/no longer managed/)).toHaveTextContent("web-02");
  await press(await drawer.findByRole("button", { name: "Run on 1 host" }));
  expect(sent[1]).toMatchObject({ targets: { include: ["1"] }, retryOf: ID });
});

test("fewer hosts are still a retry; another command or another host is a run of its own", async () => {
  const drawer = await send();
  stream().emit("operation", run("Failed", [target(1, "Failed", failure), target(2, "Failed", failure)]));
  await press(drawer.getByRole("button", { name: "Retry on 2 hosts" }));
  await press(drawer.getByRole("button", { name: "Change the hosts" }));
  await press(drawer.getByRole("checkbox", { name: /^web-02/ }));
  expect(title(drawer)).toBe("Retry");
  await press(drawer.getByRole("checkbox", { name: /^web-03/ }));
  expect(title(drawer)).toBe("Run on hosts");
  await press(drawer.getByRole("checkbox", { name: /^web-03/ }));
  expect(title(drawer)).toBe("Retry");
  await userEvent.type(drawer.getByRole("combobox", { name: "Command or template" }), " -v");
  expect(title(drawer)).toBe("Run on hosts");
  expect(drawer.queryByText("Again, only where it failed")).toBeNull();
  await press(await drawer.findByRole("button", { name: "Run on 1 host" }));
  expect(sent[1]).toMatchObject({ hostIds: ["1"], task: { input: { argv: ["systemctl", "restart", "nginx", "-v"] } } });
  expect(sent[1]).not.toHaveProperty("retryOf");
});

test("200 different failures are shown a part at a time", async () => {
  const drawer = await send();
  const many = Array.from({ length: 200 }, (_, i) => ({ ...target(1, "Failed", failure), spec: { hostId: `m${i}`, displayName: `many-${i}` } }));
  act(() => many.forEach((t, i) => stream().emit("output", { hostId: t.spec.hostId, stream: "stderr", text: `error ${i}`, truncated: false })));
  stream().emit("operation", run("Failed", many));
  expect(title(drawer)).toBe("Failed on 200 of 200 hosts");
  expect(drawer.getAllByRole("region", { name: /^Failed: many-/ })).toHaveLength(20);
  await press(drawer.getByRole("button", { name: "Show 20 more of 200 results" }));
  expect(drawer.getAllByRole("region", { name: /^Failed: many-/ })).toHaveLength(40);
});

test("a change of state is said once, not for every line, and a lost stream ends nothing", async () => {
  const drawer = await send();
  const said: string[] = [];
  const status = drawer.getAllByRole("status")[0];
  const watch = new MutationObserver(() => said.push(status.textContent ?? ""));
  watch.observe(status, { childList: true, characterData: true, subtree: true });
  stream().emit("operation", run("Running", [target(1, "Running"), target(2, "Running")]));
  for (const text of ["a", "ab", "abc"]) output(1, text);
  stream().refuse();
  await act(async () => {});
  expect(title(drawer)).toBe("Running on 2 hosts");
  expect(drawer.getByText(/Live updates are paused/)).toBeInTheDocument();
  expect(said).toEqual(["Running on 2 hosts"]);
  expect(drawer.getAllByRole("status").filter((s) => s.textContent?.includes("abc"))).toEqual([]);
});

test("output that somebody may not see is not told as none, and such hosts are not said to be equal", async () => {
  const drawer = await send(3);
  stream().emit("access", { output: true });
  output(3, "part of it");
  stream().emit("access", { output: false });
  stream().emit("operation", run("Failed", [target(1, "Failed", failure), target(2, "Failed", failure), target(3, "Succeeded", { exitCode: 0 }), target(4, "Succeeded", { exitCode: 0 }), target(5, "Succeeded", { exitCode: 0 })]));
  stream().emit("done");
  expect(drawer.queryByText(/printed nothing|said the same|same answer/)).toBeNull();
  for (const name of ["Failed: web-01", "Failed: web-02"]) expect(card(drawer, name).getByText("You may not see the output.")).toBeInTheDocument();
  await press(drawer.getByRole("button", { name: /^Done on 3 hosts/ }));
  expect(card(drawer, "Answer of web-03").getByText("You may not see more of the output.")).toBeInTheDocument();
  expect(drawer.getByText(/^You may not see the output of/)).toHaveTextContent("You may not see the output of web-04, web-05.");
});

test("a host where the command did not start has no output to hide", async () => {
  const drawer = await send(1);
  stream().emit("access", { output: false });
  stream().emit("operation", run("Failed", [target(1, "Failed", { explanation: { summary: "The host refused the connection.", why: "x", ran: "no", next: "" } } as Target["result"])]));
  stream().emit("done");
  expect(drawer.queryByText(/may not see/)).toBeNull();
});

test("a second click on Retry does not start the run, and a second click on Run stays in the window", async () => {
  const drawer = await send();
  // Another click before anybody can have read what came: it is not for the new button.
  await userEvent.click(drawer.getByRole("link", { name: "Open the run page" }));
  expect(title(drawer)).toBe("Starting on 2 hosts");
  await userEvent.click(drawer.getByRole("button", { name: "Cancel the run" }));
  expect(cancelled).toBe(0);

  stream().emit("operation", run("Failed", [target(1, "Failed", failure), target(2, "Failed", failure)]));
  settled();
  await userEvent.click(drawer.getByRole("button", { name: "Retry on 2 hosts" }));
  await userEvent.click(await drawer.findByRole("button", { name: "Run on 2 hosts" }));
  expect(sent).toHaveLength(1);
  expect(title(drawer)).toBe("Retry");

  // After a moment it works, with the keyboard too.
  settled();
  drawer.getByRole("button", { name: "Run on 2 hosts" }).focus();
  await userEvent.keyboard("{Enter}");
  await waitFor(() => expect(sent).toHaveLength(2));
});

test("clicking on and on at Cancel the run cancels it once, and presses nothing that comes in its place", async () => {
  const drawer = await send();
  const clicks = async (role: string, name: string) => {
    for (let click = 0; click < 10; click++) {
      ahead += 300;
      await userEvent.click(drawer.getByRole(role, { name }));
    }
  };
  await clicks("button", "Cancel the run");
  await waitFor(() => expect(cancelled).toBe(1));

  stream().emit("operation", afterCancel);
  await clicks("link", "Open the run page");
  expect(title(drawer)).toBe("Cancelling");
  stream().emit("operation", run("Cancelled", [target(1, "Cancelled"), target(2, "Cancelled")]));
  await clicks("button", "Run something else");
  expect(title(drawer)).toMatch(/^Cancelled/);
  expect(cancelled).toBe(1);
  expect(sent).toHaveLength(1);
});

test("closing the window sends nothing, and the lists are read again", async () => {
  const drawer = await send();
  await press(drawer.getByRole("button", { name: "Close" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(cancelled).toBe(0);
  expect(sent).toHaveLength(1);
});
