import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "../App";

const HOSTS = "/api/v1/managed/hosts?limit=100";
const web = {
  metadata: { id: "1", name: "web-01", createdAt: "", updatedAt: "" },
  spec: {},
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
};

const TWO = [
  { id: 1, name: "production", protected: true },
  { id: 2, name: "staging", protected: false },
];

function serve({ hosts = [] as unknown[], role = "owner", ready = 200, environments = TWO } = {}) {
  const asked: string[] = [];
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", role },
    "/api/v1/version": { version: "0.41.0" },
    "/api/v1/environments": environments,
    "/api/v1/managed/operations?limit=50": { items: [] },
    [HOSTS]: { items: hosts },
    [`${HOSTS}&environment=1`]: { items: hosts },
  };
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    if (path === "/healthz/ready") return new Response("{}", { status: ready });
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
  return asked;
}

async function open() {
  localStorage.setItem("machinarchy.guide", "skipped");
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByText(/^\d+ hosts?( in \w+)? · /);
}
const header = () => within(screen.getByRole("heading", { name: "Hosts" }).closest("header")!);
const sidebar = () => within(screen.getByRole("navigation", { name: "Main" }));
const group = (name: string) => sidebar().getByRole("button", { name });

afterEach(() => vi.unstubAllGlobals());

test.each([[[]], [[web]]])("the page header has Add host beside the filter (%j)", async (hosts) => {
  serve({ hosts });
  await open();
  expect(header().getByLabelText("Filter hosts")).toBeInTheDocument();
  expect(header().getByRole("button", { name: "Add host" })).not.toHaveClass("btn-primary");
});

test("the empty state has one primary button, an agent command and the CLI command", async () => {
  serve();
  const user = userEvent.setup();
  await open();
  const card = within(screen.getByRole("heading", { name: "No hosts yet" }).closest("section")!);
  expect(card.getByRole("button", { name: "Add host" })).toHaveClass("btn-primary");
  expect(document.querySelectorAll(".btn-primary")).toHaveLength(1);
  expect(card.getByText("machinarchy hosts add web-01 10.0.1.1")).toBeInTheDocument();
  expect(card.getByRole("button", { name: "Copy" })).toBeInTheDocument();
  await user.click(card.getByRole("button", { name: "Install an agent" }));
  expect(await screen.findByRole("heading", { name: "Add your first host" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "With an agent" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByText("machinarchy hosts add NAME --agent")).toBeInTheDocument();
});

test("a reader is told once who can add a host", async () => {
  serve({ role: "reader" });
  await open();
  for (const button of screen.getAllByRole("button", { name: "Add host" })) expect(button).toBeDisabled();
  expect(screen.getAllByText("An owner can add hosts.")).toHaveLength(1);
});

const unready = (id: string, reason: string) => ({
  ...web,
  metadata: { ...web.metadata, id, name: `web-0${id}` },
  status: { phase: "Active", conditions: [{ type: "Ready", status: "False", reason }] },
});
const states = /^\d+ (needs? you|unreachable|working)$/;

test("with no hosts the sidebar has no sub-views and no counts", async () => {
  serve();
  await open();
  expect(sidebar().queryByRole("link", { name: states })).toBeNull();
  expect(sidebar().getByRole("link", { name: "Hosts" })).toHaveTextContent(/^Hosts$/);
});

test("a state at 0 has no row under Hosts", async () => {
  serve({ hosts: [web] });
  await open();
  expect(sidebar().getByRole("link", { name: /^Hosts\s?1$/ })).toBeInTheDocument();
  expect(sidebar().queryByRole("link", { name: states })).toBeNull();
});

test("the states under Hosts are said in words", async () => {
  serve({ hosts: [unready("1", "ConnectionRefused"), unready("2", "HostKeyPendingApproval"), unready("3", "NotObserved")] });
  await open();
  for (const name of ["2 need you", "1 unreachable", "1 working"]) expect(sidebar().getByRole("link", { name })).toBeInTheDocument();
});

test("aria-current marks one row: the page, or the view of the hosts", async () => {
  serve({ hosts: [unready("1", "ConnectionRefused")] });
  const user = userEvent.setup();
  await open();
  const current = () => sidebar().getAllByRole("link").filter((l) => l.getAttribute("aria-current") === "page");
  expect(current().map((l) => l.title)).toEqual(["Hosts"]);
  await user.click(sidebar().getByRole("link", { name: "1 unreachable" }));
  expect(current().map((l) => l.title)).toEqual(["1 unreachable"]);
  await user.click(sidebar().getByRole("link", { name: "Runs" }));
  expect(current().map((l) => l.title)).toEqual(["Runs"]);
});

// The rows of the menu, without the server's line in its foot.
const rows = () => sidebar().getAllByRole("link").filter((l) => l.classList.contains("side-item")).map((l) => l.title);
const automation = ["Templates", "Workflows", "Schedules", "Groups"];
const configuration = ["Configurations", "Files", "Assignments", "Plans", "Rollouts", "Policies", "Compliance", "Imports"];

test("one menu: the everyday pages, then groups that open, close and are remembered", async () => {
  serve();
  const user = userEvent.setup();
  await open();
  expect(screen.queryByRole("navigation", { name: "Sections" })).toBeNull();
  // Outside every group, Automation is open.
  expect(rows()).toEqual(["Hosts", "Runs", "Approvals", ...automation]);
  expect(group("Automation")).toHaveAttribute("aria-expanded", "true");
  expect(group("Configuration")).toHaveAttribute("aria-expanded", "false");
  await user.click(group("Configuration"));
  expect(rows()).toEqual(["Hosts", "Runs", "Approvals", ...automation, ...configuration]);
  expect(localStorage.getItem("machinarchy.menu")).toBe("configuration");
  await user.click(sidebar().getByRole("link", { name: "Policies" }));
  // Automation was not opened by hand, so it closes on a Configuration page.
  expect(group("Automation")).toHaveAttribute("aria-expanded", "false");
  // The group of the page can be closed, and then stands for the page.
  await user.click(group("Configuration"));
  expect(sidebar().queryByRole("link", { name: "Policies" })).toBeNull();
  expect(group("Configuration")).toHaveAttribute("aria-current", "true");
  expect(localStorage.getItem("machinarchy.menu")).toBe("");
});

test("a group opened before is open again", async () => {
  localStorage.setItem("machinarchy.menu", "configuration");
  serve();
  await open();
  expect(group("Configuration")).toHaveAttribute("aria-expanded", "true");
  localStorage.removeItem("machinarchy.menu");
});

test("the host states are under Hosts only while a Hosts page is open", async () => {
  serve({ hosts: [unready("1", "ConnectionRefused")] });
  const user = userEvent.setup();
  await open();
  expect(sidebar().getByRole("link", { name: "1 unreachable" })).toBeInTheDocument();
  await user.click(sidebar().getByRole("link", { name: "Runs" }));
  expect(sidebar().queryByRole("link", { name: states })).toBeNull();
});

test("the gear leads to Settings, where the menu shows only its pages and the way back", async () => {
  serve();
  const user = userEvent.setup();
  await open();
  const gear = screen.getByRole("link", { name: "Settings" });
  expect(gear).not.toHaveAttribute("aria-current");
  await user.click(gear);
  const menu = within(screen.getByRole("navigation", { name: "Settings" }));
  expect(menu.getAllByRole("link").filter((l) => l.classList.contains("side-item")).map((l) => l.title)).toEqual(["Back to Hosts", "Workspace", "Members", "Server"]);
  expect(gear).toHaveAttribute("aria-current", "true");
  await user.click(menu.getByRole("link", { name: "Server" }));
  expect(gear).toHaveAttribute("aria-current", "true");
  await user.click(menu.getByRole("link", { name: "Back to Hosts" }));
  expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
});

test("collapsed, a group is its icon: it opens the first page and lists the others", async () => {
  serve();
  const user = userEvent.setup();
  await open();
  await user.keyboard("[[");
  expect(sidebar().queryByRole("button", { name: "Configuration" })).toBeNull();
  const icon = sidebar().getByRole("link", { name: "Configuration" });
  expect(icon).toHaveAttribute("href", "/configurations");
  const fly = within(sidebar().getByRole("group", { name: "Configuration pages" }));
  expect(fly.getAllByRole("link").map((l) => l.textContent)).toEqual(configuration);
  await user.click(fly.getByRole("link", { name: "Rollouts" }));
  expect(icon).toHaveAttribute("aria-current", "true");
  expect(fly.getByRole("link", { name: "Rollouts" })).toHaveAttribute("aria-current", "page");
});

const onPhone = () => {
  let phone = true;
  const changes = new Set<() => void>();
  vi.stubGlobal("matchMedia", (query: string) => ({
    get matches() {
      return query.includes("max-width") && phone;
    },
    addEventListener: (_: string, changed: () => void) => changes.add(changed),
    removeEventListener: (_: string, changed: () => void) => changes.delete(changed),
  }));
  return () =>
    act(() => {
      phone = false;
      changes.forEach((changed) => changed());
    });
};
const menuButton = () => screen.getByRole("button", { name: "Menu" });
const phoneMenu = () => screen.queryByRole("dialog", { name: "Menu" });

test("on a phone the menu opens from a button and takes the focus", async () => {
  onPhone();
  serve({ hosts: [unready("1", "ConnectionRefused")] });
  const user = userEvent.setup();
  await open();
  // The bar has no logo, gear or account: they are in the menu.
  expect(screen.queryByRole("navigation", { name: "Main" })).toBeNull();
  expect(screen.queryByRole("link", { name: "Settings" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Your account" })).toBeNull();
  await user.click(menuButton());
  const menu = within(phoneMenu()!);
  expect(phoneMenu()).toHaveFocus();
  expect(menu.getByRole("link", { name: /^Hosts/ })).toHaveAttribute("aria-current", "page");
  expect(menu.queryByRole("link", { name: "1 unreachable" })).toBeNull();
  expect(menu.queryByRole("button", { name: /sidebar/ })).toBeNull();
});

test("the phone's menu closes by Escape, the cross, a tap beside it and a picked page", async () => {
  onPhone();
  serve();
  const user = userEvent.setup();
  await open();
  const closes = async (close: () => Promise<void>) => {
    await user.click(menuButton());
    await close();
    expect(phoneMenu()).toBeNull();
    expect(menuButton()).toHaveFocus();
  };
  await closes(() => user.keyboard("{Escape}"));
  await closes(() => user.click(screen.getByRole("button", { name: "Close the menu" })));
  await closes(() => user.click(phoneMenu()!.parentElement!));
  await closes(() => user.click(within(phoneMenu()!).getByRole("link", { name: "Runs" })));
  expect(await screen.findByRole("heading", { name: "Runs" })).toBeInTheDocument();
  // The page that is already open closes it too.
  await closes(() => user.click(within(phoneMenu()!).getByRole("link", { name: "Runs" })));
});

test("in the phone's menu the gear swaps the list and leaves the page", async () => {
  onPhone();
  serve();
  const user = userEvent.setup();
  await open();
  await user.click(menuButton());
  const menu = within(phoneMenu()!);
  const gear = menu.getByRole("button", { name: "Settings" });
  await user.click(gear);
  expect(gear).toHaveAttribute("aria-pressed", "true");
  const list = within(menu.getByRole("navigation", { name: "Settings" }));
  expect(list.getByRole("link", { name: "Workspace" })).toBeInTheDocument();
  expect(list.getByRole("link", { name: "Workspace" })).not.toHaveAttribute("aria-current");
  await user.click(list.getByRole("button", { name: "Back to the menu" }));
  expect(menu.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
  await user.click(gear);
  await user.click(menu.getByRole("link", { name: "Server" }));
  expect(phoneMenu()).toBeNull();
  // On a page of Settings the menu opens with the pages of Settings.
  await user.click(menuButton());
  expect(within(phoneMenu()!).getByRole("navigation", { name: "Settings" })).toBeInTheDocument();
});

test("the account row of the phone's menu has what the account menu has", async () => {
  onPhone();
  serve();
  const user = userEvent.setup();
  await open();
  await user.click(menuButton());
  const account = within(phoneMenu()!).getByRole("button", { name: "Your account" });
  await user.click(account);
  const panel = within(screen.getByRole("region", { name: "Your account" }));
  expect(panel.getByRole("radiogroup", { name: "Theme" })).toBeInTheDocument();
  expect(panel.getByRole("switch", { name: "Quiet mode" })).toBeInTheDocument();
  expect(panel.getByRole("link", { name: "Setup guide" })).toBeInTheDocument();
  expect(panel.getByRole("button", { name: "Sign out" })).toBeInTheDocument();
  // Escape closes the panel first, then the menu.
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("region", { name: "Your account" })).toBeNull();
  expect(account).toHaveFocus();
  await user.keyboard("{Escape}");
  expect(phoneMenu()).toBeNull();
});

test("turned to a wide screen, the phone's menu gives way to the sidebar", async () => {
  const turn = onPhone();
  serve();
  const user = userEvent.setup();
  await open();
  await user.click(menuButton());
  turn();
  expect(phoneMenu()).toBeNull();
  expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Menu" })).toBeNull();
});

test("the sidebar foot shows the server, its release and the collapse button", async () => {
  serve();
  await open();
  const server = await sidebar().findByRole("link", { name: /Server ok/ });
  expect(server).toHaveTextContent("Server okv0.41.0");
  expect(server).toHaveAttribute("href", "/settings/server");
  const toggle = sidebar().getByRole("button", { name: "Collapse sidebar" });
  expect(toggle).toHaveAttribute("title", "Collapse sidebar  [");
  expect(toggle).toHaveAttribute("aria-expanded", "true");
});

test("collapsed by [, every row keeps its name", async () => {
  serve({ hosts: [unready("1", "ConnectionRefused")] });
  const user = userEvent.setup();
  await open();
  await user.keyboard("[[");
  expect(sidebar().getByRole("button", { name: "Expand sidebar" })).toHaveAttribute("aria-expanded", "false");
  expect(sidebar().queryByRole("link", { name: states })).toBeNull();
  expect(sidebar().getByRole("link", { name: /^Hosts.*1 needs you/ })).toHaveAttribute("title", "Hosts");
  expect(sidebar().getByRole("link", { name: "Runs" })).toHaveAttribute("title", "Runs");
});

test("a server that is not ready says so in the foot", async () => {
  serve({ ready: 503 });
  await open();
  expect(await sidebar().findByText("Server not ready")).toBeInTheDocument();
});

test("the environment pill picks an environment and closes on Escape", async () => {
  const asked = serve({ hosts: [web] });
  const user = userEvent.setup();
  await open();
  const pill = screen.getByRole("button", { name: "Environment: All environments" });
  await user.click(pill);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("group", { name: "Environments" })).toBeNull();
  expect(pill).toHaveFocus();
  await user.click(pill);
  await user.click(within(screen.getByRole("group", { name: "Environments" })).getByRole("button", { name: /^production/ }));
  expect(screen.getByRole("button", { name: "Environment: production, protected" })).toHaveFocus();
  expect(localStorage.getItem("machinarchy.environment")).toBe("1");
  expect(asked).toContain(`${HOSTS}&environment=1`);
});

test("with one environment the pill names it", async () => {
  serve({ environments: [{ id: 1, name: "production", protected: true }] });
  await open();
  expect(await screen.findByRole("button", { name: "Environment: production, protected" })).toBeInTheDocument();
});

const at = (id: string, environmentId: number, status = "True", reason = "SSHVerified") => ({
  ...web,
  metadata: { ...web.metadata, id, name: `host-${id}`, environmentId },
  status: { phase: "Active", conditions: [{ type: "Ready", status, reason }] },
});

const openMenu = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(screen.getByRole("button", { name: /^Environment:/ }));
  return within(screen.getByRole("group", { name: "Environments" }));
};

test("the environment menu says each one's hosts and state in words", async () => {
  serve({
    hosts: [at("1", 1, "False", "ConnectionRefused"), at("2", 1), at("3", 2)],
    environments: [...TWO, { id: 3, name: "old-lab", protected: false }],
  });
  const user = userEvent.setup();
  await open();
  const menu = await openMenu(user);
  expect(menu.getByRole("button", { name: /^All environments.*3 hosts/ })).toHaveAttribute("aria-pressed", "true");
  expect(menu.getByRole("button", { name: /^production.*protected.*2 hosts.*1 needs you/ })).toBeInTheDocument();
  expect(menu.getByRole("button", { name: /^staging.*1 host.*All healthy/ })).toBeInTheDocument();
  expect(menu.getByRole("button", { name: /^old-lab.*No hosts yet/ })).not.toHaveTextContent("healthy");
  expect(menu.queryByText(/is protected:/)).toBeNull();
  await user.click(menu.getByRole("button", { name: /^production/ }));
  expect((await openMenu(user)).getByText(/^production is protected:/)).toBeInTheDocument();
});

test("counts that did not load leave the names and call nothing healthy", async () => {
  serve();
  const fetched = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string) => (path === HOSTS ? new Response("{}", { status: 500 }) : fetched(path)));
  const user = userEvent.setup();
  localStorage.setItem("machinarchy.environment", "1");
  await open();
  const menu = await openMenu(user);
  expect(menu.getByRole("button", { name: /^staging/ })).toBeInTheDocument();
  expect(menu.queryByText(/All healthy|No hosts yet|\d+ hosts?/)).toBeNull();
});

test("the hosts of all environments are read only when the menu opens", async () => {
  const asked = serve({ hosts: [web] });
  const user = userEvent.setup();
  localStorage.setItem("machinarchy.environment", "1");
  await open();
  await screen.findByRole("button", { name: "Environment: production, protected" });
  // The frame may read all hosts before it knows the picked environment.
  asked.length = 0;
  await user.click(screen.getByRole("link", { name: "Runs" }));
  await screen.findByRole("heading", { name: "Runs" });
  expect(asked).not.toContain(HOSTS);
  await openMenu(user);
  expect(asked).toContain(HOSTS);
});

test("arrows, Enter and Escape work in the environment menu", async () => {
  serve({ hosts: [web] });
  const user = userEvent.setup();
  await open();
  const pill = screen.getByRole("button", { name: "Environment: All environments" });
  pill.focus();
  await user.keyboard("{ArrowDown}");
  const menu = within(screen.getByRole("group", { name: "Environments" }));
  expect(menu.getByRole("button", { name: /^All environments/ })).toHaveFocus();
  await user.keyboard("{ArrowUp}");
  expect(menu.getByRole("link", { name: "Manage environments" })).toHaveFocus();
  expect(menu.getByRole("link", { name: "Manage environments" })).toHaveAttribute("href", "/settings/workspace");
  await user.keyboard("{ArrowDown}{ArrowDown}{Enter}");
  expect(screen.getByRole("button", { name: "Environment: production, protected" })).toHaveFocus();
});

test("the search lists hosts with their state and only pages that exist", async () => {
  serve({ hosts: [{ ...web, metadata: { ...web.metadata, labels: { role: "web" } } }] });
  await open();
  await userEvent.click(screen.getByRole("button", { name: /Search or jump to/ }));
  const palette = within(screen.getByRole("dialog", { name: "Search or jump to" }));
  expect(palette.getByText("Hosts", { selector: "p" })).toBeInTheDocument();
  expect(palette.getByText("Pages", { selector: "p" })).toBeInTheDocument();
  expect(palette.getByText("role=web")).toBeInTheDocument();
  expect(palette.getByText("Healthy")).toBeInTheDocument();
  expect(palette.getByRole("button", { name: /Approvals/ })).toBeInTheDocument();
  // Section headings are not pages; only real routes are listed.
  for (const hidden of ["Configuration", "Automation"]) expect(palette.queryByText(hidden)).toBeNull();
  await userEvent.type(palette.getByRole("textbox"), "zzz");
  expect(palette.getByText("Nothing matches.")).toBeInTheDocument();
});

test("no two items of one menu have the same icon", async () => {
  serve({ hosts: [web] });
  const user = userEvent.setup();
  await open();
  const unique = (label: string) => {
    // The first drawing of a row is its icon; a group's second is its arrow.
    const icons = [...screen.getByRole("navigation", { name: label }).querySelectorAll(".side-item")].flatMap(
      (row) => row.querySelector("svg")?.innerHTML ?? [],
    );
    expect(icons.length).toBeGreaterThan(1);
    expect(new Set(icons).size, label).toBe(icons.length);
  };
  unique("Main");
  await user.click(screen.getByRole("link", { name: "Settings" }));
  unique("Settings");
});
