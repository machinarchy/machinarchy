import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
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
const sidebar = () => within(screen.getByRole("navigation", { name: "Operate" }));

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

test("with no hosts the sidebar has no sub-views and no counts", async () => {
  serve();
  await open();
  for (const name of [/Needs you/, /Unreachable/, /Working/]) expect(sidebar().queryByRole("link", { name })).toBeNull();
  expect(sidebar().getByRole("link", { name: "Hosts" })).toHaveTextContent(/^Hosts$/);
});

test("with hosts, a sub-view at 0 shows no count", async () => {
  serve({ hosts: [web] });
  await open();
  expect(sidebar().getByRole("link", { name: /^Hosts\s?1$/ })).toBeInTheDocument();
  expect(sidebar().getByRole("link", { name: "Working" })).toHaveTextContent(/^Working$/);
});

test("the sidebar foot shows the server, its release and Collapse [", async () => {
  serve();
  await open();
  expect(await sidebar().findByText("Server ok · v0.41.0")).toBeInTheDocument();
  expect(sidebar().getByRole("button", { name: "Collapse sidebar" })).toHaveTextContent("Collapse[");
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
  await user.click(within(screen.getByRole("group", { name: "Environments" })).getByRole("button", { name: "production" }));
  expect(screen.getByRole("button", { name: "Environment: production" })).toHaveFocus();
  expect(localStorage.getItem("machinarchy.environment")).toBe("1");
  expect(asked).toContain(`${HOSTS}&environment=1`);
});

test("with one environment the pill names it", async () => {
  serve({ environments: [{ id: 1, name: "production", protected: true }] });
  await open();
  expect(await screen.findByRole("button", { name: "Environment: production" })).toBeInTheDocument();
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

test("no two items of one sidebar have the same icon", async () => {
  serve({ hosts: [web] });
  const user = userEvent.setup();
  await open();
  for (const section of ["Operate", "Configuration", "Settings"]) {
    await user.click(within(screen.getByRole("navigation", { name: "Sections" })).getByRole("link", { name: section }));
    // The host views under Hosts have a lamp, not an icon.
    const icons = within(screen.getByRole("navigation", { name: section }))
      .getAllByRole("link")
      .flatMap((link) => link.querySelector("svg")?.innerHTML ?? []);
    expect(icons.length).toBeGreaterThan(1);
    expect(new Set(icons).size, section).toBe(icons.length);
  }
});
