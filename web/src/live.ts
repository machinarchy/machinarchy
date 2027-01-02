import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { api, ApiError, request, type Operation, type TargetOutput } from "./api";

// Streams are Server-Sent Events. The server ends each one within its request
// deadline and EventSource reconnects by itself, with the id of the last event:
// the server then sends only the output that changed since, so what is shown
// is kept over a reconnect.

// How long to wait before opening a refused stream again, doubling.
const RETRY_MIN = 1_000;
const RETRY_MAX = 30_000;
// A stream that ends as planned is back after about a second.
const AWAY = 5_000;

/**
 * Keeps an event stream open until the returned function is called. The
 * browser reconnects after a lost connection by itself, but gives up for good
 * (CLOSED) on a refusal such as a 429 or a proxy's 502; then this opens it again.
 * away is called when the connection has been gone for some seconds.
 */
function keepOpen(url: string, listen: (source: EventSource) => void, on: { open?: () => void; away?: () => void; refused: () => void }) {
  let source: EventSource;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let away: ReturnType<typeof setTimeout> | undefined;
  let delay = RETRY_MIN;
  const back = () => {
    clearTimeout(away);
    away = undefined;
  };
  const open = () => {
    source = new EventSource(url);
    source.onopen = () => {
      delay = RETRY_MIN;
      back();
      on.open?.();
    };
    source.onerror = () => {
      if (source.readyState !== EventSource.CLOSED) {
        // Each failed try of the browser is an error; the first one counts.
        away ??= setTimeout(() => on.away?.(), AWAY);
        return;
      }
      back();
      on.refused();
      timer = setTimeout(open, delay);
      delay = Math.min(delay * 2, RETRY_MAX);
    };
    listen(source);
  };
  open();
  return () => {
    clearTimeout(timer);
    back();
    source.close();
  };
}

const STATUS = "server-status";
// How often the server is asked whether it is there, and while it is not.
const CHECK = 30_000;
const CHECK_LOST = 5_000;
// A network that swallows everything gives no error, so silence counts as one.
const SILENCE = 10_000;

/** Nothing came back, or only a proxy's word that the server is gone. An answer that refuses is an answer. */
const unreachable = (error: unknown) => !!error && !(error instanceof ApiError && error.status < 500);

async function readStatus() {
  const signal = AbortSignal.timeout(SILENCE);
  const ready = await api.ready(signal);
  const { version } = await request<{ version: string }>("/api/v1/version", { signal });
  // A server can be not ready and still give its data, for example when only
  // the agents cannot connect. Then what is shown is not old.
  const readable = ready || (await request("/api/v1/me", { signal }).then(
    () => true,
    (error: unknown) => !unreachable(error),
  ));
  return { ready, readable, version };
}

/** Whether the server is there and ready, and its release. */
export function useServerStatus() {
  return useQuery({
    queryKey: [STATUS],
    queryFn: readStatus,
    refetchInterval: ({ state }) => (unreachable(state.error) || state.data?.readable === false ? CHECK_LOST : CHECK),
    retry: false,
    // Asked without a network too: otherwise the last good answer would stand.
    networkMode: "always",
  });
}

export interface Lost {
  why: "unreachable" | "not ready";
  /** When something was last read, in milliseconds: nothing shown is newer. */
  since: number;
}

const lastRead = (queries: QueryClient) => Math.max(...queries.getQueryCache().getAll().map((query) => query.state.dataUpdatedAt));

/**
 * Says while nothing new can be read. Once the server is back, everything shown
 * is read again first, so that old data never stands there without the notice.
 */
function useLost(status: ReturnType<typeof useServerStatus>): Lost | null {
  const queries = useQueryClient();
  const [lost, setLost] = useState<Lost | null>(null);
  const why = unreachable(status.error) ? "unreachable" : status.data?.readable === false ? "not ready" : null;
  const back = lost !== null && why === null && !status.isPending;
  useEffect(() => {
    if (why) setLost((before) => ({ why, since: before?.since ?? lastRead(queries) }));
  }, [why, queries]);
  useEffect(() => {
    if (!back) return;
    let gone = false;
    void queries.invalidateQueries({ predicate: (query) => query.queryKey[0] !== STATUS }).then(() => {
      if (!gone) setLost(null);
    });
    return () => {
      gone = true;
    };
  }, [back, queries]);
  return lost;
}

/** Refetches host data whenever the server says hosts changed, and tells when the connection is gone. */
export function useHostEvents(): Lost | null {
  const queries = useQueryClient();
  const status = useServerStatus();
  const streaming = useRef(true);
  useEffect(() => {
    const check = () => void queries.invalidateQueries({ queryKey: [STATUS] });
    const away = () => {
      streaming.current = false;
      check();
    };
    window.addEventListener("offline", check);
    window.addEventListener("online", check);
    const close =
      typeof EventSource === "undefined"
        ? undefined
        : keepOpen(
            "/api/v1/managed/hosts/events",
            (source) => source.addEventListener("hosts", () => readHosts(queries)),
            {
              open: () => {
                if (!streaming.current) check();
                streaming.current = true;
              },
              away,
              refused: () => {
                away();
                // A session that ended leads back to sign-in.
                void queries.invalidateQueries({ queryKey: ["me"] });
              },
            },
          );
    return () => {
      window.removeEventListener("offline", check);
      window.removeEventListener("online", check);
      close?.();
    };
  }, [queries]);

  // The server answers but its stream does not: then nobody says that a host
  // changed, so the hosts are read with every check.
  const { dataUpdatedAt } = status;
  useEffect(() => {
    if (dataUpdatedAt && !streaming.current) readHosts(queries);
  }, [dataUpdatedAt, queries]);
  return useLost(status);
}

function readHosts(queries: QueryClient) {
  void queries.invalidateQueries({ queryKey: ["hosts"] });
  void queries.invalidateQueries({ queryKey: ["host"] });
}

export interface RunProgress {
  operation?: Operation;
  output: Record<string, { stdout: string; stderr: string; truncated: boolean }>;
  finished: boolean;
  /** The person may not see the output, or no longer: what is missing is not known. */
  withheld: boolean;
  /** Nothing new arrives: the connection is gone, or the server refused the stream. Both are tried again. */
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
      away: () => setLost(true),
      refused: () => setLost(true),
    });
  }, [id]);
  return progress;
}
