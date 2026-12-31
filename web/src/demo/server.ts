// The pretend server of the demo on the website. It lives in the visitor's
// browser and answers the requests of the web UI with the made-up servers of
// data.ts. Runs, approvals, retries, host keys, adding a host and collecting its
// details work; anything else that would change something is refused with a
// sentence that says so.
import type { Host, HostCheck, HostDrift, NewHost, NewKeyProfile, OperationSummary, RunForecast, TargetRule } from "../api";
import * as data from "./data";
import type { Person, Run } from "./data";
import * as made from "./imports";

/** What a request wants to run. */
interface Asked {
  task?: { name?: string; input?: { argv?: string[] } };
  template?: { ref: string; revision: number; values?: Record<string, string> };
}
const refusal = (program: string) =>
  `command execution is not permitted: program "${program}" is not on the allowed list. This demo allows uptime, df -h, free -m, uname -a and systemctl restart SERVICE`;

interface Answer {
  status: number;
  body?: unknown;
}
const ok = (body: unknown, status = 200): Answer => ({ status, body });
const no = (status: number, error: string, code: string): Answer => ({ status, body: { error, code } });
const missing = () => no(404, "not found", "not_found");
const page = (items: unknown[]) => ok({ items });

type Listener = (event: string, data?: unknown) => void;

/** What a person did, for the steps beside the demo. */
export type Step = "asked" | "approved" | "rejected" | "finished" | "trusted" | "added" | "opened" | "repaired" | "checked";

const PER_HOST = 1_100;
const word = () => crypto.getRandomValues(new Uint32Array(2)).join("-");
const fresh = () => data.idOf(word());
const now = () => new Date().toISOString();

export class DemoServer {
  private hosts = data.someHosts();
  private runs = data.someRuns(this.hosts);
  private profiles = [{ id: data.deployKey, name: "deploy-key", publicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDemoDemoDemoDemoDemoDemoDemoDemoDemoDemoDemo deploy-key", fingerprint: data.buildKey }];
  /** Whether SSH runs again on the machine that stopped answering. */
  private repaired = false;
  private listeners = new Map<string, Set<Listener>>();
  private timers = new Set<ReturnType<typeof setTimeout>>();

  /** speed 0 is for tests: everything happens as soon as possible. */
  constructor(
    private readonly onStep: (step: Step, by: Person | undefined, run?: Run) => void = () => {},
    private readonly speed = 1,
  ) {}

  /** Forgets everything the visitor did. */
  stop() {
    this.timers.forEach(clearTimeout);
    this.timers.clear();
    this.listeners.clear();
  }

  /** What the visitor does on the machine itself. The next check finds it, as a real one would. */
  startSsh() {
    this.repaired = true;
    this.onStep("repaired", undefined);
  }

  /** How many things wait for this person to say yes. */
  waitingFor(who: Person): number {
    return this.runs.filter((r) => r.status.state === "PendingApproval" && r.createdBy?.userId !== data.people[who].id).length;
  }

  // ---- What happens later

  private later(ms: number, then: () => void) {
    const timer = setTimeout(() => {
      this.timers.delete(timer);
      then();
    }, ms * this.speed);
    this.timers.add(timer);
  }

  private tell(topic: string, event: string, body?: unknown) {
    this.listeners.get(topic)?.forEach((listener) => listener(event, body));
  }

  private shown({ output: _output, ...run }: Run) {
    return run;
  }

  private runChanged(run: Run) {
    this.tell(run.id, "operation", this.shown(run));
    if (run.finishedAt) this.tell(run.id, "done", {});
    this.tell("changes", "changes");
  }

  /** Follows the events of the hosts or of one run, as EventSource does; "changes" is every change of a run. */
  listen(url: string, listener: Listener): () => void {
    const run = this.runs.find((r) => url.includes(`/operations/${r.id}/`));
    const topic = run?.id ?? (url === "changes" ? url : "hosts");
    const all = this.listeners.get(topic) ?? new Set();
    this.listeners.set(topic, all.add(listener));
    if (run) {
      listener("operation", this.shown(run));
      for (const [hostId, printed] of Object.entries(run.output))
        for (const stream of ["stdout", "stderr"] as const) if (printed[stream]) listener("output", { hostId, stream, text: printed[stream], truncated: false });
      if (run.finishedAt) listener("done", {});
    }
    return () => all.delete(listener);
  }

  private start(run: Run) {
    run.status.state = "Running";
    run.startedAt = now();
    run.status.targets.forEach((target, at) => {
      this.later(150 + at * 120, () => {
        if (run.status.state !== "Running") return;
        target.state = "Running";
        this.runChanged(run);
      });
      this.later(PER_HOST + at * 420 + Math.random() * 500, () => {
        if (target.state !== "Running") return;
        const host = this.hosts.find((h) => h.metadata.id === target.spec.hostId);
        const argv = run.spec!.task!.input?.argv;
        if (host && !argv) host.facts = { ...(host.facts ?? this.hosts[0].facts!), collectedAt: now() };
        const printed = host && (argv ? data.output(argv, host) : { exitCode: 0, stdout: data.factsText(host), stderr: "" });
        if (host?.status.conditions?.some((c) => c.reason === "ConnectionRefused")) {
          target.state = "Failed";
          target.result = { errorClass: "connection_refused", explanation: { ran: "no", ...data.refused(host.metadata.name) } };
        } else {
          target.state = printed?.exitCode ? "Failed" : "Succeeded";
          target.result = { exitCode: printed?.exitCode ?? 0 };
          run.output[target.spec.hostId] = { stdout: printed?.stdout ?? "", stderr: printed?.stderr ?? "" };
          for (const stream of ["stdout", "stderr"] as const) if (printed?.[stream]) this.tell(run.id, "output", { hostId: target.spec.hostId, stream, text: printed[stream], truncated: false });
        }
        this.finishIfDone(run);
      });
    });
    this.runChanged(run);
  }

  private finishIfDone(run: Run) {
    const states = run.status.targets.map((t) => t.state);
    if (states.every((s) => s !== "Pending" && s !== "Running")) {
      const failed = states.filter((s) => s === "Failed").length;
      run.status.state = states.every((s) => s === "Cancelled") ? "Cancelled" : failed === 0 ? "Succeeded" : failed === states.length ? "Failed" : "PartiallySucceeded";
      run.finishedAt = now();
      this.onStep("finished", undefined, run);
    }
    this.runChanged(run);
  }

  // ---- Requests

  private matching(rule: TargetRule = {}): Host[] {
    const pairs = (rule.selector ?? "").split(",").filter(Boolean).map((pair) => pair.split("="));
    const groups = (rule.groups ?? []).flatMap((name) => data.groups.filter((g) => g.name === name || g.id === name));
    return this.hosts.filter((host) => {
      const { id, name, labels = {}, environmentId } = host.metadata;
      if (rule.exclude?.some((x) => x === id || x === name)) return false;
      if (rule.all || rule.include?.some((x) => x === id || x === name)) return true;
      if (groups.some((g) => this.matching({ selector: g.selector }).includes(host))) return true;
      const environment = data.environments.find((e) => e.id === environmentId)?.name;
      return pairs.length > 0 && pairs.every(([key, value]) => (key === "environment" ? environment : labels[key]) === value);
    });
  }

  private summary(run: Run, who: Person): OperationSummary {
    const targets: Record<string, number> = {};
    for (const target of run.status.targets) targets[target.state] = (targets[target.state] ?? 0) + 1;
    const by = Object.values(data.people).find((p) => p.id === run.createdBy?.userId);
    return {
      id: run.id,
      task: run.spec!.task!.name,
      state: run.status.state,
      createdAt: run.createdAt!,
      startedAt: run.startedAt,
      finishedAt: run.finishedAt,
      createdBy: run.createdBy,
      ...(by && (data.people[who].role === "owner" || by.username === who) ? { createdByName: by.username } : {}),
      scheduleId: run.scheduleId,
      title: run.spec!.task!.input?.argv?.join(" "),
      template: run.spec!.template,
      targets,
    };
  }

  private listRuns(query: URLSearchParams, who: Person): Answer {
    const states = query.getAll("state");
    const [host, retryOf, after, before] = ["host", "retryOf", "createdAfter", "createdBefore"].map((key) => query.get(key));
    const found = this.runs.filter(
      (run) =>
        (!states.length || states.includes(run.status.state)) &&
        (!retryOf || run.spec?.retryOf === retryOf) &&
        (!after || run.createdAt! >= after) &&
        (!before || run.createdAt! < before) &&
        (!host || run.status.targets.some((t) => t.spec.hostId === host || t.spec.displayName === host)),
    );
    return page(found.slice(0, Number(query.get("limit") ?? 50)).map((run) => this.summary(run, who)));
  }

  /** The command of a run, also when a template makes it; nothing for an unknown template. */
  private command({ task, template }: Asked) {
    if (!template) return { argv: task?.input?.argv ?? [] };
    const found = data.templates.find((t) => t.id === template.ref || t.name === template.ref);
    const spec = found && data.templateRevisions[found.id].find((r) => r.number === template.revision)?.spec;
    if (!found || !spec) return undefined;
    return {
      argv: [spec.program, ...(spec.args ?? []).map((a) => (a.param ? template.values?.[a.param.name] || a.param.default || "" : (a.value ?? "")))],
      template: { id: found.id, name: found.name, revision: template.revision },
    };
  }

  /** What submit would do. In the demo a rule holds every systemctl. */
  private forecast(run: Asked, hosts: Host[]): RunForecast | undefined {
    const argv = this.command(run)?.argv;
    if (!argv?.length || !hosts.length) return undefined;
    if (!data.output(argv, hosts[0])) return { allowed: false, refusal: refusal(argv[0]), needsApproval: false };
    const held = argv[0] === "systemctl";
    return { allowed: true, needsApproval: held, reasons: held ? [{ code: "program", program: argv[0] }] : undefined, approver: "other", waitSeconds: 3600 };
  }

  private submit(body: Asked & { hostIds?: string[]; targets?: TargetRule; reason?: string; retryOf?: string; askApproval?: boolean }, who: Person): Answer {
    const hosts = body.hostIds ? this.hosts.filter((h) => body.hostIds!.includes(h.metadata.id)) : this.matching(body.targets);
    const command = this.command(body);
    if (!command) return missing();
    const { argv, template } = command;
    const facts = body.task?.name === "system.facts";
    if (!hosts.length || (!argv.length && !facts)) return no(400, "invalid request", "invalid_request");
    if (!facts && !data.output(argv, hosts[0]))
      return no(403, refusal(argv[0]), "execution_not_allowed");
    const run = data.newRun({ id: fresh(), by: data.people[who].id, at: now(), argv: facts ? undefined : argv, hosts, reason: body.reason, template, retryOf: body.retryOf });
    this.runs.unshift(run);
    if (argv[0] === "systemctl" || body.askApproval) {
      run.status.state = "PendingApproval";
      run.status.approval = { expiresAt: new Date(Date.now() + 3_600_000).toISOString() };
      this.onStep("asked", who, run);
      this.tell("changes", "changes");
    } else this.later(200, () => this.start(run));
    return ok(this.shown(run), 202);
  }

  private decide(run: Run, decision: string, who: Person): Answer {
    if (run.status.state !== "PendingApproval") return no(409, "this run is no longer waiting for approval", "conflict");
    if (run.createdBy?.userId === data.people[who].id) return no(403, "you cannot approve your own request", "permission_denied");
    const approved = decision === "approve";
    run.status.approval = { ...run.status.approval!, decision: approved ? "approved" : "rejected", decidedByUserId: data.people[who].id, decidedAt: now() };
    if (approved) this.start(run);
    else this.cancel(run);
    this.onStep(approved ? "approved" : "rejected", who, run);
    return ok(this.shown(run));
  }

  private cancel(run: Run) {
    for (const target of run.status.targets) if (target.state === "Pending") target.state = "Cancelled";
    if (run.status.targets.some((t) => t.state === "Running")) run.status.state = "CancelRequested";
    else {
      run.status.state = "Cancelled";
      run.finishedAt = now();
    }
    this.runChanged(run);
  }

  private check(host: Host): HostCheck {
    let reason = host.status.conditions?.find((c) => c.type === "Ready")?.reason ?? "SSHVerified";
    host.status.lastObservedAt = now();
    const { id, name } = host.metadata;
    if (reason === "ConnectionRefused" && this.repaired) {
      reason = "SSHVerified";
      host.status.conditions = data.healthy(now());
      this.onStep("checked", undefined);
      this.tell("hosts", "hosts", {});
    }
    const steps = data.checkSteps(reason, name);
    if (reason === "ConnectionRefused") return { hostId: id, ready: false, reachable: false, reason, explanation: data.refused(name), steps };
    return { hostId: id, ready: reason === "SSHVerified", reachable: true, reason, steps };
  }

  private trust(host: Host, body: { fingerprints: string[] }): Answer {
    host.spec.accessTarget!.trust = body.fingerprints;
    host.metadata.generation++;
    host.status.conditions = [{ type: "Ready", status: "Unknown", reason: "ProbePending" }];
    this.tell("hosts", "hosts", {});
    this.later(1_600, () => {
      host.status.conditions = data.healthy();
      host.status.lastObservedAt = now();
      this.onStep("trusted", undefined);
      this.tell("hosts", "hosts", {});
    });
    return ok(host);
  }

  private add(body: NewHost): Answer {
    if (this.hosts.some((h) => h.metadata.name === body.name)) return no(409, `a host with the name "${body.name}" exists already`, "conflict");
    const host: Host = {
      metadata: { id: fresh(), name: body.name, environmentId: body.environmentId ?? 2, revision: 1, generation: 1, labels: body.labels, createdAt: now(), updatedAt: now() },
      spec: { accessProfileId: body.spec.accessProfileId, accessTarget: { endpoint: body.spec.accessTarget.endpoint, trust: [] } },
      status: { phase: "Pending", conditions: [{ type: "Ready", status: "Unknown", reason: "ProbePending" }] },
    };
    this.hosts.push(host);
    this.later(1_800, () => {
      host.status = { phase: "Active", conditions: data.waitingForKey(), observedHostKeys: [{ algorithm: "ssh-ed25519", fingerprint: data.buildKey }], lastObservedAt: now() };
      this.tell("hosts", "hosts", {});
    });
    this.onStep("added", undefined);
    this.tell("hosts", "hosts", {});
    return ok(host, 201);
  }

  /** Answers one request of the web UI as this person. */
  answer(who: Person, method: string, url: string, text?: string): Answer {
    const { pathname, searchParams: query } = new URL(url, "http://demo");
    if (pathname === "/healthz/ready") return ok({ status: "ok" });
    const [area, ...rest] = pathname.replace(/^\/api\/(v1\/)?(managed\/)?/, "").split("/").map(decodeURIComponent);
    const [id, part, extra, last] = rest;
    const me = data.people[who];
    const named = <T extends { id: string; name?: string }>(items: T[]) => items.find((x) => x.id === id || x.name === id);
    const one = (found: unknown) => (found ? ok(found) : missing());

    if (method === "GET") {
      switch (area) {
        case "me":
          return ok(id === "second-factor" ? { enabled: true, since: "2026-11-03T09:00:00Z", recoveryCodesLeft: 9 } : me);
        case "sessions":
          return ok({
            items: [
              { id: "s1", current: true, client: "Firefox on macOS", clientIp: "203.0.113.24", createdAt: new Date(Date.now() - 2 * 3_600_000).toISOString() },
              { id: "s2", current: false, client: "CLI on Linux", clientIp: "198.51.100.7", createdAt: new Date(Date.now() - 9 * 3_600_000).toISOString() },
            ],
          });
        case "agents":
          if (id === "controller-key") return ok({ publicKey: "demo", publicKeys: ["demo"], agentUrl: "https://machinarchy.example.com:9443" });
          return missing();
        case "version":
          // The newest release, so that the CLI of the demo is one that exists.
          return ok({ version: import.meta.env.VITE_RELEASE ?? "demo" });
        case "environments":
          return ok(data.environments);
        case "members":
          return ok(id ? [] : Object.values(data.people));
        case "hosts":
          if (part === "drift") {
            // Only the page of a host asks for it.
            if (this.hosts.some((h) => h.metadata.id === id && h.metadata.name === data.brokenHost)) this.onStep("opened", who);
            return ok(this.driftOf(id));
          }
          if (id) return one(this.hosts.find((h) => h.metadata.id === id));
          return page(this.hosts.filter((h) => !query.get("environment") || String(h.metadata.environmentId) === query.get("environment")));
        case "access-profiles":
          return id ? one(this.profileShown(id)) : page(this.profiles.map(({ id, name }) => ({ id, name })));
        case "operations": {
          if (!id) return this.listRuns(query, who);
          const run = this.runs.find((r) => r.id === id);
          return run && !part ? ok(this.shown(run)) : missing();
        }
        case "run-templates":
          return id ? one(data.templateRevisions[id]?.find((r) => r.number === Number(extra))) : page(data.templates);
        case "schedules":
          return page(data.schedules);
        case "groups":
          return page(data.groups);
        case "workflows":
          return !id ? page([data.workflow]) : part === "runs" ? page(data.workflowRuns) : part === "versions" ? ok(data.workflowVersion) : missing();
        case "configurations":
          if (!id) return page(data.configurations);
          if (!part) return one(named(data.configurations));
          return extra ? one(data.revisions[id]?.find((r) => r.number === Number(extra))) : page((data.revisions[id] ?? []).map(({ document: _document, ...r }) => r));
        case "config-assignments": {
          if (!id) return page(data.assignments);
          const found = named(data.assignments);
          if (!found) return missing();
          if (part === "drift") return one(data.drifts[found.id]);
          if (part === "decisions") return ok([]);
          return part === "items" && last === "explain" ? this.explain(found.id, extra) : ok(found);
        }
        case "config-plans":
          if (!id)
            return page(
              data.plans.map((p) => ({ id: p.id, assignmentId: p.assignmentId, configurationId: p.configurationId, revision: p.revision, createdAt: p.createdAt, createdBy: p.createdBy, items: 3, hosts: p.hosts.length, applied: p.id in data.applies })),
            );
          if (part === "apply") return one(data.applies[id]);
          if (part) return ok({ revision: { number: named(data.plans)?.revision ?? 1 }, plan: { id }, applies: [] });
          return one(named(data.plans));
        case "config-rollouts":
          if (id) return one(named(data.rollouts));
          return page(query.get("state") ? [] : data.rollouts.map((r) => ({ ...r, hosts: r.hosts.length, batches: undefined })));
        case "imports":
          if (!id) return page(made.imports(query));
          if (id !== made.importDetail.id && id !== made.importDetail.name) return missing();
          if (!part) return ok(made.importDetail);
          return part !== "numbers" ? missing() : extra ? one(made.importNumber(Number(extra))) : page(made.importNumbers);
        case "export":
          return ok({ file: made.importNumber(2)!.file, notes: ["Secrets and SSH keys are never in this file."] });
        case "rights":
          return ok(made.rights);
        case "files": {
          if (id !== "entry") return page(made.fileList(query.get("host")));
          const configurations = made.files().filter((f) => f.path === query.get("path"));
          return configurations.length ? ok({ path: query.get("path"), configurations }) : missing();
        }
        case "config-policies":
          if (!id) return page(data.policies);
          return extra ? ok(data.policyRevision) : page([data.policyRevision]);
        case "compliance-packs":
          return page([data.compliancePack]);
        case "compliance-report":
          return ok(data.complianceReport(this.hosts));
        default:
          return page([]);
      }
    }

    const body = text ? JSON.parse(text) : {};
    const host = this.hosts.find((h) => h.metadata.id === id);
    const run = this.runs.find((r) => r.id === id);
    if (area === "operations" && id === "preview") {
      const hosts = this.matching(body.targets);
      const unknown = (body.targets?.include ?? []).filter((x: string) => !this.hosts.some((h) => h.metadata.id === x || h.metadata.name === x));
      return ok({ hosts, unknownIncludes: unknown, targetsHash: "sha256:" + hosts.map((h) => h.metadata.name).join("+"), run: body.run && this.forecast(body.run, hosts) });
    }
    if (area === "operations" && !id) return this.submit(body, who);
    if (area === "operations" && run && part === "cancel") {
      this.cancel(run);
      return ok(this.shown(run));
    }
    if (area === "operations" && run && (part === "approve" || part === "reject")) return this.decide(run, part, who);
    if (area === "hosts" && host && part === "check") return ok(this.check(host));
    if (area === "hosts" && host && part === "trust") return this.trust(host, body);
    if (area === "hosts" && !id) return this.add(body as NewHost);
    if (area === "access-profiles" && !id) {
      const { name } = body as NewKeyProfile;
      const made = { id: fresh(), name, publicKey: `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI${data.idOf(name).replaceAll("-", "")}Demo ${name}`, fingerprint: data.buildKey };
      this.profiles.push(made);
      return ok(made, 201);
    }
    // Looking at a list saves nothing, so the demo can show it.
    if (area === "imports" && id && (part === "rollback" || part === "remove") && (body as { validateOnly?: boolean }).validateOnly) return ok(part === "remove" ? made.removal : made.back);
    return no(403, "This is a demo, so this button changes nothing. Runs, approvals, retries, host keys, adding a host and collecting its details work.", "demo");
  }

  private driftOf(hostId: string): HostDrift {
    const found = Object.values(data.drifts).flatMap((d) =>
      (d.hosts ?? []).filter((h) => h.hostId === hostId).map((h) => ({ assignmentId: d.assignmentId, assignmentName: d.name, state: h.state, checkedAt: d.checkedAt, driftedItems: h.driftedItems })),
    );
    return { state: found.find((a) => a.state === "drift")?.state ?? found[0]?.state ?? "unknown", assignments: found };
  }

  private profileShown(id: string) {
    const found = this.profiles.find((p) => p.id === id);
    return found && { ...found, spec: { connectorKind: "ssh", username: "deploy", authenticationMethod: "private-key", enabled: true } };
  }

  private explain(assignment: string, item: string): Answer {
    const found = data.assignments.find((a) => a.id === assignment)!;
    const desired = data.revisions[found.configurationId].find((r) => r.number === found.revision)?.document?.items.filter((i) => i.id === item) ?? [];
    return ok({
      entries: (data.drifts[assignment].hosts ?? []).map((h) => ({ hostId: h.hostId, hostName: h.name, assignment: { name: found.name, mode: found.mode }, revision: { number: found.revision }, matched: !h.driftedItems?.includes(item), desired, reasons: [] })),
    });
  }
}
