import type { ConfigChange } from "../api";
import type { LampState } from "../status";

const MAX_VALUE = 80;

// What an item should be, in one line. A document holds secret references,
// never values; long text (file content) is cut. React escapes what is shown.
export function shouldBe(spec: unknown): string {
  if (spec === null || typeof spec !== "object") return "";
  return Object.entries(spec as Record<string, unknown>)
    .filter(([, value]) => value !== undefined)
    .map(([key, value]) => {
      const text = typeof value === "string" ? value : JSON.stringify(value);
      return `${key}: ${text.length > MAX_VALUE ? `${text.slice(0, MAX_VALUE)}…` : text}`;
    })
    .join(", ");
}

// Who reads the text of a configuration (ADR-132 §4).
export const TEXT_HIDDEN = "Its text is shown to owners and operators, also of a single environment.";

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

/**
 * What would be different about one property of an item. For what a file holds
 * the server says only that it differs: it can be a secret.
 */
export const changeWords = ({ property, from, to }: ConfigChange): string =>
  from || to ? `${property}: ${from || "(none)"} → ${to || "(none)"}` : `${property}: different`;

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
