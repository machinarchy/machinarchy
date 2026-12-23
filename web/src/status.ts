import type { Host } from "./api";

export type LampState = "ok" | "attention" | "danger" | "working" | "idle" | "done";

export interface HostState {
  lamp: LampState;
  label: string;
  /** A person can act on it now: every "Needs you" count uses this. */
  needsYou: boolean;
}

// The reasons of internal/hostaccess/access_checker.go for a host that was not
// reached.
const unreachable = new Set(["ConnectionFailed", "ConnectionRefused", "ConnectionTimedOut", "HostNameNotResolved", "TargetNotAllowed"]);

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

// What a reason of internal/hostaccess means and the one next step. The server
// is to send these texts itself (plan 107.1); then this list goes.
const reasons: Record<string, string> = {
  HostKeyPendingApproval: "It answered for the first time. Compare its key once before Machinarchy signs in.",
  HostKeyChanged: "It shows a different key than the one you trusted. Nothing runs on it. Ask whoever runs the machine why.",
  HostKeyNotTrusted: "Its key is not trusted, so Machinarchy did not sign in.",
  HostKeyRejected: "Its key was not accepted, so Machinarchy did not sign in.",
  ConnectionRefused: "The connection was refused. Check that SSH is running there and that the port is right.",
  ConnectionTimedOut: "It did not answer in time. Check the address and the firewall.",
  ConnectionFailed: "The connection broke before sign-in. Check the address and the firewall.",
  HostNameNotResolved: "No machine has this name in DNS. Check the address for a typing mistake.",
  TargetNotAllowed: "This server's rules do not allow SSH to that address or port. Whoever runs the server can allow it.",
  AuthenticationFailed: "The machine refused the sign-in. Check the user name, and that the public key is installed for that user.",
  AccessProfileRequired: "It has no way to sign in yet. Give it an access profile.",
  AccessProfileDisabled: "Its access profile is turned off.",
  AgentGatewayDisabled: "It uses an agent, and this server does not accept agents yet.",
  AgentNotEnrolled: "Its agent has not reported in yet. Run the install command on the machine.",
  AgentDisconnected: "Its agent stopped reporting. Check that the machine is on and the agent is running.",
};

// The same in a few words, for a row of the bell.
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
export const explain = (reason: string, message?: string): string =>
  (reason === "TargetNotAllowed" && message) || (reasons[reason] ?? (message || reason));

/** Why this host is not ready; nothing for a healthy one or one still being checked. */
export function hostHelp(host: Host): string | undefined {
  const ready = host.status.conditions?.find((c) => c.type === "Ready");
  return ready && hostState(host).needsYou ? explain(ready.reason, ready.message) : undefined;
}

// conditionText keeps the server's detail, but not for a key that waits for a
// check: that text carries the whole fingerprint, and its end must be read on
// the machine, not here.
export const conditionText = (c: { reason: string; message?: string }): string =>
  c.message && c.reason !== "HostKeyPendingApproval" ? `${c.reason}: ${c.message}` : c.reason;

/** The host waits for a person to compare its first key. */
export const keyPending = (host: Host) =>
  host.status.conditions?.some((c) => c.type === "Ready" && c.status !== "True" && c.reason === "HostKeyPendingApproval") ?? false;

// Needs you first (a check before a problem), then by name.
export function compareHosts(a: Host, b: Host): number {
  const rank = (h: Host) => {
    const s = hostState(h);
    return !s.needsYou ? 2 : s.lamp === "danger" ? 1 : 0;
  };
  return rank(a) - rank(b) || a.metadata.name.localeCompare(b.metadata.name);
}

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
