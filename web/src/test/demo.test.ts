import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Host, HostCheck, HostDrift, Operation, OperationSummary, RunForecast } from "../api";
import { brokenHost, buildKey } from "../demo/data";
import { DemoServer, type Step } from "../demo/server";
import { factRows } from "../run/FactsTable";

const V1 = "/api/v1/managed";
let steps: Step[];
let server: DemoServer;

beforeEach(() => {
  vi.useFakeTimers();
  steps = [];
  server = new DemoServer((step) => steps.push(step));
});
afterEach(() => {
  server.stop();
  vi.useRealTimers();
});

const get = <T>(url: string) => server.answer("olena", "GET", url).body as T;
const hosts = () => get<{ items: Host[] }>(`${V1}/hosts?limit=100`).items;
const named = (name: string) => hosts().find((h) => h.metadata.name === name)!;
const run = (argv: string[], ...names: string[]) =>
  server.answer("olena", "POST", `${V1}/operations`, JSON.stringify({ hostIds: names.map((n) => named(n).metadata.id), task: { name: "exec.run", input: { argv } } }));
const runOf = (id: string) => get<Operation>(`${V1}/operations/${id}`);

describe("the pretend server of the demo", () => {
  it("says where the person is signed in", () => {
    const { items } = get<{ items: { current: boolean }[] }>("/api/v1/sessions");
    expect(items.filter((s) => s.current)).toHaveLength(1);
  });

  it("has an import, rights and files that agree with its servers", () => {
    const [shop] = get<{ items: { name: string }[] }>(`${V1}/imports?limit=100`).items;
    expect(shop.name).toBe("shop");
    const web = named("web-01").metadata.id;
    expect(get<{ items: { holds: string[] }[] }>(`${V1}/imports?kind=host&thing=${web}&thing=x`).items).toMatchObject([{ holds: [web] }]);
    expect(get<{ items: unknown[] }>(`${V1}/imports?kind=template&thing=${web}`).items).toEqual([]);
    const files = get<{ items: { path: string; state: string }[] }>(`${V1}/files?limit=100&host=${web}`).items;
    expect(files.find((f) => f.state === "drift")?.path).toBe("/etc/nginx/conf.d/web.conf");
    expect(server.answer("olena", "GET", `${V1}/files/entry?path=/etc/shadow`).status).toBe(404);
    expect(get<{ items: { name: string }[] }>("/api/v1/rights?limit=100").items.map((s) => s.name)).toEqual(["maria", "olena", "petro", "ci", "grafana"]);
    // A list can be looked at, but nothing is saved in the demo.
    expect(server.answer("olena", "POST", `${V1}/imports/shop/rollback`, '{"to":1,"validateOnly":true}').status).toBe(200);
    expect(server.answer("olena", "POST", `${V1}/imports/shop/rollback`, '{"to":1,"expectHash":"back"}').status).toBe(403);
    expect(server.answer("olena", "POST", `${V1}/imports`, "{}").status).toBe(403);
  });

  it("asks a second person, and runs when that person says yes", () => {
    const asked = run(["systemctl", "restart", "nginx"], "web-01", "web-02");
    expect(asked.status).toBe(202);
    const { id, status } = asked.body as Operation;
    expect(status.state).toBe("PendingApproval");
    expect(server.waitingFor("maria")).toBe(1);
    expect(server.waitingFor("olena")).toBe(0);

    // The person who asked cannot say yes.
    expect(server.answer("olena", "POST", `${V1}/operations/${id}/approve`)).toMatchObject({ status: 403 });
    vi.advanceTimersByTime(60_000);
    expect(runOf(id).status.state).toBe("PendingApproval");

    expect(server.answer("maria", "POST", `${V1}/operations/${id}/approve`).status).toBe(200);
    vi.advanceTimersByTime(60_000);
    expect(runOf(id).status).toMatchObject({ state: "Succeeded", approval: { decision: "approved", decidedByUserId: 1 } });
    expect(steps).toEqual(["asked", "approved", "finished"]);
  });

  it("runs a program that needs nobody's yes at once and tells who listens", () => {
    const { id } = run(["df", "-h"], "web-01").body as Operation;
    const events: string[] = [];
    server.listen(`${V1}/operations/${id}/events`, (event) => events.push(event));
    vi.advanceTimersByTime(60_000);
    expect(runOf(id).status.state).toBe("Succeeded");
    expect(events).toContain("output");
    expect(events.at(-1)).toBe("done");
  });

  it("fails where a host cannot do it", () => {
    const { id } = run(["df", "-h"], "web-01", "edge-kharkiv-02").body as Operation;
    vi.advanceTimersByTime(60_000);
    expect(runOf(id).status.state).toBe("PartiallySucceeded");
  });

  it("refuses programs that are not on its list and everything it cannot do", () => {
    expect(run(["rm", "-rf", "/"], "web-01")).toMatchObject({ status: 403, body: { code: "execution_not_allowed" } });
    expect(server.answer("olena", "POST", `${V1}/groups`, "{}")).toMatchObject({ status: 403, body: { code: "demo" } });
    expect(server.answer("olena", "GET", `${V1}/hosts/nobody`).status).toBe(404);
  });

  it("says before a run what it would do with it", () => {
    const preview = (argv: string[]) =>
      (server.answer("olena", "POST", `${V1}/operations/preview`, JSON.stringify({ targets: { include: ["web-01"] }, run: { task: { name: "exec.run", input: { argv } } } })).body as { run?: RunForecast }).run;
    expect(preview(["systemctl", "restart", "nginx"])).toMatchObject({ allowed: true, needsApproval: true, reasons: [{ code: "program", program: "systemctl" }], approver: "other" });
    expect(preview(["uptime"])).toMatchObject({ allowed: true, needsApproval: false });
    expect(preview(["rm", "x"])).toMatchObject({ allowed: false });
    const asked = server.answer("olena", "POST", `${V1}/operations`, JSON.stringify({ hostIds: [named("web-01").metadata.id], task: { name: "exec.run", input: { argv: ["uptime"] } }, askApproval: true })).body as Operation;
    expect(asked.status.state).toBe("PendingApproval");
  });

  it("collects the details of a host again, and says when", () => {
    const before = named("web-01").facts!.collectedAt;
    const body = JSON.stringify({ targets: { include: ["web-01"] }, task: { name: "system.facts" } });
    const { id } = server.answer("olena", "POST", `${V1}/operations`, body).body as Operation;
    vi.advanceTimersByTime(60_000);
    expect(runOf(id).status.state).toBe("Succeeded");
    expect(Date.parse(named("web-01").facts!.collectedAt)).toBeGreaterThan(Date.parse(before));
    // The page of the run shows them as a table, as it does for a real host.
    const told: { event: string; data?: unknown }[] = [];
    server.listen(`${V1}/operations/${id}/events`, (event, data) => told.push({ event, data }));
    const { text } = told.find((t) => t.event === "output")!.data as { text: string };
    expect(factRows(text)?.map(([term]) => term)).toEqual(["Name", "System", "Kernel", "CPU", "Memory", "Disk /", "Addresses"]);
  });

  it("says for one host which configurations it does not match", () => {
    const drift = get<HostDrift>(`${V1}/hosts/${named("web-02").metadata.id}/drift`);
    expect(drift.state).toBe("drift");
    expect(drift.assignments).toHaveLength(2);
    expect(get<HostDrift>(`${V1}/hosts/${named("build-01").metadata.id}/drift`)).toEqual({ state: "unknown", assignments: [] });
  });

  it("finds a server again only after SSH was started on it, and then catches up", () => {
    const { id } = named(brokenHost).metadata;
    const check = () => server.answer("olena", "POST", `${V1}/hosts/${id}/check`).body as HostCheck;
    get(`${V1}/hosts/${id}/drift`);
    expect(check()).toMatchObject({ ready: false, reason: "ConnectionRefused", explanation: { next: expect.any(String) } });
    expect(check().steps?.map((step) => step.state)).toEqual(["ok", "failed", "notChecked", "notChecked", "notChecked"]);

    server.startSsh();
    // As on a real server, the page knows it when it has looked again.
    expect(named(brokenHost).status.conditions?.[0].status).toBe("False");
    expect(check()).toMatchObject({ ready: true });
    expect(named(brokenHost).status.conditions?.[0]).toMatchObject({ type: "Ready", status: "True" });

    // The newest run on it is the one that missed it.
    const [missed] = get<{ items: OperationSummary[] }>(`${V1}/operations?host=${id}&limit=5`).items;
    expect(missed).toMatchObject({ state: "PartiallySucceeded", targets: { Failed: 1 } });
    const retry = JSON.stringify({ targets: { include: [id] }, task: runOf(missed.id).spec!.task, retryOf: missed.id });
    const again = server.answer("olena", "POST", `${V1}/operations`, retry).body as Operation;
    vi.advanceTimersByTime(60_000);
    expect(runOf(again.id).status.state).toBe("Succeeded");
    expect(steps).toEqual(["opened", "repaired", "checked", "finished"]);
  });

  it("trusts a host's key and then finds the host healthy", () => {
    const { metadata, status } = named("build-01");
    expect(status.observedHostKeys?.[0].fingerprint).toBe(buildKey);
    server.answer("olena", "POST", `${V1}/hosts/${metadata.id}/trust`, JSON.stringify({ generation: metadata.generation, fingerprints: [buildKey] }));
    vi.advanceTimersByTime(5_000);
    expect(named("build-01").status.conditions?.[0]).toMatchObject({ type: "Ready", status: "True" });
    expect(steps).toEqual(["trusted"]);
  });
});
