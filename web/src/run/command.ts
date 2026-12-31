// A command as a person types it, split into the program and its arguments.
// Only quotes and backslashes are read, as a shell would group words. Nothing
// is expanded: no variables, no wildcards, no pipes. The preview shows the
// result, and the server receives exactly those arguments.

import type { OperationSummary } from "../api";

/** What starts a run that is ready to send: "Run again", or the first check. */
export interface StartCommand {
  argv: string[];
  timeoutSeconds?: number;
  detach?: boolean;
  /** Hosts at once, only when it was fewer than all. */
  atOnce?: number;
}

export function splitCommand(text: string): { words: string[]; open: boolean } {
  const words: string[] = [];
  let word: string | undefined;
  let quote = "";
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quote) {
      if (c === quote) quote = "";
      else if (c === "\\" && quote === '"' && /["\\]/.test(text[i + 1] ?? "")) word += text[++i];
      else word += c;
    } else if (c === '"' || c === "'") {
      quote = c;
      word ??= "";
    } else if (c === "\\" && i + 1 < text.length) {
      word = (word ?? "") + text[++i];
    } else if (/\s/.test(c)) {
      if (word !== undefined) words.push(word);
      word = undefined;
    } else {
      word = (word ?? "") + c;
    }
  }
  if (word !== undefined) words.push(word);
  return { words, open: quote !== "" };
}

// What only a shell would act on, so a person who types it expects one.
const SHELL = /^(\|\|?|&&?|;|[0-9]?>>?|<)$|;$|^\$[A-Za-z_({]/;

/** The first word that would need a shell to mean what it looks like. */
export const shellWord = (words: string[]) => words.find((w) => SHELL.test(w));

/** Read-only programs to try first, with what they show. The server still decides what may run. */
export const SAFE_COMMANDS: { command: string; shows: string }[] = [
  { command: "uptime", shows: "how long it is on, and the load" },
  { command: "df -h", shows: "free disk space" },
  { command: "free -m", shows: "memory" },
  { command: "uname -a", shows: "the system and its kernel" },
];

/** The server cuts a listed command to this many characters. */
const TITLE_MAX = 200;

/**
 * The last three commands this person started, newest first. Left out is what
 * the list does not hold as it was sent: a command that was cut, and one with
 * characters that the server spells out (\u{1b}).
 */
export function usedLately(runs: OperationSummary[], me: number): { command: string; at: string }[] {
  const found = new Map<string, string>();
  for (const { task, title, template, scheduleId, createdBy, createdAt } of runs) {
    if (task !== "exec.run" || !title || template || scheduleId || createdBy?.userId !== me || createdBy.apiTokenId) continue;
    if ([...title].length >= TITLE_MAX || title.includes("\\u{") || found.has(title)) continue;
    found.set(title, createdAt);
    if (found.size === 3) break;
  }
  return [...found].map(([command, at]) => ({ command, at }));
}
