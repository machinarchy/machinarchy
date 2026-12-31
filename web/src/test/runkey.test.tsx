// A run whose answer was lost can be sent again without running twice.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const SUBMIT = "/api/v1/managed/operations";
let answer: () => Response;
let keys: (string | null)[];
let previewHash: string;

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
const created = () => json(202, { id: "op-2", status: { state: "Succeeded", targets: [] } });
const lost = () => {
  throw new TypeError("Failed to fetch");
};

beforeEach(() => {
  answer = created;
  keys = [];
  previewHash = "h1";
  const host = { metadata: { id: "1", name: "web-01", generation: 1 }, spec: {}, status: {} };
  const replies: Record<string, unknown> = {
    "/api/v1/me": { id: 1, username: "maria", role: "owner" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [host] },
    "/api/v1/managed/run-templates?limit=100": { items: [] },
    [`${SUBMIT}/op-1`]: {
      id: "op-1",
      createdBy: { userId: 1 },
      spec: { task: { name: "exec.run", input: { argv: ["uptime"] }, timeoutSeconds: 60 } },
      status: { state: "Failed", targets: [{ spec: { hostId: "1", displayName: "web-01" }, state: "Failed" }] },
    },
    [`${SUBMIT}/op-2`]: { id: "op-2", status: { state: "Succeeded", targets: [] } },
  };
  vi.stubGlobal("EventSource", class { static CLOSED = 2; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST" && path === SUBMIT) {
      keys.push(new Headers(init.headers).get("Idempotency-Key"));
      return answer();
    }
    if (path === `${SUBMIT}/preview`) return json(200, { hosts: [host], targetsHash: previewHash });
    return json(path in replies ? 200 : 404, replies[path] ?? {});
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function openRunWindow() {
  mount("/hosts");
  await userEvent.click(await screen.findByRole("button", { name: "Run" }));
  const dialog = within(screen.getByRole("dialog"));
  await userEvent.click(dialog.getByRole("button", { name: "Change the hosts" }));
  await userEvent.click(dialog.getByRole("checkbox", { name: /^web-01/ }));
  await userEvent.type(dialog.getByRole("combobox", { name: "Command or template" }), "uptime");
  return { dialog, press: async () => userEvent.click(await dialog.findByRole("button", { name: "Run on 1 host" })) };
}

test("the same key goes with a run until it is answered, and a changed run gets a new one", async () => {
  const { dialog, press } = await openRunWindow();
  answer = lost;
  await press();
  expect(await dialog.findByRole("alert")).toHaveTextContent(/will not run twice/);
  // The gateway gave up, and then the server was busy: still the first press.
  answer = () => json(504, {});
  await press();
  answer = () => json(429, { error: "too many requests" });
  await press();
  // The database went away, maybe after the run was stored.
  answer = () => json(503, { error: "no database", code: "database_unavailable" });
  await press();
  expect(await dialog.findByRole("alert")).toHaveTextContent(/will not run twice/);
  expect(keys[0]).toMatch(/^[A-Za-z0-9._:-]{16,128}$/);
  expect(keys).toEqual([keys[0], keys[0], keys[0], keys[0]]);

  await userEvent.type(dialog.getByRole("combobox", { name: "Command or template" }), " -p");
  await press();
  expect(keys[4]).toBeTruthy();
  expect(keys[4]).not.toBe(keys[0]);
});

test("the same command run once more on purpose is a new run", async () => {
  const { dialog, press } = await openRunWindow();
  await press();
  const back = await dialog.findByRole("button", { name: "Run something else" });
  // The window that has just changed takes no click at first.
  await new Promise((done) => setTimeout(done, 600));
  await userEvent.click(back);
  await new Promise((done) => setTimeout(done, 600));
  await press();
  expect(keys).toHaveLength(2);
  expect(keys[1]).toBeTruthy();
  expect(keys[1]).not.toBe(keys[0]);
});

test("a refused run does not promise anything about sending it again", async () => {
  const { dialog, press } = await openRunWindow();
  answer = () => json(403, { error: "permission denied" });
  await press();
  expect(await dialog.findByRole("alert")).toHaveTextContent("permission denied");
  expect(dialog.queryByText(/will not run twice/)).toBeNull();
});

test("retrying failed hosts keeps its key when only the preview was read again", async () => {
  mount("/runs/op-1");
  await userEvent.click(await screen.findByRole("button", { name: "Retry failed hosts" }));
  const dialog = within(screen.getByRole("dialog", { name: "Retry failed hosts" }));
  const press = async () => userEvent.click(await dialog.findByRole("button", { name: "Run on 1 host" }));
  await dialog.findByLabelText("Hosts to retry");
  answer = lost;
  previewHash = "h2";
  await press();
  await dialog.findByRole("alert");
  answer = created;
  await press();
  expect(keys).toHaveLength(2);
  expect(keys[0]).toBeTruthy();
  expect(keys[1]).toBe(keys[0]);
});
