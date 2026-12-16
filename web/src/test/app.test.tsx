import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readFileSync } from "node:fs";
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
    if (init?.method === "POST") {
      posted = JSON.parse(String(init.body));
      return new Response(JSON.stringify({ error: "program is not allowed", code: "execution_not_allowed" }), { status: 403 });
    }
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});

async function open() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={["/hosts"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("link", { name: "web-01" });
}

test("the frame has four tabs, a quiet Run button and a sidebar that remembers itself", async () => {
  await open();
  const tabs = within(screen.getByRole("navigation", { name: "Sections" })).getAllByRole("link");
  expect(tabs.map((t) => t.textContent)).toEqual(["Operate", "Configuration", "Automation", "Settings"]);
  expect(screen.getByRole("button", { name: "Run" })).not.toHaveClass("btn-primary");
  await userEvent.click(screen.getByRole("button", { name: "Collapse sidebar" }));
  expect(localStorage.getItem("machinarchy.sidebar")).toBe("closed");
  await userEvent.click(tabs[1]);
  expect(screen.getByText(/Coming soon/)).toBeInTheDocument();
  expect(screen.queryByRole("navigation", { name: "Operate" })).toBeNull();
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

test("the run drawer sends each box as one argument and shows a refusal", async () => {
  await open();
  await userEvent.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run" }));
  await userEvent.type(drawer.getByLabelText("Program"), "systemctl");
  await userEvent.click(drawer.getByRole("button", { name: "Add argument" }));
  await userEvent.type(drawer.getByLabelText("Argument 1"), "a b | c");
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(await drawer.findByRole("alert")).toHaveTextContent("program is not allowed");
  expect(posted).toEqual({
    hostIds: ["1"],
    concurrency: 1,
    task: { name: "exec.run", input: { argv: ["systemctl", "a b | c"], detach: true }, timeoutSeconds: 60 },
  });
});

test("a reader can look at the run drawer but not run", async () => {
  vi.stubGlobal("fetch", async (path: string) =>
    new Response(JSON.stringify(path === "/api/v1/me" ? { id: 2, username: "rui", role: "reader" } : (replies[path] ?? {}))),
  );
  await open();
  await userEvent.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  await userEvent.click(screen.getByRole("button", { name: "Run on 1 host" }));
  const drawer = within(screen.getByRole("dialog", { name: "Run" }));
  await userEvent.type(drawer.getByLabelText("Program"), "uptime");
  expect(drawer.getByRole("button", { name: "Run on 1 host" })).toBeDisabled();
  expect(drawer.getByText(/can look but not run/)).toBeInTheDocument();
});

test("a host that was not reached is named as such", () => {
  for (const reason of ["ConnectionFailed", "ConnectionRefused", "ConnectionTimedOut", "TargetNotAllowed"]) {
    expect(hostState(host("9", "web-09", "False", reason) as Host).label).toBe("Can't connect");
  }
});

test("the UI writes no colour of its own", () => {
  const css = readFileSync("src/styles.css", "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  expect(css).not.toMatch(/#[0-9a-f]{3,8}\b|\b(rgba?|hsla?)\(/i);
});
