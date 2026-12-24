// A listed run says what ran, on how many hosts, who asked and how long it took (119.1).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import type { OperationSummary } from "../api";
import { runAsker, runHosts, runTitle } from "../run/states";

const run = (more: Partial<OperationSummary>): OperationSummary => ({ id: "r1", task: "exec.run", state: "Succeeded", createdAt: "", targets: {}, ...more });
const template = { id: "t1", name: "restart-web", revision: 2 };

test("the title is the template, the command, or what kind of work it is", () => {
  expect(runTitle(run({ title: "systemctl restart nginx" }))).toBe("systemctl restart nginx");
  expect(runTitle(run({ title: "systemctl restart nginx", template }))).toBe("restart-web");
  expect(runTitle(run({ titleHidden: true, template }))).toBe("restart-web");
  expect(runTitle(run({ titleHidden: true }))).toBe("Command hidden");
  expect(runTitle(run({}))).toBe("Run a program"); // a server from before the title
  expect(runTitle(run({ task: "system.facts" }))).toBe("Collect host details");
  expect(runTitle(run({ title: "a\u202eb" }))).toBe("a\\u{202e}b");
});

test("who asked is a person, a token or a schedule", () => {
  expect(runAsker(run({ createdBy: { userId: 1 } }), 1)).toBe("You");
  expect(runAsker(run({ createdBy: { userId: 2 }, createdByName: "olena" }), 1)).toBe("olena");
  expect(runAsker(run({ createdBy: { userId: 2 } }), 1)).toBe("Another member");
  expect(runAsker(run({ createdBy: { userId: 2, apiTokenId: 5 }, createdByName: "olena" }), 1)).toBe("olena, with an API token");
  expect(runAsker(run({ createdBy: { userId: 2 }, createdByName: "olena", scheduleId: "s1" }), 1)).toBe("A schedule");
  expect(runHosts(run({ targets: { Succeeded: 2, Failed: 1 } }))).toBe("3 hosts");
  expect(runHosts(run({ targets: { Succeeded: 1 } }))).toBe("1 host");
  expect(runHosts(run({}))).toBe("");
});

beforeEach(() => {
  localStorage.setItem("machinarchy.guide", "skipped");
  const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString();
  const items = [
    run({ id: "op-1", title: "systemctl restart nginx", createdBy: { userId: 2 }, createdByName: "olena", targets: { Succeeded: 3 }, createdAt: ago(60), startedAt: ago(60), finishedAt: ago(48) }),
    run({ id: "op-2", titleHidden: true, createdBy: { userId: 1 }, state: "Running", targets: { Running: 1 }, createdAt: ago(20), startedAt: ago(20) }),
  ];
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    const reply = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });
    if (path === "/api/v1/me") return reply({ id: 1, username: "maria", role: "owner" });
    if (path === "/api/v1/environments") return reply([]);
    if (path === "/api/v1/managed/operations?limit=50") return reply({ items });
    return reply({ items: [] });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/runs"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("the Runs list names each run", async () => {
  mount();
  const [, first, second] = within(await screen.findByRole("table", { name: "Runs" })).getAllByRole("row");
  for (const text of ["systemctl restart nginx", "3 hosts", "olena", "12 s"]) expect(first).toHaveTextContent(text);
  for (const text of ["Command hidden", "1 host", "You", /running for 2\d s/]) expect(second).toHaveTextContent(text);
});

test("the search finds a run by its command", async () => {
  mount();
  await userEvent.click(await screen.findByRole("button", { name: /Search or jump to/ }));
  const palette = within(screen.getByRole("dialog", { name: "Search or jump to" }));
  await userEvent.type(palette.getByRole("textbox"), "restart ng");
  expect(await palette.findByRole("button", { name: /systemctl restart nginx/ })).toBeInTheDocument();
  expect(palette.queryByText("Command hidden")).toBeNull();
});
