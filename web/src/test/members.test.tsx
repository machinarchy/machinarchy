// The members page sends what `machinarchy members` sends (ADR-130): a test per
// form keeps it that way. Every rule stays the server's.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const daysAgo = (days: number) => new Date(Date.now() - days * 24 * 60 * 60 * 1000).toISOString();
const maria = { id: 1, username: "maria", role: "owner", createdAt: daysAgo(90), environmentRoles: [] };
const sam = { id: 2, username: "sam", role: "operator", createdAt: daysAgo(30), environmentRoles: [{ environmentId: 1, environment: "lab", role: "operator" }] };
const olena = { id: 3, username: "olena", role: "operator", createdAt: daysAgo(0), pending: true, environmentRoles: [] };

let role: string;
let members: unknown[];
let invitations: unknown[];
let answers: Record<string, { status: number; body?: unknown }>;
let sent: { method: string; path: string; body?: unknown }[];
let asked: string[];

beforeEach(() => {
  role = "owner";
  members = [maria, sam, olena];
  invitations = [];
  answers = {};
  sent = [];
  asked = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status });
    const method = init?.method ?? "GET";
    if (method !== "GET") {
      sent.push({ method, path, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      const answer = answers[`${method} ${path}`] ?? { status: 204 };
      return json(answer.body, answer.status);
    }
    asked.push(path);
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role },
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [] },
      "/api/v1/managed/operations?limit=50": { items: [] },
      "/api/v1/members": members,
      "/api/v1/members/invitations": invitations,
    };
    return path in replies ? json(replies[path]) : json({ error: "not found" }, 404);
  });
});
afterEach(() => vi.unstubAllGlobals());

const mount = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/settings/members"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
const list = async () => within(await screen.findByRole("list", { name: "Members" }));
const tokenLink = { status: 201, body: { id: 9, username: "petro", role: "operator", token: "tok_A-b", expiresAt: new Date(Date.now() + 86_400_000).toISOString() } };

test("inviting sends the name and the role, and shows the link once", async () => {
  answers["POST /api/v1/members"] = tokenLink;
  mount();
  await list();
  const form = within(screen.getByRole("form", { name: "Invite someone" }));
  expect(form.getByRole("radio", { name: /Operator/ })).toBeChecked();
  expect(form.getByRole("radio", { name: /Owner/ })).toBeDisabled();
  await userEvent.type(form.getByLabelText("Username"), " petro ");
  await userEvent.click(form.getByRole("button", { name: "Make a link" }));

  const dialog = within(await screen.findByRole("dialog", { name: "Send this link to petro" }));
  expect(sent).toEqual([{ method: "POST", path: "/api/v1/members", body: { username: "petro", role: "operator" } }]);
  // Behind "#", so that no server and no proxy ever writes the token down.
  expect(dialog.getByLabelText("The link")).toHaveTextContent(`${window.location.origin}/join#name=petro&token=tok_A-b`);
  await userEvent.click(dialog.getByRole("button", { name: "Done" }));
  expect(screen.queryByText(/tok_A-b/)).toBeNull();
  expect(form.getByLabelText("Username")).toHaveValue("");
});

test("what the server refuses stays in the form, in its own words", async () => {
  answers["POST /api/v1/members"] = { status: 409, body: { error: "this username is taken" } };
  mount();
  await list();
  await userEvent.type(screen.getByLabelText("Username"), "sam");
  await userEvent.click(screen.getByRole("button", { name: "Make a link" }));
  expect(await screen.findByText("this username is taken")).toBeInTheDocument();
  expect(screen.getByLabelText("Username")).toHaveValue("sam");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("the list says who has not joined, and makes them a new link", async () => {
  // The server's answer has no name and no role for a new link.
  answers["POST /api/v1/members/3/link"] = { status: 200, body: { id: 3, token: "tok_new", expiresAt: tokenLink.body.expiresAt } };
  mount();
  const people = await list();
  expect(people.getAllByRole("listitem")).toHaveLength(3);
  expect(people.getAllByText("Has not joined yet")).toHaveLength(1);
  expect(people.getByText(/operator in lab/)).toBeInTheDocument();
  expect(people.queryByRole("button", { name: "New link for sam" })).toBeNull();
  await userEvent.click(people.getByRole("button", { name: "New link for olena" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Send this link to olena" }));
  // Without the name the page behind the link would ask for one, and only this one works.
  expect(dialog.getByLabelText("The link")).toHaveTextContent(`${window.location.origin}/join#name=olena&token=tok_new`);
  expect(dialog.getByText(/is in as operator\./)).toBeInTheDocument();
  expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual(["POST /api/v1/members/3/link"]);
});

test("a new role is asked back first, with when an owner may say yes", async () => {
  answers["PUT /api/v1/members/2/role"] = { status: 200, body: { ...sam, role: "owner" } };
  mount();
  const people = await list();
  await userEvent.selectOptions(people.getByLabelText("Role of sam"), "owner");
  expect(sent).toEqual([]);
  const dialog = within(screen.getByRole("dialog", { name: "Make sam an owner?" }));
  const day = new Date(Date.now() + 7 * 86_400_000).toLocaleDateString(undefined, { day: "numeric", month: "long" });
  expect(dialog.getByText(new RegExp(`can say yes to your changes from ${day}`))).toBeInTheDocument();
  await userEvent.click(dialog.getByRole("button", { name: "Change the role" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(sent).toEqual([{ method: "PUT", path: "/api/v1/members/2/role", body: { role: "owner" } }]);
});

test("on the first day of a server nobody waits", async () => {
  members = [{ ...maria, createdAt: daysAgo(0.2) }, { ...sam, createdAt: daysAgo(0.1) }];
  mount();
  await userEvent.selectOptions((await list()).getByLabelText("Role of sam"), "owner");
  expect(screen.getByText(/can say yes to your changes at once/)).toBeInTheDocument();
});

test("the only owner cannot be changed or removed, and somebody who has not joined cannot be an owner", async () => {
  mount();
  const people = await list();
  expect(people.getByLabelText("Role of maria")).toBeDisabled();
  expect(people.queryByRole("button", { name: "Remove maria" })).toBeNull();
  expect(within(people.getByLabelText("Role of olena")).getByRole("option", { name: /Owner/ })).toBeDisabled();
  expect(screen.getByText(/You are the only owner/)).toBeInTheDocument();
});

test("removing somebody needs their name typed", async () => {
  mount();
  await userEvent.click((await list()).getByRole("button", { name: "Remove sam" }));
  const dialog = within(screen.getByRole("dialog", { name: "Remove sam?" }));
  const remove = dialog.getByRole("button", { name: "Remove" });
  expect(remove).toBeDisabled();
  await userEvent.type(dialog.getByRole("textbox"), "sam");
  await userEvent.click(remove);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(sent).toEqual([{ method: "DELETE", path: "/api/v1/members/2", body: undefined }]);
});

test("removing somebody who has not joined says that the link stops working", async () => {
  mount();
  await userEvent.click((await list()).getByRole("button", { name: "Remove olena" }));
  const dialog = within(screen.getByRole("dialog", { name: "Remove olena?" }));
  expect(dialog.getByText(/has not joined yet.*link stops working at once/)).toBeInTheDocument();
  expect(dialog.queryByText(/can sign in/)).toBeNull();
});

test("one's own role warns before it is given away", async () => {
  members = [maria, { ...sam, role: "owner" }];
  mount();
  await userEvent.selectOptions((await list()).getByLabelText("Role of maria"), "reader");
  const dialog = within(screen.getByRole("dialog", { name: "Change your own role to reader?" }));
  expect(dialog.getByText(/only another owner can change that back/)).toBeInTheDocument();
  await userEvent.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(sent).toEqual([]);
});

test("invitations by email are listed only when there are some, and can be taken back", async () => {
  invitations = [{ id: 5, email: "petro@example.com", role: "reader", invitedBy: "maria", expiresAt: daysAgo(-1) }];
  mount();
  const mail = within(await screen.findByRole("region", { name: "Invited by email" }));
  await userEvent.click(mail.getByRole("button", { name: "Take back the invitation of petro@example.com" }));
  await waitFor(() => expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual(["DELETE /api/v1/members/invitations/5"]));
});

test.each(["operator", "reader"])("a %s sees who can invite, and nothing owner-only is asked", async (given) => {
  role = given;
  mount();
  expect(await screen.findByText(/Only an owner sees who can sign in/)).toBeInTheDocument();
  expect(screen.queryByRole("form", { name: "Invite someone" })).toBeNull();
  expect(screen.queryByRole("link", { name: "Members" })).toBeNull();
  expect(asked.filter((path) => path.startsWith("/api/v1/members"))).toEqual([]);
});
