// Commands that can cut the connection to a host, or that cannot be undone. The
// CLI reads the same list (internal/cli/commands/shared/caution.go). It is a
// hint: it blocks nothing, and no hint does not mean that a command is safe.
import list from "../../../internal/cli/commands/shared/caution.json";

export interface Caution {
  /** What happens; {hosts} stands for where. */
  what: string;
  /** What that means for whoever starts it. */
  then: string;
}

/** A pattern fits one whole argument. */
const whole = (pattern: string) => new RegExp(`^(?:${pattern})$`);
const shells = whole(list.shells);
const rules = (list.rules as { kind: string; program: string; with?: string[]; without?: string }[]).map((rule) => ({
  kind: rule.kind,
  program: whole(rule.program),
  with: (rule.with ?? []).map(whole),
  without: rule.without ? whole(rule.without) : undefined,
}));
const kinds = new Map<string, Caution>(Object.entries(list.kinds));
// Programs that start another one, with their options that take a value.
const wrappers = new Map(Object.entries(list.wrappers));

const base = (program = "") => program.slice(program.lastIndexOf("/") + 1);

/** What to know before this command runs, or nothing. */
export function caution(argv: string[]): Caution | undefined {
  const [program, ...args] = started(argv);
  const name = base(program);
  if (shells.test(name)) {
    const script = args[args.findIndex((a) => /^-[a-z]*c$/.test(a)) + 1 || args.length] ?? "";
    return commands(script).reduce<Caution | undefined>((found, command) => found ?? caution(command), undefined);
  }
  const some = (pattern: RegExp) => args.some((a) => pattern.test(a));
  const rule = rules.find((r) => r.program.test(name) && r.with.every(some) && !(r.without && some(r.without)));
  return rule && kinds.get(rule.kind);
}

/** The command of a task. The capability that controls a service does what systemctl does. */
export function commandOf(task?: { name: string; input?: object }): string[] {
  const { argv, action, service } = (task?.input ?? {}) as { argv?: string[]; action?: string; service?: string };
  return argv ?? (task?.name === "service.control" ? ["systemctl", String(action), String(service)] : []);
}

/** The command that really runs: what stands behind sudo, env, timeout and the like. */
function started(argv: string[]): string[] {
  let start = 0;
  for (;;) {
    const valued = wrappers.get(base(argv[start]));
    if (valued === undefined) return argv.slice(start);
    start++;
    // Its options, variables and a time limit come before the program.
    while (/^-|^\w+=|^[\d.]+[smhd]?$/.test(argv[start] ?? "")) start += /^-.$/.test(argv[start]) && valued.includes(argv[start][1]) ? 2 : 1;
  }
}

/** The commands in the text of `sh -c`, roughly: a hint need not know the whole language. */
const commands = (script: string) =>
  script
    .split(/[;&|\n(){}`]+/)
    .map((command) => command.replace(/['"]/g, "").split(/\s+/).filter(Boolean))
    .filter((words) => words.length > 0);
