// A form with typed text asks before it is lost, and only then.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { BrowserRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const KEYS = "/api/v1/managed/access-profiles?limit=100";
const host = { metadata: { id: "1", name: "web-01", labels: {}, createdAt: "", updatedAt: "" }, spec: {}, status: { phase: "Active", conditions: [] } };
const assignment = {
  id: "a1", name: "base", configurationId: "c1", configurationName: "ssh", revision: 1, mode: "detect", maxTargets: 5, resourceVersion: 1,
  targets: { selector: "tier=web" }, createdAt: "", updatedAt: "",
};
let replies: Record<string, unknown>;

beforeEach(() => {
  localStorage.setItem("machinarchy.guide", "skipped");
  window.history.replaceState(null, "", "/hosts");
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [host] },
    [KEYS]: { items: [{ id: "k1", name: "deploy-key" }] },
    "/api/v1/managed/access-profiles/k1": { id: "k1", name: "deploy-key", spec: { connectorKind: "ssh", username: "deploy" } },
    "/api/v1/managed/configurations?limit=100": { items: [{ id: "c1", name: "ssh", latestRevision: 1, createdAt: "" }] },
    "/api/v1/managed/config-assignments?limit=500": { items: [assignment] },
    "/api/v1/managed/config-assignments/base": assignment,
    "/api/v1/managed/config-assignments/base/drift": { assignmentId: "a1", name: "base", state: "compliant", hosts: [], history: [], suspended: [], pauses: [], local: [] },
    "POST /api/v1/managed/configurations": { id: "c2", name: "nginx", latestRevision: 1, createdAt: "" },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const key = init?.method && init.method !== "GET" ? `${init.method} ${path}` : path;
    return new Response(JSON.stringify(replies[key] ?? {}), { status: key in replies ? 200 : 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function open(path: string) {
  // The page before this one, for Back.
  window.history.pushState({ idx: 0, key: "a" }, "", "/runs");
  window.history.pushState({ idx: 1, key: "b" }, "", path);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </QueryClientProvider>,
  );
}
const question = () => screen.queryByRole("dialog", { name: "Leave without saving?" });
const answer = async (name: string) => userEvent.click(within(await screen.findByRole("dialog", { name: "Leave without saving?" })).getByRole("button", { name }));
const form = (name: string) => screen.queryByRole("dialog", { name });
const settle = () => act(() => new Promise((done) => setTimeout(done, 60)));
const press = async (name: string) => userEvent.click(await screen.findByRole("button", { name }));

/** Opens each form and gives one of its text fields. */
const forms: [string, string, () => Promise<HTMLElement>][] = [
  ["New configuration", "/configurations", async () => (await press("New configuration"), screen.findByLabelText(/^Document/))],
  ["New assignment", "/assignments", async () => (await press("New assignment"), screen.findByLabelText("Tag selector"))],
  ["Change base", "/assignments/base", async () => (await press("Change"), screen.findByLabelText("Tag selector"))],
  ["Pause enforcement", "/assignments/base", async () => (await press("Pause"), screen.findByLabelText(/^Why/))],
  ["Add a host", "/hosts", async () => (await press("Add host"), screen.findByLabelText(/^Address/))],
];

test.each(forms)("%s: Esc closes an untouched form, and asks about a changed one", async (name, path, field) => {
  open(path);
  await field();
  await userEvent.keyboard("{Escape}");
  expect(form(name)).toBeNull();
  expect(question()).toBeNull();

  const input = await field();
  await userEvent.type(input, "x");
  await userEvent.keyboard("{Escape}");
  expect(question()).toBeInTheDocument();
  // Esc again keeps it, and the focus goes back to where it was.
  await userEvent.keyboard("{Escape}");
  expect(question()).toBeNull();
  expect(input).toHaveFocus();
  expect((input as HTMLInputElement).value).toMatch(/x$/);

  // What was changed and put back is not changed.
  await userEvent.type(input, "{Backspace}");
  await userEvent.click(within(form(name)!).getByRole("button", { name: "Cancel" }));
  expect(form(name)).toBeNull();
  expect(question()).toBeNull();

  await userEvent.type(await field(), "x");
  await userEvent.click(within(form(name)!).getByRole("button", { name: "Close" }));
  await answer("Discard");
  expect(form(name)).toBeNull();
  // Nothing of it is kept.
  expect(((await field()) as HTMLInputElement).value).not.toMatch(/x$/);
  expect(JSON.stringify({ ...localStorage, ...sessionStorage })).not.toContain('"x"');
});

test.each(forms)("%s: Back asks, stays, and goes", async (name, path, field) => {
  open(path);
  const input = await field();
  await userEvent.type(input, "x");
  window.history.back();
  await waitFor(() => expect(question()).toBeInTheDocument());
  await settle();
  expect(window.location.pathname).toBe(path);
  await answer("Keep editing");
  expect(input).toBeInTheDocument();
  window.history.back();
  await answer("Discard");
  await waitFor(() => expect(window.location.pathname).toBe("/runs"));
  expect(form(name)).toBeNull();
  expect(await screen.findByRole("heading", { name: "Runs" })).toBeInTheDocument();
});

test("Back from an untouched form just goes", async () => {
  open("/configurations");
  await forms[0][2]();
  window.history.back();
  await waitFor(() => expect(window.location.pathname).toBe("/runs"));
  expect(question()).toBeNull();
});

test("the page for a host asks at a link, at the other way and at a reload", async () => {
  open("/hosts/new");
  const reload = () => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  };
  const name = await screen.findByLabelText(/^Name/);
  expect(reload()).toBe(false);
  await userEvent.type(name, "web-02");
  expect(reload()).toBe(true);
  await userEvent.click(screen.getByRole("link", { name: "Back to hosts" }));
  await answer("Keep editing");
  expect(window.location.pathname).toBe("/hosts/new");
  expect(name).toHaveValue("web-02");

  await userEvent.click(screen.getByRole("button", { name: "With an agent" }));
  await answer("Discard");
  const agent = await screen.findByLabelText(/^Name/);
  expect(agent).toHaveValue("");
  await userEvent.type(agent, "web-03");
  await userEvent.click(screen.getByRole("link", { name: "Back to hosts" }));
  await answer("Discard");
  expect(window.location.pathname).toBe("/hosts");
  expect(reload()).toBe(false);
});

test("a new key counts too, and its own Back keeps what was typed", async () => {
  open("/hosts");
  await forms[4][2]();
  await press("New key");
  await userEvent.type(await screen.findByLabelText(/^User name/), "ops");
  await press("Back");
  await press("New key");
  expect(screen.getByLabelText(/^User name/)).toHaveValue("ops");
  await userEvent.keyboard("{Escape}");
  expect(question()).toBeInTheDocument();
});

test("a form that was saved does not ask", async () => {
  open("/configurations");
  await userEvent.type(await forms[0][2](), "items");
  await userEvent.type(screen.getByLabelText(/^Name/), "nginx");
  await press("Create configuration");
  await waitFor(() => expect(window.location.pathname).toBe("/configurations/nginx"));
  expect(question()).toBeNull();
  expect(form("New configuration")).toBeNull();
});
