// The filter of Runs and Hosts is in the address: a copied link opens the same list.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation, useNavigate } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let asked: string[];
let at = "";
let back: () => void;

const summary = (id: string, state: string) => ({ id, task: "exec.run", state, createdAt: "2026-12-01T00:00:00Z", targets: {}, createdBy: { userId: 1 } });
const host = (id: string, name: string) => ({ metadata: { id, name }, spec: {}, status: {} });
const FAILED = "state=Failed&state=PartiallySucceeded&state=TimedOut&state=Interrupted";

beforeEach(() => {
  asked = [];
  localStorage.setItem("machinarchy.guide", "skipped");
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    const reply = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });
    if (path === "/api/v1/me") return reply({ id: 1, username: "maria", role: "owner" });
    if (path === "/api/v1/environments") return reply([]);
    if (path === "/api/v1/managed/hosts?limit=100") return reply({ items: [host("h1", "web-01"), host("h2", "db-01")] });
    if (path.startsWith("/api/v1/managed/operations?limit=50")) {
      // The failed run is older than the first page of all runs.
      return reply(path.includes("state=Failed") ? { items: [summary("old-failed", "Failed")] } : { items: [summary("newest", "Succeeded")], nextCursor: "c" });
    }
    return new Response("{}", { status: 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function Where() {
  const location = useLocation();
  const navigate = useNavigate();
  at = location.pathname + location.search;
  back = () => void navigate(-1);
  return null;
}

function mount(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
        <Where />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("Failed searches all runs, and Back returns", async () => {
  mount("/runs");
  await screen.findByRole("link", { name: /newest$/ });
  await userEvent.click(screen.getByRole("button", { name: /^Failed/ }));
  await screen.findByRole("link", { name: /old-failed$/ });
  expect(at).toBe("/runs?view=failed");
  expect(asked).toContain(`/api/v1/managed/operations?limit=50&${FAILED}`);
  back();
  await screen.findByRole("link", { name: /newest$/ });
  expect(at).toBe("/runs");
});

test("a copied link opens the same list: state, host and days", async () => {
  mount("/runs?view=failed&host=h2&from=2026-12-01&to=2026-12-02");
  await screen.findByRole("link", { name: /old-failed$/ });
  const after = new Date(2026, 11, 1).toISOString();
  const before = new Date(2026, 11, 3).toISOString();
  const query = new URLSearchParams({ limit: "50", host: "h2", createdAfter: after, createdBefore: before });
  expect(asked).toContain(`/api/v1/managed/operations?${query}&${FAILED}`);
  expect(await screen.findByRole("combobox", { name: "Host" })).toHaveValue("h2");
  expect(screen.getByLabelText("From")).toHaveValue("2026-12-01");
  expect(screen.getByLabelText("To")).toHaveValue("2026-12-02");
});

test("picking a host puts it in the address, and Clear takes all filters away", async () => {
  mount("/runs");
  await screen.findByRole("link", { name: /newest$/ });
  await userEvent.selectOptions(screen.getByRole("combobox", { name: "Host" }), "h1");
  await waitFor(() => expect(at).toBe("/runs?host=h1"));
  await userEvent.click(screen.getByRole("button", { name: "Clear filters" }));
  await waitFor(() => expect(at).toBe("/runs"));
});

test("a day that is no day is not sent", async () => {
  mount("/runs?from=yesterday");
  await screen.findByRole("link", { name: /newest$/ });
  expect(asked.filter((p) => p.includes("createdAfter"))).toEqual([]);
});

test("the Hosts filter is in the address", async () => {
  mount("/hosts?q=db");
  const box = await screen.findByRole("textbox", { name: "Filter hosts" });
  expect(box).toHaveValue("db");
  expect(await screen.findByRole("link", { name: "db-01" })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "web-01" })).toBeNull();
  await userEvent.clear(box);
  await userEvent.type(box, "web");
  await waitFor(() => expect(at).toBe("/hosts?q=web"));
  await userEvent.click(screen.getByRole("button", { name: /^All/ }));
  expect(at).toBe("/hosts?q=web");
});
