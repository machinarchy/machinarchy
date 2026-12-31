// `?` shows the keys that work, and the first stop of Tab jumps over the menu (137.2).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

let at = "";

beforeEach(() => {
  localStorage.setItem("machinarchy.guide", "skipped");
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string) => {
    const replies: Record<string, unknown> = {
      "/api/v1/me": { id: 1, username: "maria", role: "owner" },
      "/api/v1/environments": [],
      "/api/v1/managed/hosts?limit=100": { items: [{ metadata: { id: "h1", name: "web-01" }, spec: {}, status: {} }] },
      "/api/v1/managed/operations?limit=50": { items: [] },
    };
    return new Response(JSON.stringify(replies[path] ?? {}), { status: path in replies ? 200 : 404 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function Where() {
  const { pathname, search, hash } = useLocation();
  at = pathname + search + hash;
  return null;
}

async function open() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/hosts"]}>
        <App />
        <Where />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("link", { name: "web-01" });
  return userEvent.setup();
}
const keys = () => screen.queryByRole("dialog", { name: "Keys that work here" });

test("? shows the keys, and Escape gives the focus back", async () => {
  const user = await open();
  const run = screen.getByRole("button", { name: "Run" });
  run.focus();
  await user.keyboard("?");
  expect(within(keys()!).getByText("Search or jump to a host, a run or a page")).toBeInTheDocument();
  expect(within(keys()!).getByText("Make the menu narrow, or wide again")).toBeInTheDocument();
  await user.keyboard("{Escape}");
  expect(keys()).toBeNull();
  expect(run).toHaveFocus();
});

test("? in a field is a question mark, and in a window it opens nothing on top", async () => {
  const user = await open();
  const filter = screen.getByLabelText("Filter hosts");
  await user.type(filter, "web?");
  expect(filter).toHaveValue("web?");
  expect(keys()).toBeNull();

  await user.keyboard("{Meta>}k{/Meta}");
  await user.keyboard("?");
  expect(screen.getByLabelText("Search hosts and pages")).toHaveValue("?");
  expect(screen.getAllByRole("dialog")).toHaveLength(1);
});

test("? works after a box was ticked: nothing is typed there", async () => {
  const user = await open();
  await user.click(screen.getByRole("checkbox", { name: "Select web-01" }));
  await user.keyboard("?");
  expect(keys()).toBeInTheDocument();
});

test("with Ctrl or ⌘ the key is the browser's", async () => {
  const user = await open();
  await user.keyboard("{Control>}?{/Control}{Meta>}?{/Meta}");
  expect(keys()).toBeNull();
});

test("on a phone the window leaves out the key for the menu, which has no width there", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
  const user = await open();
  await user.keyboard("?");
  expect(keys()).toBeInTheDocument();
  expect(within(keys()!).queryByText(/menu narrow/)).toBeNull();
  expect(within(keys()!).getByText("In a field, ? is only typed.")).toBeInTheDocument();
});

test("the first stop of Tab jumps over the menu to the page, and the next one is in the page", async () => {
  const user = await open();
  await user.tab();
  const skip = screen.getByRole("link", { name: "Skip to the page" });
  expect(skip).toHaveFocus();
  await user.keyboard("{Enter}");
  expect(screen.getByRole("main")).toHaveFocus();
  expect(at).toBe("/hosts");
  await user.keyboard("?{Escape}");
  expect(screen.getByRole("main")).toHaveFocus();
  await user.tab();
  expect(screen.getByRole("main")).toContainElement(document.activeElement as HTMLElement);
  // A click beside a button must not give the focus to the whole page.
  await user.click(screen.getByRole("heading", { name: "Hosts" }));
  expect(screen.getByRole("main")).not.toHaveFocus();
});
