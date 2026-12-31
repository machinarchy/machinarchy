// The Configuration section reads, and an owner or operator may create a configuration and publish a revision (ADR-110).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../App";

const when = "2026-12-01T10:00:00Z";
const drift = {
  assignmentId: "a1",
  name: "base",
  state: "drift",
  checkedAt: when,
  hosts: [
    { hostId: "1", name: "db-primary", state: "drift", driftedItems: ["ssh"] },
    { hostId: "2", name: "web-01", state: "compliant" },
    { hostId: "3", name: "edge", state: "error", errorClass: "ConnectionFailed" },
  ],
  history: [],
  suspended: [{ hostId: "1", itemId: "ssh", attempts: 3, since: when, reason: "kept drifting" }],
  pauses: [{ id: "p-31", kind: "suppression", hostId: "3", startsAt: when, endsAt: "2099-01-01T00:00:00Z", reason: "maintenance <b>window</b>" }],
  local: [],
};
const explanation = {
  entries: [
    {
      hostId: "1",
      hostName: "db-primary",
      assignment: { name: "base", mode: "detect" },
      revision: { number: 2 },
      matched: true,
      desired: [{ id: "ssh", type: "service", spec: { state: "running" } }],
      lastPlan: { host: { items: [{ id: "ssh", status: "drifted", changes: [{ property: "state", from: "stopped", to: "running" }] }] } },
      reasons: [{ source: "check", itemId: "ssh", class: "drifted" }],
    },
  ],
};
let replies: Record<string, unknown>;
let requests: string[];

beforeEach(() => {
  replies = {
    "/api/v1/me": { id: 1, username: "maria", role: "reader" },
    "/api/v1/environments": [],
    "/api/v1/managed/hosts?limit=100": { items: [] },
    "/api/v1/managed/operations?limit=100&state=PendingApproval": { items: [] },
    "/api/v1/managed/workflows?limit=50": { items: [] },
    "/api/v1/managed/config-assignments?limit=500": { items: [] },
    "/api/v1/managed/config-rollouts?limit=100&state=pending_approval": { items: [] },
    "/api/v1/managed/configurations?limit=100": {
      items: [{ id: "c1", name: "base-hardening", latestRevision: 2, createdAt: when }, { id: "c2", name: "nginx", latestRevision: 1, createdAt: when }],
    },
    "/api/v1/managed/configurations/c1/revisions/2": {
      number: 2,
      source: { repository: "https://git.example/x", commit: "a3f9c21deadbeef", path: "base.yaml" },
      document: { items: [{ id: "fail2ban", type: "package", spec: { state: "installed" } }, { id: "motd", type: "file", spec: { content: "<img src=x onerror=alert(1)>" } }] },
    },
    "/api/v1/managed/configurations/c1/revisions/1": { number: 1, document: { items: [] } },
    "/api/v1/managed/configurations/c1/revisions?limit=100": {
      items: [{ number: 2, createdAt: when, source: { repository: "r", commit: "a3f9c21deadbeef", path: "p" } }, { number: 1, createdAt: when }],
    },
    "/api/v1/managed/config-assignments?limit=100": {
      items: [{ id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "detect", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 }],
    },
    "/api/v1/managed/config-assignments/base": { id: "a1", name: "base", configurationId: "c1", revision: 2, mode: "detect", targets: { all: true }, maxTargets: 10, resourceVersion: 1, updatedBy: 1 },
    "/api/v1/managed/config-assignments/a1/drift": drift,
    "/api/v1/managed/config-assignments/base/drift": drift,
    "/api/v1/managed/config-assignments/base/items/ssh/explain": explanation,
  };
  requests = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    requests.push(`${init?.method ?? "GET"} ${path}`);
    const reply = replies[path];
    return new Response(JSON.stringify(reply ?? {}), { status: reply === undefined ? 404 : 200 });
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

/** A command for what a button does as well is there, but folded away. */
const folded = (command: HTMLElement) => expect(command.closest("details")).not.toHaveAttribute("open");

test("configurations list items of the latest revision as text, and the CLI line", async () => {
  mount("/configurations");
  expect(await screen.findByRole("heading", { name: /base-hardening/ })).toBeInTheDocument();
  const items = within(await screen.findByRole("table", { name: "Items" }));
  expect(items.getByText("fail2ban")).toBeInTheDocument();
  // File content is shown as text, never as markup.
  expect(items.getByText(/<img src=x/)).toBeInTheDocument();
  expect(document.querySelector("main img")).toBeNull();
  expect(screen.getAllByText("machinarchy configs show base-hardening").length).toBeGreaterThan(0);
  expect(screen.getByRole("heading", { name: /from Git a3f9c21/ })).toBeInTheDocument();
});

test("whoever may not read the text sees what each item is about, and who can read it", async () => {
  const revision = replies["/api/v1/managed/configurations/c1/revisions/2"] as Record<string, unknown>;
  delete revision.document;
  Object.assign(revision, { textHidden: true, itemNames: [{ id: "motd", type: "file", target: "/etc/motd" }] });
  mount("/configurations/base-hardening");
  const items = within(await screen.findByRole("table", { name: "Items" }));
  expect(items.getByText("/etc/motd")).toBeInTheDocument();
  expect(screen.getByText(/shown to owners and operators/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole("tab", { name: "Document" }));
  expect(screen.getByText(/shown to owners and operators/)).toBeInTheDocument();
  expect(screen.queryByLabelText("Document")).toBeNull();
  await userEvent.click(screen.getByRole("tab", { name: /Revisions/ }));
  expect(await screen.findByRole("button", { name: /r1/ })).toBeInTheDocument();
  expect(screen.queryByText("What changed")).toBeNull();
});

test("Explain says who reads the text when this person may not", async () => {
  replies["/api/v1/managed/config-assignments/base/items/ssh/explain"] = {
    entries: [{ ...explanation.entries[0], desired: [], textHidden: true, itemNames: [{ id: "ssh", type: "service", target: "ssh.service" }] }],
  };
  mount("/assignments/base");
  await userEvent.click(await screen.findByRole("button", { name: "ssh" }));
  const panel = within(await screen.findByRole("complementary", { name: "Explain ssh on db-primary" }));
  expect(await panel.findByText(/shown to owners and operators/)).toBeInTheDocument();
});

test("a revision is picked from the Revisions tab", async () => {
  mount("/configurations/base-hardening");
  await userEvent.click(await screen.findByRole("tab", { name: /Revisions/ }));
  await userEvent.click(await screen.findByRole("button", { name: /r1/ }));
  expect(await screen.findByRole("heading", { name: /r1/ })).toBeInTheDocument();
});

test("an unknown configuration says so", async () => {
  mount("/configurations/missing");
  expect(await screen.findByText(/No configuration is named missing/)).toBeInTheDocument();
});

test("assignments show their drift state", async () => {
  mount("/assignments");
  const row = within(await screen.findByRole("row", { name: /base/ }));
  expect(await row.findByText("Differs")).toBeInTheDocument();
});

test("an assignment shows hosts, explains a differing item, and lists pauses with the resume command", async () => {
  mount("/assignments/base");
  expect(await screen.findByRole("heading", { name: /base r2/ })).toBeInTheDocument();
  await userEvent.click(await screen.findByRole("button", { name: "ssh" }));
  const panel = within(await screen.findByRole("complementary", { name: "Explain ssh on db-primary" }));
  expect(await panel.findByText("state: running")).toBeInTheDocument();
  folded(panel.getByText(/machinarchy assignments pause base --host db-primary/));
  const pauses = within(screen.getByRole("region", { name: "Pauses" }));
  expect(pauses.getByText("maintenance <b>window</b>")).toBeInTheDocument();
  folded(pauses.getByText("machinarchy assignments resume base p-31"));
  expect(screen.getByText("kept drifting")).toBeInTheDocument();
});

test("a failed drift read is shown, not hidden", async () => {
  delete replies["/api/v1/managed/config-assignments/base/drift"];
  mount("/assignments/base");
  expect(await screen.findByText("Couldn't load the drift")).toBeInTheDocument();
});

test("the Configuration pages send no write unless a form is submitted", async () => {
  mount("/configurations");
  await screen.findByRole("table", { name: "Items" });
  await userEvent.click(screen.getByRole("tab", { name: /Assigned/ }));
  await userEvent.click(within(await screen.findByRole("list", { name: "Assigned" })).getByRole("link"));
  await screen.findByRole("heading", { name: /base r2/ });
  await userEvent.click(await screen.findByRole("button", { name: "ssh" }));
  await screen.findByRole("complementary");
  expect(requests.filter((r) => !r.startsWith("GET "))).toEqual([]);
});

test("a reader sees the form buttons disabled and who can use them", async () => {
  mount("/configurations");
  await screen.findByRole("table", { name: "Items" });
  expect(screen.getByRole("button", { name: "New configuration" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "New revision" })).toBeDisabled();
  expect(screen.getAllByText(/An owner or an operator can create and change configurations/).length).toBeGreaterThan(0);
});

const sent: { path: string; body: unknown }[] = [];
function recordWrites() {
  sent.length = 0;
  const read = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      sent.push({ path, body: JSON.parse(String(init.body)) });
      return new Response(
        JSON.stringify({
          id: "c9",
          name: "motd",
          latestRevision: 1,
          createdAt: when,
        }),
        { status: 201 },
      );
    }
    return read(path, init);
  });
}

test("an operator creates a configuration with the body the CLI sends", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordWrites();
  mount("/configurations");
  await screen.findByRole("table", { name: "Items" });
  await userEvent.click(screen.getByRole("button", { name: "New configuration" }));
  const dialog = within(await screen.findByRole("dialog", { name: "New configuration" }));
  await userEvent.type(dialog.getByLabelText(/^Name/), "motd");
  await userEvent.click(dialog.getByLabelText(/^Document/));
  await userEvent.paste("items: []");
  folded(dialog.getByText("machinarchy configs create motd --file FILE"));
  await userEvent.click(dialog.getByRole("button", { name: "Create configuration" }));
  await vi.waitFor(() => expect(sent).toHaveLength(1));
  // The CLI sends the same two fields and, without --git, no source or review.
  expect(sent[0]).toEqual({
    path: "/api/v1/managed/configurations",
    body: { name: "motd", document: "items: []" },
  });
});

test("an operator publishes a revision against the latest one seen", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordWrites();
  mount("/configurations/base-hardening");
  await userEvent.click(await screen.findByRole("button", { name: "New revision" }));
  const dialog = within(
    await screen.findByRole("dialog", {
      name: "New revision of base-hardening",
    }),
  );
  expect(dialog.getByText(/configs publish base-hardening --file FILE --expected-revision 2/)).toBeInTheDocument();
  await userEvent.click(dialog.getByRole("button", { name: "Publish revision" }));
  await vi.waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0].path).toBe("/api/v1/managed/configurations/c1/revisions");
  expect(sent[0].body).toMatchObject({ expectedRevision: 2 });
  expect(Object.keys(sent[0].body as object).sort()).toEqual(["document", "expectedRevision"]);
});

test("the server's refusal is shown beside the document and nothing is invented", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  const read = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) =>
    init?.method === "POST" ? new Response(JSON.stringify({ detail: 'item 3: unknown type "pakage"' }), { status: 400 }) : read(path, init),
  );
  mount("/configurations");
  await screen.findByRole("table", { name: "Items" });
  await userEvent.click(screen.getByRole("button", { name: "New configuration" }));
  const dialog = within(await screen.findByRole("dialog", { name: "New configuration" }));
  await userEvent.type(dialog.getByLabelText(/^Name/), "motd");
  await userEvent.click(dialog.getByLabelText(/^Document/));
  await userEvent.paste("bad");
  await userEvent.click(dialog.getByRole("button", { name: "Create configuration" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent('item 3: unknown type "pakage"');
  expect(dialog.getByLabelText(/^Document/)).toHaveAttribute("aria-invalid", "true");
});

test("an empty box is not sent", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  mount("/configurations");
  await screen.findByRole("table", { name: "Items" });
  await userEvent.click(screen.getByRole("button", { name: "New configuration" }));
  expect(
    within(await screen.findByRole("dialog")).getByRole("button", {
      name: "Create configuration",
    }),
  ).toBeDisabled();
});

// Assignment forms (ADR-110): the same body the CLI sends, after a preview.
const writes: { method: string; path: string; body?: unknown }[] = [];
function recordAssignmentWrites(refuse?: string) {
  writes.length = 0;
  const read = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    if (path === "/api/v1/managed/operations/preview") {
      return new Response(JSON.stringify({ hosts: [{ metadata: { id: "1", name: "web-01" } }], unknownIncludes: [], targetsHash: "h1" }));
    }
    if (method !== "GET") {
      writes.push({ method, path, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (refuse) return new Response(JSON.stringify({ detail: refuse }), { status: 400 });
      return new Response(JSON.stringify({ id: "a9", name: "web-motd", configurationId: "c2", revision: 1, targets: {}, maxTargets: 10, resourceVersion: 1, updatedBy: 1 }), { status: 201 });
    }
    return read(path, init);
  });
}

test("a reader sees the assignment buttons disabled and who can use them", async () => {
  mount("/assignments/base");
  await screen.findByRole("heading", { name: /base r2/ });
  expect(screen.getByRole("button", { name: "Change" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Pause" })).toBeDisabled();
  expect(screen.getAllByText(/An owner or an operator can create, change and pause assignments/).length).toBeGreaterThan(0);
});

test("an operator creates an assignment after a preview, with the body the CLI sends", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordAssignmentWrites();
  mount("/assignments");
  await userEvent.click(await screen.findByRole("button", { name: "New assignment" }));
  const dialog = within(await screen.findByRole("dialog", { name: "New assignment" }));
  await userEvent.type(dialog.getByLabelText(/^Name/), "web-motd");
  await userEvent.selectOptions(await dialog.findByLabelText("Configuration"), "nginx");
  await userEvent.type(dialog.getByLabelText("Tag selector"), "tier=web");
  await userEvent.type(dialog.getByLabelText(/^Most hosts it may match/), "10");
  // Not saved before the hosts are shown.
  expect(dialog.getByRole("button", { name: "Create assignment" })).toBeDisabled();
  await userEvent.click(dialog.getByRole("button", { name: "Preview hosts" }));
  expect(await dialog.findByText(/Matches 1 host: web-01/)).toBeInTheDocument();
  folded(dialog.getByText("machinarchy assignments create web-motd --configuration nginx --revision 1 --mode detect --on tier=web --max-targets 10"));
  await userEvent.click(dialog.getByRole("button", { name: "Create assignment" }));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    method: "POST",
    path: "/api/v1/managed/config-assignments",
    body: { name: "web-motd", configurationId: "c2", revision: 1, mode: "detect", targets: { selector: "tier=web" }, maxTargets: 10, expectTargetsHash: "h1" },
  });
});

test("changing the hosts asks for a new preview", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordAssignmentWrites();
  mount("/assignments");
  await userEvent.click(await screen.findByRole("button", { name: "New assignment" }));
  const dialog = within(await screen.findByRole("dialog", { name: "New assignment" }));
  await userEvent.type(dialog.getByLabelText(/^Name/), "x");
  await userEvent.selectOptions(await dialog.findByLabelText("Configuration"), "nginx");
  await userEvent.type(dialog.getByLabelText("Tag selector"), "tier=web");
  await userEvent.type(dialog.getByLabelText(/^Most hosts it may match/), "2");
  await userEvent.click(dialog.getByRole("button", { name: "Preview hosts" }));
  await dialog.findByText(/Matches 1 host/);
  await userEvent.type(dialog.getByLabelText("Except"), "web-09");
  expect(dialog.getByText("The hosts changed: preview again.")).toBeInTheDocument();
  expect(dialog.getByRole("button", { name: "Create assignment" })).toBeDisabled();
});

test("an operator changes an assignment: the whole definition goes back at its resource version", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordAssignmentWrites();
  mount("/assignments/base");
  await userEvent.click(await screen.findByRole("button", { name: "Change" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Change base" }));
  await userEvent.selectOptions(dialog.getByLabelText("Mode"), "enforce");
  await userEvent.click(dialog.getByRole("button", { name: "Preview hosts" }));
  await dialog.findByText(/Matches 1 host/);
  await userEvent.click(dialog.getByRole("button", { name: "Save assignment" }));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    method: "PUT",
    path: "/api/v1/managed/config-assignments/a1",
    body: { expectedResourceVersion: 1, configurationId: "c1", revision: 2, mode: "enforce", targets: { all: true }, maxTargets: 10, expectTargetsHash: "h1" },
  });
});

test("the server's refusal of an assignment is shown and nothing is invented", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordAssignmentWrites("this matches 12 hosts now, more than maxTargets 10");
  mount("/assignments/base");
  await userEvent.click(await screen.findByRole("button", { name: "Change" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Change base" }));
  await userEvent.click(dialog.getByRole("button", { name: "Preview hosts" }));
  await dialog.findByText(/Matches 1 host/);
  await userEvent.click(dialog.getByRole("button", { name: "Save assignment" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent("this matches 12 hosts now, more than maxTargets 10");
});

test("an operator pauses one host and resumes a pause", async () => {
  replies["/api/v1/me"] = { id: 1, username: "omar", role: "operator" };
  recordAssignmentWrites();
  mount("/assignments/base");
  await userEvent.click(await screen.findByRole("button", { name: "Pause" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Pause enforcement" }));
  await userEvent.selectOptions(dialog.getByLabelText("Host"), "web-01");
  await userEvent.type(dialog.getByLabelText("Until"), "2099-01-01T10:00");
  await userEvent.type(dialog.getByLabelText(/^Why/), "patching");
  folded(dialog.getByText("machinarchy assignments pause base --host web-01 --until TIME --reason TEXT"));
  await userEvent.click(dialog.getByRole("button", { name: "Pause" }));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].method).toBe("POST");
  expect(writes[0].path).toBe("/api/v1/managed/config-assignments/base/pauses");
  expect(writes[0].body).toEqual({ kind: "suppression", endsAt: new Date("2099-01-01T10:00").toISOString(), hostId: "2", reason: "patching" });
  await userEvent.click(await screen.findByRole("button", { name: "Resume" }));
  await vi.waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toEqual({ method: "DELETE", path: "/api/v1/managed/config-assignments/base/pauses/p-31", body: undefined });
});
