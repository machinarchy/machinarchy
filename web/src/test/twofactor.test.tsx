// The second factor in the browser (ADR-123): setting it up, the codes shown once,
// signing in with it, and what an owner sees of the others.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { qr } from "../qr";
import { SignIn } from "../pages/SignIn";

const key = "K5QW7TRNZX2M4HVB2LPD3CYEJGAF6SUT";
const uri = `otpauth://totp/Machinarchy:maria?secret=${key}&issuer=Machinarchy&algorithm=SHA1&digits=6&period=30`;
const codes = Array.from({ length: 10 }, (_, i) => `aaaa-bbbb-cccc-ddd${i}`);
const daysAgo = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString();

let me: Record<string, unknown> | undefined;
let factor: Record<string, unknown>;
let members: unknown[];
let answers: Record<string, () => { status: number; body?: unknown }>;
let sent: { method: string; path: string; body?: unknown }[];
let fetched: string[];

beforeEach(() => {
  me = { id: 1, username: "maria", role: "owner" };
  factor = { enabled: false, recoveryCodesLeft: 0 };
  members = [{ id: 1, username: "maria", role: "owner", createdAt: daysAgo(90), secondFactor: false }];
  sent = [];
  fetched = [];
  answers = {
    "POST /api/v1/me/second-factor": () => ({ status: 200, body: { key, uri, expiresAt: daysAgo(-1) } }),
    "POST /api/v1/me/second-factor/confirm": () => {
      factor = { enabled: true, since: daysAgo(0), recoveryCodesLeft: 10 };
      if (me) delete me.secondFactorSetupRequired;
      return { status: 200, body: { recoveryCodes: codes } };
    },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status });
    const method = init?.method ?? "GET";
    fetched.push(path);
    if (method !== "GET") {
      sent.push({ method, path, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      const answer = answers[`${method} ${path}`]?.() ?? { status: 204 };
      return json(answer.body, answer.status);
    }
    if (path === "/api/v1/me") return me ? json(me) : json({ error: "unauthorized" }, 401);
    const replies: Record<string, unknown> = {
      "/api/v1/me/second-factor": factor,
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [] },
      "/api/v1/managed/operations?limit=50": { items: [] },
      "/api/v1/members": members,
      "/api/v1/members/invitations": [],
    };
    return path in replies ? json(replies[path]) : json({ error: "not found" }, 404);
  });
});
afterEach(() => vi.unstubAllGlobals());

const mount = (at: string) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[at]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
const refusal = (status: number, code: string, error = code) => ({ status, body: { error, code } });
const begin = async () => {
  await userEvent.type(await screen.findByLabelText("Your password"), "the password");
  await userEvent.click(screen.getByRole("button", { name: "Show the picture to scan" }));
};

test("setting it up: password, picture, first code, then the recovery codes once", async () => {
  const user = userEvent.setup();
  const copy = vi.spyOn(navigator.clipboard, "writeText");
  mount("/account/two-factor");
  expect(screen.queryByRole("img", { name: /QR code/ })).toBeNull();
  await begin();
  expect(sent[0]).toEqual({ method: "POST", path: "/api/v1/me/second-factor", body: { password: "the password" } });
  expect(await screen.findByRole("img", { name: "QR code for your authenticator app" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "2. Scan this" })).toHaveFocus();
  expect(screen.getByLabelText("The key")).toHaveTextContent("K5QW 7TRN ZX2M 4HVB 2LPD 3CYE JGAF 6SUT");
  await user.type(screen.getByLabelText("The 6 digits you see now"), "482913");
  await user.click(screen.getByRole("button", { name: "Turn it on" }));

  expect(await screen.findByRole("heading", { name: "Keep these codes" })).toHaveFocus();
  expect(within(screen.getByRole("region", { name: "Recovery codes" })).getAllByRole("listitem")).toHaveLength(10);
  expect(screen.queryByText(/K5QW/)).toBeNull();
  await user.click(screen.getByRole("button", { name: "Copy all" }));
  expect(copy).toHaveBeenCalledWith(codes.join("\n") + "\n");
  expect(screen.getByRole("button", { name: "Done" })).toBeDisabled();
  await user.click(screen.getByLabelText("I have put them somewhere safe"));
  await user.click(screen.getByRole("button", { name: "Done" }));
  expect(await screen.findByText(/It is on/)).toBeInTheDocument();
  expect(screen.queryByText(codes[0])).toBeNull();
  // Nothing goes to another server, and nothing secret is kept in the browser.
  expect(fetched.every((path) => path.startsWith("/"))).toBe(true);
  expect(JSON.stringify({ ...localStorage, ...sessionStorage })).not.toMatch(/K5QW|aaaa-/);
});

test("a wrong first code keeps the picture; an old picture asks for the password again", async () => {
  mount("/account/two-factor");
  await begin();
  answers["POST /api/v1/me/second-factor/confirm"] = () => refusal(403, "second_factor_invalid", "wrong code");
  await userEvent.type(await screen.findByLabelText("The 6 digits you see now"), "000000");
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("wrong code");
  expect(screen.getByRole("img", { name: /QR code/ })).toBeInTheDocument();
  answers["POST /api/v1/me/second-factor/confirm"] = () => refusal(409, "second_factor_setup_expired", "start again");
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  expect(await screen.findByLabelText("Your password")).toHaveValue("");
  expect(screen.getByRole("alert")).toHaveTextContent("start again");
});

test("replacing and turning off ask for the password and a code", async () => {
  factor = { enabled: true, since: daysAgo(3), recoveryCodesLeft: 1 };
  mount("/account/two-factor");
  expect(await screen.findByText(/1 recovery code is left/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "New phone or new recovery codes" }));
  await userEvent.type(screen.getByLabelText("Your password"), "pw");
  await userEvent.type(screen.getByLabelText("Code from your app, or a recovery code"), codes[0]);
  await userEvent.click(screen.getByRole("button", { name: "Show the picture to scan" }));
  expect(sent.at(-1)).toEqual({ method: "POST", path: "/api/v1/me/second-factor", body: { password: "pw", code: codes[0] } });
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));

  await userEvent.click(screen.getByRole("button", { name: "Turn it off" }));
  answers["POST /api/v1/me/second-factor/remove"] = () => refusal(403, "second_factor_invalid", "wrong code");
  await userEvent.type(screen.getByLabelText("Your password"), "pw");
  await userEvent.type(screen.getByLabelText("Code from your app, or a recovery code"), "123456");
  await userEvent.click(screen.getByRole("button", { name: "Turn it off" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("wrong code");
  expect(sent.at(-1)).toEqual({ method: "POST", path: "/api/v1/me/second-factor/remove", body: { password: "pw", code: "123456" } });
});

test("signing in asks for the code only after the password, and says when it is wrong", async () => {
  const onSignedIn = vi.fn();
  render(
    <MemoryRouter>
      <SignIn onSignedIn={onSignedIn} />
    </MemoryRouter>,
  );
  answers["POST /api/auth/login"] = () => refusal(401, "second_factor_required");
  await userEvent.type(screen.getByLabelText("Username or email"), "maria");
  await userEvent.type(screen.getByLabelText("Password"), "pw");
  expect(screen.queryByLabelText("Code")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  expect(sent.at(-1)?.body).toEqual({ username: "maria", password: "pw" });
  expect(await screen.findByRole("heading", { name: "One more step" })).toBeInTheDocument();
  // Being asked is no failure.
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByLabelText("Code")).toHaveFocus();

  answers["POST /api/auth/login"] = () => refusal(401, "second_factor_invalid");
  await userEvent.type(screen.getByLabelText("Code"), "111111");
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("That code didn't work.");
  expect(screen.getByLabelText("Code")).toHaveValue("");
  expect(onSignedIn).not.toHaveBeenCalled();

  answers["POST /api/auth/login"] = () => ({ status: 204 });
  await userEvent.type(screen.getByLabelText("Code"), "482913");
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  await waitFor(() => expect(onSignedIn).toHaveBeenCalled());
  expect(sent.at(-1)?.body).toEqual({ username: "maria", password: "pw", code: "482913" });
});

test("stopped codes lead to the recovery code, and somebody else starts over without the password", async () => {
  render(
    <MemoryRouter>
      <SignIn onSignedIn={() => {}} />
    </MemoryRouter>,
  );
  answers["POST /api/auth/login"] = () => refusal(429, "second_factor_locked");
  await userEvent.type(screen.getByLabelText("Username or email"), "maria");
  await userEvent.type(screen.getByLabelText("Password"), "pw");
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  expect(await screen.findByLabelText("Recovery code")).toBeInTheDocument();
  expect(screen.getByRole("alert")).toHaveTextContent("A recovery code still signs you in.");
  await userEvent.click(screen.getByRole("button", { name: "Somebody else?" }));
  expect(screen.getByLabelText("Password")).toHaveValue("");
});

test("a server that requires it lets the owner do nothing else, until the codes are put away", async () => {
  me = { ...me, secondFactorSetupRequired: true };
  mount("/hosts");
  expect(await screen.findByText(/requires a second factor of its owners/)).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "Hosts" })).toBeNull();
  await begin();
  await userEvent.type(await screen.findByLabelText("The 6 digits you see now"), "482913");
  await userEvent.click(screen.getByRole("button", { name: "Turn it on" }));
  await userEvent.click(await screen.findByLabelText("I have put them somewhere safe"));
  await userEvent.click(screen.getByRole("button", { name: "Done" }));
  expect((await screen.findAllByRole("link", { name: /Hosts/ })).length).toBeGreaterThan(0);
});

test.each([
  ["a new server", 0, "Two-factor sign-in"],
  ["an old one", 90, "Hosts"],
])("the first sign-in on %s", async (_, age, heading) => {
  members = [{ id: 1, username: "maria", role: "owner", createdAt: daysAgo(age), secondFactor: false }];
  const signedIn = me;
  me = undefined;
  mount("/hosts");
  await userEvent.type(await screen.findByLabelText("Username or email"), "maria");
  await userEvent.type(screen.getByLabelText("Password"), "pw");
  me = signedIn;
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  if (age === 0) {
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await userEvent.click(await screen.findByRole("button", { name: "Not now" }));
  }
  await waitFor(() => expect(fetched).toContain("/api/v1/members"));
  await waitFor(() => expect(screen.queryByRole("heading", { name: "Two-factor sign-in" })).toBeNull());
  expect((await screen.findAllByRole("link", { name: /Hosts/ })).length).toBeGreaterThan(0);
});

test("members: who has none, and help for somebody who lost the phone", async () => {
  members = [
    { id: 1, username: "maria", role: "owner", createdAt: daysAgo(90), secondFactor: false },
    { id: 2, username: "olena", role: "owner", createdAt: daysAgo(80), secondFactor: true },
    { id: 3, username: "sam", role: "operator", createdAt: daysAgo(30), secondFactor: false },
  ];
  mount("/settings/members");
  const list = within(await screen.findByRole("list", { name: "Members" }));
  expect(list.getAllByText("No two-factor sign-in")).toHaveLength(1);
  expect(list.getByRole("link", { name: "Set it up" })).toHaveAttribute("href", "/account/two-factor");
  await userEvent.click(list.getByRole("button", { name: "Remove the second factor of olena" }));
  expect(sent).toEqual([]);
  await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove it" }));
  await waitFor(() => expect(sent).toEqual([{ method: "DELETE", path: "/api/v1/members/2/second-factor", body: undefined }]));
});

test("the QR code has its three corners, grows with the text, and gives up on one that is too long", () => {
  const grid = qr(uri)!;
  const size = grid.length;
  expect((size - 17) % 4).toBe(0);
  const corner = (x: number, y: number) => Array.from({ length: 7 }, (_, i) => grid[y + i].slice(x, x + 7).map(Number).join(""));
  const finder = ["1111111", "1000001", "1011101", "1011101", "1011101", "1000001", "1111111"];
  expect([corner(0, 0), corner(size - 7, 0), corner(0, size - 7)]).toEqual([finder, finder, finder]);
  expect(qr("a")).toHaveLength(21);
  expect(qr("a".repeat(412))).toHaveLength(77);
  expect(qr("a".repeat(413))).toBeUndefined();
});
