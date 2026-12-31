// Imports (ADR-128) as the pages show them, and which of the chosen files are
// sent. The server reads the files; what is found here only helps to choose.
import { ApiError, type ImportKind, type ImportMistake, type ImportNumber, type NamedFile } from "./api";

/** The page of an import. One that is called "new" is reached by its ID, because /imports/new is the way to import a file. */
export const importPath = ({ id, name }: { id: string; name: string }) => `/imports/${encodeURIComponent(name === "new" ? id : name)}`;

const kinds: Record<ImportKind, [string, string]> = {
  env: ["environment", "Environments"],
  host: ["host", "Hosts"],
  template: ["template", "Templates"],
  config: ["configuration", "Configurations"],
  assignment: ["assignment", "Assignments"],
};
export const kindNames = Object.keys(kinds) as ImportKind[];
// A newer server may know more kinds.
export const kindName = (kind: ImportKind) => kinds[kind]?.[0] ?? kind;
export const kindTitle = (kind: ImportKind) => kinds[kind]?.[1] ?? kind;

/** Where a thing is shown; undefined for what has no page. */
export function thingPath(kind: ImportKind, name: string, id?: string): string | undefined {
  switch (kind) {
    case "host":
      return id && `/hosts/${encodeURIComponent(id)}`;
    case "template":
      return "/templates";
    case "config":
      return `/configurations/${encodeURIComponent(name)}`;
    case "assignment":
      return `/assignments/${encodeURIComponent(name)}`;
  }
  return undefined;
}

/** "1 new, 3 changed". */
export function whatItDid({ new: added, changed }: Pick<ImportNumber, "new" | "changed">): string {
  return [added > 0 && `${added} new`, changed > 0 && `${changed} changed`].filter(Boolean).join(", ") || "Nothing new or changed";
}

/** Everything that is wrong in a file, when that is why the server refused it. */
export function mistakesOf(error: unknown): ImportMistake[] | undefined {
  const found = error instanceof ApiError && error.status === 400 ? (error.body as { mistakes?: ImportMistake[] } | undefined)?.mistakes : undefined;
  return found?.length ? found : undefined;
}

/** The list as it is now, when something changed since the one that was looked at. */
export function newListOf<T>(error: unknown): T | undefined {
  return error instanceof ApiError && error.status === 409 ? (error.body as { list?: T } | undefined)?.list : undefined;
}

// ---- The chosen files

/** The most that the server takes of all files together. */
export const MAX_BYTES = 1024 * 1024;
export const sizeOf = (text: string) => new TextEncoder().encode(text).length;
export const inKib = (bytes: number) => (bytes < 1024 ? `${bytes} bytes` : `${Math.ceil(bytes / 1024)} KiB`);

export interface Chosen extends NamedFile {
  /** The name in the import that it was chosen for, when a person said so. */
  for?: string;
}

/** Whether a text has the parts of an import: a name, and a list of things. */
export function looksLikeImport(text: string): boolean {
  return /^(?:\s*\{)?\s*["']?name["']?\s*:/m.test(text) && /^\s*["']?(?:envs|hosts|templates|configs|assignments)["']?\s*:/m.test(text);
}

/** The name as it is seen from the folder of the import, as the server reads it. */
function beside(from: string, name: string): string | undefined {
  if (!name || name.startsWith("/") || /[\\:]/.test(name)) return undefined;
  const parts = from.split("/").slice(0, -1);
  for (const part of name.split("/")) {
    if (part === "..") {
      if (parts.length === 0) return undefined;
      parts.pop();
    } else if (part && part !== ".") parts.push(part);
  }
  return parts.join("/") || undefined;
}

function namesIn(text: string, from: string, fields: string): { name: string; field: string }[] {
  const found = new RegExp(`(?:^|[\\s{,])["']?(${fields})["']?[ \\t]*:[ \\t]*("[^"\\n]*"|'[^'\\n]*'|[^\\s"'|>#][^\\n,}\\]]*)`, "gm");
  return [...text.replace(/^[ \t]*#.*$/gm, "").matchAll(found)].flatMap(([, field, written]) => {
    const name = beside(from, written.replace(/\s+#.*$/, "").trim().replace(/^(["'])(.*)\1$/, "$2"));
    return name ? [{ name, field }] : [];
  });
}

const base = (name: string) => name.slice(name.lastIndexOf("/") + 1);

/**
 * Which chosen file is meant by each name in the import. A browser gives a file
 * without its folder, so a file is found by the last part of the name. missing
 * can hold a word that only looks like a name: the server decides.
 */
export function sortFiles(main: Chosen, others: Chosen[]): { sent: { name: string; file: Chosen }[]; missing: string[]; unused: Chosen[] } {
  const sent: { name: string; file: Chosen }[] = [];
  const missing: string[] = [];
  const open = namesIn(main.text, main.name, "file|contentFile");
  const seen = new Set<string>();
  for (let next = open.shift(); next; next = open.shift()) {
    const { name, field } = next;
    if (seen.has(name)) continue;
    seen.add(name);
    const file = others.find((f) => f.for === name) ?? others.find((f) => !f.for && base(f.name) === base(name) && !sent.some((s) => s.file === f));
    if (!file) {
      missing.push(name);
      continue;
    }
    sent.push({ name, file });
    // A configuration in a file of its own can name files again.
    if (field === "file") open.push(...namesIn(file.text, name, "contentFile"));
  }
  return { sent, missing, unused: others.filter((f) => !sent.some((s) => s.file === f)) };
}

/** The text of a file; undefined when it is not text. */
export async function textOf(file: File): Promise<string | undefined> {
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer());
  } catch {
    return undefined;
  }
}
