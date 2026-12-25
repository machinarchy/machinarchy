import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useLocation } from "react-router";
import { ApiError, api } from "../api";
import { Lamp } from "./Lamp";
import { NoPermission } from "./NoPermission";
import { ReportProblem } from "./ReportProblem";

// A part of a page that did not load: what happened, what to check and Retry.
// Plain on purpose, with no Rivet and no friendly lines.
export function Failure({ title, error, onRetry, children }: { title: string; error: Error; onRetry: () => void; children?: ReactNode }) {
  const [reporting, setReporting] = useState(false);
  // The server answered and said no: a different case from a server problem, and Retry cannot change it.
  if (error instanceof ApiError && error.status === 403) return <NoPermission what={title} message={error.message} />;
  // The server's own mistake. A database it cannot reach (503), or no answer at all, is for whoever runs it.
  const mistake = error instanceof ApiError && error.status >= 500 && error.status !== 503;
  return (
    <>
      <section className="card failure" role="alert">
        <p>
          <Lamp state="danger" label={title} />{" "}
          {error instanceof ApiError && <span className="small muted">{error.status}</span>}
        </p>
        <p>{error.message}</p>
        {error instanceof ApiError && error.requestId && <RequestReference error={error} id={error.requestId} />}
        <p className="small muted">
          Check that the server is running and read its log, then retry. This is about the page: the hosts themselves may be fine.
        </p>
        <div className="chips">
          <button type="button" className="btn btn-sm" onClick={onRetry}>
            Retry
          </button>
          {children}
          {mistake && (
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => setReporting(true)}>
              Report a problem
            </button>
          )}
        </div>
      </section>
      {reporting && <ReportProblem details={error instanceof ApiError && !!error.requestId} onClose={() => setReporting(false)} />}
    </>
  );
}

// What whoever reads the server log needs. The copied text holds the path only:
// a query can name a Host.
function RequestReference({ error, id }: { error: ApiError; id: string }) {
  const { pathname } = useLocation();
  const version = useQuery({ queryKey: ["version"], queryFn: api.version, retry: false, staleTime: 60_000 });
  const [result, setResult] = useState("");
  const copy = () => {
    const lines = [`Time: ${error.at.toISOString()}`, `Page: ${pathname}`, `Status: ${error.status}`, `Request ID: ${id}`];
    if (version.data?.version) lines.push(`Server version: ${version.data.version}`);
    // The clipboard exists only over HTTPS or on localhost.
    void Promise.resolve()
      .then(() => navigator.clipboard.writeText(lines.join("\n")))
      .then(
        () => setResult("Copied"),
        () => setResult("Couldn't copy. Select the request ID instead."),
      );
  };
  return (
    <p className="small muted">
      Request <code>{id}</code>{" "}
      <button type="button" className="btn btn-ghost btn-sm" onClick={copy}>
        Copy
      </button>{" "}
      <span aria-live="polite">{result}</span>
    </p>
  );
}
