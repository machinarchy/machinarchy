import type { FileEntry } from "./api";
import type { LampState } from "./status";

/** The page of one file. */
export const filePath = (path: string) => `/files/show?${new URLSearchParams({ path })}`;

/** What the latest checks found of a file. */
export function fileLook(state: FileEntry["state"] | string): { lamp: LampState; label: string } {
  switch (state) {
    case "compliant":
      return { lamp: "ok", label: "Same" };
    case "drift":
      return { lamp: "attention", label: "Differs" };
    case "error":
      return { lamp: "danger", label: "Could not check" };
    case "unknown":
      return { lamp: "idle", label: "Not checked" };
  }
  return { lamp: "idle", label: state };
}

/** "r2", or "r2, r3" while assignments of one environment use several. */
export const revisions = (versions: number[] | null) => (versions ?? []).map((v) => `r${v}`).join(", ");
