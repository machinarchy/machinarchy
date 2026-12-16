import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { Operation, TargetOutput } from "./api";

// Streams are Server-Sent Events. The server ends each one within its request
// deadline and EventSource reconnects by itself.

/** Refetches host data whenever the server says hosts changed. */
export function useHostEvents() {
  const queries = useQueryClient();
  useEffect(() => {
    if (typeof EventSource === "undefined") return;
    const source = new EventSource("/api/v1/managed/hosts/events");
    source.addEventListener("hosts", () => {
      void queries.invalidateQueries({ queryKey: ["hosts"] });
      void queries.invalidateQueries({ queryKey: ["host"] });
    });
    return () => source.close();
  }, [queries]);
}

export interface RunProgress {
  operation?: Operation;
  output: Record<string, { stdout: string; stderr: string; truncated: boolean }>;
  finished: boolean;
  lost: boolean;
}

const idle: RunProgress = { output: {}, finished: false, lost: false };

export function useRunEvents(id: string | undefined): RunProgress {
  const [progress, setProgress] = useState<RunProgress>(idle);
  useEffect(() => {
    setProgress(idle);
    if (!id) return;
    const source = new EventSource(`/api/v1/managed/operations/${encodeURIComponent(id)}/events`);
    source.addEventListener("operation", (event) => {
      const operation = JSON.parse((event as MessageEvent<string>).data) as Operation;
      setProgress((p) => ({ ...p, operation, lost: false }));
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
    source.onerror = () => {
      // CLOSED means the browser gave up (the server refused the stream).
      if (source.readyState === EventSource.CLOSED) setProgress((p) => ({ ...p, lost: true }));
    };
    return () => source.close();
  }, [id]);
  return progress;
}
