import { ApiError } from "../api";
import { Lamp } from "../components/Lamp";

export function ServerDown({ error, onRetry }: { error: Error; onRetry: () => void }) {
  const answered = error instanceof ApiError;
  return (
    <main className="splash">
      <section className="card failure server-down" role="alert">
        <p>
          <Lamp state="danger" label={answered ? `Error ${error.status}` : "No answer"} /> <span className="small muted">GET /api/v1/me</span>
        </p>
        <h1 className="title">Server not reachable</h1>
        <p>
          The page loaded, but the server {answered ? "answered with an error" : "didn't answer"}: {error.message}. Nothing can be started
          from this page while it waits.
        </p>
        <h2 className="label">What to check</h2>
        <ol className="small">
          <li>
            The server is running. In the folder it was set up in, <code>docker compose ps</code> says so, and{" "}
            <code>docker compose logs machinarchy</code> says why it stopped.
          </li>
          <li>
            This address is the server's: <code>{window.location.origin}</code>
          </li>
          <li>
            A proxy in between passes <code>/api</code> through.
          </li>
        </ol>
        <div className="chips">
          <button type="button" className="btn btn-primary" onClick={onRetry}>
            Retry
          </button>
          <span className="small muted">Trying again by itself every 10 s</span>
        </div>
      </section>
    </main>
  );
}
