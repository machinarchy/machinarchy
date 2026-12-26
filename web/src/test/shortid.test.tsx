// A run opens from the short ID that the CLI and the pages print.
import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const ID = "1a2b3c4d-0c60-4c7e-906a-c7391ed80acd";
const TWIN = "1a2b3c4d-1111-4c7e-906a-c7391ed80acd";
const LIST = "/api/v1/managed/operations?limit=500";
const summary = (id: string) => ({ id, task: "exec.run", state: "Succeeded", createdAt: "2026-12-01T00:00:00Z", title: "uptime" });

let replies: Record<string, unknown>;
let asked: string[];
let at: string;

beforeEach(() => {
  asked = [];
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    [LIST]: { items: [summary("9f2b3c4d-0c60-4c7e-906a-c7391ed80acd"), summary(ID)] },
    [`/api/v1/managed/operations/${ID}`]: {
      id: ID,
      createdBy: { userId: 2 },
      spec: { task: { name: "exec.run", input: { argv: ["uptime"] }, timeoutSeconds: 60 } },
      status: { state: "Succeeded", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Succeeded" }] },
    },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    asked.push(path);
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function At() {
  at = useLocation().pathname;
  return null;
}

function mount(path: string) {
  localStorage.setItem("machinarchy.guide", "skipped");
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
        <At />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test.each(["r-1a2b3c4d", "R-1A2B3C4D", "1a2b3c4d", "r-1a2b3c", `r-${ID}`])("%s opens the run", async (short) => {
  mount(`/runs/${short}`);
  expect(await screen.findByRole("heading", { name: "Run uptime" })).toBeInTheDocument();
  expect(at).toBe(`/runs/${ID}`);
});

test("a short ID that fits several runs lists them", async () => {
  replies[LIST] = { items: [summary(ID), summary(TWIN)] };
  mount("/runs/r-1a2b3c4d");
  expect(await screen.findByText(/2 runs start with r-1a2b3c4d/)).toBeInTheDocument();
  expect(screen.getByRole("link", { name: new RegExp(ID) })).toHaveAttribute("href", `/runs/${ID}`);
  expect(screen.getByRole("link", { name: new RegExp(TWIN) })).toHaveAttribute("href", `/runs/${TWIN}`);
});

// The list leaves out what the person may not see, so both read the same.
test("a short ID that fits no run, or one out of sight, says so", async () => {
  replies[LIST] = { items: [] };
  mount("/runs/r-1a2b3c4d");
  expect(await screen.findByText(/There is no run with this ID/)).toBeInTheDocument();
  expect(screen.getByText(/500 newest runs/)).toBeInTheDocument();
});

test("too short an ID finds nothing and asks for nothing", async () => {
  mount("/runs/r-1a2");
  expect(await screen.findByText(/There is no run with this ID/)).toBeInTheDocument();
  expect(asked).not.toContain(LIST);
});

test("a whole ID asks for no list", async () => {
  mount(`/runs/${ID}`);
  await screen.findByRole("heading", { name: "Run uptime" });
  expect(asked).not.toContain(LIST);
});

test("a list that cannot be read is an error, not a missing run", async () => {
  delete replies[LIST];
  mount("/runs/r-1a2b3c4d");
  expect(await screen.findByText("Couldn't look up this run")).toBeInTheDocument();
  await waitFor(() => expect(screen.queryByText(/There is no run with this ID/)).toBeNull());
});

test("the tab that is not chosen in the Run window has a colour and a ground of its own", () => {
  const rule = /^\.drawer-tabs \.tab \{([^}]*)\}/m.exec(readFileSync("src/styles.css", "utf8"))?.[1];
  expect(rule).toMatch(/background: transparent/);
  expect(rule).toMatch(/color: var\(--ink-muted\)/);
});
