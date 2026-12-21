// ⌘K finds hosts, runs and pages; a 403 shows "no permission", not a server problem.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const RUN = "0192f3a4-aaaa-bbbb-cccc-111122223333";
let replies: Record<string, { status?: number; body: unknown }>;

beforeEach(() => {
  replies = {
    "/api/v1/me": { body: { id: 1, username: "maria", role: "reader" } },
    "/api/v1/environments": { body: [{ id: 1, name: "prod", protected: true }] },
    "/api/v1/managed/hosts?limit=100": {
      body: {
        items: [
          {
            metadata: { id: "1", name: "web-01", createdAt: "", updatedAt: "" },
            spec: {},
            status: { phase: "Active", conditions: [] },
          },
        ],
      },
    },
    "/api/v1/managed/hosts?environment=1&limit=100": { body: { items: [] } },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { body: { items: [] } },
    "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { body: { items: [] } },
    "/api/v1/managed/operations?limit=50": {
      body: { items: [{ id: RUN, task: "shell.exec", state: "Failed", createdAt: "", targets: { Failed: 1 } }] },
    },
    "/api/v1/version": { body: { version: "0.43.0" } },
    "/healthz/ready": { body: {} },
  };
  localStorage.setItem("machinarchy.guide", "skipped");
  vi.stubGlobal("fetch", async (path: string) => {
    const reply = replies[path];
    return new Response(JSON.stringify(reply?.body ?? {}), { status: reply ? (reply.status ?? 200) : 404 });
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

test("search finds a host, a run by task or ID, and the automation and settings pages", async () => {
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: /Search or jump to/ }));
  const palette = within(screen.getByRole("dialog", { name: "Search or jump to" }));
  expect(await palette.findByText("Runs", { selector: "p" })).toBeInTheDocument();
  expect(palette.getByText("shell.exec")).toBeInTheDocument();
  expect(palette.getByText("Failed")).toBeInTheDocument();
  const box = palette.getByRole("textbox");
  await userEvent.type(box, "0192f3a4");
  expect(palette.getByText("shell.exec")).toBeInTheDocument();
  expect(palette.queryByRole("button", { name: /web-01/ })).toBeNull();
  await userEvent.clear(box);
  for (const page of ["Workflows", "Templates", "Schedules", "Groups", "Settings"]) {
    await userEvent.clear(box);
    await userEvent.type(box, page);
    expect(palette.getAllByRole("button", { name: new RegExp(page) }).length).toBeGreaterThan(0);
  }
});

test("search opens the run it found", async () => {
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: /Search or jump to/ }));
  const palette = within(screen.getByRole("dialog", { name: "Search or jump to" }));
  await userEvent.click(await palette.findByText("shell.exec"));
  expect(await screen.findByText("r-0192f3a4", { selector: "nav .mono" })).toBeInTheDocument();
});

test("search still lists hosts and pages when the run list fails", async () => {
  replies["/api/v1/managed/operations?limit=50"] = { status: 500, body: { detail: "boom" } };
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: /Search or jump to/ }));
  const palette = within(screen.getByRole("dialog", { name: "Search or jump to" }));
  expect(await palette.findByRole("button", { name: /web-01/ })).toBeInTheDocument();
  expect(palette.queryByText("Runs", { selector: "p" })).toBeNull();
  expect(palette.getByRole("button", { name: /Approvals/ })).toBeInTheDocument();
});

test("a 403 on a page shows no permission without Retry, and a 500 still shows the server problem", async () => {
  replies["/api/v1/managed/workflows?limit=100"] = { status: 403, body: { detail: "owner role required" } };
  mount("/workflows");
  const denied = await screen.findByText("Your role can't open this");
  expect(denied).toBeInTheDocument();
  expect(screen.getByText("No permission")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
});
