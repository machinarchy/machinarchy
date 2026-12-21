import type { LampState } from "../status";

const MAX_VALUE = 80;

// What an item should be, in one line. A document holds secret references,
// never values; long text (file content) is cut. React escapes what is shown.
export function shouldBe(spec: unknown): string {
  if (spec === null || typeof spec !== "object") return "";
  return Object.entries(spec as Record<string, unknown>)
    .map(([key, value]) => {
      const text = typeof value === "string" ? value : JSON.stringify(value);
      return `${key}: ${text.length > MAX_VALUE ? `${text.slice(0, MAX_VALUE)}…` : text}`;
    })
    .join(", ");
}

// How a drift class reads. Unknown classes read as they are named.
export function driftLook(state: string): { lamp: LampState; label: string } {
  switch (state) {
    case "compliant":
      return { lamp: "ok", label: "Matches" };
    case "drift":
      return { lamp: "attention", label: "Differs" };
    case "error":
      return { lamp: "danger", label: "Could not check" };
    case "checking":
      return { lamp: "working", label: "Checking" };
    case "acknowledged":
      return { lamp: "idle", label: "Changed since the check" };
    case "unknown":
      return { lamp: "idle", label: "Not checked yet" };
  }
  return { lamp: "idle", label: state };
}

// A name goes into a command the person copies: quote anything a shell would split.
export const quote = (value: string) => (/^[\w./:@%+=-]+$/.test(value) ? value : `'${value.replaceAll("'", "'\\''")}'`);

export const shortCommit = (commit: string) => commit.slice(0, 7);

// How a rollout state reads. Unknown states read as they are named.
export function rolloutLook(state: string | undefined, released?: number): { lamp: LampState; label: string } {
  switch (state) {
    case "pending_approval":
      return { lamp: "attention", label: "Needs approval" };
    case "running":
      return { lamp: "working", label: released ? `Running · batch ${released}` : "Running" };
    case "paused":
      return { lamp: "attention", label: "Paused" };
    case "completed":
      return { lamp: "ok", label: "Done" };
    case "aborted":
      return { lamp: "idle", label: "Aborted" };
  }
  return { lamp: "idle", label: state ?? "Unknown" };
}

// Who asked: the server names a user by number only.
export const whoIs = (actor?: { userId?: number; apiTokenId?: number }) =>
  actor?.userId ? `user ${actor.userId}` : actor?.apiTokenId ? `token ${actor.apiTokenId}` : "unknown";
