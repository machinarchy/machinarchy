// A change that needs a fresh code (ADR-123 §5): asked for after the server has
// refused, sent with one request, and never kept.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const long = "2020-01-01T00:00:00Z";
const people = [
  { id: 1, username: "maria", role: "owner", createdAt: long, environmentRoles: [], secondFactor: true },
  { id: 2, username: "sam", role: "operator", createdAt: long, environmentRoles: [] },
  { id: 3, username: "anna", role: "owner", createdAt: long, environmentRoles: [], secondFactor: true },
];

let answer: (code: string | null) => { status: number; code?: string };
let sent: { request: string; code: string | null }[];

beforeEach(() => {
  sent = [];
  answer = (code) => (code === null ? { status: 403, code: "fresh_code_required" } : code === "123456" ? { status: 204 } : { status: 403, code: "second_factor_invalid" });
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status });
    if ((init?.method ?? "GET") !== "GET") {
      const code = new Headers(init?.headers).get("Machinarchy-Code");
      sent.push({ request: `${init?.method} ${path}`, code });
      const { status, code: why } = answer(code);
      return json({ error: `the server says ${why}`, code: why }, status);
    }
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role: "owner" },
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [] },
      "/api/v1/managed/operations?limit=50": { items: [] },
      "/api/v1/members": people,
      "/api/v1/members/invitations": [],
      "/api/v1/rights?limit=100": { items: [], may: [] },
    };
    return path in replies ? json(replies[path]) : json({ error: "not found" }, 404);
  });
});
afterEach(() => vi.unstubAllGlobals());

async function makeSamAnOwner() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/settings/members"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  const list = within(await screen.findByRole("list", { name: "Members" }));
  await userEvent.selectOptions(list.getByLabelText("Role of sam"), "owner");
  await userEvent.click(within(screen.getByRole("dialog", { name: "Make sam an owner?" })).getByRole("button", { name: "Change the role" }));
}

test("a new owner needs a code: a wrong one is asked again, a right one is sent once", async () => {
  await makeSamAnOwner();
  const field = await screen.findByLabelText("Code from your authenticator app");
  expect(field).toHaveFocus();
  expect(field).toHaveAccessibleDescription(/A recovery code doesn't work here/);
  expect(screen.getByRole("button", { name: "Change the role" })).toBeDisabled();

  await userEvent.type(field, "000000{Enter}");
  expect(await screen.findByRole("alert")).toHaveTextContent("wrong or was already used");
  expect(field).toHaveValue("");

  await userEvent.type(field, "123456{Enter}");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  const request = "PUT /api/v1/members/2/role";
  expect(sent).toEqual([null, "000000", "123456"].map((code) => ({ request, code })));
});

test("an owner without a second factor is shown where to set one up", async () => {
  answer = () => ({ status: 403, code: "fresh_code_needs_second_factor" });
  await makeSamAnOwner();
  const dialog = within(await screen.findByRole("dialog", { name: "Two-factor sign-in comes first" }));
  expect(dialog.getByText("Nothing has changed.")).toBeInTheDocument();
  expect(dialog.getByRole("link", { name: "Set it up" })).toHaveAttribute("href", "/account/two-factor");
});

test("another refusal is shown as the server words it, and asks for no code", async () => {
  answer = () => ({ status: 429, code: "second_factor_locked" });
  await makeSamAnOwner();
  expect(await screen.findByRole("alert")).toHaveTextContent("the server says second_factor_locked");
  expect(screen.queryByLabelText("Code from your authenticator app")).not.toBeInTheDocument();
});
