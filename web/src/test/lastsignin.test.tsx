// After signing in: when and from where it was the time before, and what failed since.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let signedIn: boolean;
let previous: Record<string, unknown> | undefined;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const at = new Date(Date.now() - 50 * 3_600_000).toISOString();

beforeEach(() => {
  signedIn = false;
  previous = { at, client: "Firefox on macOS", clientIp: "203.0.113.7", failedTries: 0 };
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", email: "maria@example.com", role: "reader" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/sessions": { items: [] },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/auth/login") {
      signedIn = true;
      return json({ token: "t", user: {}, previousSignIn: previous });
    }
    if (!signedIn) return json({ error: "sign in first" }, 401);
    return json(replies[path] ?? {}, path in replies ? 200 : 404);
  });
});
afterEach(() => vi.unstubAllGlobals());

async function signIn(path = "/") {
  localStorage.setItem("machinarchy.guide", "skipped");
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("Username or email"), "maria");
  await user.type(screen.getByLabelText("Password"), "pw");
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  await screen.findByRole("button", { name: "Your account" });
  return user;
}
const line = () => screen.queryByRole("region", { name: "Your last sign-in" });

test("says when, with what and from where, and goes when closed", async () => {
  const user = await signIn();
  expect(line()).toHaveTextContent(/You last signed in 2 d ago.* with Firefox on macOS, from 203\.0\.113\.7\./);
  expect(line()).not.toHaveTextContent("failed");
  await user.click(within(line()!).getByRole("button", { name: "Close" }));
  expect(line()).toBeNull();
});

test("without failed tries it goes with the next page", async () => {
  const user = await signIn();
  expect(line()).not.toBeNull();
  await user.click(screen.getByRole("link", { name: "Runs" }));
  expect(line()).toBeNull();
});

test("failed tries are counted, stay until closed and lead to the password", async () => {
  previous = { ...previous, failedTries: 3 };
  const user = await signIn("/runs");
  expect(line()).toHaveTextContent("3 tries to sign in to your account have failed since your last sign-in");
  await user.click(within(line()!).getByRole("link", { name: "change your password" }));
  expect(await screen.findByRole("heading", { name: "Your account" })).toBeInTheDocument();
  expect(line()).not.toBeNull();
});

test("one failed try, and no address", async () => {
  previous = { at, client: "CLI on Linux", failedTries: 1 };
  await signIn();
  expect(line()).toHaveTextContent("1 try to sign in to your account has failed since your last sign-in");
  expect(line()).toHaveTextContent("with CLI on Linux.");
});

test("the first sign-in says nothing", async () => {
  previous = undefined;
  await signIn();
  expect(line()).toBeNull();
});
