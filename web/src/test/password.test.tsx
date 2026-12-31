// Changing your own password: what is said before, sent, and left after.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const CURRENT = "correct-horse-battery";
const NEXT = "seven-quiet-lanterns";

let signedIn: boolean;
let answer: () => Response;
let sent: Record<string, unknown>[];

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  signedIn = true;
  sent = [];
  answer = () => {
    signedIn = false; // the server ends every session
    return json({ message: "Password changed", revokedTokens: 0, liveTokens: 0 });
  };
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", email: "maria@example.com", role: "reader" },
    "/api/v1/environments": [],
    "/api/v1/sessions": { items: [] },
    "/api/v1/managed/hosts?limit=100": { items: [] },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init: RequestInit = {}) => {
    if (path === "/api/auth/login") {
      signedIn = true;
      return json({});
    }
    if (!signedIn) return json({ error: "sign in first" }, 401);
    if (path === "/api/v1/me/password") {
      sent.push(JSON.parse(String(init.body)));
      return answer();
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

const current = () => screen.findByLabelText("Current password");
const next = () => screen.getByLabelText("New password");
const again = () => screen.getByLabelText("New password again");
const save = () => screen.getByRole("button", { name: "Change password" });

async function fill(user: ReturnType<typeof userEvent.setup>, old = CURRENT, fresh = NEXT, repeat = fresh) {
  await user.type(await current(), old);
  await user.type(next(), fresh);
  await user.type(again(), repeat);
  await user.click(save());
}

test("the account menu leads to the page", async () => {
  const user = mount("/runs");
  await user.click(await screen.findByRole("button", { name: "Your account" }));
  await user.click(within(screen.getByRole("region", { name: "Your account" })).getByRole("link", { name: "Your account" }));
  expect(await screen.findByRole("heading", { name: "Your account" })).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "Your account" })).toBeNull();
  await waitFor(() => expect(document.title).toBe("Your account · Machinarchy"));
});

test("the rules and what happens are said before anything is typed", async () => {
  mount();
  expect(await current()).toHaveAttribute("autocomplete", "current-password");
  expect(await current()).toHaveAccessibleDescription(/counts as a failed sign-in/);
  for (const field of [next(), again()]) {
    expect(field).toHaveAttribute("type", "password");
    expect(field).toHaveAttribute("autocomplete", "new-password");
  }
  expect(next()).toHaveAccessibleDescription(/12 to 72.*common.*username.*email/);
  expect(screen.getByText(/ends every sign-in of your account.*this one/i)).toBeInTheDocument();
  expect(screen.getByText(/schedules.*keep running/i)).toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: "Also end my API tokens" })).not.toBeChecked();
});

test("a change keeps the API tokens, and leads to the sign-in page that says so", async () => {
  answer = () => {
    signedIn = false;
    return json({ revokedTokens: 0, liveTokens: 2 });
  };
  localStorage.setItem("machinarchy.recent", "h1");
  const user = mount();
  await fill(user);
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  expect(sent).toEqual([{ currentPassword: CURRENT, newPassword: NEXT, revokeTokens: false }]);
  const status = screen.getByRole("status");
  expect(status).toHaveTextContent("Password changed");
  expect(status).toHaveTextContent("2 API tokens still work");
  expect(localStorage.getItem("machinarchy.recent")).toBeNull();
  expect(document.body.innerHTML).not.toContain(NEXT);

  await user.type(screen.getByLabelText("Username or email"), "maria");
  await user.type(screen.getByLabelText("Password"), NEXT);
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  expect(await screen.findByRole("heading", { name: "Hosts" })).toBeInTheDocument();
});

test("the tokens end when asked, and the answer counts them", async () => {
  answer = () => {
    signedIn = false;
    return json({ revokedTokens: 1, liveTokens: 0 });
  };
  const user = mount();
  await user.click(await screen.findByRole("checkbox", { name: "Also end my API tokens" }));
  await fill(user);
  expect(await screen.findByRole("status")).toHaveTextContent("1 API token was ended");
  expect(screen.getByRole("status")).not.toHaveTextContent("still work");
  expect(sent[0]).toMatchObject({ revokeTokens: true });
});

// Nothing is sent, so none of these counts as a failed sign-in.
test.each([
  ["too short", CURRENT, "short", "short", /at least 12/],
  ["over 72 bytes, not characters", CURRENT, "ж".repeat(37), "ж".repeat(37), /at most 72/],
  ["not the same twice", CURRENT, NEXT, `${NEXT}x`, /not the same/],
  ["the current one", CURRENT, CURRENT, CURRENT, /differ from the current/],
])("a new password that is %s is refused here", async (_, old, fresh, repeat, message) => {
  const user = mount();
  await fill(user, old, fresh, repeat);
  expect(await screen.findByRole("alert")).toHaveTextContent(message);
  expect(sent).toEqual([]);
});

test.each([
  [403, "the current password is incorrect"],
  [400, "This password is too common. Try a longer phrase of a few random words."],
  [429, "too many failed attempts; try again later"],
])("a refusal by the server (%i) is shown, and the page stays", async (status, message) => {
  answer = () => json({ error: message }, status);
  const user = mount();
  await fill(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(message);
  expect(save()).toBeEnabled();
  expect(next()).toHaveValue(NEXT);
  if (status === 403) {
    expect(await current()).toHaveValue("");
    expect(await current()).toHaveFocus();
  }
});

test("an answer that never came says the password may have changed", async () => {
  answer = () => {
    throw new TypeError("Failed to fetch");
  };
  const user = mount();
  await fill(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(/may have changed/);
});

test("a session that ended meanwhile leads to the sign-in page, without claiming a change", async () => {
  answer = () => {
    signedIn = false;
    return json({ error: "sign in first" }, 401);
  };
  const user = mount();
  await fill(user);
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  expect(screen.queryByRole("status")).toBeNull();
});

test("a second press while the first is on its way sends nothing", async () => {
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  const plain = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const response = await plain(path, init);
    if (path === "/api/v1/me/password") await held;
    return response;
  });
  const user = mount();
  await fill(user);
  expect(save()).toBeDisabled();
  await user.click(save());
  release();
  await screen.findByRole("heading", { name: "Sign in" });
  expect(sent).toHaveLength(1);
});
