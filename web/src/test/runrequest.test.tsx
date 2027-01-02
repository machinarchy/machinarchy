// Who may only look asks an owner for a run (ADR-139): the Run window, the page
// of the run, and what the owner reads and sends.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { RunForecast } from "../api";
import { App } from "../App";

const RUNS = "/api/v1/managed/operations";
const SEES = /You see whether it worked, not what it printed\./;
const host = (id: string, name: string, environmentId: number) => ({
  metadata: { id, name, labels: {}, createdAt: "", updatedAt: "", environmentId },
  spec: { accessTarget: { endpoint: `10.0.0.${id}:22` } },
  status: { phase: "Active", conditions: [{ type: "Ready", status: "True", reason: "SSHVerified" }] },
});
const reader = { id: 7, username: "olena", role: "reader", runRequests: true };
const inStaging = { ...reader, environmentRoles: [{ environmentId: 2, environment: "staging", role: "operator" }] };
const mustAsk: RunForecast = { allowed: true, needsApproval: true, reasons: [{ code: "role", environments: ["production"] }], approver: "other", waitSeconds: 3600 };

const waiting = (change: Record<string, unknown> = {}, spec: Record<string, unknown> = {}) => ({
  id: "0a1b2c3d-0000-4000-8000-000000000001",
  createdAt: new Date().toISOString(),
  createdBy: { userId: 7 },
  requested: true,
  spec: { task: { name: "exec.run", input: { argv: ["df", "-h"] }, timeoutSeconds: 60 }, reason: "disk is full", approvalReasons: [{ code: "asked" }], ...spec },
  status: { state: "PendingApproval", approval: { expiresAt: "2099-01-01T00:00:00Z" }, targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Pending" }] },
  ...change,
});
const ID = waiting().id;

let replies: Record<string, unknown>;
let forecast: RunForecast | undefined;
let sent: { path: string; body?: Record<string, unknown> }[];
let answer: (path: string) => [number, unknown];

beforeEach(() => {
  forecast = mustAsk;
  sent = [];
  answer = () => [201, waiting()];
  replies = {
    "/api/v1/me": reader,
    "/api/v1/environments": [{ id: 1, name: "production", protected: false }, { id: 2, name: "staging", protected: false }],
    "/api/v1/managed/hosts?limit=100": { items: [host("1", "web-01", 1), host("2", "stg-01", 2)] },
    "/api/v1/managed/run-templates?limit=100": { items: [{ id: "t1", name: "Restart a service", latestRevision: 4 }] },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (path === `${RUNS}/preview`) return json(200, { hosts: [], targetsHash: "h1", run: body.run ? forecast : undefined });
    if (init?.method === "POST") {
      sent.push({ path, body });
      return json(...answer(path));
    }
    return json(path in replies ? 200 : 404, replies[path] ?? {});
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
async function open(...names: string[]) {
  mount("/hosts");
  await screen.findByRole("link", { name: "web-01" });
  for (const name of names) await userEvent.click(screen.getByRole("checkbox", { name: `Select ${name}` }));
  await userEvent.click(screen.getByRole("button", { name: /^Run on/ }));
  return within(screen.getByRole("dialog", { name: "Run on hosts" }));
}

test("a reader asks: what they will see is said before, and the request says that it asks", async () => {
  const drawer = await open("web-01");
  const box = drawer.getByRole("combobox", { name: "Command" });
  // A template cannot be asked for, so none is offered.
  await userEvent.click(box);
  expect(drawer.queryByRole("option", { name: /Restart a service/ })).toBeNull();
  await userEvent.type(box, "df -h");
  expect(await drawer.findByText("Your role can look, not run")).toBeInTheDocument();
  expect(drawer.getByText(SEES)).toBeInTheDocument();
  expect(drawer.queryByText(/You see the output/)).toBeNull();
  expect(drawer.queryByRole("switch", { name: "Ask for approval first" })).toBeNull();
  await userEvent.click(drawer.getByRole("button", { name: "Change how it runs" }));
  expect(drawer.queryByRole("switch", { name: /Show the output/ })).toBeNull();
  expect(drawer.getByTitle(/--ask-approval -- df -h$/)).toBeInTheDocument();

  await userEvent.click(drawer.getByRole("button", { name: "Ask for approval" }));
  expect(sent[0]).toMatchObject({ path: RUNS, body: { hostIds: ["1"], askApproval: true } });
  expect(await screen.findByText("An owner has to say yes")).toBeInTheDocument();
  expect(screen.queryByText(/run without asking/)).toBeNull();
});

test("an operator where the hosts are runs without asking", async () => {
  forecast = undefined;
  replies["/api/v1/me"] = inStaging;
  const drawer = await open("stg-01");
  await userEvent.type(drawer.getByRole("combobox", { name: "Command or template" }), "df");
  expect(await drawer.findByRole("button", { name: "Run on 1 host" })).toBeEnabled();
  await userEvent.click(drawer.getByRole("button", { name: "Run on 1 host" }));
  expect(sent[0].body).not.toHaveProperty("askApproval");
});

test("one host without the role makes the whole run a request, and a template cannot be asked for", async () => {
  replies["/api/v1/me"] = inStaging;
  const drawer = await open("web-01", "stg-01");
  const box = drawer.getByRole("combobox", { name: "Command or template" });
  await userEvent.type(box, "df");
  await userEvent.click(await drawer.findByRole("button", { name: "Ask for approval" }));
  expect(sent[0].body).toMatchObject({ askApproval: true });
  expect((sent[0].body!.hostIds as string[]).sort()).toEqual(["1", "2"]);
});

test("a template is refused in words where the role is missing", async () => {
  replies["/api/v1/me"] = inStaging;
  const drawer = await open("web-01");
  await userEvent.click(drawer.getByRole("combobox", { name: "Command or template" }));
  await userEvent.click(await drawer.findByRole("option", { name: /Restart a service/ }));
  expect(await drawer.findByText(/ask an owner for a command, but not for a template/)).toBeInTheDocument();
  expect(drawer.getByRole("button", { name: /^Run on|^Ask for/ })).toBeDisabled();
});

test("without the setting a reader is told who can run, as before", async () => {
  replies["/api/v1/me"] = { ...reader, runRequests: undefined };
  const drawer = await open("web-01");
  await userEvent.type(drawer.getByRole("combobox"), "df");
  expect(drawer.getByText(/can look but not run/)).toBeInTheDocument();
  expect(drawer.getByRole("button", { name: "Run on 1 host" })).toBeDisabled();
});

test("nobody can say yes, and what is not allowed, stop a request", async () => {
  forecast = { ...mustAsk, approver: "nobody" };
  const drawer = await open("web-01");
  await userEvent.type(drawer.getByRole("combobox"), "df");
  expect(await drawer.findByText("Nobody can approve this")).toBeInTheDocument();
  expect(drawer.getByRole("button", { name: "Ask for approval" })).toBeDisabled();
});

test("the author reads what they asked for on its page, and can cancel it", async () => {
  replies[`${RUNS}/${ID}`] = waiting();
  mount(`/runs/${ID}`);
  const card = within(await screen.findByRole("region", { name: "Approval" }));
  expect(card.getByLabelText("What would run")).toHaveTextContent("df -h");
  expect(card.getByText("Reason: disk is full")).toBeInTheDocument();
  expect(card.getByText(SEES)).toBeInTheDocument();
  expect(card.queryByText(/may only look/)).toBeNull();
  expect(card.getByRole("button", { name: "Approve run" })).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Cancel run" }));
  expect(sent[0].path).toBe(`${RUNS}/${ID}/cancel`);
});

test("another reader neither reads nor cancels it", async () => {
  replies["/api/v1/me"] = { ...reader, id: 8 };
  replies[`${RUNS}/${ID}`] = waiting({}, { task: { name: "exec.run", timeoutSeconds: 60 }, reason: undefined });
  mount(`/runs/${ID}`);
  expect(await screen.findByText("What would run is shown to operators and owners.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Cancel run" })).toBeNull();
});

test("a failed request is asked for again, only where it failed", async () => {
  replies[`${RUNS}/${ID}`] = waiting({ status: { state: "Failed", approval: { expiresAt: "", decision: "approved", decidedByUserId: 1 }, targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Failed", result: { exitCode: 1 } }] } });
  mount(`/runs/${ID}`);
  await userEvent.click(await screen.findByRole("button", { name: "Ask again where it failed" }));
  const drawer = within(await screen.findByRole("dialog", { name: "Run on hosts" }));
  expect(drawer.getByRole("combobox")).toHaveValue("df -h");
  expect(await drawer.findByRole("button", { name: "Ask for approval" })).toBeEnabled();
});

const owner = { id: 1, username: "maria", role: "owner", runRequests: true };
const missing = (...environments: string[]) => ({ approvalReasons: [{ code: "role", environments }, { code: "program", program: "re\u200bboot" }, { code: "asked" }] });
const members = [{ id: 1, username: "maria", role: "owner" }, { id: 2, username: "sam", role: "owner" }, { id: 7, username: "olena", role: "reader" }];

test("an owner reads first that the author may only look, and sends back where", async () => {
  Object.assign(replies, { "/api/v1/me": owner, "/api/v1/members": members, [`${RUNS}/${ID}`]: waiting({}, missing("production", "staging")) });
  mount(`/runs/${ID}`);
  const card = within(await screen.findByRole("region", { name: "Approval" }));
  const role = await card.findByText("olena may only look in production and staging.");
  const rule = card.getByText(/A rule here asks for approval for re\\u\{200b\}boot/);
  expect(role.compareDocumentPosition(rule) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await userEvent.click(card.getByRole("button", { name: "Approve run" }));
  expect(sent[0]).toEqual({ path: `${RUNS}/${ID}/approve`, body: { roleMissingIn: ["production", "staging"] } });
});

test("an approval that is refused once shows the reason, and the next one names it", async () => {
  Object.assign(replies, { "/api/v1/me": owner, "/api/v1/members": members, [`${RUNS}/${ID}`]: waiting({ requested: false }, { approvalReasons: [{ code: "asked" }] }) });
  answer = () => {
    replies[`${RUNS}/${ID}`] = waiting({ requested: false }, missing("production"));
    return [409, { error: "whoever asked may not run commands in production now", code: "author_role_missing" }];
  };
  mount(`/runs/${ID}`);
  const card = within(await screen.findByRole("region", { name: "Approval" }));
  expect(await card.findByText("olena asked for approval by choice.")).toBeInTheDocument();
  await userEvent.click(card.getByRole("button", { name: "Approve run" }));
  expect(sent[0].body).toBeUndefined();
  expect(await card.findByText("olena may only look in production.")).toBeInTheDocument();
  expect(card.getByText(/may not run commands in production now/)).toBeInTheDocument();
  answer = () => [200, waiting()];
  await userEvent.click(card.getByRole("button", { name: "Approve run" }));
  await waitFor(() => expect(sent[1]?.body).toEqual({ roleMissingIn: ["production"] }));
});

test("the requests of one person stand together and are decided one by one", async () => {
  const item = (id: string, userId: number, createdByName: string) => ({ id, task: "exec.run", state: "PendingApproval", createdAt: new Date().toISOString(), createdBy: { userId }, createdByName, requested: true, title: id, targets: {} });
  Object.assign(replies, {
    "/api/v1/me": owner,
    "/api/v1/members": members,
    [`${RUNS}?limit=100&state=PendingApproval`]: { items: [item("op-a", 7, "olena"), item("op-b", 9, "ivan"), item("op-c", 7, "olena")] },
  });
  mount("/approvals");
  await screen.findByRole("region", { name: "Run op-a" });
  expect(screen.getAllByRole("region", { name: /^Run op-/ }).map((r) => r.getAttribute("aria-label"))).toEqual(["Run op-a", "Run op-c", "Run op-b"]);
  expect(screen.getAllByText(/who may not run them alone/)).toHaveLength(1);
  expect(screen.getByText(/2 requests of/)).toHaveTextContent("2 requests of olena");
});

test("Members says what a reader can do here", async () => {
  Object.assign(replies, { "/api/v1/me": owner, "/api/v1/members": members });
  mount("/settings/members");
  expect(await screen.findByText(/Can ask an owner to run a command, and starts nothing alone/)).toBeInTheDocument();
});
