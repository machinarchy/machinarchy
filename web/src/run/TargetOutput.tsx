// What one host printed, with Copy and Find.
import { useEffect, useLayoutEffect, useRef, useState, type UIEvent } from "react";

// More marks than this slow the page and help nobody.
const MARKS = 1000;

interface Props {
  host: string;
  stdout: string;
  stderr: string;
  /** The server did not keep all of it. */
  partial: boolean;
  /** The host still prints: the newest lines stay in view until somebody scrolls up. */
  live?: boolean;
  /** After a failure the errors say more than what was printed before them. */
  errorsFirst?: boolean;
}

export function TargetOutput({ host, stdout, stderr, partial, live, errorsFirst }: Props) {
  const [finding, setFinding] = useState(false);
  const [query, setQuery] = useState("");
  const [at, setAt] = useState(0);
  const [copied, setCopied] = useState("");
  const box = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);

  const needle = finding ? query : "";
  const out = split(stdout, needle);
  const errors = split(stderr, needle);
  const found = matches(out) + matches(errors);
  const current = found ? at % found : -1;

  useEffect(() => {
    box.current?.querySelector("mark.current")?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [current, needle]);

  useLayoutEffect(() => {
    if (!live || !atEnd.current) return;
    for (const pre of box.current?.querySelectorAll("pre") ?? []) pre.scrollTop = pre.scrollHeight;
  }, [live, stdout, stderr]);
  const scrolled = ({ currentTarget: pre }: UIEvent<HTMLPreElement>) => {
    atEnd.current = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 24;
  };

  // The clipboard exists only over HTTPS or on localhost.
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(errorsFirst ? joined(stderr, stdout) : joined(stdout, stderr)))
      .then(
        () => setCopied(partial ? "Copied what is shown. Part of the output was not kept." : "Copied"),
        () =>
          setCopied(
            navigator.clipboard
              ? "Couldn't copy. Select the output instead."
              : "Couldn't copy: a browser allows it only over HTTPS. Select the output instead.",
          ),
      );
  const close = () => {
    setFinding(false);
    setQuery("");
  };

  const outBox = stdout && (
    <pre key="out" tabIndex={0} aria-label={`Output from ${host}`} onScroll={scrolled}>
      {marked(out, errorsFirst ? current - matches(errors) : current)}
    </pre>
  );
  const errorBox = stderr && (
    <pre key="errors" tabIndex={0} className="stderr" aria-label={`Errors from ${host}`} onScroll={scrolled}>
      {marked(errors, errorsFirst ? current : current - matches(out))}
    </pre>
  );

  return (
    <div ref={box}>
      <div className="output-tools">
        <button type="button" className="btn btn-ghost btn-sm" aria-label={`Copy the output of ${host}`} onClick={() => void copy()}>
          Copy
        </button>
        <button
          type="button"
          className="btn btn-ghost btn-sm"
          aria-label={`Find in the output of ${host}`}
          aria-expanded={finding}
          onClick={() => (finding ? close() : setFinding(true))}
        >
          Find
        </button>
        {finding && (
          <>
            <input
              type="search"
              autoFocus
              aria-label={`Find in the output of ${host}`}
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setAt(0);
              }}
              onKeyDown={(e) => {
                if (e.key === "Escape") close();
                if (e.key === "Enter" && found) setAt((current + (e.shiftKey ? found - 1 : 1)) % found);
              }}
            />
            {query && (
              <span className="small muted" role="status">
                {found ? `${current + 1} of ${found}${found >= MARKS ? " or more" : ""}` : "Not found"}
              </span>
            )}
            {found > 1 && (
              <button type="button" className="btn btn-ghost btn-sm" onClick={() => setAt((current + 1) % found)}>
                Next
              </button>
            )}
          </>
        )}
        <span className="small muted" aria-live="polite">
          {copied}
        </span>
      </div>
      {errorsFirst ? [errorBox, outBox] : [outBox, errorBox]}
    </div>
  );
}

// Text and match take turns: the matches are the odd parts.
function split(text: string, needle: string): string[] {
  if (!needle) return [text];
  const parts = text.split(new RegExp(`(${needle.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")})`, "ig"));
  return parts.length > 2 * MARKS ? [...parts.slice(0, 2 * MARKS), parts.slice(2 * MARKS).join("")] : parts;
}

const matches = (parts: string[]) => (parts.length - 1) >> 1;

function marked(parts: string[], current: number) {
  return parts.map((part, i) =>
    i % 2 ? (
      <mark key={i} className={(i - 1) / 2 === current ? "current" : undefined}>
        {part}
      </mark>
    ) : (
      part
    ),
  );
}

const joined = (first: string, second: string) => (first && second && !first.endsWith("\n") ? `${first}\n${second}` : first + second);
