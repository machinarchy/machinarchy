import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { joinLink } from "../pages/Join";

let sent: { path: string; body: unknown }[];
let accept: number | "lost";
let login: number;
let me: unknown;

beforeEach(() => {
  sent = [];
  accept = 201;
  login = 200;
  me = undefined;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (init?.method === "POST") {
      sent.push({ path, body: JSON.parse(String(init.body)) });
      if (path.endsWith("/accept")) {
        if (accept === "lost") throw new TypeError("Failed to fetch");
        return json(accept === 201 ? { username: "olena" } : { error: accept === 404 ? "invitation not found" : "password is too common" }, accept);
      }
      if (login === 200) me = { id: 3, username: "olena", role: "operator" };
      return json(login === 200 ? {} : { error: "too many attempts" }, login);
    }
    if (path === "/api/v1/me") return me ? json(me) : json({ error: "authentication required" }, 401);
    const replies: Record<string, unknown> = {
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [] },
      "/api/v1/managed/operations?limit=50": { items: [] },
    };
    return path in replies ? json(replies[path]) : json({ error: "not found" }, 404);
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

function open(link: string) {
  // What a browser does with a link: the part behind "#" is the page's alone.
  window.history.replaceState(null, "", new URL(link).pathname + new URL(link).hash);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/join"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
const passwords = async (password: string, again = password) => {
  await userEvent.type(await screen.findByLabelText("Password"), password);
  await userEvent.type(screen.getByLabelText("Password again"), again);
  await userEvent.click(screen.getByRole("button", { name: "Create my account" }));
};

test("a link from the members page asks for a password only, and leads in", async () => {
  open(joinLink("olena", "tok+/=&"));
  expect(await screen.findByLabelText("Your username")).toHaveValue("olena");
  expect(screen.getByLabelText("Your username")).toHaveAttribute("readonly");
  // It lets one person in, so it does not stay in the address bar.
  expect(window.location.hash).toBe("");
  await passwords("correct horse battery");
  expect(await screen.findByRole("heading", { name: "Welcome to Machinarchy" })).toBeInTheDocument();
  await waitFor(() => expect(screen.getByRole("button", { name: "Your account" })).toBeInTheDocument());
  expect(sent).toEqual([
    { path: "/api/auth/invitations/accept", body: { token: "tok+/=&", username: "olena", password: "correct horse battery" } },
    { path: "/api/auth/login", body: { username: "olena", password: "correct horse battery" } },
  ]);
});

test("a link from an email lets the person choose the name", async () => {
  open(`${window.location.origin}/join#token=tok`);
  await userEvent.type(await screen.findByLabelText("Your username"), "petro");
  await passwords("correct horse battery");
  await waitFor(() => expect(sent[0]?.body).toEqual({ token: "tok", username: "petro", password: "correct horse battery" }));
});

test("two different passwords, or a short one, are not sent", async () => {
  open(joinLink("olena", "tok"));
  await passwords("correct horse battery", "correct horse batter");
  expect(await screen.findByRole("alert")).toHaveTextContent("not the same");
  await userEvent.clear(screen.getByLabelText("Password"));
  await userEvent.clear(screen.getByLabelText("Password again"));
  await passwords("short");
  expect(await screen.findByRole("alert")).toHaveTextContent("at least 12 characters");
  expect(sent).toEqual([]);
});

test("a used or old link says so and leaves no form", async () => {
  accept = 404;
  open(joinLink("olena", "tok"));
  await passwords("correct horse battery");
  expect(await screen.findByRole("heading", { name: "This link does not work any more" })).toBeInTheDocument();
  expect(screen.queryByLabelText("Password")).toBeNull();
  await userEvent.click(screen.getByRole("link", { name: "Go to sign in" }));
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
});

test("what the server says about the password stays in the form", async () => {
  accept = 400;
  open(joinLink("olena", "tok"));
  await passwords("password password");
  expect(await screen.findByRole("alert")).toHaveTextContent("password is too common");
  expect(screen.getByRole("button", { name: "Create my account" })).toBeEnabled();
});

test("a lost answer says what to do next", async () => {
  accept = "lost";
  open(joinLink("olena", "tok"));
  await passwords("correct horse battery");
  expect(await screen.findByRole("alert")).toHaveTextContent("sign in with your new password");
});

test("the account stays when only the sign-in after it fails", async () => {
  login = 429;
  open(joinLink("olena", "tok"));
  await passwords("correct horse battery");
  expect(await screen.findByRole("heading", { name: "Your account is ready" })).toBeInTheDocument();
  expect(sent.filter((s) => s.path.endsWith("/accept"))).toHaveLength(1);
});

test("a link without its end, and somebody who is signed in, get a plain word", async () => {
  open(`${window.location.origin}/join`);
  expect(await screen.findByRole("heading", { name: "This link is not complete" })).toBeInTheDocument();
});

test("somebody who is signed in does not make a second account by accident", async () => {
  me = { id: 1, username: "maria", role: "owner" };
  open(joinLink("olena", "tok"));
  expect(await screen.findByRole("heading", { name: "You are signed in as maria" })).toBeInTheDocument();
  expect(screen.queryByLabelText("Password")).toBeNull();
});

test("a second link opened in the same tab takes the place of the first", async () => {
  accept = 404;
  open(joinLink("olena", "old"));
  await passwords("correct horse battery");
  expect(await screen.findByRole("heading", { name: "This link does not work any more" })).toBeInTheDocument();

  accept = 201;
  sent = [];
  // Only the part behind "#" differs, so the browser does not load the page again.
  act(() => {
    window.history.replaceState(null, "", new URL(joinLink("petro", "new")).hash);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(await screen.findByLabelText("Your username")).toHaveValue("petro");
  expect(window.location.hash).toBe("");
  await passwords("correct horse battery");
  await waitFor(() => expect(sent[0]?.body).toEqual({ token: "new", username: "petro", password: "correct horse battery" }));
});
