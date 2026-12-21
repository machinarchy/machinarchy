import type { ReactNode } from "react";
import { ApiError } from "../api";
import { Lamp } from "./Lamp";
import { NoPermission } from "./NoPermission";

// A part of a page that did not load: what happened, what to check and Retry.
// Plain on purpose, with no Rivet and no friendly lines.
export function Failure({ title, error, onRetry, children }: { title: string; error: Error; onRetry: () => void; children?: ReactNode }) {
  // The server answered and said no: a different case from a server problem, and Retry cannot change it.
  if (error instanceof ApiError && error.status === 403) return <NoPermission what={title} message={error.message} />;
  return (
    <section className="card failure" role="alert">
      <p>
        <Lamp state="danger" label={title} />{" "}
        {error instanceof ApiError && <span className="small muted">{error.status}</span>}
      </p>
      <p>{error.message}</p>
      <p className="small muted">
        Check that the server is running and read its log, then retry. This is about the page: the hosts themselves may be fine.
      </p>
      <div className="chips">
        <button type="button" className="btn btn-sm" onClick={onRetry}>
          Retry
        </button>
        {children}
      </div>
    </section>
  );
}
