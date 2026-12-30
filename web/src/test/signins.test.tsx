// Where you're signed in: what is shown, and ending one or all.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let signedIn: boolean;
let sessions: Record<string, unknown>[];
let ended: string[];
let refuse: Response | undefined;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();

beforeEach(() => {
  signedIn = true;
  ended = [];
  refuse = undefined;
  sessions = [
    { id: "a1", current: true, client: "Firefox on macOS", clientIp: "203.0.113.7", createdAt: hoursAgo(2), expiresAt: hoursAgo(-22) },
    { id: "b2", current: false, client: "CLI on Linux", clientIp: "2001:db8::7", createdAt: hoursAgo(5), expiresAt: hoursAgo(-19) },
    { id: "c3", current: false, userAgent: "Mozilla/5.0 <b>odd</b>", createdAt: hoursAgo(9), expiresAt: hoursAgo(-15) },
  ];
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", email: "maria@example.com", role: "reader" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init: RequestInit = {}) => {
    if (!signedIn) return json({ error: "sign in first" }, 401);
    if (path.startsWith("/api/v1/sessions")) {
      if (init.method !== "DELETE") return json({ items: sessions });
      ended.push(path);
      if (refuse) return refuse;
      const id = path.split("/")[4];
      if (!id || sessions.find((s) => s.id === id)?.current) signedIn = false;
      sessions = id ? sessions.filter((s) => s.id !== id) : [];
      return json(id ? { message: "Session revoked" } : { revoked: 3 });
    }
    return json(replies[path] ?? {}, path in replies ? 200 : 404);
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path = "/account") {
  localStorage.setItem("machinarchy.guide", "skipped");
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return userEvent.setup();
}

const table = () => screen.findByRole("table", { name: "Where you're signed in" });
const rows = async () => within(await table()).getAllByRole("row").slice(1);

test("each sign-in says with what, from where and since when, and which one is this", async () => {
  mount();
  const [here, cli, odd] = await rows();
  expect(here).toHaveTextContent(/Firefox on macOS.*This browser.*203\.0\.113\.7.*2 h ago/);
  expect(cli).toHaveTextContent(/CLI on Linux.*2001:db8::7.*5 h ago/);
  expect(cli).not.toHaveTextContent("This browser");
  // An older server sends no words for it, and what the client sent is not repeated.
  expect(odd).toHaveTextContent(/Unknown.*9 h ago/);
  expect(odd).not.toHaveTextContent("odd");
  expect(screen.getByText(/API tokens are not in this list/)).toBeInTheDocument();
});

test("ending another one keeps you here", async () => {
  const user = mount();
  await user.click(await screen.findByRole("button", { name: "Sign out CLI on Linux, 2001:db8::7" }));
  await waitFor(async () => expect(await rows()).toHaveLength(2));
  expect(ended).toEqual(["/api/v1/sessions/b2"]);
  expect(screen.getByRole("heading", { name: "Your account" })).toBeInTheDocument();
});

test("ending this one signs you out", async () => {
  localStorage.setItem("machinarchy.recent", "h1");
  const user = mount();
  await user.click(await screen.findByRole("button", { name: "Sign out Firefox on macOS, 203.0.113.7" }));
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  expect(ended).toEqual(["/api/v1/sessions/a1"]);
  expect(localStorage.getItem("machinarchy.recent")).toBeNull();
});

test("ending all asks first, and then signs you out", async () => {
  const user = mount();
  await user.click(await screen.findByRole("button", { name: "Sign out everywhere" }));
  let dialog = within(screen.getByRole("dialog"));
  await user.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(ended).toEqual([]);

  await user.click(screen.getByRole("button", { name: "Sign out everywhere" }));
  dialog = within(screen.getByRole("dialog"));
  await user.click(dialog.getByRole("button", { name: "Sign out everywhere" }));
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  expect(ended).toEqual(["/api/v1/sessions"]);
  expect(screen.getByRole("status")).toHaveTextContent(/Every sign-in of your account was ended/);
});

test("one that had already ended is gone from the list, without an error", async () => {
  const user = mount();
  await rows();
  refuse = json({ error: "session not found" }, 404);
  sessions = sessions.slice(0, 1);
  await user.click(screen.getByRole("button", { name: "Sign out CLI on Linux, 2001:db8::7" }));
  await waitFor(async () => expect(await rows()).toHaveLength(1));
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a refusal is shown, and the list stays", async () => {
  const user = mount();
  await rows();
  refuse = json({ error: "the database is busy" }, 503);
  await user.click(screen.getByRole("button", { name: "Sign out CLI on Linux, 2001:db8::7" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("the database is busy");
  expect(await rows()).toHaveLength(3);
});

test("the old address of the page leads to it", async () => {
  mount("/account/password");
  expect(await screen.findByRole("heading", { name: "Your account" })).toBeInTheDocument();
  await waitFor(() => expect(document.title).toBe("Your account · Machinarchy"));
});
