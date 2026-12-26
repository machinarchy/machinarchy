// Settings only reads, and a Reader never triggers an owner-only call.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let replies: Record<string, unknown>;
let requests: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "reader" },
    "/api/v1/environments": [{ id: 1, name: "prod", protected: true }],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/managed/hosts?environment=1&limit=100": { items: [] },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { items: [] },
    "/api/v1/version": { version: "0.43.0" },
    "/healthz/ready": {},
  };
  requests = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    requests.push(`${init?.method ?? "GET"} ${path}`);
    const reply = replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const forbidden = /users|invitations|secrets|audit|members/;

// ADR-113 §4: protected is a lock, and no lamp that would mean a state.
test("Settings shows a protected environment with a lock and no lamp", async () => {
  replies["/api/v1/environments"] = [{ id: 1, name: "prod", protected: true }, { id: 2, name: "lab", protected: false }];
  mount("/settings");
  const table = await screen.findByRole("table", { name: "Environments" });
  const cell = (name: string) => within(table).getByRole("row", { name: new RegExp(name) }).querySelectorAll("td")[1]!;
  expect(cell("prod")).toHaveTextContent(/^Protected$/);
  expect(cell("prod").querySelector("svg")).not.toBeNull();
  expect(cell("prod").querySelector(".lamp")).toBeNull();
  expect(cell("lab")).toHaveTextContent(/^Not protected$/);
  expect(cell("lab").querySelector("svg, .lamp")).toBeNull();
});

test("a Reader sees owner-only areas locked and no owner-only call is made", async () => {
  mount("/settings");
  expect(await screen.findByRole("heading", { name: "Workspace" })).toBeTruthy();
  expect(await screen.findByRole("table", { name: "Environments" })).toBeTruthy();
  expect(screen.getAllByText("Protected").length).toBeGreaterThan(0);
  const table = screen.getByRole("table", { name: "Owner-only areas" });
  expect(table.textContent).toContain("Members");
  expect(table.textContent).toContain("Secrets");
  expect(screen.getAllByText(/Owner only\. Ask a workspace owner\./)).toHaveLength(3);
  expect(table.textContent).not.toContain("machinarchy secret");
  expect(requests.filter((r) => forbidden.test(r))).toEqual([]);
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});

test("an owner sees where each area is, still without calling it", async () => {
  replies["/api/v1/me"] = { id: 1, username: "olga", role: "owner" };
  mount("/settings");
  expect(await screen.findByRole("link", { name: "Open Members" })).toHaveAttribute("href", "/settings/members");
  for (const command of ["machinarchy secret", "machinarchy audit"]) {
    expect(await screen.findByText(command)).toBeTruthy();
  }
  expect(requests.filter((r) => forbidden.test(r))).toEqual([]);
});

test("the server page shows the release and says the rest is not available", async () => {
  mount("/settings/server");
  expect(await screen.findByText("0.43.0")).toBeTruthy();
  expect(screen.getByText(/not available yet/)).toBeTruthy();
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});
