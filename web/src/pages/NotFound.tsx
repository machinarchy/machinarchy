import { Link } from "react-router";
import { Rivet } from "../components/Rivet";

// Any address the app has no page for (design: "Page not found").
export function NotFound() {
  return (
    <section className="not-found">
      <Rivet pose="look" />
      <div className="label">404</div>
      <h1 className="title">This page rusted away.</h1>
      <p className="small muted">The link may be old, or the thing it pointed to was removed. Nothing is broken on your hosts.</p>
      <div className="actions">
        <Link to="/hosts" className="btn">
          Go to Hosts
        </Link>
        <button type="button" className="btn btn-ghost" onClick={() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "k", metaKey: true }))}>
          Search ⌘K
        </button>
      </div>
    </section>
  );
}
