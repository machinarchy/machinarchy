// Made-up servers and people for the demo on the website. Nothing here is real.
// Everything has the type the API gives it, so a change of the API shows here
// at the next type check.
import type {
  CheckStep,
  ComplianceReport,
  Condition,
  ConfigApply,
  ConfigAssignment,
  ConfigDrift,
  ConfigPlan,
  ConfigTaskItem,
  Configuration,
  ConfigurationRevision,
  Environment,
  Host,
  HostGroup,
  Operation,
  Rollout,
  RunTemplate,
  RunTemplateRevision,
  Schedule,
  Workflow,
  WorkflowRunSummary,
  WorkflowVersion,
} from "../api";

const start = Date.now();
export const ago = (minutes: number) => new Date(start - minutes * 60_000).toISOString();
const HOUR = 60;
const DAY = 24 * HOUR;

/** An ID in the form the server gives, always the same for the same word. */
export function idOf(word: string): string {
  let hex = "";
  for (let part = 0; part < 4; part++) {
    let hash = 0x811c9dc5 ^ part;
    for (const letter of word) hash = Math.imul(hash ^ letter.charCodeAt(0), 0x01000193);
    hex += (hash >>> 0).toString(16).padStart(8, "0");
  }
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-4${hex.slice(13, 16)}-a${hex.slice(17, 20)}-${hex.slice(20)}`;
}

// ---- People

export const people = {
  maria: { id: 1, username: "maria", email: "maria@example.com", role: "owner", createdAt: ago(41 * DAY) },
  olena: { id: 2, username: "olena", email: "olena@example.com", role: "owner", createdAt: ago(40 * DAY) },
  petro: { id: 3, username: "petro", email: "petro@example.com", role: "reader", createdAt: ago(12 * DAY) },
};
export type Person = "maria" | "olena";

// ---- Hosts

export const environments: Environment[] = [
  { id: 2, name: "production", protected: false },
  { id: 3, name: "staging", protected: false },
  { id: 4, name: "edge", protected: false },
];

/** SSH stopped on it half an hour ago. */
export const brokenHost = "edge-kharkiv-02";
export const buildKey = "SHA256:n6WNo4oN7lqta7zcB19J79dkEvH3OVLK3IPiVlpS5iM";
export const refused = (name: string) => ({
  summary: "The host refused the connection.",
  why: "Nothing accepts SSH at that address and port.",
  next: "Check that SSH is running there and the port is right, then test it.",
  command: `machinarchy hosts check ${name}`,
});
export const healthy = (since = ago(9 * DAY)): Condition[] => [
  { type: "Ready", status: "True", reason: "SSHVerified", lastTransitionTime: since },
  { type: "Reachable", status: "True", reason: "Reachable", lastTransitionTime: since },
  { type: "Configured", status: "True", reason: "ConfigurationPresent", lastTransitionTime: ago(40 * DAY) },
  { type: "Executor", status: "True", reason: "ExecutorInstalled", message: "executor 0.12.0, protocol 1", lastTransitionTime: ago(9 * DAY) },
];
export const waitingForKey = (): Condition[] => [
  { type: "Ready", status: "False", reason: "HostKeyPendingApproval", lastTransitionTime: ago(12) },
  { type: "Reachable", status: "True", reason: "Reachable", lastTransitionTime: ago(12) },
];

/** How far a check comes: it stops at the first step that fails. */
export function checkSteps(reason: string, name: string): CheckStep[] {
  const stops = { ConnectionRefused: 1, HostKeyPendingApproval: 2 }[reason] ?? 9;
  return ["address", "port", "hostKey", "login", "executor"].map((step, at): CheckStep => {
    if (at === stops) return { name: step, state: "failed", reason, ...(at === 1 ? { explanation: refused(name) } : {}) };
    return at > stops ? { name: step, state: "notChecked" } : { name: step, state: "ok", ...(step === "executor" ? { lastKnownAt: ago(3 * HOUR) } : {}) };
  });
}

export const deployKey = idOf("access deploy-key");
const GIB = 1024 ** 3;

function host(name: string, environmentId: number, labels: Record<string, string>, address: string, more: { cpus: number; memory: number; used: number; disk: number; full: number }): Host {
  return {
    metadata: { id: idOf(`host ${name}`), name, environmentId, revision: 1, generation: 2, labels, createdAt: ago(40 * DAY), updatedAt: ago(2) },
    spec: { accessProfileId: deployKey, accessTarget: { endpoint: `${address}:22`, trust: ["SHA256:" + idOf(`key ${name}`).replaceAll("-", "") + "k3IPiVlpS5i"] } },
    status: { phase: "Active", conditions: healthy(), lastObservedAt: ago(2) },
    facts: {
      collectedAt: ago(3 * HOUR),
      osPlatform: "linux",
      osName: "Ubuntu 24.04.1 LTS",
      osVersion: "24.04",
      kernel: "6.8.0-49-generic",
      architecture: "x86_64",
      logicalCpus: more.cpus,
      memory: { totalBytes: more.memory * GIB, availableBytes: (more.memory - more.used) * GIB },
      rootFs: { totalBytes: more.disk * GIB, availableBytes: more.disk * GIB * (1 - more.full) },
      disks: [
        { mount: "/", totalBytes: more.disk * GIB, availableBytes: more.disk * GIB * (1 - more.full) },
        ...(labels.role === "db" ? [{ mount: "/var/lib/postgresql", totalBytes: 1024 * GIB, availableBytes: 1024 * GIB * 0.29 }] : []),
      ],
      interfaces: [{ name: "eth0", up: true, addresses: [`${address}/24`] }],
    },
  };
}

export function someHosts(): Host[] {
  const small = { cpus: 4, memory: 8, used: 3, disk: 80, full: 0.31 };
  const hosts = [
    host("web-01", 2, { role: "web" }, "10.0.4.11", small),
    host("web-02", 2, { role: "web" }, "10.0.4.12", { ...small, full: 0.44 }),
    host("web-03", 2, { role: "web" }, "10.0.4.13", { ...small, full: 0.29 }),
    host("db-primary", 2, { role: "db" }, "10.0.4.21", { cpus: 16, memory: 64, used: 41, disk: 500, full: 0.62 }),
    host("db-replica-1", 2, { role: "db" }, "10.0.4.22", { cpus: 16, memory: 64, used: 38, disk: 500, full: 0.61 }),
    host("cache-01", 2, { role: "cache" }, "10.0.4.31", { cpus: 4, memory: 16, used: 11, disk: 40, full: 0.18 }),
    host("worker-01", 2, { role: "worker" }, "10.0.4.41", { ...small, full: 0.52 }),
    host("worker-02", 2, { role: "worker" }, "10.0.4.42", { ...small, full: 0.5 }),
    host("stg-app-01", 3, { role: "app" }, "10.0.8.11", small),
    host("stg-db-01", 3, { role: "db" }, "10.0.8.21", small),
    host("build-01", 3, { role: "ci" }, "10.0.8.51", small),
    host("edge-lviv-01", 4, { site: "lviv" }, "10.20.1.11", small),
    host("edge-kharkiv-02", 4, { site: "kharkiv" }, "10.20.2.12", small),
  ];
  const named = (name: string) => hosts.find((h) => h.metadata.name === name)!;
  const build = named("build-01");
  build.metadata.createdAt = ago(14);
  build.spec.accessTarget!.trust = [];
  build.status.conditions = waitingForKey();
  build.status.observedHostKeys = [{ algorithm: "ssh-ed25519", fingerprint: buildKey }];
  build.facts = null;
  const down = named(brokenHost);
  down.status.conditions = [
    { type: "Ready", status: "False", reason: "ConnectionRefused", explanation: refused(brokenHost), lastTransitionTime: ago(26) },
    { type: "Reachable", status: "False", reason: "ConnectionRefused", lastTransitionTime: ago(26) },
    { type: "Configured", status: "True", reason: "ConfigurationPresent", lastTransitionTime: ago(40 * DAY) },
  ];
  return hosts;
}

// ---- What the programs print

/** The services of a host, by what the host is for. */
const services: Record<string, string> = { web: "nginx", app: "nginx", db: "postgresql", cache: "redis-server", worker: "worker", ci: "docker" };

/** The programs this server allows, and what they print on a host. */
export function output(argv: string[], host: Host): { exitCode: number; stdout: string; stderr: string } | undefined {
  const [program, ...args] = argv;
  const seed = parseInt(idOf(host.metadata.name).slice(0, 6), 16);
  const facts = host.facts ?? someHosts()[0].facts!;
  const gib = (bytes = 0) => Math.round(bytes / GIB);
  const done = (stdout: string) => ({ exitCode: 0, stdout, stderr: "" });
  if (program === "uptime" && !args.length) {
    const load = (n: number) => (((seed >> n) % 90) / 100 + 0.02).toFixed(2);
    return done(` ${new Date().toTimeString().slice(0, 8)} up ${20 + (seed % 70)} days,  ${1 + (seed % 9)}:${String(seed % 60).padStart(2, "0")},  0 users,  load average: ${load(1)}, ${load(3)}, ${load(5)}\n`);
  }
  if (program === "df" && args[0] === "-h") {
    const size = gib(facts.rootFs?.totalBytes);
    const free = gib(facts.rootFs?.availableBytes);
    return done(`Filesystem      Size  Used Avail Use% Mounted on\n/dev/vda1       ${String(size).padStart(3)}G  ${String(size - free).padStart(3)}G  ${String(free).padStart(3)}G  ${String(Math.round(((size - free) / size) * 100)).padStart(2)}% /\n/dev/vda15      105M  6.1M   99M   6% /boot/efi\n`);
  }
  if (program === "free" && args[0] === "-m") {
    const total = gib(facts.memory?.totalBytes) * 1024;
    const free = gib(facts.memory?.availableBytes) * 1024;
    return done(`               total        used        free      shared  buff/cache   available\nMem:        ${String(total).padStart(8)}    ${String(total - free).padStart(8)}    ${String(Math.round(free / 3)).padStart(8)}           2    ${String(Math.round((free * 2) / 3)).padStart(8)}    ${String(free).padStart(8)}\nSwap:              0           0           0\n`);
  }
  if (program === "uname" && args[0] === "-a") return done(`Linux ${host.metadata.name} ${facts.kernel} #49-Ubuntu SMP PREEMPT_DYNAMIC x86_64 GNU/Linux\n`);
  if (program === "systemctl" && args[0] === "restart" && args.length === 2) {
    const service = args[1].replace(/\.service$/, "");
    const there = ["ssh", "cron", services[host.metadata.labels?.role ?? ""]].includes(service);
    return there ? done("") : { exitCode: 5, stdout: "", stderr: `Failed to restart ${service}.service: Unit ${service}.service not found.\n` };
  }
  return undefined;
}

// ---- Runs

/** One run as the server keeps it, with what each host printed. */
export interface Run extends Operation {
  output: Record<string, { stdout: string; stderr: string }>;
}

/** What a host says about itself, in the words of its agent. */
export function factsText({ metadata, facts }: Host): string {
  const space = (c?: { totalBytes: number; availableBytes: number }) => c && { total_bytes: c.totalBytes, available_bytes: Math.round(c.availableBytes) };
  if (!facts) return "";
  return JSON.stringify({
    hostname: metadata.name,
    os: { platform: facts.osPlatform, name: facts.osName, version: facts.osVersion, kernel: facts.kernel },
    architecture: facts.architecture,
    logical_cpus: facts.logicalCpus,
    memory: space(facts.memory),
    disks: facts.disks?.map((d) => ({ mount: d.mount, ...space(d) })),
    interfaces: facts.interfaces,
  });
}

/** Without argv the run collects the details of its hosts. */
export function newRun(from: { id: string; by?: number; at: string; argv?: string[]; hosts: Host[]; reason?: string; template?: { id: string; name: string; revision: number }; retryOf?: string; scheduleId?: string }): Run {
  return {
    id: from.id,
    createdAt: from.at,
    createdBy: from.by ? { userId: from.by } : {},
    ...(from.scheduleId ? { scheduleId: from.scheduleId } : {}),
    spec: {
      task: from.argv ? { name: "exec.run", input: { argv: from.argv, detach: true }, timeoutSeconds: 60 } : { name: "system.facts", timeoutSeconds: 60 },
      concurrency: from.hosts.length,
      ...(from.reason ? { reason: from.reason } : {}),
      ...(from.template ? { template: from.template } : {}),
      ...(from.retryOf ? { retryOf: from.retryOf } : {}),
    },
    status: { state: "Queued", targets: from.hosts.map((h) => ({ spec: { hostId: h.metadata.id, displayName: h.metadata.name }, state: "Pending" })) },
    output: {},
  };
}

export const restartTemplate = { id: idOf("template restart-service"), name: "restart-service", revision: 2 };
const diskTemplate = { id: idOf("template disk-space"), name: "disk-space", revision: 1 };
const nightly = idOf("schedule nightly-uptime");
const JOB_FAILED = 'Job for nginx.service failed because the control process exited with error code.\nSee "systemctl status nginx.service" and "journalctl -xeu nginx.service" for details.\n';

export function someRuns(hosts: Host[]): Run[] {
  const named = (...names: string[]) => names.map((name) => hosts.find((h) => h.metadata.name === name)!);
  const production = hosts.filter((h) => h.metadata.environmentId === 2);
  const web = named("web-01", "web-02", "web-03");
  const finished = (run: Run, at: number, seconds: number, approvedBy?: number): Run => {
    run.startedAt = ago(at);
    run.finishedAt = ago(at - seconds / 60);
    if (approvedBy) run.status.approval = { expiresAt: ago(at - HOUR), decision: "approved", decidedByUserId: approvedBy, decidedAt: ago(at) };
    for (const target of run.status.targets) {
      const host = hosts.find((h) => h.metadata.id === target.spec.hostId)!;
      if (host.metadata.name === brokenHost) {
        target.state = "Failed";
        target.result = { errorClass: "connection_refused", explanation: { ran: "no", ...refused(host.metadata.name) } };
        continue;
      }
      const printed = output(run.spec!.task!.input!.argv!, host)!;
      target.state = "Succeeded";
      target.result = { exitCode: 0 };
      run.output[host.metadata.id] = printed;
    }
    const failed = run.status.targets.filter((t) => t.state === "Failed").length;
    run.status.state = failed === 0 ? "Succeeded" : failed === run.status.targets.length ? "Failed" : "PartiallySucceeded";
    return run;
  };

  const disks = finished(newRun({ id: idOf("run disks"), by: 2, at: ago(38), argv: ["df", "-h"], hosts: production, template: diskTemplate }), 38, 3);
  const broken = finished(newRun({ id: idOf("run nginx"), by: 2, at: ago(2 * HOUR + 4), argv: ["systemctl", "restart", "nginx"], hosts: web, reason: "New certificate" }), 2 * HOUR, 5, 1);
  const second = broken.status.targets[1];
  second.state = "Failed";
  second.result = { exitCode: 1 };
  broken.output[second.spec.hostId] = { stdout: "", stderr: JOB_FAILED };
  broken.status.state = "PartiallySucceeded";
  const again = finished(newRun({ id: idOf("run nginx again"), by: 2, at: ago(HOUR + 48), argv: ["systemctl", "restart", "nginx"], hosts: named("web-02"), retryOf: broken.id }), HOUR + 46, 4, 1);
  const night = finished(newRun({ id: idOf("run nightly"), at: ago(9 * HOUR), argv: ["uptime"], hosts: production, scheduleId: nightly }), 9 * HOUR, 2);
  const memory = finished(newRun({ id: idOf("run memory"), by: 1, at: ago(DAY + 3 * HOUR), argv: ["free", "-m"], hosts: named("db-primary", "db-replica-1") }), DAY + 3 * HOUR, 2);
  const rejected = newRun({ id: idOf("run postgres"), by: 2, at: ago(DAY + 5 * HOUR), argv: ["systemctl", "restart", "postgresql"], hosts: named("db-primary"), reason: "Try the new settings" });
  rejected.finishedAt = ago(DAY + 5 * HOUR - 6);
  rejected.status.state = "Cancelled";
  rejected.status.targets[0].state = "Cancelled";
  rejected.status.approval = { expiresAt: ago(DAY + 4 * HOUR), decision: "rejected", decidedByUserId: 1, decidedAt: rejected.finishedAt };
  // It ran after SSH had stopped on one of them.
  const everywhere = finished(newRun({ id: idOf("run everywhere"), by: 1, at: ago(12), argv: ["df", "-h"], hosts: hosts.filter((h) => h.metadata.name !== "build-01"), reason: "Is a disk full anywhere?" }), 12, 11);
  return [everywhere, disks, again, broken, night, memory, rejected];
}

// ---- Automation

export const templates: RunTemplate[] = [
  { id: restartTemplate.id, name: "restart-service", description: "Restart one service on the chosen hosts", latestRevision: 2 },
  { id: diskTemplate.id, name: "disk-space", description: "How full the disks are", latestRevision: 1 },
];
export const templateRevisions: Record<string, RunTemplateRevision[]> = {
  [restartTemplate.id]: [1, 2].map((number) => ({
    number,
    spec: {
      program: "systemctl",
      args: [{ value: "restart" }, { param: { name: "service", label: "Service", type: "unit" as const, default: "nginx", ...(number === 2 ? { allowed: ["nginx", "postgresql", "redis-server"] } : {}) } }],
      timeoutSeconds: 60,
    },
  })),
  [diskTemplate.id]: [{ number: 1, spec: { program: "df", args: [{ value: "-h" }], targets: { selector: "environment=production" }, timeoutSeconds: 30 } }],
};

const nextAt = (hour: number) => {
  const at = new Date(start);
  at.setUTCHours(hour, 0, 0, 0);
  if (at.getTime() < start) at.setUTCDate(at.getUTCDate() + 1);
  return at.toISOString();
};
export const schedules: Schedule[] = [
  {
    id: nightly,
    name: "nightly-uptime",
    enabled: true,
    spec: { description: "Every host answers once a night", timetable: { cron: "0 1 * * *", timeZone: "UTC" }, task: { name: "exec.run" } },
    runsAs: { userId: 1 },
    status: { nextFireAt: nextAt(1), lastFiring: { scheduledFor: ago(9 * HOUR), outcome: "started", operationId: idOf("run nightly") }, lastRun: { operationId: idOf("run nightly"), state: "Succeeded" } },
    updatedAt: ago(20 * DAY),
  },
  {
    id: idOf("schedule disk-check"),
    name: "disk-check",
    enabled: true,
    spec: { description: "Morning look at the disks", timetable: { cron: "0 6 * * *", timeZone: "UTC" }, task: { name: "exec.run" } },
    runsAs: { userId: 2 },
    status: { nextFireAt: nextAt(6) },
    updatedAt: ago(6 * DAY),
  },
];

export const groups: HostGroup[] = [
  { id: idOf("group web"), name: "web", description: "Everything that answers the public", selector: "role=web", includes: [], updatedAt: ago(30 * DAY) },
  { id: idOf("group databases"), name: "databases", selector: "role=db", includes: [], updatedAt: ago(30 * DAY) },
];

export const workflow: Workflow = { id: idOf("workflow restart"), name: "restart-web-safely", latestVersion: 1, createdAt: ago(18 * DAY) };
export const workflowVersion: WorkflowVersion = {
  document: {
    stages: [
      { steps: [{ id: "before", kind: "run", argv: ["uptime"], timeoutSeconds: 30 }] },
      { steps: [{ id: "confirm", kind: "approval" }] },
      { steps: [{ id: "restart", kind: "run", argv: ["systemctl", "restart", "nginx"], timeoutSeconds: 60 }] },
      { steps: [{ id: "after", kind: "run", argv: ["uptime"], timeoutSeconds: 30 }] },
    ],
  },
};
export const workflowRuns: WorkflowRunSummary[] = [
  { id: idOf("workflow run 2"), workflowVersion: 1, state: "completed", hosts: 3, totalFailures: 0, createdByUserId: 2, createdAt: ago(4 * DAY) },
  { id: idOf("workflow run 1"), workflowVersion: 1, state: "completed", hosts: 3, totalFailures: 0, createdByUserId: 1, createdAt: ago(11 * DAY) },
];

// ---- Configuration

const nginx = idOf("configuration nginx-web");
const base = idOf("configuration base");
export const configurations: Configuration[] = [
  { id: base, name: "base", latestRevision: 1, createdAt: ago(39 * DAY) },
  { id: nginx, name: "nginx-web", latestRevision: 2, createdAt: ago(35 * DAY) },
];
const site = (server: string): ConfigTaskItem[] => [
  { id: "nginx-package", type: "package", spec: { name: "nginx", state: "present" } },
  { id: "site", type: "file", spec: { path: "/etc/nginx/conf.d/web.conf", mode: "0644", content: server } },
  { id: "nginx", type: "service", spec: { name: "nginx.service", state: "running", enabled: true } },
];
export const revisions: Record<string, ConfigurationRevision[]> = {
  [nginx]: [
    { number: 2, sha256: idOf("sha 2").replaceAll("-", "").repeat(2), createdAt: ago(5 * HOUR), createdBy: 2, document: { items: site("server {\n  listen 80;\n  listen 443 ssl;\n}\n") } },
    { number: 1, sha256: idOf("sha 1").replaceAll("-", "").repeat(2), createdAt: ago(35 * DAY), createdBy: 1, document: { items: site("server {\n  listen 80;\n}\n") } },
  ],
  [base]: [
    {
      number: 1,
      sha256: idOf("sha 3").replaceAll("-", "").repeat(2),
      createdAt: ago(39 * DAY),
      createdBy: 1,
      document: {
        items: [
          { id: "motd", type: "file", spec: { path: "/etc/motd", mode: "0644", content: "Managed by Machinarchy. Ask in #ops before changing this host by hand.\n" } },
          { id: "no-telnetd", type: "package", spec: { name: "telnetd", state: "absent" } },
        ],
      },
    },
  ],
};

const webNginx = idOf("assignment web-nginx");
const baseEverywhere = idOf("assignment base-everywhere");
export const assignments: ConfigAssignment[] = [
  { id: webNginx, name: "web-nginx", configurationId: nginx, revision: 2, mode: "detect", targets: { selector: "environment=production,role=web" }, maxTargets: 10, resourceVersion: 3, updatedBy: 2 },
  { id: baseEverywhere, name: "base-everywhere", configurationId: base, revision: 1, mode: "detect", targets: { selector: "environment=production" }, maxTargets: 50, resourceVersion: 1, updatedBy: 1 },
];

const planId = idOf("plan web 2");
const oldPlan = idOf("plan web 1");
const web = ["web-01", "web-02", "web-03"];
export const plans: ConfigPlan[] = [
  {
    id: planId,
    assignmentId: webNginx,
    state: "complete",
    configurationId: nginx,
    revision: 2,
    hash: "sha256:" + idOf("hash 2").replaceAll("-", "").repeat(2),
    createdAt: ago(52),
    createdBy: { userId: 2 },
    hosts: web.map((name) => ({
      hostId: idOf(`host ${name}`),
      name,
      state: "observed",
      items: [
        { id: "nginx-package", type: "package", status: "compliant" },
        { id: "site", type: "file", status: "drifted", changes: name === "web-02" ? [{ property: "content" }, { property: "mode", from: "0600", to: "0644" }] : [{ property: "content" }] },
        name === "web-02" ? { id: "nginx", type: "service", status: "drifted", changes: [{ property: "state", from: "stopped", to: "running" }] } : { id: "nginx", type: "service", status: "compliant" },
      ],
    })),
  },
  {
    id: oldPlan,
    assignmentId: webNginx,
    state: "complete",
    configurationId: nginx,
    revision: 1,
    hash: "sha256:" + idOf("hash 1").replaceAll("-", "").repeat(2),
    createdAt: ago(34 * DAY),
    createdBy: { userId: 2 },
    hosts: web.map((name) => ({
      hostId: idOf(`host ${name}`),
      name,
      state: "observed",
      items: [
        { id: "nginx-package", type: "package", status: "drifted", changes: [{ property: "state", from: "absent", to: "present" }] },
        { id: "site", type: "file", status: "drifted", changes: [{ property: "content" }] },
        { id: "nginx", type: "service", status: "drifted", changes: [{ property: "state", from: "stopped", to: "running" }] },
      ],
    })),
  },
];
const rolloutId = idOf("rollout web 1");
export const applies: Record<string, ConfigApply> = {
  [oldPlan]: {
    planId: oldPlan,
    rolloutId,
    state: "succeeded",
    createdAt: ago(34 * DAY - 9),
    createdBy: { userId: 2 },
    hosts: web.map((name) => ({ hostId: idOf(`host ${name}`), name, operationId: idOf(`apply ${name}`), state: "succeeded", items: ["nginx-package", "site", "nginx"].map((id) => ({ id, type: id === "site" ? "file" : id === "nginx" ? "service" : "package", status: "changed" })) })),
  },
};
export const rollouts: Rollout[] = [
  {
    id: rolloutId,
    assignmentId: webNginx,
    planId: oldPlan,
    state: "completed",
    batchSize: 2,
    failureThreshold: 1,
    canarySize: 1,
    actor: { userId: 2 },
    releasedBatch: 2,
    totalFailures: 0,
    createdAt: ago(34 * DAY - 9),
    batches: [
      { number: 1, state: "finished", hosts: 1, succeeded: 1, failed: 0 },
      { number: 2, state: "finished", hosts: 2, succeeded: 2, failed: 0 },
    ],
    hosts: web.map((name, at) => ({ hostId: idOf(`host ${name}`), name, batch: at ? 2 : 1, state: "succeeded" })),
  },
];

const history = (from: number) => [1, 2, 3, 4].map((n) => ({ id: idOf(`check ${from} ${n}`), startedAt: ago(n * 15 + from), outcome: n > 3 ? "compliant" : "drift" }));
export const drifts: Record<string, ConfigDrift> = {
  [webNginx]: {
    assignmentId: webNginx,
    name: "web-nginx",
    state: "drift",
    checkedAt: ago(7),
    hosts: web.map((name) => ({ hostId: idOf(`host ${name}`), name, state: "drift", driftedItems: name === "web-02" ? ["site", "nginx"] : ["site"] })),
    history: history(0),
    suspended: [],
    pauses: [],
    local: [],
  },
  [baseEverywhere]: {
    assignmentId: baseEverywhere,
    name: "base-everywhere",
    state: "compliant",
    checkedAt: ago(4),
    hosts: ["web-01", "web-02", "web-03", "db-primary", "db-replica-1", "cache-01", "worker-01", "worker-02"].map((name) => ({ hostId: idOf(`host ${name}`), name, state: "compliant", driftedItems: [] })),
    history: [1, 2, 3].map((n) => ({ id: idOf(`check base ${n}`), startedAt: ago(n * 15), outcome: "compliant" })),
    suspended: [],
    pauses: [],
    local: [],
  },
};

const policy = idOf("policy safe-limits");
export const policies = [{ id: policy, name: "safe-limits", latestRevision: 1, createdAt: ago(28 * DAY) }];
export const policyRevision = {
  policyId: policy,
  number: 1,
  mode: "report",
  sha256: idOf("sha 4").replaceAll("-", "").repeat(2),
  createdAt: ago(28 * DAY),
  document: {
    rules: [
      { id: "no-ssh-files", check: "forbidden_path", paths: ["/etc/ssh"] },
      { id: "small-blast-radius", check: "max_targets", limit: 20 },
    ],
  },
};

export const compliancePack = {
  name: "debian-base",
  title: "No telnet server and audit logging on, for Debian and Ubuntu",
  checks: [
    { id: "no-telnet-server", title: "The telnetd package is not installed", doesNotProve: "that no other telnet server is installed or running" },
    { id: "audit-logging", title: "auditd is installed, running and enabled", doesNotProve: "which events are audited" },
  ],
};
export function complianceReport(hosts: Host[]): ComplianceReport {
  const inside = (h: Host) => h.metadata.environmentId === 2;
  return {
    pack: compliancePack.name,
    generatedAt: new Date().toISOString(),
    incomplete: false,
    environments: environments.map((e) => {
      const count = hosts.filter((h) => h.metadata.environmentId === e.id).length;
      return { environmentId: e.id, name: e.name, hosts: count, checks: compliancePack.checks.map((c, at) => ({ checkId: c.id, pass: e.id === 2 && at === 0 ? count : 0, fail: 0, unknown: e.id === 2 && at === 0 ? 0 : count })) };
    }),
    hosts: hosts.map((h) => ({
      hostId: h.metadata.id,
      name: h.metadata.name,
      environment: environments.find((e) => e.id === h.metadata.environmentId)?.name,
      checks: compliancePack.checks.map((c, at) => {
        const pass = inside(h) && at === 0;
        return { checkId: c.id, title: c.title, doesNotProve: c.doesNotProve, result: pass ? "pass" : "unknown", ...(pass ? {} : { reason: "not_assigned" }), items: pass ? [{ itemId: "no-telnetd", status: "compliant", assignmentName: "base-everywhere", revision: 1, observedAt: ago(4) }] : null };
      }),
    })),
  };
}
