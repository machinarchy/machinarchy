// What a host says about itself (the task system.facts), as a table. The text
// comes from the host, so nothing in it is taken for granted: what cannot be
// read this way is shown as it came.
import { gib, used } from "../size";
import { duration } from "../status";

const DISKS = 12;

type Row = [term: string, value: string];
const record = (value: unknown) => (value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {});
const list = (value: unknown) => (Array.isArray(value) ? value.map(record) : []);
const words = (...values: unknown[]) => values.filter((v) => typeof v === "string" || typeof v === "number").join(" ");
const space = (value: unknown) => {
  const { total_bytes: total, available_bytes: available } = record(value);
  return typeof total === "number" && typeof available === "number" ? { totalBytes: total, availableBytes: available } : undefined;
};

const DAY = 86_400;
const upFor = (seconds: number) => (seconds < 2 * DAY ? duration(seconds * 1000) : `${Math.floor(seconds / DAY)} days`);

/** The rows of the table, or nothing when the text is not the facts of a host. */
export function factRows(text: string): Row[] | undefined {
  let facts: Record<string, unknown>;
  try {
    facts = record(JSON.parse(text));
  } catch {
    return undefined;
  }
  const os = record(facts.os);
  if (!facts.os) return undefined;
  const memory = space(facts.memory);
  const disks = list(facts.disks);
  const addresses = list(facts.interfaces)
    .filter((i) => i.up && Array.isArray(i.addresses))
    .map((i) => words(i.name, ...(i.addresses as unknown[])));
  const rows: (Row | undefined)[] = [
    ["Name", words(facts.hostname)],
    ["System", words(os.name) || words(os.platform, os.version)],
    ["Kernel", words(os.kernel)],
    ["CPU", [typeof facts.logical_cpus === "number" && `${facts.logical_cpus} cores`, words(facts.architecture)].filter(Boolean).join(" · ")],
    ["Memory", memory ? `${gib(memory.totalBytes)}, ${gib(memory.availableBytes)} free` : ""],
    ...disks.slice(0, DISKS).map((d): Row => [`Disk ${words(d.mount)}`, used(space(d)) ?? ""]),
    disks.length > DISKS ? ["More disks", String(disks.length - DISKS)] : undefined,
    ["Addresses", addresses.join(", ")],
    ["Running for", typeof facts.uptime_seconds === "number" ? upFor(facts.uptime_seconds) : ""],
  ];
  const known = rows.filter((row): row is Row => !!row && row[1] !== "");
  return known.length > 0 ? known : undefined;
}

export function FactsTable({ rows }: { rows: Row[] }) {
  return (
    <dl className="facts">
      {rows.map(([term, value]) => (
        <div key={term}>
          <dt className="small muted">{term}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}
