// Import from a file, its numbers, the rights and the files. Every request is
// the one the CLI sends: first a list, then the same with the hash of that list.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { App } from "../App";
import { looksLikeImport, sortFiles, textOf } from "../imports";

const when = "2026-12-01T10:00:00Z";
const latest = { number: 3, createdAt: when, createdBy: { userId: 1 }, new: 1, changed: 2, source: { repository: "r", commit: "a3f9c21deadbeef", path: "shop.yaml" } };
const host = (id: string, name: string) => ({ metadata: { id, name, environmentId: 1, generation: 1, revision: 1 }, spec: {}, status: { phase: "Active", conditions: [] } });
const list = {
  name: "shop",
  number: 4,
  validateOnly: true,
  changes: true,
  hash: "h1",
  confirmEnvironment: ["production"],
  lines: [
    { action: "new", kind: "host", name: "web-03", env: "production", what: ["203.0.113.13"] },
    { action: "changed", kind: "config", name: "nginx", what: ["item conf"], changes: ["-worker_processes 2;", "+worker_processes 4;"] },
    { action: "left", kind: "host", name: "web-02", env: "production" },
    { action: "same", kind: "template", name: "disk-space" },
  ],
  afterwards: [{ kind: "schedule", name: "nightly", hosts: ["web-03"] }],
  leftToDo: [{ kind: "trust", names: ["web-03"] }, { kind: "prepare", names: ["web-03"], assignments: ["web-nginx"] }, { kind: "plan", names: ["web-nginx"] }],
};
const subject = (id: number, name: string, role: string, staging = role) => ({
  kind: "member",
  id,
  name,
  role,
  environments: [
    { environmentId: 1, environment: "production", role, from: "workspace" },
    { environmentId: 2, environment: "staging", role: staging, from: staging === role ? "workspace" : "environment" },
  ],
});
const may = [
  { text: "See hosts", needs: "reader", where: "workspace" },
  { text: "Run commands", needs: "operator", where: "environments" },
  { text: "Write configurations", needs: "operator", where: "somewhere" },
  { text: "Delete configurations", needs: "operator", where: "workspace" },
  { text: "Approve", needs: "owner", where: "workspace" },
];
const entry = { path: "/etc/nginx/nginx.conf", configurationId: "c1", configuration: "nginx", latestVersion: 3, environments: [{ environment: "production", versions: [2, 3], hosts: 5 }], hosts: 5, state: "drift", checkedAt: when };
const motd = { ...entry, path: "/etc/motd", configurationId: "c2", configuration: "base", environments: [], hosts: 0, state: "unknown" };

let me: Record<string, unknown>;
let replies: Record<string, unknown>;
let posts: ((path: string, body: Record<string, unknown>) => [number, unknown])[];
let sent: { path: string; body: Record<string, unknown> }[];

beforeEach(() => {
  me = { id: 1, username: "maria", role: "owner" };
  sent = [];
  posts = [];
  replies = {
    "/api/v1/environments": [{ id: 1, name: "production", protected: true }, { id: 2, name: "staging", protected: false }],
    "/api/v1/managed/hosts?limit=100": { items: [host("h1", "web-01"), host("h2", "web-02")] },
    "/api/v1/managed/hosts/h1": host("h1", "web-01"),
    "/api/v1/members": [{ id: 1, username: "maria", role: "owner", createdAt: when }],
    "/api/v1/members/invitations": [],
    "/api/v1/managed/imports?limit=100": { items: [{ id: "i1", name: "shop", latest }] },
    "/api/v1/managed/imports/shop": {
      id: "i1",
      name: "shop",
      latest,
      things: [{ kind: "host", id: "h1", name: "web-01", existed: true }, { kind: "config", id: "c1", name: "nginx" }],
    },
    "/api/v1/managed/imports/shop/numbers?limit=100": { items: [latest, { number: 2, createdAt: when, new: 0, changed: 1 }] },
    "/api/v1/managed/imports/shop/numbers/2": { name: "shop", number: 2, createdAt: when, new: 0, changed: 1, textHidden: true },
    "/api/v1/managed/imports?kind=host&thing=h1": { items: [{ id: "i1", name: "shop", latest, holds: ["h1"] }] },
    "/api/v1/managed/files?limit=100": { items: [motd, entry] },
    "/api/v1/managed/files?limit=100&host=h1": { items: [entry] },
    "/api/v1/managed/files/entry?path=%2Fetc%2Fnginx%2Fnginx.conf": {
      path: entry.path,
      configurations: [{ ...entry, version: 3, text: "workers 4;\n", mode: "0644", owner: "root", group: "root", changes: [{ version: 3, change: "changed", at: when, by: "maria", commit: "a3f9c21deadbeef" }, { version: 1, change: "added", at: when }] }],
    },
    "/api/v1/managed/configurations/c1/revisions/1": { number: 1, document: { items: [{ id: "conf", type: "file", spec: { path: entry.path, content: "workers 2;\n" } }] } },
    "/api/v1/rights?limit=100": {
      items: [subject(1, "maria", "owner"), subject(3, "petro", "reader", "operator"), { kind: "token", id: 1, name: "grafana", user: "maria", role: "reader", limited: true, environments: [{ environmentId: 2, environment: "staging", role: "reader", from: "token" }] }],
      may,
    },
  };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    if (path === "/api/v1/me") return json(me);
    if (init?.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
      sent.push({ path, body });
      const [status, answer] = posts.shift()?.(path, body) ?? [404, { error: "not found" }];
      return json(answer, status);
    }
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
const shop = "name: shop\nhosts:\n  - {name: web-01}\nconfigs:\n  - name: nginx\n    items:\n      - {id: conf, type: file, path: /etc/x, contentFile: files/nginx.conf}\n";
const file = (name: string, text: string | Uint8Array<ArrayBuffer>) => new File([text], name);
const choose = async (...files: File[]) => userEvent.upload(await screen.findByLabelText("Choose files"), files);

describe("import a file", () => {
  test("sends the named files under their names, shows the list, and saves with its hash", async () => {
    posts = [() => [200, list], () => [201, { ...list, validateOnly: false }]];
    mount("/imports/new");
    await choose(file("notes.txt", "hello"), file("shop.yaml", shop), file("nginx.conf", "worker_processes 4;\n"));
    const files = within(await screen.findByRole("list", { name: "Files" }));
    expect(files.getByText("files/nginx.conf")).toBeInTheDocument();
    expect(files.getByText(/not sent/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "See what it would do" }));

    const lines = await screen.findByRole("list", { name: "What the import does" });
    expect(sent[0]).toEqual({
      path: "/api/v1/managed/imports",
      body: { file: { name: "shop.yaml", text: shop }, files: [{ name: "files/nginx.conf", text: "worker_processes 4;\n" }], validateOnly: true },
    });
    expect(lines).toHaveTextContent("Not in the file any more");
    expect(lines).toHaveTextContent("worker_processes 4;");
    expect(screen.getByText(/1 new, 1 changed, 1 no longer in the file/)).toBeInTheDocument();
    expect(screen.getByText(/the schedule nightly also runs on web-03/)).toBeInTheDocument();

    // A protected environment asks for its name.
    const save = screen.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await userEvent.type(screen.getByLabelText(/This touches production/), "production");
    await userEvent.click(save);
    expect(await screen.findByRole("heading", { name: "Saved shop, number 4" })).toBeInTheDocument();
    expect(sent[1].body).toMatchObject({ expectHash: "h1", confirmEnvironment: ["production"], files: [{ name: "files/nginx.conf" }] });
    expect(sent[1].body).not.toHaveProperty("validateOnly");
    const left = within(screen.getByRole("region", { name: "Left to do" }));
    expect(left.getByText("machinarchy hosts prepare --for web-nginx --access ENTRY")).toBeInTheDocument();

    posts = [() => [201, { id: "p1" }]];
    await userEvent.click(left.getByRole("button", { name: "Make a plan of web-nginx" }));
    await waitFor(() => expect(sent[2]?.path).toBe("/api/v1/managed/config-assignments/web-nginx/plans"));
  });

  test("names a file that is missing, and adds it under the name of the import", async () => {
    posts = [() => [200, list]];
    mount("/imports/new");
    await choose(file("shop.yaml", shop));
    const needed = (await screen.findByText("files/nginx.conf")).closest("li")!;
    expect(needed).toHaveTextContent("Missing");
    await userEvent.upload(needed.querySelector("input")!, file("other-name.conf", "x"));
    await waitFor(() => expect(screen.queryByText(/Missing/)).not.toBeInTheDocument());
    await userEvent.click(screen.getByRole("button", { name: "See what it would do" }));
    await screen.findByRole("list", { name: "What the import does" });
    expect(sent[0].body.files).toEqual([{ name: "files/nginx.conf", text: "x" }]);
  });

  test("lists everything that is wrong, and takes the corrected file", async () => {
    posts = [() => [400, { error: "1 thing to fix. Nothing was saved.", code: "invalid_request", mistakes: [{ file: "shop.yaml", line: 8, thing: "hosts, web-01", message: "there is no adress here" }] }], () => [200, list]];
    mount("/imports/new");
    await choose(file("shop.yaml", "name: shop\nhosts: []\n"));
    await userEvent.click(await screen.findByRole("button", { name: "See what it would do" }));
    const wrong = await screen.findByRole("list", { name: "What to fix" });
    expect(wrong).toHaveTextContent("shop.yaml, line 8");
    expect(wrong).toHaveTextContent("there is no adress here");
    await choose(file("shop.yaml", "name: shop\nhosts: [{}]\n"));
    await waitFor(() => expect(screen.queryByRole("list", { name: "What to fix" })).not.toBeInTheDocument());
    await userEvent.click(screen.getByRole("button", { name: "See what it would do" }));
    await screen.findByRole("list", { name: "What the import does" });
    expect(sent[1].body.file).toEqual({ name: "shop.yaml", text: "name: shop\nhosts: [{}]\n" });
  });

  test("shows the new list when something changed meanwhile, and saves that one", async () => {
    const now = { ...list, hash: "h2", confirmEnvironment: undefined, lines: [{ action: "new", kind: "host", name: "web-09" }] };
    posts = [() => [200, { ...list, confirmEnvironment: undefined }], () => [409, { error: "something changed", code: "conflict", list: now }], () => [201, now]];
    mount("/imports/new");
    await choose(file("shop.yaml", "name: shop\nhosts: []\n"));
    await userEvent.click(await screen.findByRole("button", { name: "See what it would do" }));
    await userEvent.click(await screen.findByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("nothing was saved");
    expect(screen.getByText("web-09")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByRole("heading", { name: "Saved shop, number 4" });
    expect(sent[2].body.expectHash).toBe("h2");
  });

  test("has nothing to save when everything is the same, and refuses a file that is not text", async () => {
    posts = [() => [200, { ...list, changes: false, lines: [{ action: "same", kind: "host", name: "web-01" }], leftToDo: [], afterwards: [] }]];
    mount("/imports/new");
    await choose(file("photo.png", new Uint8Array([0xff, 0xd8, 0xfe])));
    expect(await screen.findByRole("alert")).toHaveTextContent("photo.png is not a text file.");
    await choose(file("shop.yaml", "name: shop\nhosts: []\n"));
    await userEvent.click(await screen.findByRole("button", { name: "See what it would do" }));
    expect(await screen.findByText(/everything is as the file says/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  test("offers no file field to a reader", async () => {
    me = { id: 3, username: "petro", role: "reader" };
    mount("/imports/new");
    expect(await screen.findByText("An operator or owner can import a file.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Choose files")).not.toBeInTheDocument();
  });
});

describe("which files are sent", () => {
  const f = (name: string, text = "x") => ({ name, text });
  test("a configuration of its own names files from its folder", () => {
    const main = f("shop.yaml", "name: a\nconfigs:\n  - {name: c, file: configs/nginx.yaml}\n  # file: old.yaml\n");
    const { sent, missing } = sortFiles(main, [f("nginx.yaml", "- type: file\n  contentFile: ../files/a.conf # the site\n"), f("a.conf")]);
    expect(sent.map((s) => s.name)).toEqual(["configs/nginx.yaml", "files/a.conf"]);
    expect(missing).toEqual([]);
  });
  test("one file does not stand for two names, and no name leaves the folder", () => {
    const main = f("shop.yaml", 'x: {contentFile: a/site.conf}\ny: {"contentFile": "b/site.conf"}\nz: {contentFile: ../secret}\nw: {contentFile: /etc/passwd}\n');
    expect(sortFiles(main, [f("site.conf")])).toMatchObject({ sent: [{ name: "a/site.conf" }], missing: ["b/site.conf"] });
  });
  test("knows an import, in YAML and in JSON", () => {
    expect(looksLikeImport("# mine\nname: shop\nhosts:\n")).toBe(true);
    expect(looksLikeImport('{\n  "name": "shop",\n  "hosts": []\n}')).toBe(true);
    expect(looksLikeImport("server {\n  listen 80;\n}\n")).toBe(false);
  });
  test("a file that is not UTF-8 has no text", async () => {
    expect(await textOf(file("a", new Uint8Array([0xff])))).toBeUndefined();
    expect(await textOf(file("a", "Привіт"))).toBe("Привіт");
  });
});

describe("one import", () => {
  test("is in the list, with who saved it and from where", async () => {
    mount("/imports");
    const row = (await screen.findByRole("link", { name: "shop" })).closest("tr")!;
    expect(row).toHaveTextContent("1 new, 2 changed");
    expect(row).toHaveTextContent("a3f9c21");
    expect(row).toHaveTextContent("by you");
  });

  test("shows its numbers and its things", async () => {
    mount("/imports/shop");
    expect(await screen.findByRole("link", { name: "Go back to number 2" })).toHaveAttribute("href", "/imports/shop/back/2");
    expect(screen.queryByRole("link", { name: "Go back to number 3" })).not.toBeInTheDocument();
    const things = within(screen.getByRole("region", { name: "What belongs to it" }));
    expect(things.getByRole("link", { name: "web-01" })).toHaveAttribute("href", "/hosts/h1");
    expect(things.getByText("was here before")).toBeInTheDocument();
  });

  test("goes back with a list and its hash", async () => {
    posts = [() => [200, { ...list, confirmEnvironment: undefined }], () => [201, list]];
    mount("/imports/shop/back/2");
    await userEvent.click(await screen.findByRole("button", { name: "Save" }));
    await screen.findByRole("heading", { name: "Saved shop, number 4" });
    expect(sent.map((s) => s.body)).toEqual([{ to: 2, validateOnly: true }, { to: 2, expectHash: "h1", confirmEnvironment: [] }]);
    expect(sent[0].path).toBe("/api/v1/managed/imports/shop/rollback");
  });

  test("is removed only after its name and the protected environment were typed", async () => {
    const goes = { name: "shop", hash: "r1", confirmEnvironment: ["production"], lines: [{ action: "goes", kind: "host", name: "web-01" }, { action: "stays", kind: "env", name: "staging", why: "there are hosts in it" }] };
    posts = [() => [200, goes], () => [200, goes]];
    mount("/imports/shop/remove");
    const remove = await screen.findByRole("button", { name: "Remove the import" });
    expect(screen.getByText("There are hosts in it.")).toBeInTheDocument();
    await userEvent.type(screen.getByLabelText(/Type shop/), "shop");
    expect(remove).toBeDisabled();
    await userEvent.type(screen.getByLabelText(/This touches production/), "production");
    await userEvent.click(remove);
    expect(await screen.findByText(/1 thing went, 1 stayed/)).toBeInTheDocument();
    expect(sent[1].body).toEqual({ expectHash: "r1", confirmEnvironment: ["production"] });
  });

  test("keeps the file from who may not read it", async () => {
    mount("/imports/shop/numbers/2");
    expect(await screen.findByText(/shown to those who may run commands/)).toBeInTheDocument();
  });
});

describe("the page of a host", () => {
  test("says its import and its files", async () => {
    mount("/hosts/h1");
    expect(await screen.findByText(/From the import/)).toHaveTextContent("From the import shop, number 3.");
    const files = within(await screen.findByRole("region", { name: "Files on this host" }));
    expect(files.getByRole("link", { name: "/etc/nginx/nginx.conf" })).toHaveAttribute("href", "/files/show?path=%2Fetc%2Fnginx%2Fnginx.conf");
    expect(files.getByText("Differs")).toBeInTheDocument();
  });

  test("takes no import from an older server, which answers with all of them", async () => {
    replies["/api/v1/managed/imports?kind=host&thing=h1"] = { items: [{ id: "i1", name: "shop", latest }] };
    mount("/hosts/h1");
    await screen.findByRole("region", { name: "Files on this host" });
    expect(screen.queryByText(/From the import/)).not.toBeInTheDocument();
  });
});

describe("files", () => {
  test("are found by path and by state", async () => {
    mount("/files");
    const table = await screen.findByRole("table", { name: "Files" });
    expect(table).toHaveTextContent("On no host yet");
    expect(table).toHaveTextContent("r2, r3");
    await userEvent.click(screen.getByRole("button", { name: "Differs 1" }));
    expect(screen.queryByText("/etc/motd")).not.toBeInTheDocument();
    await userEvent.type(screen.getByRole("searchbox", { name: "Find a file" }), "motd");
    expect(screen.getByText("No file matches.")).toBeInTheDocument();
  });

  test("one file shows its text, who changed it, and what changed", async () => {
    mount("/files/show?path=/etc/nginx/nginx.conf");
    const text = within(await screen.findByRole("region", { name: "Text" }));
    expect(text.getByText("workers 4;")).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Versions" })).toHaveTextContent("maria");
    await userEvent.click(text.getByRole("button", { name: "What changed" }));
    expect(await text.findByText("workers 2;")).toBeInTheDocument();
    expect(text.getByText("1 line added, 1 line removed.")).toBeInTheDocument();
  });

  test("a reader is told that the text is hidden", async () => {
    replies["/api/v1/managed/files/entry?path=%2Fetc%2Fmotd"] = { path: "/etc/motd", configurations: [{ ...motd, version: 1, textHidden: true, changes: [] }] };
    mount("/files/show?path=/etc/motd");
    expect(await screen.findByText("The text is not shown to you")).toBeInTheDocument();
  });
});

describe("rights", () => {
  test("an owner sees everybody and every token, by environment", async () => {
    mount("/settings/members");
    const table = await screen.findByRole("table", { name: "Who may do what" });
    const row = (name: string) => within(table).getByText(name).closest("tr")!;
    expect([...row("petro").cells].map((c) => c.textContent)).toEqual(["petro", "Reader", "Operator given here"]);
    expect([...row("grafana").cells].map((c) => c.textContent)).toEqual(["grafana token of maria", "Nothing", "Reader"]);
  });

  test("anybody else sees only their own", async () => {
    me = { id: 3, username: "petro", role: "reader", environmentRoles: [{ environmentId: 2, environment: "staging", role: "operator" }] };
    replies["/api/v1/rights?limit=100"] = { items: [subject(3, "petro", "reader", "operator")], may };
    mount("/settings/members");
    expect(await screen.findByText(/You are a reader, and operator in staging/)).toBeInTheDocument();
    const under = (title: string) => within(screen.getByRole("heading", { name: title }).closest("section")!).getAllByRole("listitem").map((li) => li.textContent);
    expect(under("Everywhere")).toEqual(["See hosts", "Write configurations"]);
    expect(under("In staging")).toEqual(["Run commands"]);
    expect(under("Not with your role")).toEqual(["Delete configurations", "Approve"]);
    expect(screen.queryByRole("form", { name: "Invite someone" })).not.toBeInTheDocument();
  });
});
