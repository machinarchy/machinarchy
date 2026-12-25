// What's new after an update, "Report a problem", and a page that breaks.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readFileSync } from "node:fs";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { Broken } from "../components/Broken";
import { bugForm } from "../components/ReportProblem";
import { NEWS } from "../news";

const web01 = { metadata: { id: "1", name: "web-01", labels: {}, createdAt: "", updatedAt: "" }, spec: {}, status: { phase: "Active", conditions: [] } };
let hosts: unknown[];
let version: string;
let schedules: number;
const asked: string[] = [];
beforeEach(() => {
  localStorage.clear();
  [hosts, version, schedules] = [[web01], "0.57.0", 200];
  asked.length = 0;
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 7, username: "maria", role: "owner" },
      "/api/v1/environments": [],
      "/api/v1/version": { version },
      "/api/v1/managed/hosts?limit=100": { items: hosts },
      "/api/v1/managed/schedules?limit=100": { items: [] },
    };
    if (path.includes("/schedules") && schedules !== 200) return new Response(JSON.stringify({ error: "it broke", requestId: "r1" }), { status: schedules, headers: { "X-Request-ID": "r1" } });
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

async function mount(path = "/words") {
  const page = render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("navigation", { name: "Main" });
  await waitFor(() => expect(asked).toContain("/api/v1/managed/hosts?limit=100"));
  return page;
}
const card = () => screen.queryByRole("region", { name: "What's new" });
const seen = () => localStorage.getItem("machinarchy.news.7");
const fromMenu = async (name: string) => {
  await userEvent.click(screen.getByRole("button", { name: "Your account" }));
  await userEvent.click(screen.getByRole("button", { name }));
};

test("the news are up to three short lines with the day they were written", () => {
  expect(NEWS.id).toMatch(/^\d{4}-\d{2}-\d{2}$/);
  expect(NEWS.lines.length).toBeGreaterThan(0);
  expect(NEWS.lines.length).toBeLessThanOrEqual(3);
  for (const line of NEWS.lines) expect(line.length, line).toBeLessThanOrEqual(120);
});

test("after an update it says what is new, until it is closed for good", async () => {
  localStorage.setItem("machinarchy.news.7", "2026-01-01");
  const page = await mount();
  const news = within(await screen.findByRole("region", { name: "What's new" }));
  expect(news.getAllByRole("listitem")).toHaveLength(NEWS.lines.length);
  expect(news.getByRole("link", { name: "All changes" })).toHaveAttribute("rel", "noreferrer");
  await userEvent.click(news.getByRole("button", { name: "Got it" }));
  expect(card()).toBeNull();
  expect(seen()).toBe(NEWS.id);
  page.unmount();
  await mount();
  expect(card()).toBeNull();
  // Nothing was asked of anybody else.
  expect(asked.filter((path) => !path.startsWith("/"))).toEqual([]);
});

test("somebody who used this browser before there were news sees them once", async () => {
  localStorage.setItem("machinarchy.recent", "1");
  await mount();
  expect(await screen.findByRole("region", { name: "What's new" })).toBeInTheDocument();
});

test("a new server has no news, also not once its first host is there", async () => {
  hosts = [];
  localStorage.setItem("machinarchy.sidebar", "open");
  const page = await mount();
  await waitFor(() => expect(seen()).toBe(NEWS.id));
  expect(card()).toBeNull();
  page.unmount();
  hosts = [web01];
  await mount();
  expect(card()).toBeNull();
});

test("somebody new on a server that runs for long has no news either", async () => {
  await mount();
  await waitFor(() => expect(seen()).toBe(NEWS.id));
  expect(card()).toBeNull();
});

test("Quiet mode hides the news, and the account menu shows them when asked", async () => {
  localStorage.setItem("machinarchy.news.7", "2026-01-01");
  localStorage.setItem("machinarchy.quiet", "on");
  await mount();
  await screen.findByRole("heading", { name: "The words used here" });
  expect(card()).toBeNull();
  await fromMenu("What's new");
  expect(card()).toHaveFocus();
});

test("only the version goes into the address of the bug form", () => {
  const template = readFileSync("../.github/ISSUE_TEMPLATE/bug_report.yml", "utf8");
  expect(template).toContain("id: control-plane-version");
  const address = new URL(bugForm("0.57.0"));
  expect(address.origin + address.pathname).toBe("https://github.com/machinarchy/machinarchy/issues/new");
  expect([...address.searchParams]).toEqual([
    ["template", "bug_report.yml"],
    ["control-plane-version", "v0.57.0"],
  ]);
  expect(bugForm("dev")).toContain("control-plane-version=dev");
  for (const odd of [undefined, "", "web-01.example.com:22 failed", "a".repeat(65)]) expect([...new URL(bugForm(odd)).searchParams.keys()], odd).toEqual(["template"]);
});

test("Report a problem says what leaves this server, and asks GitHub for nothing itself", async () => {
  await mount("/hosts");
  await fromMenu("Report a problem");
  const dialog = within(screen.getByRole("dialog", { name: "Report a problem" }));
  expect(await dialog.findByText("v0.57.0")).toBeInTheDocument();
  const form = dialog.getByRole("link", { name: "Open the form" });
  expect(form).toHaveAttribute("href", bugForm("0.57.0"));
  for (const link of dialog.getAllByRole("link")) {
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noreferrer");
  }
  expect(dialog.getByRole("link", { name: "Report it privately" })).toHaveAttribute("href", "https://github.com/machinarchy/machinarchy/security/advisories/new");
  expect(asked.filter((path) => !path.startsWith("/"))).toEqual([]);
});

test.each([
  [500, true],
  [503, false],
  [404, false],
])("a part of a page that failed with %i offers a report: %s", async (status, offered) => {
  schedules = status;
  await mount("/schedules");
  const failure = within((await screen.findAllByRole("alert"))[0]);
  expect(!!failure.queryByRole("button", { name: "Report a problem" })).toBe(offered);
});

test("a page that breaks says so instead of staying white, and another page starts afresh", async () => {
  const quiet = vi.spyOn(console, "error").mockImplementation(() => {});
  const Bad = () => {
    throw new Error("x is undefined");
  };
  const at = (path: string, page: React.ReactNode) => (
    <QueryClientProvider client={new QueryClient()}>
      <Broken path={path}>{page}</Broken>
    </QueryClientProvider>
  );
  const page = render(at("/a", <Bad />));
  expect(screen.getByRole("alert")).toHaveTextContent("This page stopped working");
  expect(screen.getByText("x is undefined").closest("details")).not.toHaveAttribute("open");
  await userEvent.click(screen.getByRole("button", { name: "Report a problem" }));
  expect(screen.getByRole("dialog", { name: "Report a problem" })).toBeInTheDocument();
  page.rerender(at("/b", <p>fine</p>));
  expect(screen.getByText("fine")).toBeInTheDocument();
  quiet.mockRestore();
});
