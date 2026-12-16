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

export interface Host {
  metadata: {
    id: string;
    name: string;
    environmentId?: number;
    labels?: Record<string, string>;
    createdAt: string;
    updatedAt: string;
  };
  spec: { accessProfileId?: string; accessTarget?: { endpoint?: string } };
  status: {
    phase: string;
    conditions?: Condition[];
    lastObservedAt?: string;
    observedHostKeys?: unknown[];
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

export interface TargetResult {
  exitCode?: number;
  errorClass?: string;
}

export interface Operation {
  id: string;
  status: {
    state: string;
    targets: {
      spec: { hostId: string; displayName: string };
      state: string;
      result?: TargetResult;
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

// HOST_PAGE_LIMIT bounds how many pages the list reads (100 hosts each).
const HOST_PAGE_LIMIT = 20;

export const api = {
  me: () => request<Me>("/api/v1/me"),
  login: (login: string, password: string) =>
    request("/api/auth/login", {
      method: "POST",
      body: JSON.stringify(login.includes("@") ? { email: login, password } : { username: login, password }),
    }),
  logout: () => request("/api/auth/logout", { method: "POST" }),
  environments: () => request<Environment[] | { items: Environment[] }>("/api/v1/environments"),
  async hosts(environmentId?: number): Promise<Host[]> {
    const hosts: Host[] = [];
    let cursor = "";
    for (let page = 0; page < HOST_PAGE_LIMIT; page++) {
      const query = new URLSearchParams({ limit: "100" });
      if (environmentId) query.set("environment", String(environmentId));
      if (cursor) query.set("cursor", cursor);
      const result = await request<{ items: Host[] | null; nextCursor?: string }>(`/api/v1/managed/hosts?${query}`);
      hosts.push(...(result.items ?? []));
      cursor = result.nextCursor ?? "";
      if (!cursor) break;
    }
    return hosts;
  },
  host: (id: string) => request<Host>(`/api/v1/managed/hosts/${encodeURIComponent(id)}`),
  submitRun: (body: unknown) =>
    request<Operation>("/api/v1/managed/operations", { method: "POST", body: JSON.stringify(body) }),
  cancelRun: (id: string) =>
    request<Operation>(`/api/v1/managed/operations/${encodeURIComponent(id)}/cancel`, { method: "POST" }),
};
