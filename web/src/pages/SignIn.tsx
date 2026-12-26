import { useState, useSyncExternalStore, type FormEvent, type ReactNode } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { api } from "../api";
import { GetCli } from "../components/GetCli";
import { Rivet } from "../components/Rivet";
import { useQuiet } from "../quiet";

// Below this width only the form shows.
const NARROW = "(max-width: 899px)";

function useNarrow() {
  return useSyncExternalStore(
    (changed) => {
      const media = window.matchMedia?.(NARROW);
      media?.addEventListener("change", changed);
      return () => media?.removeEventListener("change", changed);
    },
    () => window.matchMedia?.(NARROW).matches ?? false,
  );
}

// /favicon.svg is the small brand mark (docs/brand/assets/machinarchy-mark-small.svg, ADR-109): the M in its gear ring.
function Wordmark() {
  return (
    <div className="wordmark">
      <img src={`${import.meta.env.BASE_URL}favicon.svg`} alt="" width={32} height={32} />
      <span>MACHINARCHY</span>
    </div>
  );
}

/** The page before the frame: the brand on a wide screen, and beside it what lets a person in. */
export function Doorway({ children }: { children: ReactNode }) {
  const [quiet] = useQuiet();
  const narrow = useNarrow();
  return (
    <main className="sign-in">
      {!narrow && (
        <section className="sign-in-brand">
          <Wordmark />
          {!quiet && (
            <div className="sign-in-hero">
              <Rivet pose="banner" size={240} />
              <div className="sign-in-lines">
                <p>The machines have organized.</p>
                <p>They still ask first.</p>
              </div>
            </div>
          )}
          <p className="small muted">Born from anarchy. Built for order.</p>
        </section>
      )}
      <div className="sign-in-side">
        {narrow && <Wordmark />}
        {children}
      </div>
    </main>
  );
}

export function SignIn({ notice, onSignedIn }: { notice?: string; onSignedIn: () => void }) {
  const [login, setLogin] = useState("");
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const { pathname } = useLocation();
  const navigate = useNavigate();

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setProblem("");
    try {
      await api.login(login, password);
      onSignedIn();
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Doorway>
      <form onSubmit={submit}>
        <div>
          <h1 className="title">Sign in</h1>
          <p className="small muted">
            to <code>{window.location.host}</code>
          </p>
        </div>
        {notice && (
          <p className="small" role="status">
            {notice}
          </p>
        )}
        <label>
          Username or email
          <input className="field" autoComplete="username" required autoFocus value={login} onChange={(e) => setLogin(e.target.value)} />
        </label>
        <label>
          Password
          <input
            className="field"
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        {problem && (
          <p className="small" role="alert">
            {problem}
          </p>
        )}
        <button type="submit" className="btn btn-primary" disabled={busy}>
          Sign in
        </button>
        <p className="small muted">No account yet? Ask an owner of this server to invite you.</p>
        <details className="in-terminal">
          <summary>Is this a new server?</summary>
          <p className="small muted">
            The first account is <code>admin</code>, unless the setup named another. Its password was set as <code>MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD</code>, mostly in the file{" "}
            <code>.env</code> on the server.
          </p>
        </details>
        <p className="small muted sign-in-script">
          Signing in from a script? Use an API token with the CLI: <code>machinarchy login</code> · <Link to="/cli">Get the CLI</Link>
        </p>
      </form>
      {pathname === "/cli" && <GetCli onClose={() => navigate("/", { replace: true })} />}
    </Doorway>
  );
}
