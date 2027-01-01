import type { Condition, Explanation, Host } from "./api";

export type LampState = "ok" | "attention" | "danger" | "working" | "idle" | "done";

export interface HostState {
  lamp: LampState;
  label: string;
  /** A person can act on it now: every "Needs you" count uses this. */
  needsYou: boolean;
}

// The reasons of internal/hostaccess/access_checker.go for a host that was not
// reached.
const unreachable = new Set(["ConnectionFailed", "ConnectionRefused", "ConnectionTimedOut", "HostNameNotResolved", "TargetNotAllowed", "AgentDisconnected", "AgentClockWrong"]);

// hostState follows the CLI's reading of the Ready condition
// (internal/cli/commands/shared/hostsgroup.go), so both name a host alike.
export function hostState(host: Host): HostState {
  const ready = host.status.conditions?.find((c) => c.type === "Ready");
  if (!ready) return { lamp: "working", label: "Checking", needsYou: false };
  if (ready.status === "True") return { lamp: "ok", label: "Healthy", needsYou: false };
  switch (ready.reason) {
    case "HostKeyPendingApproval":
      return { lamp: "attention", label: "Waiting for key check", needsYou: true };
    case "HostKeyChanged":
      return { lamp: "danger", label: "Host key changed", needsYou: true };
  }
  if (host.status.phase === "Pending" || ready.reason === "NotObserved" || ready.reason === "ProbePending") {
    return { lamp: "working", label: "Checking", needsYou: false };
  }
  if (unreachable.has(ready.reason)) {
    return { lamp: "danger", label: "Can't connect", needsYou: true };
  }
  return { lamp: "attention", label: "Needs attention", needsYou: true };
}

// A reason in a few words, for a row of the bell. The full text is the
// server's (Explanation).
const shortReasons: Record<string, string> = {
  HostKeyChanged: "Shows a different SSH key",
  HostKeyNotTrusted: "SSH key is not trusted",
  HostKeyRejected: "SSH key was not accepted",
  ConnectionRefused: "Refused the connection",
  ConnectionTimedOut: "Did not answer in time",
  ConnectionFailed: "Connection broke before sign-in",
  HostNameNotResolved: "Name not found in DNS",
  TargetNotAllowed: "Address not allowed here",
  AuthenticationFailed: "Refused the sign-in",
  AccessProfileRequired: "No way to sign in yet",
  AccessProfileDisabled: "Access profile is off",
  AgentGatewayDisabled: "Agents are off on this server",
  AgentNotEnrolled: "Agent has not reported yet",
  AgentDisconnected: "Agent stopped reporting",
  AgentClockWrong: "Its clock is wrong",
  AgentOnTwoMachines: "Two machines say they are this host",
  AgentBindingUnavailable: "Its agent could not be looked up",
  AccessProfileUnavailable: "Access profile is missing",
  AccessUnavailable: "The server could not check it",
  ConnectorAtCapacity: "Waiting for a free connection",
  ConnectorUnavailable: "This server cannot check hosts",
  HostKeyTrusting: "Saving its first SSH key",
  ProbeOverdue: "No check result in time",
};

export const shortReason = (reason: string): string | undefined => shortReasons[reason];

/** Why, in words, with one next step; the server's own text when there are none. */
// A refusal by the network rules carries its own words: they name the setting.
export function explain(c: { reason: string; message?: string; explanation?: Explanation }): string {
  if (c.reason === "TargetNotAllowed" && c.message) return c.message;
  if (c.explanation) return `${c.explanation.summary} ${c.explanation.next}`;
  // Its message holds the whole fingerprint (see conditionText).
  if (c.reason === "HostKeyPendingApproval") return "Compare its key once before Machinarchy signs in.";
  return c.message || c.reason;
}

/** The condition that says why this host needs you; nothing for a healthy one or one still being checked. */
export function hostProblem(host: Host): Condition | undefined {
  const ready = host.status.conditions?.find((c) => c.type === "Ready");
  return ready && hostState(host).needsYou ? ready : undefined;
}

/** Why this host is not ready, on one line. */
export function hostHelp(host: Host): string | undefined {
  const problem = hostProblem(host);
  return problem && explain(problem);
}

// conditionText keeps the server's detail, but not for a key that waits for a
// check: that text carries the whole fingerprint, and its end must be read on
// the machine, not here.
export const conditionText = (c: { reason: string; message?: string }): string =>
  c.message && c.reason !== "HostKeyPendingApproval" ? `${c.reason}: ${c.message}` : c.reason;

/** "in 55 min", for a time still to come; nothing once it has passed. */
export function until(at: string, now = Date.now()): string {
  const minutes = Math.round((Date.parse(at) - now) / 60_000);
  if (!(minutes >= 0)) return "";
  if (minutes < 1) return "in less than a minute";
  if (minutes < 60) return `in ${minutes} min`;
  const hours = Math.round(minutes / 60);
  return hours < 48 ? `in ${hours} h` : `in ${Math.round(hours / 24)} days`;
}

/** The host waits for a person to compare its first key. */
export const keyPending = (host: Host) =>
  host.status.conditions?.some((c) => c.type === "Ready" && c.status !== "True" && c.reason === "HostKeyPendingApproval") ?? false;

function hostRank(host: Host): number {
  const s = hostState(host);
  return !s.needsYou ? 2 : s.lamp === "danger" ? 1 : 0;
}

// Needs you first (a check before a problem), then by name.
export function compareHosts(a: Host, b: Host): number {
  return hostRank(a) - hostRank(b) || a.metadata.name.localeCompare(b.metadata.name);
}

/** The states as a column is sorted: needs you first, and equal ones together. */
export const hostStateOrder = (host: Host): string => `${hostRank(host)} ${hostState(host).label}`;

export function labelText(host: Host): string {
  return Object.entries(host.metadata.labels ?? {})
    .map(([key, value]) => `${key}=${value}`)
    .join(" · ");
}

// via tells how Machinarchy reaches a host. The API has no field for it: an
// SSH host has an address, an agent host has none (`hosts add --agent`).
export function via(host: Host): "Agent" | "SSH" {
  return host.spec.accessTarget?.endpoint ? "SSH" : "Agent";
}

export function ago(iso: string | undefined, now = Date.now()): string {
  if (!iso) return "never";
  const seconds = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (seconds < 60) return "just now";
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} h ago`;
  return `${Math.floor(seconds / 86400)} d ago`;
}

/** "12 s", "4 min 5 s", "2 h 10 min". */
export function duration(ms: number): string {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 1) return "<1 s";
  if (seconds < 60) return `${seconds} s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ${seconds % 60} s`;
  return `${Math.floor(seconds / 3600)} h ${Math.floor(seconds / 60) % 60} min`;
}
