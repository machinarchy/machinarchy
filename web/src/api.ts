// The API client: the browser's session cookie authenticates every call, and
// no credential is kept in the page.

export interface Condition {
  type: string;
  status: "True" | "False" | "Unknown";
  reason: string;
  message?: string;
  lastTransitionTime?: string;
}

export interface Capacity {
  totalBytes: number;
  availableBytes: number;
}

export interface HostFacts {
  collectedAt: string;
  osPlatform: string;
  osName?: string;
  osVersion?: string;
  kernel?: string;
  architecture: string;
  logicalCpus: number;
  memory?: Capacity;
  rootFs?: Capacity;
}

export interface ObservedHostKey {
  algorithm: string;
  fingerprint: string;
}

export interface Host {
  metadata: {
    id: string;
    name: string;
    environmentId?: number;
    /** Changes with the spec, not with status. */
    generation: number;
    labels?: Record<string, string>;
    createdAt: string;
    updatedAt: string;
  };
  spec: { accessProfileId?: string; accessTarget?: { endpoint?: string; trust?: string[] } };
  status: {
    phase: string;
    conditions?: Condition[];
    lastObservedAt?: string;
    observedHostKeys?: ObservedHostKey[];
  };
  facts?: HostFacts | null;
}

export interface Environment {
  id: number;
  name: string;
  protected: boolean;
}

export interface Me {
  id: number;
  username: string;
  email?: string;
  role?: string;
}

export interface AccessProfile {
  id: string;
  name: string;
  description?: string;
}

export interface HostCheck {
  hostId: string;
  ready: boolean;
  reachable: boolean;
  reason: string;
  message?: string;
}

export interface NewHost {
  name: string;
  environmentId?: number;
  labels?: Record<string, string>;
  spec: { accessProfileId: string; accessTarget: { endpoint: string } };
}

export interface TargetResult {
  exitCode?: number;
  errorClass?: string;
}

export interface RunTemplate {
  id: string;
  name: string;
  description?: string;
  latestRevision: number;
}

export interface TargetRule {
  selector?: string;
  include?: string[];
  exclude?: string[];
  all?: boolean;
  groups?: string[];
}

export interface RunTemplateParam {
  name: string;
  label?: string;
  type: "unit" | "word" | "int" | "path" | "any";
  default?: string;
}

export interface RunTemplateRevision {
  number: number;
  spec: {
    program: string;
    args?: { value?: string; param?: RunTemplateParam }[];
    targets?: TargetRule;
    timeoutSeconds: number;
    retry?: { maxAttempts: number };
  };
}

export interface OperationSummary {
  id: string;
  task: string;
  state: string;
  createdAt: string;
  /** How many of the run's hosts are in each state. */
  targets: Record<string, number>;
}

export interface Operation {
  id: string;
  createdAt?: string;
  spec?: {
    template?: { id: string; name: string; revision: number };
    /** The input is left out for a reader. */
    task?: { name: string; input?: { argv?: string[]; detach?: boolean }; timeoutSeconds: number };
    concurrency?: number;
    /** The run this one retries. */
    retryOf?: string;
  };
  status: {
    state: string;
    targets: {
      spec: { hostId: string; displayName: string };
      state: string;
      result?: TargetResult;
      outputExpired?: boolean;
    }[];
  };
}

export interface TargetOutput {
  hostId: string;
  stream: "stdout" | "stderr";
  text: string;
  truncated: boolean;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
  ) {
    super(message);
  }
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body) headers.set("Content-Type", "application/json");
  const response = await fetch(path, { ...init, headers, credentials: "same-origin" });
  const text = await response.text();
  let body: unknown;
  try {
    body = text ? JSON.parse(text) : undefined;
  } catch {
    body = undefined;
  }
  if (!response.ok) {
    const problem = (body ?? {}) as { detail?: string; title?: string; message?: string; error?: string; code?: string };
    throw new ApiError(
      response.status,
      problem.detail ?? problem.message ?? problem.error ?? problem.title ?? `Request failed (${response.status})`,
      problem.code,
    );
  }
  return body as T;
}

// PAGE_LIMIT bounds how many pages a list reads (100 items each).
const PAGE_LIMIT = 20;

async function list<T>(path: string, query: Record<string, string> = {}): Promise<T[]> {
  const items: T[] = [];
  const params = new URLSearchParams({ limit: "100", ...query });
  for (let page = 0; page < PAGE_LIMIT; page++) {
    const result = await request<{ items: T[] | null; nextCursor?: string }>(`${path}?${params}`);
    items.push(...(result.items ?? []));
    if (!result.nextCursor) break;
    params.set("cursor", result.nextCursor);
  }
  return items;
}

export const api = {
  me: () => request<Me>("/api/v1/me"),
  version: () => request<{ version: string }>("/api/v1/version"),
  // Not under /api: a 503 here is an answer (a dependency is down), not a failure to reach the server.
  ready: () => fetch("/healthz/ready").then((response) => response.ok),
  login: (login: string, password: string) =>
    request("/api/auth/login", {
      method: "POST",
      body: JSON.stringify(login.includes("@") ? { email: login, password } : { username: login, password }),
    }),
  logout: () => request("/api/auth/logout", { method: "POST" }),
  environments: () => request<Environment[] | { items: Environment[] }>("/api/v1/environments"),
  hosts: (environmentId?: number) =>
    list<Host>("/api/v1/managed/hosts", environmentId ? { environment: String(environmentId) } : {}),
  host: (id: string) => request<Host>(`/api/v1/managed/hosts/${encodeURIComponent(id)}`),
  accessProfiles: () => list<AccessProfile>("/api/v1/managed/access-profiles"),
  createHost: (body: NewHost) => request<Host>("/api/v1/managed/hosts", { method: "POST", body: JSON.stringify(body) }),
  checkHost: (id: string) => request<HostCheck>(`/api/v1/managed/hosts/${encodeURIComponent(id)}/check`, { method: "POST" }),
  // There is no `replace` here: a changed key is only replaced with the CLI.
  trustHost: (id: string, body: { generation: number; fingerprints: string[]; confirmEnvironment?: string[] }) =>
    request<Host>(`/api/v1/managed/hosts/${encodeURIComponent(id)}/trust`, { method: "POST", body: JSON.stringify(body) }),
  runTemplates: () => list<RunTemplate>("/api/v1/managed/run-templates"),
  runTemplateRevision: (id: string, number: number) =>
    request<RunTemplateRevision>(`/api/v1/managed/run-templates/${encodeURIComponent(id)}/revisions/${number}`),
  previewTargets: (targets: TargetRule) =>
    request<{ hosts: Host[] | null; unknownIncludes?: string[] | null; targetsHash: string }>("/api/v1/managed/operations/preview", {
      method: "POST",
      body: JSON.stringify({ targets }),
    }),
  // One page at a time, newest first: a workspace keeps many runs.
  runs: (cursor: string) =>
    request<{ items: OperationSummary[] | null; nextCursor?: string }>(
      `/api/v1/managed/operations?${new URLSearchParams(cursor ? { limit: "50", cursor } : { limit: "50" })}`,
    ),
  run: (id: string) => request<Operation>(`/api/v1/managed/operations/${encodeURIComponent(id)}`),
  retries: (id: string) => list<OperationSummary>("/api/v1/managed/operations", { retryOf: id }),
  submitRun: (body: unknown) =>
    request<Operation>("/api/v1/managed/operations", { method: "POST", body: JSON.stringify(body) }),
  cancelRun: (id: string) =>
    request<Operation>(`/api/v1/managed/operations/${encodeURIComponent(id)}/cancel`, { method: "POST" }),
};
