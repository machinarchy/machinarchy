// Two revisions side by side in time: which lines changed. Each line carries its
// sign and a word for a screen reader, so nothing depends on colour.
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { diffLines, documentLines, type DiffLine } from "../config/diff";
import { Failure } from "./Failure";
import { Spinner } from "./Spinner";

const AROUND = 3;
const words = { "+": "added", "-": "removed", " ": "" } as const;
const lines = (n: number) => `${n} ${n === 1 ? "line" : "lines"}`;

interface Props {
  latest: number;
  /** Names what is compared in the cache; read returns one revision's document. */
  queryKey: string[];
  read: (number: number) => Promise<unknown>;
}

export function CompareRevisions({ latest, queryKey, read }: Props) {
  const heading = useId();
  const [from, setFrom] = useState(latest - 1);
  const [to, setTo] = useState(latest);
  const both = useQuery({
    queryKey: ["compare", ...queryKey, from, to],
    queryFn: async () => {
      const [before, after] = await Promise.all([read(from), read(to)]);
      return diffLines(documentLines(before), documentLines(after));
    },
    enabled: latest > 1 && from !== to,
    // A revision never changes.
    staleTime: Infinity,
  });
  if (latest < 2) return null;

  const pick = (label: string, value: number, set: (n: number) => void) => (
    <label>
      {label}
      <select className="field mono" value={value} onChange={(e) => set(Number(e.target.value))}>
        {Array.from({ length: latest }, (_, i) => latest - i).map((n) => (
          <option key={n} value={n}>
            r{n}
          </option>
        ))}
      </select>
    </label>
  );

  return (
    <section className="compare" aria-labelledby={heading}>
      <h3 id={heading} className="label">
        What changed
      </h3>
      <div className="chips">
        {pick("From", from, setFrom)}
        {pick("To", to, setTo)}
      </div>
      {from === to ? (
        <p className="muted">Pick two different revisions.</p>
      ) : both.error ? (
        <Failure title="Couldn't load the revisions" error={both.error} onRetry={() => void both.refetch()} />
      ) : both.data ? (
        <DiffLines diff={both.data} from={from} to={to} />
      ) : (
        <Spinner size="sm" label="Comparing…" />
      )}
    </section>
  );
}

/** The changed lines, with a few around them. */
export function DiffLines({ diff, from, to }: { diff: DiffLine[]; from: number; to: number }) {
  const added = diff.filter((l) => l.op === "+").length;
  const removed = diff.filter((l) => l.op === "-").length;
  if (added + removed === 0) {
    return <p role="status">No difference between r{from} and r{to}.</p>;
  }
  const near = new Set<number>();
  diff.forEach((line, i) => {
    if (line.op !== " ") for (let k = i - AROUND; k <= i + AROUND; k++) near.add(k);
  });
  // Runs of lines far from any change become one row that counts them.
  const rows: ({ line: DiffLine } | { hidden: number })[] = [];
  diff.forEach((line, i) => {
    const last = rows[rows.length - 1];
    if (near.has(i)) rows.push({ line });
    else if (last && "hidden" in last) last.hidden++;
    else rows.push({ hidden: 1 });
  });
  return (
    <>
      <p role="status">
        {lines(added)} added, {lines(removed)} removed.
      </p>
      <div className="card diff" tabIndex={0} role="group" aria-label={`Changes from r${from} to r${to}`}>
        {rows.map((row, i) =>
          "hidden" in row ? (
            <p key={i} className="small muted">
              … {lines(row.hidden)} the same
            </p>
          ) : (
            <div key={i} className={row.line.op === "+" ? "added" : row.line.op === "-" ? "removed" : undefined}>
              <span aria-hidden="true">{row.line.op}</span>
              {row.line.op !== " " && <span className="sr">{words[row.line.op]}: </span>}
              <code>{row.line.text}</code>
            </div>
          ),
        )}
      </div>
    </>
  );
}
