// A run can say why: typed in the Run window, read by who approves.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let replies: Record<string, unknown>;
let bodies: Record<string, unknown>[];

const held = (reason?: string) => ({
  id: "op-1",
  createdBy: { userId: 2 },
  spec: { task: { name: "exec.run", input: { argv: ["uptime"] }, timeoutSeconds: 60 }, reason },
  status: { state: "PendingApproval", approval: { expiresAt: "2027-01-01T00:00:00Z" }, targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Pending" }] },
});

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [{ metadata: { id: "1", name: "web-01", generation: 1 }, spec: {}, status: {} }] },
    "/api/v1/managed/run-templates?limit=100": { items: [] },
    "/api/v1/managed/operations/op-1": held("disk full <script>x</script> \u202eelif"),
    "POST /api/v1/managed/operations": { id: "op-2", status: { state: "Queued", targets: [] } },
  };
  bodies = [];
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.body && !path.endsWith("/preview")) bodies.push(JSON.parse(init.body as string) as Record<string, unknown>);
    const reply = replies[`${init?.method ?? "GET"} ${path}`] ?? replies[path];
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

test("who approves reads the reason above the command, shown harmlessly", async () => {
  mount("/runs/op-1");
  const approval = within(await screen.findByRole("region", { name: "Approval" }));
  const reason = approval.getByText(/disk full/);
  expect(reason).toHaveTextContent("Reason: disk full <script>x</script> \\u{202e}elif");
  expect(reason.compareDocumentPosition(approval.getByLabelText("What would run")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(document.querySelector("script")).toBeNull();
});

test("a run without a reason looks as before", async () => {
  replies["/api/v1/managed/operations/op-1"] = held();
  mount("/runs/op-1");
  await screen.findByRole("region", { name: "Approval" });
  expect(screen.queryByText(/Reason:/)).toBeNull();
});

test("the Run window sends the reason with the run", async () => {
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: "Run" }));
  const dialog = within(screen.getByRole("dialog"));
  await userEvent.click(dialog.getByRole("button", { name: "Change the hosts" }));
  await userEvent.click(dialog.getByRole("checkbox", { name: /^web-01/ }));
  await userEvent.type(dialog.getByRole("combobox", { name: "Command or template" }), "uptime");
  await userEvent.type(dialog.getByRole("textbox", { name: /Why \(optional\)/ }), " ticket 42 ");
  expect(dialog.getByText(/Do not write passwords here/)).toBeTruthy();
  await userEvent.click(dialog.getByRole("button", { name: "Run on 1 host" }));
  expect(bodies.at(-1)).toMatchObject({ reason: "ticket 42" });
});
