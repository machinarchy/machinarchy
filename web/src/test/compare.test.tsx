// Two revisions compared (139.2): which lines changed, readable without colour,
// and only for those who may read a revision.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";
import { diffLines, documentLines } from "../config/diff";

const when = "2026-12-01T10:00:00Z";
const motd = (content: string) => ({ document: { items: [{ id: "motd", type: "file", spec: { content, path: "/etc/motd" } }] } });
const template = (program: string) => ({ spec: { program, args: [{ value: "restart" }], timeoutSeconds: 60 } });
let replies: Record<string, unknown>;
let requests: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "operator" },
    "/api/v1/environments": [],
    "/api/v1/managed/configurations?limit=100": { items: [{ id: "c1", name: "motd", latestRevision: 3, createdAt: when }, { id: "c2", name: "one", latestRevision: 1, createdAt: when }] },
    "/api/v1/managed/configurations/c1/revisions?limit=100": { items: [1, 2, 3].map((number) => ({ number, createdAt: when })) },
    "/api/v1/managed/configurations/c2/revisions?limit=100": { items: [{ number: 1, createdAt: when }] },
    "/api/v1/managed/configurations/c1/revisions/1": { number: 1, ...motd("a\n<img src=x>\nc\n") },
    "/api/v1/managed/configurations/c1/revisions/2": { number: 2, ...motd("a\nb\nc\n") },
    "/api/v1/managed/configurations/c1/revisions/3": { number: 3, ...motd("a\nb\nc\n") },
    "/api/v1/managed/configurations/c2/revisions/1": { number: 1, ...motd("a") },
    "/api/v1/managed/run-templates?limit=100": { items: [{ id: "t1", name: "restart-web", latestRevision: 2 }, { id: "t2", name: "never-changed", latestRevision: 1 }] },
    "/api/v1/managed/run-templates/t1/revisions/1": { number: 1, ...template("service") },
    "/api/v1/managed/run-templates/t1/revisions/2": { number: 2, ...template("systemctl") },
  };
  requests = [];
  vi.stubGlobal("fetch", async (path: string) => {
    requests.push(path);
    const reply = replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
  });
});
afterEach(() => vi.unstubAllGlobals());

function mount(path: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

test("two revisions of a configuration are compared line by line", async () => {
  mount("/configurations/motd");
  await userEvent.click(await screen.findByRole("tab", { name: /Revisions/ }));
  const compare = within(await screen.findByRole("region", { name: "What changed" }));
  // The latest and the one before it, which say the same here.
  expect(await compare.findByText("No difference between r2 and r3.")).toBeInTheDocument();
  await userEvent.selectOptions(compare.getByLabelText("From"), "1");
  expect(await compare.findByText("1 line added, 1 line removed.")).toBeInTheDocument();
  const changes = compare.getByRole("group", { name: "Changes from r1 to r3" });
  // Sign and word, not colour alone; and text, never markup.
  expect(changes).toHaveTextContent("-removed: <img src=x>");
  expect(changes).toHaveTextContent("+added: b");
  expect(changes.querySelector("img")).toBeNull();
  await userEvent.selectOptions(compare.getByLabelText("To"), "1");
  expect(compare.getByText("Pick two different revisions.")).toBeInTheDocument();
});

test("one revision has nothing to compare", async () => {
  mount("/configurations/one");
  await userEvent.click(await screen.findByRole("tab", { name: /Revisions/ }));
  expect(await screen.findByRole("button", { name: /r1/ })).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "What changed" })).toBeNull();
});

test("a revision that cannot be read shows no comparison", async () => {
  delete replies["/api/v1/managed/configurations/c1/revisions/2"];
  mount("/configurations/motd");
  await userEvent.click(await screen.findByRole("tab", { name: /Revisions/ }));
  expect(await screen.findByText("Couldn't load the revisions")).toBeInTheDocument();
  expect(screen.queryByText(/No difference|added/)).toBeNull();
});

test("a template's revisions are compared by those who may run", async () => {
  mount("/templates");
  const list = await screen.findByRole("combobox", { name: "Template" });
  expect(within(list).queryByText("never-changed")).toBeNull();
  await userEvent.selectOptions(list, "t1");
  const changes = await screen.findByRole("group", { name: "Changes from r1 to r2" });
  expect(changes).toHaveTextContent('-removed: program: "service"');
  expect(changes).toHaveTextContent('+added: program: "systemctl"');
});

test("a reader is not offered a comparison of templates", async () => {
  replies["/api/v1/me"] = { id: 1, username: "maria", role: "reader" };
  mount("/templates");
  expect(await screen.findByText("restart-web")).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "Compare revisions" })).toBeNull();
  expect(requests.filter((p) => p.includes("/revisions/"))).toEqual([]);
});

test("a document is written with one line for each line of its texts", () => {
  expect(documentLines({ items: [{ id: "a", content: "x\ny" }, { id: "b", content: "x\n", tags: [], n: 1 }], on: true })).toEqual([
    "items:",
    '  - id: "a"',
    "    content: |-",
    "      x",
    "      y",
    '  - id: "b"',
    "    content: |",
    "      x",
    "    tags: []",
    "    n: 1",
    "on: true",
  ]);
});

test("the lines rebuild both sides, also past the size of the exact comparison", () => {
  const many = (n: number, prefix: string) => Array.from({ length: n }, (_, i) => `${prefix}${i % 7}`);
  for (const [before, after] of [
    [["a", "b"], ["a", "x", "b"]],
    [["a", "a", "b", "a"], ["a", "b", "b", "a", "a"]],
    [[], ["b"]],
    [many(2500, "a"), many(2600, "b")],
  ]) {
    const diff = diffLines(before, after);
    expect(diff.filter((l) => l.op !== "+").map((l) => l.text)).toEqual(before);
    expect(diff.filter((l) => l.op !== "-").map((l) => l.text)).toEqual(after);
  }
});
