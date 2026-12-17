import type { Host } from "./api";

export type LampState = "ok" | "attention" | "danger" | "working" | "idle" | "done";

export interface HostState {
  lamp: LampState;
  label: string;
  /** A person has to act before Machinarchy can go on. */
  needsYou: boolean;
}

// The reasons of internal/hostaccess/access_checker.go for a host that was not
// reached.
const unreachable = new Set(["ConnectionFailed", "ConnectionRefused", "ConnectionTimedOut", "TargetNotAllowed"]);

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
    return { lamp: "danger", label: "Can't connect", needsYou: false };
  }
  return { lamp: "attention", label: "Needs attention", needsYou: true };
}

/** The host waits for a person to compare its first key. */
export const keyPending = (host: Host) =>
  host.status.conditions?.some((c) => c.type === "Ready" && c.status !== "True" && c.reason === "HostKeyPendingApproval") ?? false;

// Needs you first, then problems, then by name.
export function compareHosts(a: Host, b: Host): number {
  const rank = (h: Host) => {
    const s = hostState(h);
    return s.needsYou ? 0 : s.lamp === "danger" ? 1 : 2;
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
