import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readdirSync, readFileSync } from "node:fs";
import { MemoryRouter } from "react-router";
import { beforeEach, expect, test, vi } from "vitest";
import type { Host } from "../api";
import { App } from "../App";
import { hostState } from "../status";

const host = (id: string, name: string, status: string, reason: string) => ({
  metadata: { id, name, labels: { role: "web" }, createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status, reason }] },
});
const replies: Record<string, unknown> = {
  "/api/v1/me": { id: 1, username: "maria", role: "owner" },
  "/api/v1/environments": [{ id: 1, name: "production", protected: false }],
  "/api/v1/managed/hosts?limit=100": {
    items: [host("1", "web-01", "True", "SSHVerified"), host("2", "web-14", "False", "HostKeyPendingApproval")],
  },
};
let posted: unknown;

beforeEach(() => {
  posted = undefined;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST" && !path.endsWith("/preview")) {
      posted = JSON.parse(String(init.body));
      return new Response(JSON.stringify({ error: "program is not allowed", code: "execution_not_allowed" }), { status: 403 });
    }
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});

function mount(path = "/hosts") {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function open() {
  mount();
  await screen.findByRole("link", { name: "web-01" });
}

// serve replaces some replies; a number is a failing status, "never" hangs.
function serve(overrides: Record<string, unknown>) {
  vi.stubGlobal("fetch", async (path: string) => {
    const reply = path in overrides ? overrides[path] : replies[path];
    if (reply === "never") return new Promise<Response>(() => {});
    if (typeof reply === "number") return new Response(JSON.stringify({ error: "database is locked" }), { status: reply });
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
}
const HOSTS = "/api/v1/managed/hosts?limit=100";
const rivet = () => screen.queryByRole("img", { name: /Rivet/ });

test("the frame has one menu and no tabs, a quiet Run button and a menu that remembers itself", async () => {
  await open();
  expect(screen.queryByRole("navigation", { name: "Sections" })).toBeNull();
  expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/settings");
  expect(screen.getByRole("button", { name: "Run" })).not.toHaveClass("btn-primary");
  await userEvent.click(screen.getByRole("button", { name: "Collapse sidebar" }));
  expect(localStorage.getItem("machinarchy.sidebar")).toBe("closed");
});

test.each(["/configuration", "/automation", "/nowhere"])("%s has no page, so it shows Not found with the sidebar", async (path) => {
  mount(path);
  expect(await screen.findByRole("heading", { name: "This page rusted away." })).toBeInTheDocument();
  expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
  expect(screen.queryByText(/Coming soon/)).toBeNull();
});

test("the hosts list names each state and puts hosts that need you first", async () => {
  await open();
  const rows = within(screen.getByRole("table", { name: "Hosts" })).getAllByRole("row").slice(1);
  expect(rows[0]).toHaveTextContent("web-14");
  expect(rows[0]).toHaveTextContent("Waiting for key check");
  expect(rows[0]).toHaveClass("needs");
  expect(rows[1]).toHaveTextContent("Healthy");
  expect(screen.getByRole("button", { name: "Needs you: 1 waiting" })).toBeInTheDocument();
});

test("the run drawer keeps quoted words as one argument and shows a refusal", async () => {
  await open();
  await userEvent.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.type(await drawer.findByLabelText("Command or template"), "systemctl 'a b | c'");
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(await drawer.findByRole("alert")).toHaveTextContent("program is not allowed");
  expect(drawer.getByText(/machinarchy runtime-config allow/)).toBeInTheDocument();
  expect(posted).toEqual({
    hostIds: ["1"],
    concurrency: 1,
    task: { name: "exec.run", input: { argv: ["systemctl", "a b | c"], detach: true }, timeoutSeconds: 60 },
  });
});

test("the run drawer limits how many hosts run at once, also for a detached run", async () => {
  // A host that waits for its key check cannot be run on.
  replies[HOSTS] = { items: [host("1", "web-01", "True", "SSHVerified"), host("2", "web-14", "True", "SSHVerified")] };
  await open();
  const boxes = screen.getAllByRole("checkbox", { name: /^Select (?!all)/ });
  await userEvent.click(boxes[0]);
  await userEvent.click(boxes[1]);
  await userEvent.click(screen.getByRole("button", { name: "Run on 2 hosts" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.type(await drawer.findByLabelText("Command or template"), "uptime");
  expect(drawer.getByText(/^All at once, /)).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Change how it runs" }));
  await userEvent.type(drawer.getByLabelText(/^Hosts at once/), "1");
  await userEvent.click(drawer.getByRole("button", { name: "Done with how it runs" }));
  expect(drawer.getByText(/^One host after another, /)).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Run on 2 hosts" }));
  await drawer.findByRole("alert");
  expect(posted).toMatchObject({ concurrency: 1, task: { input: { detach: true } } });
});

test("a reader can look at the run drawer but not run", async () => {
  vi.stubGlobal("fetch", async (path: string) =>
    new Response(JSON.stringify(path === "/api/v1/me" ? { id: 2, username: "rui", role: "reader" } : (replies[path] ?? {}))),
  );
  await open();
  await userEvent.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.type(await drawer.findByLabelText("Command or template"), "uptime");
  expect(drawer.getByRole("button", { name: "Run on 1 host" })).toBeDisabled();
  expect(drawer.getByText(/can look but not run/)).toBeInTheDocument();
});

test("the run drawer footer has Copy as CLI, Cancel and the main button", async () => {
  await open();
  await userEvent.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run on hosts" }));
  await userEvent.type(await drawer.findByLabelText("Command or template"), "uptime");
  expect(drawer.getByRole("button", { name: "Copy as CLI" })).toHaveAttribute("title", expect.stringContaining("machinarchy run --on web-01"));
  await userEvent.click(drawer.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("dialog", { name: "Run on hosts" })).toBeNull();
});

const TEMPLATES = "/api/v1/managed/run-templates?limit=100";
const template = { id: "t1", name: "restart", description: "Restart a service.", latestRevision: 3 };
const revision = {
  number: 3,
  spec: {
    program: "systemctl",
    args: [{ value: "restart" }, { param: { name: "unit", label: "Service", type: "unit" } }],
    targets: { selector: "role=web" },
    timeoutSeconds: 120,
  },
};

// serveTemplates serves one template and keeps what is posted as a run.
function serveTemplates(role: string, param: object = {}) {
  const reads: string[] = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    reads.push(path);
    if (path === "/api/v1/managed/operations/preview") {
      return new Response(JSON.stringify({ hosts: [host("2", "web-14", "True", "SSHVerified")], targetsHash: "h1" }));
    }
    if (init?.method === "POST") {
      posted = JSON.parse(String(init.body));
      return new Response(JSON.stringify({ error: "program is not allowed" }), { status: 403 });
    }
    const all: Record<string, unknown> = {
      ...replies,
      "/api/v1/me": { id: 3, username: "sam", role },
      [TEMPLATES]: { items: [template] },
      "/api/v1/managed/run-templates/t1/revisions/3": {
        ...revision,
        spec: { ...revision.spec, args: [revision.spec.args[0], { param: { ...revision.spec.args[1].param, ...param } }] },
      },
    };
    return new Response(JSON.stringify(all[path] ?? {}), { status: path in all ? 200 : 404 });
  });
  return reads;
}

async function openDrawer() {
  await open();
  await userEvent.click(screen.getByRole("button", { name: "Run" }));
  return within(screen.getByRole("dialog", { name: "Run on hosts" }));
}

test("a template runs its shown revision on its default hosts", async () => {
  serveTemplates("operator");
  const drawer = await openDrawer();
  await userEvent.click(await drawer.findByRole("option", { name: /^restart/ }));
  await userEvent.type(await drawer.findByLabelText("Service"), "nginx");
  expect(await drawer.findByText("web-14", { selector: ".run-hosts-names" })).toBeInTheDocument();
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(await drawer.findByRole("alert")).toHaveTextContent("program is not allowed");
  expect(posted).toEqual({
    template: { ref: "t1", revision: 3, values: { unit: "nginx" }, detach: true, timeoutSeconds: 120 },
    targets: { selector: "role=web" },
    expectTargetsHash: "h1",
  });
});

test("a parameter with allowed values is a list to pick from", async () => {
  serveTemplates("operator", { allowed: ["nginx", "sshd"] });
  const drawer = await openDrawer();
  await userEvent.click(await drawer.findByRole("option", { name: /^restart/ }));
  const list = await drawer.findByRole("combobox", { name: "Service" });
  expect(within(list).getAllByRole("option").map((o) => o.textContent)).toEqual(["Choose…", "nginx", "sshd"]);
  await drawer.findByText("web-14", { selector: ".run-hosts-names" });
  // Nothing is chosen for the person.
  expect(drawer.getByRole("button", { name: "Run on 1 host" })).toBeDisabled();
  await userEvent.selectOptions(list, "sshd");
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  await drawer.findByRole("alert");
  expect(posted).toMatchObject({ template: { values: { unit: "sshd" } } });
});

test("a list starts at the parameter's default", async () => {
  serveTemplates("operator", { allowed: ["nginx", "sshd"], default: "sshd" });
  const drawer = await openDrawer();
  await userEvent.click(await drawer.findByRole("option", { name: /^restart/ }));
  const list = await drawer.findByRole("combobox", { name: "Service" });
  expect(list).toHaveValue("sshd");
  expect(within(list).getAllByRole("option")).toHaveLength(2);
});

test("the chosen template takes the place of the box", async () => {
  serveTemplates("operator");
  const drawer = await openDrawer();
  await userEvent.click(await drawer.findByRole("option", { name: /^restart/ }));
  expect(await drawer.findByText("template, revision 3")).toBeInTheDocument();
  expect(drawer.queryByRole("combobox", { name: "Command or template" })).toBeNull();
});

test("a picked host replaces the template's default target", async () => {
  serveTemplates("owner");
  const drawer = await openDrawer();
  await userEvent.click(await drawer.findByRole("option", { name: /^restart/ }));
  await userEvent.type(await drawer.findByLabelText("Service"), "nginx");
  await userEvent.click(drawer.getByRole("button", { name: "Change the hosts" }));
  await userEvent.click(drawer.getByRole("checkbox", { name: /^web-01/ }));
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  await drawer.findByRole("alert");
  expect(posted).toMatchObject({ hostIds: ["1"] });
  expect(posted).not.toHaveProperty("targets");
});

test("a reader sees templates, a disabled button and who can use it", async () => {
  const reads = serveTemplates("reader");
  const drawer = await openDrawer();
  await userEvent.click(await drawer.findByRole("option", { name: /^restart/ }));
  expect(drawer.getByText(/Restart a service/)).toBeInTheDocument();
  expect(drawer.getByRole("button", { name: /^Run on/ })).toBeDisabled();
  expect(drawer.getByText(/An operator or owner can/)).toBeInTheDocument();
  expect(reads.filter((p) => p.includes("revisions") || p.includes("preview"))).toEqual([]);
});

test("every reason shows the status the CLI shows", () => {
  // The same file is read by internal/cli/commands/shared/hostsgroup_test.go.
  const { reasons } = JSON.parse(readFileSync("../internal/cli/commands/shared/testdata/host-reasons.json", "utf8")) as {
    reasons: Record<string, { ui: string }>;
  };
  for (const [reason, want] of Object.entries(reasons)) {
    expect(hostState(host("9", "web-09", "False", reason) as unknown as Host).label, reason).toBe(want.ui);
  }
});

test("the UI writes no colour of its own", () => {
  const css = readFileSync("src/styles.css", "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const colour = /#[0-9a-f]{3,8}\b|\b(rgba?|hsla?)\(/i;
  expect(css).not.toMatch(colour);
  for (const file of readdirSync("src", { recursive: true, encoding: "utf8" })) {
    if (file.endsWith(".tsx") && !file.startsWith("test")) expect(readFileSync(`src/${file}`, "utf8"), file).not.toMatch(colour);
  }
});

test("a slow load says what it waits for, then draws grey shapes", async () => {
  serve({ [HOSTS]: "never" });
  const { container } = mount();
  expect(await screen.findByText("Loading hosts…")).toBeInTheDocument();
  expect(container.querySelector(".skeleton")).toBeNull();
  await waitFor(() => expect(container.querySelector(".skeleton")).not.toBeNull());
  expect(screen.queryByText(/0 hosts/)).toBeNull();
});

test("a host's name from the list shows while its page loads", async () => {
  serve({ "/api/v1/managed/hosts/1": "never" });
  mount("/hosts/1");
  expect(await screen.findByRole("heading", { name: "web-01" })).toBeInTheDocument();
  expect(screen.getByText("Loading host…")).toBeInTheDocument();
});

test("an empty environment is not a new server", async () => {
  localStorage.setItem("machinarchy.environment", "1");
  serve({ [`${HOSTS}&environment=1`]: { items: [] } });
  mount();
  expect(await screen.findByRole("heading", { name: "No hosts yet" })).toBeInTheDocument();
  expect(rivet()).toBeInTheDocument();
  for (const add of screen.getAllByRole("button", { name: "Add host" })) expect(add).toBeEnabled();
  expect(screen.queryByRole("table")).toBeNull();
});

test("a filter that matches nothing is plain text with Clear filter", async () => {
  await open();
  await userEvent.type(screen.getByLabelText("Filter hosts"), "role=db");
  expect(screen.getByText(/No host matches/)).toHaveTextContent("No host matches role=db");
  expect(rivet()).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Clear filter" }));
  expect(screen.getByRole("link", { name: "web-01" })).toBeInTheDocument();
});

test("when /me fails, the server not reachable page retries", async () => {
  vi.stubGlobal("fetch", async () => {
    throw new TypeError("Failed to fetch");
  });
  mount();
  expect(await screen.findByRole("heading", { name: "Server not reachable" })).toBeInTheDocument();
  expect(rivet()).toBeNull();
  serve({});
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("link", { name: "web-01" })).toBeInTheDocument();
});

test("a host or list that fails to load is a plain error with Retry", async () => {
  serve({ "/api/v1/managed/hosts/1": 500 });
  const detail = mount("/hosts/1");
  expect(await screen.findByRole("alert")).toHaveTextContent("database is locked");
  expect(rivet()).toBeNull();
  serve({ "/api/v1/managed/hosts/1": host("1", "web-01", "True", "SSHVerified") });
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("button", { name: "Run a command" })).toBeInTheDocument();
  detail.unmount();

  serve({ [HOSTS]: 500 });
  mount();
  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't load hosts");
  expect(screen.queryByRole("heading", { name: "No hosts yet" })).toBeNull();
  serve({});
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("link", { name: "web-01" })).toBeInTheDocument();
});

test("Quiet mode hides Rivet and the friendly lines, and is remembered", async () => {
  localStorage.setItem("machinarchy.guide", "skipped");
  serve({ [HOSTS]: { items: [] } });
  mount();
  await screen.findByRole("heading", { name: "No hosts yet" });
  expect(screen.getByText(/It needs machines/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Your account" }));
  await userEvent.click(screen.getByRole("switch", { name: "Quiet mode" }));
  expect(rivet()).toBeNull();
  expect(screen.queryByText(/It needs machines/)).toBeNull();
  expect(screen.getByRole("heading", { name: "No hosts yet" })).toBeInTheDocument();
  expect(document.documentElement).toHaveClass("quiet");
  expect(localStorage.getItem("machinarchy.quiet")).toBe("on");
});

test("the account menu says who you are, and its theme and Quiet mode apply at once", async () => {
  localStorage.setItem("machinarchy.theme", "light");
  localStorage.setItem("machinarchy.quiet", "on");
  await open();
  await userEvent.click(screen.getByRole("button", { name: "Your account" }));
  const menu = within(screen.getByRole("region", { name: "Your account" }));
  expect(menu.getByText("maria")).toBeInTheDocument();
  expect(menu.getByText("Owner of this server")).toBeInTheDocument();
  const theme = within(menu.getByRole("radiogroup", { name: "Theme" }));
  expect(theme.getAllByRole("radio").map((r) => r.closest("label")!.textContent)).toEqual(["System", "Light", "Dark"]);
  expect(theme.getByRole("radio", { name: "Light" })).toBeChecked();
  expect(menu.getByRole("switch", { name: "Quiet mode" })).toBeChecked();
  expect(menu.getByRole("switch", { name: "Quiet mode" })).toHaveAccessibleDescription("Hides Rivet and the friendly lines");
  expect(menu.getByRole("link", { name: "Setup guide" })).toHaveAttribute("href", "/start");
  expect(menu.getByRole("button", { name: "Sign out" })).toBeInTheDocument();
  await userEvent.click(theme.getByRole("radio", { name: "Dark" }));
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(localStorage.getItem("machinarchy.theme")).toBe("dark");
});

test("the account menu works by keyboard: arrows change the theme, Esc gives the focus back", async () => {
  await open();
  const button = screen.getByRole("button", { name: "Your account" });
  await userEvent.click(button);
  await userEvent.tab();
  expect(screen.getByRole("radio", { name: "System" })).toHaveFocus();
  await userEvent.keyboard("{ArrowRight}");
  expect(localStorage.getItem("machinarchy.theme")).toBe("light");
  await userEvent.tab();
  expect(screen.getByRole("switch", { name: "Quiet mode" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("link", { name: "Setup guide" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("link", { name: "The words used here" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("button", { name: "What's new" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("button", { name: "Report a problem" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("button", { name: "Get the CLI" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("link", { name: "Change password" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("link", { name: "Two-factor sign-in" })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole("button", { name: "Sign out" })).toHaveFocus();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("region", { name: "Your account" })).toBeNull();
  expect(button).toHaveFocus();
});

test("a host's page shows its way in, labels, fact tiles and Check now", async () => {
  const gib = 1024 ** 3;
  const calls: string[] = [];
  const detail = {
    ...host("1", "web-01", "True", "SSHVerified"),
    spec: { accessTarget: { endpoint: "10.0.0.1" } },
    facts: {
      collectedAt: new Date().toISOString(),
      osPlatform: "linux",
      osName: "Ubuntu",
      osVersion: "24.04",
      kernel: "6.8.0",
      architecture: "amd64",
      logicalCpus: 16,
      memory: { totalBytes: 64 * gib, availableBytes: 32 * gib },
      rootFs: { totalBytes: 200 * gib, availableBytes: 104 * gib },
    },
  };
  serve({ "/api/v1/managed/hosts/1": detail });
  const base = globalThis.fetch;
  vi.stubGlobal("fetch", (path: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      calls.push(path);
      return Promise.resolve(new Response("{}", { status: 200 }));
    }
    return base(path, init);
  });
  mount("/hosts/1");
  expect(await screen.findByRole("button", { name: "Run a command" })).toBeInTheDocument();
  expect(screen.getByText("SSH")).toBeInTheDocument();
  expect(within(screen.getByRole("list", { name: "Environment and labels" })).getByText("role=web")).toBeInTheDocument();
  expect(screen.getByText("16 cores · amd64")).toBeInTheDocument();
  expect(screen.getByText("48% of 200.0 GiB")).toBeInTheDocument();
  expect(screen.getByText("64.0 GiB")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Check now" }));
  expect(calls).toEqual(["/api/v1/managed/hosts/1/check"]);
});
