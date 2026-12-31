import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { Operation, TargetOutput } from "./api";

// Streams are Server-Sent Events. The server ends each one within its request
// deadline and EventSource reconnects by itself, with the id of the last event:
// the server then sends only the output that changed since, so what is shown
// is kept over a reconnect.

// How long to wait before opening a refused stream again, doubling.
const RETRY_MIN = 1_000;
const RETRY_MAX = 30_000;

/**
 * Keeps an event stream open until the returned function is called. The
 * browser reconnects after a lost connection by itself, but gives up for good
 * (CLOSED) on a refusal such as a 429 or a proxy's 502; then this opens it again.
 */
function keepOpen(url: string, listen: (source: EventSource) => void, on: { open?: () => void; refused: () => void }) {
  let source: EventSource;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let delay = RETRY_MIN;
  const open = () => {
    source = new EventSource(url);
    source.onopen = () => {
      delay = RETRY_MIN;
      on.open?.();
    };
    source.onerror = () => {
      if (source.readyState !== EventSource.CLOSED) return;
      on.refused();
      timer = setTimeout(open, delay);
      delay = Math.min(delay * 2, RETRY_MAX);
    };
    listen(source);
  };
  open();
  return () => {
    clearTimeout(timer);
    source.close();
  };
}

/** Refetches host data whenever the server says hosts changed. */
export function useHostEvents() {
  const queries = useQueryClient();
  useEffect(() => {
    if (typeof EventSource === "undefined") return;
    return keepOpen(
      "/api/v1/managed/hosts/events",
      (source) =>
        source.addEventListener("hosts", () => {
          void queries.invalidateQueries({ queryKey: ["hosts"] });
          void queries.invalidateQueries({ queryKey: ["host"] });
        }),
      // A session that ended leads back to sign-in.
      { refused: () => void queries.invalidateQueries({ queryKey: ["me"] }) },
    );
  }, [queries]);
}

export interface RunProgress {
  operation?: Operation;
  output: Record<string, { stdout: string; stderr: string; truncated: boolean }>;
  finished: boolean;
  /** The person may not see the output, or no longer: what is missing is not known. */
  withheld: boolean;
  /** The server refused the stream; it is opened again after a pause. */
  lost: boolean;
}

const idle: RunProgress = { output: {}, finished: false, withheld: false, lost: false };

export function useRunEvents(id: string | undefined): RunProgress {
  const [progress, setProgress] = useState<RunProgress>(idle);
  useEffect(() => {
    setProgress(idle);
    if (!id) return;
    const listen = (source: EventSource) => {
      // Without output: that comes in its own events.
      source.addEventListener("operation", (event) => {
        const operation = JSON.parse((event as MessageEvent<string>).data) as Operation;
        setProgress((p) => ({ ...p, operation, lost: false }));
      });
      source.addEventListener("access", (event) => {
        const { output } = JSON.parse((event as MessageEvent<string>).data) as { output: boolean };
        setProgress((p) => ({ ...p, withheld: !output }));
      });
      // Each output event carries the whole kept text of one stream.
      source.addEventListener("output", (event) => {
        const chunk = JSON.parse((event as MessageEvent<string>).data) as TargetOutput;
        setProgress((p) => {
          const before = p.output[chunk.hostId] ?? { stdout: "", stderr: "", truncated: false };
          const after = { ...before, [chunk.stream]: chunk.text, truncated: before.truncated || chunk.truncated };
          return { ...p, output: { ...p.output, [chunk.hostId]: after } };
        });
      });
      source.addEventListener("done", () => {
        source.close();
        setProgress((p) => ({ ...p, finished: true }));
      });
    };
    const setLost = (lost: boolean) => setProgress((p) => ({ ...p, lost }));
    return keepOpen(`/api/v1/managed/operations/${encodeURIComponent(id)}/events`, listen, {
      open: () => setLost(false),
      refused: () => setLost(true),
    });
  }, [id]);
  return progress;
}
