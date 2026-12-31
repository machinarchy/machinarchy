import { useState, useSyncExternalStore, type FormEvent, type ReactNode } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { ApiError, api, type PreviousSignIn } from "../api";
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

export function SignIn({ notice, onSignedIn }: { notice?: string; onSignedIn: (previous?: PreviousSignIn) => void }) {
  const [login, setLogin] = useState("");
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  // The password was right, and the account has a second factor.
  const [asking, setAsking] = useState<"code" | "recovery">();
  const [code, setCode] = useState("");
  const { pathname } = useLocation();
  const navigate = useNavigate();

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setProblem("");
    try {
      onSignedIn(await api.login(login, password, asking && code));
    } catch (error) {
      const why = error instanceof ApiError ? error.code : "";
      setCode("");
      if (why === "second_factor_required") setAsking(asking ?? "code");
      else setProblem(why === "second_factor_invalid" ? "invalid" : why === "second_factor_locked" ? "stopped" : (error as Error).message);
      if (why === "second_factor_locked") setAsking("recovery");
    } finally {
      setBusy(false);
    }
  };

  const to = (step?: "code" | "recovery") => {
    setAsking(step);
    setCode("");
    setProblem("");
    if (!step) setPassword("");
  };
  if (asking)
    return (
      <Doorway>
        <SecondStep login={login} recovery={asking === "recovery"} code={code} problem={problem} busy={busy} onCode={setCode} onSubmit={submit} onStep={to} />
      </Doorway>
    );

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

interface Step {
  login: string;
  recovery: boolean;
  code: string;
  problem: string;
  busy: boolean;
  onCode: (code: string) => void;
  onSubmit: (event: FormEvent) => void;
  onStep: (step?: "code" | "recovery") => void;
}

/** The code after a right password: 6 digits of the app, or a recovery code. */
function SecondStep({ login, recovery, code, problem, busy, onCode, onSubmit, onStep }: Step) {
  const wrong = recovery ? "That code didn't work. Each one works once: try the next on your list." : "That code didn't work. It changes every 30 seconds: type the one you see now. If the app is right, check that the phone's clock is.";
  const link = (text: string, step?: "code" | "recovery") => (
    <button type="button" className="link" onClick={() => onStep(step)}>
      {text}
    </button>
  );
  return (
    <form onSubmit={onSubmit} key={recovery ? "recovery" : "code"}>
      <div>
        <h1 className="title">{recovery ? "Use a recovery code" : "One more step"}</h1>
        <p className="small muted">
          {recovery ? (
            "One of the 10 you got when you turned two-factor sign-in on. Each works once."
          ) : (
            <>
              Your authenticator app shows 6 digits for <code>{window.location.host}</code>.
            </>
          )}
        </p>
      </div>
      {problem && (
        <p className="alert small" role="alert">
          {problem === "invalid" ? wrong : problem === "stopped" ? "Too many wrong codes were entered for this account, so codes from the app are stopped for up to 24 hours. A recovery code still signs you in. If that was not you, change your password next: whoever did it knows it." : problem}
        </p>
      )}
      <label>
        {recovery ? "Recovery code" : "Code"}
        <input
          className="field mono factor-code"
          inputMode={recovery ? "text" : "numeric"}
          autoComplete={recovery ? "off" : "one-time-code"}
          autoCapitalize="off"
          spellCheck={false}
          required
          autoFocus
          maxLength={recovery ? 40 : 7}
          value={code}
          onChange={(e) => onCode(e.target.value)}
        />
      </label>
      <button type="submit" className="btn btn-primary" disabled={busy}>
        Sign in
      </button>
      {recovery ? (
        <>
          <p className="small muted">Next you can set up the new phone in your account menu, under Two-factor sign-in. The old one stops working then.</p>
          <p className="small">{link("Back to the 6 digits", "code")}</p>
          <details className="in-terminal">
            <summary>No codes either?</summary>
            <p className="small muted">
              Another owner can remove your second factor under Settings, Members. If you are the only owner, run <code>reset-second-factor {login.includes("@") ? "USERNAME" : login}</code> with the server program, on the server itself.
            </p>
          </details>
        </>
      ) : (
        <p className="small">
          <span className="muted">No phone with you?</span> {link("Use a recovery code", "recovery")}
        </p>
      )}
      <p className="small">
        <span className="muted">You are signing in as</span> <strong>{login}</strong>. {link("Somebody else?")}
      </p>
      {!recovery && <p className="small muted">After 10 wrong codes in 24 hours, codes stop for this account for the rest of that time. A recovery code still works.</p>}
    </form>
  );
}
