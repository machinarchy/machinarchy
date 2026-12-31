// The Run window: one box for commands and templates, one line of hosts, and a
// foot that says what will happen.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { RunForecast } from "../api";
import { App } from "../App";
import { splitCommand } from "../run/command";
import { quote } from "../run/shared";

const SUBMIT = "/api/v1/managed/operations";
const TEMPLATES = "/api/v1/managed/run-templates";
const host = (id: string, name: string, labels: Record<string, string> = {}, reason = "") => ({
  metadata: { id, name, labels, createdAt: "", updatedAt: "" },
  spec: { accessTarget: { endpoint: `10.0.0.${id}:22` } },
  status: { phase: "Active", conditions: reason === "Checking" ? [] : [{ type: "Ready", status: reason ? "False" : "True", reason: reason || "SSHVerified" }] },
});
const free: RunForecast = { allowed: true, needsApproval: false, approver: "other", waitSeconds: 3600 };
const rule: RunForecast = { allowed: true, needsApproval: true, reasons: [{ code: "program", program: "systemctl" }], approver: "other", waitSeconds: 3600 };

let replies: Record<string, unknown>;
/** What the preview says about a run; a number is an HTTP status. */
let forecast: () => RunForecast | undefined | number | Promise<Response>;
let asked: { targets: { include?: string[]; groups?: string[] }; run?: unknown; task?: string }[];
let sent: Record<string, unknown>[];

beforeEach(() => {
  forecast = () => free;
  asked = [];
  sent = [];
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": {
      items: [
        host("1", "web-01", { role: "web" }),
        host("2", "web-02", { role: "web" }),
        host("3", "db-01", { role: "db" }, "Checking"),
        host("4", "web-14", { role: "web" }, "HostKeyPendingApproval"),
        host("5", "web-09", { role: "web" }, "ConnectionRefused"),
      ],
    },
    "/api/v1/managed/groups?limit=100": { items: [{ id: "g1", name: "nightly", includes: ["3"], updatedAt: "" }] },
    [`${TEMPLATES}?limit=100`]: { items: [{ id: "t1", name: "Restart a service", latestRevision: 4 }] },
    [`${TEMPLATES}/t1/revisions/4`]: {
      number: 4,
      spec: { program: "systemctl", args: [{ value: "restart" }, { param: { name: "unit", label: "Service", type: "unit", default: "nginx.service" } }], timeoutSeconds: 90 },
    },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
    const body = init?.body && JSON.parse(String(init.body));
    if (path === `${SUBMIT}/preview`) {
      asked.push(body);
      const all = (replies["/api/v1/managed/hosts?limit=100"] as { items: ReturnType<typeof host>[] }).items;
      const ids: string[] = body.targets.groups ? ["3"] : (body.targets.include ?? []);
      const reply = { hosts: all.filter((h) => ids.includes(h.metadata.id)), targetsHash: "h1" };
      if (!body.run) return json(200, reply);
      const said = await forecast();
      if (said instanceof Response) return said;
      return typeof said === "number" ? json(said, { error: "invalid request" }) : json(200, { ...reply, run: said });
    }
    if (init?.method === "POST") {
      sent.push(body);
      return json(403, { error: "no" });
    }
    return json(path in replies ? 200 : 404, replies[path] ?? {});
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
/** Opens the window with these hosts picked in the list. */
async function open(...names: string[]) {
  mount("/hosts");
  await screen.findByRole("link", { name: "web-01" });
  for (const name of names) await userEvent.click(screen.getByRole("checkbox", { name: `Select ${name}` }));
  await userEvent.click(screen.getByRole("button", { name: names.length ? /^Run on/ : "Run" }));
  return within(screen.getByRole("dialog", { name: "Run on hosts" }));
}
type Drawer = Awaited<ReturnType<typeof open>>;
const box = (drawer: Drawer) => drawer.getByRole("combobox", { name: "Command or template" });
const parts = (drawer: Drawer) => [...drawer.getByRole("group", { name: "Exactly what will run" }).querySelectorAll(".part")].map((p) => p.textContent);

test("one box takes a command or finds a template, without tabs", async () => {
  const drawer = await open("web-01");
  expect(drawer.queryByRole("tab")).toBeNull();
  const list = within(await drawer.findByRole("listbox", { name: "Commands and templates" }));
  expect(await list.findByRole("option", { name: /Restart a service.*asks for: service/i })).toBeInTheDocument();
  expect(within(list.getByRole("group", { name: "Only look, change nothing" })).getByRole("option", { name: /^uptime/ })).toBeInTheDocument();
  expect(drawer.getByText("Type a command, or pick one from the list.")).toBeInTheDocument();

  await userEvent.type(box(drawer), "restart");
  expect(list.getAllByRole("option")).toHaveLength(1);
  await userEvent.keyboard("{ArrowDown}");
  expect(box(drawer)).toHaveAttribute("aria-activedescendant", list.getByRole("option").id);
  await userEvent.keyboard("{Enter}");
  expect(await drawer.findByText("template, revision 4")).toBeInTheDocument();
  await userEvent.clear(await drawer.findByLabelText("Service"));
  await userEvent.type(drawer.getByLabelText("Service"), "sshd");
  expect(parts(drawer)).toEqual(["systemctl", "restart", "sshd"]);
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(sent[0]).toMatchObject({ hostIds: ["1"], template: { ref: "t1", revision: 4, values: { unit: "sshd" }, timeoutSeconds: 90 } });

  await userEvent.click(drawer.getByRole("button", { name: "Choose something else" }));
  expect(box(drawer)).toHaveFocus();
});

test("Escape closes the list first and the window after it", async () => {
  const drawer = await open("web-01");
  await userEvent.click(box(drawer));
  await userEvent.keyboard("{Escape}");
  expect(drawer.queryByRole("listbox")).toBeNull();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test.each([
  [`echo "a b" 'c d' e\\ f ""`, ["echo", "a b", "c d", "e f", ""]],
  [`printf "%s\\n" 'it'\\''s' "\\\\"`, ["printf", "%s\\n", "it's", "\\"]],
])("what is sent for %j is what the parts and the CLI line say", async (text, argv) => {
  const drawer = await open("web-01");
  fireEvent.change(box(drawer), { target: { value: text } });
  expect(parts(drawer)).toEqual(argv.map((a) => a || "(empty)"));
  const line = drawer.getByRole("button", { name: "Copy as CLI" }).title;
  expect(splitCommand(line.slice(line.indexOf(" -- ") + 4)).words).toEqual(argv);
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(sent[0]).toMatchObject({ task: { input: { argv } } });
  // "Run again" puts the arguments back in the box as text.
  expect(splitCommand(argv.map(quote).join(" ")).words).toEqual(argv);
});

test("hosts are one line, and the list finds them by name, tag and group", async () => {
  const drawer = await open("web-02", "web-01");
  expect(drawer.getByText("web-01, web-02")).toBeInTheDocument();
  expect(drawer.getByText("2 hosts · all ready")).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Change the hosts" }));
  const hosts = within(drawer.getByRole("group", { name: "Hosts" }));
  const names = () => hosts.queryAllByRole("checkbox", { name: /^(web|db)-/ }).map((c) => c.getAttribute("aria-label") ?? c.closest("label")!.querySelector(".mono")!.textContent);
  expect(names()).toEqual(["db-01", "web-01", "web-02"]);

  const find = drawer.getByRole("searchbox", { name: "Find hosts by name, tag or group" });
  await userEvent.type(find, "nightly");
  await waitFor(() => expect(names()).toEqual(["db-01"]));
  await userEvent.clear(find);
  await userEvent.click(drawer.getByRole("button", { name: /^role=db/ }));
  expect(find).toHaveValue("role=db");
  expect(names()).toEqual(["db-01"]);
  // Enter in the search does not start a run.
  await userEvent.type(find, "{Enter}");
  expect(sent).toEqual([]);
});

test("a host that cannot run is locked with its status, and Pick all leaves it out", async () => {
  const drawer = await open();
  await userEvent.click(drawer.getByRole("button", { name: "Change the hosts" }));
  const hosts = within(drawer.getByRole("group", { name: "Hosts" }));
  const locked = within(hosts.getByRole("list", { name: "Can't run now" })).getAllByRole("listitem");
  expect(locked.map((row) => row.textContent)).toEqual([expect.stringMatching(/web-14.*Waiting for key check/), expect.stringMatching(/web-09.*Can't connect/)]);
  expect(within(locked[0]).getByRole("link", { name: "Open web-14" })).toHaveAttribute("href", "/hosts/4");
  expect(hosts.queryByRole("checkbox", { name: /web-14/ })).toBeNull();

  await userEvent.type(drawer.getByRole("searchbox"), "web");
  await userEvent.click(hosts.getByRole("checkbox", { name: "Pick all 2 that match" }));
  await userEvent.type(box(drawer), "uptime");
  await userEvent.click(drawer.getByRole("button", { name: "Run on 2 hosts" }));
  expect(sent[0]).toMatchObject({ hostIds: ["1", "2"] });
});

test("a host picked before it was locked is named and not run on", async () => {
  const drawer = await open("web-01", "web-14");
  expect(drawer.getByText(/Left out/)).toHaveTextContent("Left out web-14: Waiting for key check");
  await userEvent.type(box(drawer), "uptime");
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(sent[0]).toMatchObject({ hostIds: ["1"] });
});

test("one sentence says how, with the real values", async () => {
  const drawer = await open("web-01", "web-02");
  expect(drawer.getByText("All at once, up to 60 seconds on each. You see the output as it comes.")).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Change how it runs" }));
  await userEvent.type(drawer.getByLabelText(/^Hosts at once/), "1");
  const limit = drawer.getByLabelText(/^Stop on a host after/);
  await userEvent.clear(limit);
  await userEvent.type(limit, "1000");
  expect(drawer.getByRole("switch", { name: "Show the output while it runs" })).toBeDisabled();
  expect(drawer.getByText(/more than 900 seconds/)).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Done with how it runs" }));
  expect(drawer.getByText("One host after another, up to 1000 seconds on each. You see the output as it comes.")).toBeInTheDocument();
});

test("a run that needs nobody has a switch to ask all the same", async () => {
  const drawer = await open("web-01");
  expect(drawer.queryByRole("switch", { name: "Ask for approval first" })).toBeNull();
  await userEvent.type(box(drawer), "uptime");
  await userEvent.click(await drawer.findByRole("switch", { name: "Ask for approval first" }));
  expect(asked.filter((a) => a.run)).toEqual([
    { targets: { include: ["1"] }, run: { task: { name: "exec.run", input: { argv: ["uptime"], detach: true }, timeoutSeconds: 60 } } },
  ]);
  expect(drawer.getByRole("button", { name: "Copy as CLI" }).title).toContain("--ask-approval");
  await userEvent.click(drawer.getByRole("button", { name: "Ask for approval" }));
  expect(sent[0]).toMatchObject({ askApproval: true });
});

test("a rule that asks is named, and the (i) says the rest without closing the window", async () => {
  forecast = () => rule;
  const drawer = await open("web-01");
  await userEvent.type(box(drawer), "systemctl restart nginx");
  expect(await drawer.findByText("Needs approval")).toBeInTheDocument();
  expect(drawer.getByText("A rule here asks for it for systemctl.").closest("[role=status]")).not.toBeNull();
  expect(drawer.queryByRole("switch", { name: "Ask for approval first" })).toBeNull();

  const info = drawer.getByRole("button", { name: "Why this needs approval" });
  // Read out with the button, also before the message is open.
  expect(info).toHaveAccessibleDescription(/always needs a yes from a second person.*1 hour/);
  expect(drawer.queryByRole("tooltip")).toBeNull();
  await userEvent.hover(info);
  expect(drawer.getByRole("tooltip")).toHaveTextContent(/This server has a rule/);
  await userEvent.unhover(info);
  expect(drawer.queryByRole("tooltip")).toBeNull();
  await userEvent.click(info);
  expect(drawer.getByRole("tooltip")).toBeInTheDocument();
  await userEvent.keyboard("{Escape}");
  expect(drawer.queryByRole("tooltip")).toBeNull();
  expect(screen.getByRole("dialog", { name: "Run on hosts" })).toBeInTheDocument();
  await userEvent.keyboard("{Enter}");
  expect(drawer.getByRole("tooltip")).toBeInTheDocument();

  // The rule holds the run by itself.
  await userEvent.click(drawer.getByRole("button", { name: "Ask for approval" }));
  expect(sent[0]).not.toHaveProperty("askApproval");
});

test("a run that nobody can approve cannot be sent", async () => {
  forecast = () => ({ ...rule, approver: "nobody" });
  const drawer = await open("web-01");
  await userEvent.type(box(drawer), "systemctl stop nginx");
  expect(await drawer.findByText("Nobody can approve this")).toBeInTheDocument();
  expect(drawer.getByRole("link", { name: "Add a second owner" })).toHaveAttribute("href", "/settings/members");
  expect(drawer.getByRole("button", { name: "Ask for approval" })).toBeDisabled();
});

test("the only owner is told about their code, and gets no switch where no rule asks", async () => {
  forecast = () => ({ ...rule, approver: "self" });
  const drawer = await open("web-01");
  await userEvent.type(box(drawer), "systemctl stop nginx");
  expect(await drawer.findByText("Needs your code")).toBeInTheDocument();
  expect(drawer.getByRole("button", { name: "Run on 1 host" })).toBeEnabled();

  forecast = () => ({ ...free, approver: "self" });
  await userEvent.clear(box(drawer));
  await userEvent.type(box(drawer), "uptime");
  await waitFor(() => expect(asked.at(-1)?.run).toMatchObject({ task: { input: { argv: ["uptime"] } } }));
  await waitFor(() => expect(drawer.queryByText(/approval|fresh code/i)).toBeNull());
});

test("a preview that is late or fails promises nothing and stops nothing", async () => {
  forecast = () => new Promise(() => {});
  const drawer = await open("web-01");
  await userEvent.type(box(drawer), "uptime");
  expect(await drawer.findByText("Checking whether this needs approval…")).toBeInTheDocument();
  expect(drawer.queryByText(/You may run this yourself/)).toBeNull();
  expect(drawer.getByRole("button", { name: "Run on 1 host" })).toBeEnabled();

  // An older server does not know the question.
  forecast = () => 400;
  await userEvent.type(box(drawer), " -p");
  expect(await drawer.findByText("Can't say whether this needs approval")).toBeInTheDocument();
  expect(drawer.queryByText(/You may run this yourself/)).toBeNull();
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(sent).toHaveLength(1);
});

test("an answer for the command before is not shown for this one", async () => {
  const drawer = await open("web-01");
  await userEvent.type(box(drawer), "uptime");
  await drawer.findByText(/You may run this yourself/);
  forecast = () => new Promise(() => {});
  await userEvent.type(box(drawer), "x");
  expect(drawer.queryByText(/You may run this yourself/)).toBeNull();
});

test("a program that the server does not allow is said before it is sent", async () => {
  forecast = () => ({ allowed: false, refusal: 'program "rm" is not on the allowed list', needsApproval: false });
  const drawer = await open("web-01");
  await userEvent.type(box(drawer), "rm x");
  expect(await drawer.findByText("This server does not allow it")).toBeInTheDocument();
  expect(drawer.getByText(/program "rm" is not on the allowed list/)).toBeInTheDocument();
});

test("200 hosts open at once, and more are found by name", async () => {
  replies["/api/v1/managed/hosts?limit=100"] = { items: Array.from({ length: 450 }, (_, i) => host(String(i + 1), `web-${String(i + 1).padStart(3, "0")}`)) };
  mount("/hosts");
  await screen.findByRole("link", { name: "web-001" });
  await userEvent.click(screen.getByRole("button", { name: "Run" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.click(drawer.getByRole("button", { name: "Change the hosts" }));
  expect(drawer.getByText("250 more. Type a part of the name to find them.")).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("checkbox", { name: "Pick all 450 that can run" }));
  expect(drawer.getByRole("checkbox", { name: "All 450 that can run are picked" })).toBeChecked();
}, 30_000);

test("the commands you used lately are offered first, as you sent them", async () => {
  const run = (id: string, title: string, more: object = {}) => ({
    id,
    task: "exec.run",
    state: "Succeeded",
    createdAt: new Date(Date.now() - 26 * 3600_000).toISOString(),
    createdBy: { userId: 1 },
    title,
    targets: {},
    ...more,
  });
  replies["/api/v1/managed/operations?limit=50"] = {
    items: [
      run("r1", "systemctl restart nginx"),
      run("r2", "whoami", { createdBy: { userId: 2 } }),
      run("r3", "date", { scheduleId: "s1" }),
      run("r4", "id", { createdBy: { userId: 1, apiTokenId: 3 } }),
      run("r5", "systemctl restart sshd", { template: { id: "t1", name: "Restart a service", revision: 4 } }),
      run("r6", "systemctl restart nginx"),
      // Cut by the server, or with characters spelled out: not what was sent.
      run("r7", `echo ${"a".repeat(194)}…`),
      run("r8", "echo '\\u{1b}'"),
      run("r9", "uptime"),
      run("r10", "grep 'a b' /etc/hosts"),
      run("r11", "ls"),
    ],
  };
  const drawer = await open("web-01");
  const lately = within(await drawer.findByRole("group", { name: "You used lately" }));
  expect(lately.getAllByRole("option").map((o) => o.textContent)).toEqual(["systemctl restart nginx 1 d ago", "uptime 1 d ago", "grep 'a b' /etc/hosts 1 d ago"]);
  expect(drawer.getAllByRole("group").filter((g) => g.closest("[role=listbox]"))[0]).toHaveAccessibleName("You used lately");
  // Offered once.
  expect(drawer.getAllByRole("option", { name: /^uptime/ })).toHaveLength(1);

  await userEvent.type(box(drawer), "hosts");
  await userEvent.keyboard("{ArrowDown}{Enter}");
  expect(parts(drawer)).toEqual(["grep", "a b", "/etc/hosts"]);
});
