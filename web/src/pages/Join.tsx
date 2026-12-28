import { useEffect, useId, useState, type FormEvent } from "react";
import { Link } from "react-router";
import { ApiError, api, type Me } from "../api";
import { passwordRules, passwordSlip } from "../password";
import { Doorway } from "./SignIn";

/** The address an invited person opens. The token stands behind "#", which a browser never sends to a server. */
export const joinLink = (username: string, token: string) => `${window.location.origin}/join#${new URLSearchParams({ name: username, token })}`;

/** Where an invitation leads: choose a password, and you are in. Nobody has to be signed in. */
export function Join(props: { me?: Me; onJoined: () => void }) {
  const [opened, setOpened] = useState(() => ({ link: window.location.hash.slice(1), count: 0 }));
  useEffect(() => {
    // It lets one person in, so it does not stay in the address bar.
    const hide = () => window.history.replaceState(window.history.state, "", window.location.pathname);
    // Another link in the same tab changes only the part behind "#", and the page is not loaded again.
    const another = () => {
      const link = window.location.hash.slice(1);
      if (!link) return;
      setOpened(({ count }) => ({ link, count: count + 1 }));
      hide();
    };
    hide();
    window.addEventListener("hashchange", another);
    return () => window.removeEventListener("hashchange", another);
  }, []);
  return <Invitation key={opened.count} link={new URLSearchParams(opened.link)} {...props} />;
}

function Invitation({ link, me, onJoined }: { link: URLSearchParams; me?: Me; onJoined: () => void }) {
  const id = useId();
  const token = link.get("token") ?? "";
  // An invitation by email has no name in it: the person chooses one.
  const name = link.get("name") ?? "";
  const [username, setUsername] = useState(name);
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [problem, setProblem] = useState("");
  const [state, setState] = useState<"open" | "busy" | "ended" | "ready">("open");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (state === "busy") return;
    const slip = passwordSlip(password, again);
    setProblem(slip);
    if (slip) return;
    setState("busy");
    try {
      await api.join(token, username.trim(), password);
    } catch (error) {
      const ended = error instanceof ApiError && error.status === 404;
      setState(ended ? "ended" : "open");
      setProblem(error instanceof ApiError ? error.message : "The server did not answer. Try again; if it then says that the link was used, sign in with your new password.");
      return;
    }
    // The account is there now, whatever happens to this sign-in.
    setState("ready");
    await api.login(username.trim(), password).then(onJoined, () => {});
  };

  const signIn = (
    <Link to="/" className="btn">
      Go to sign in
    </Link>
  );
  const says = (title: string, text: string, action = signIn) => (
    <section className="join-says">
      <h1 className="title">{title}</h1>
      <p>{text}</p>
      {action}
    </section>
  );

  return (
    <Doorway>
      {state === "ready" ? (
        says("Your account is ready", "Sign in with your username and the password you chose.")
      ) : me ? (
        says(
          `You are signed in as ${me.username}`,
          "This link makes an account for a new person. If that is you, sign out first and open the link again.",
          <Link to="/hosts" className="btn">
            Go to Hosts
          </Link>,
        )
      ) : !token ? (
        says("This link is not complete", "A part of it was lost on the way. Copy the whole link again, or ask the owner who sent it for a new one.")
      ) : state === "ended" ? (
        says("This link does not work any more", "It was used already, a newer one took its place, or its time is over. Ask the owner who sent it for a new one.")
      ) : (
        <form onSubmit={submit}>
          <div>
            <h1 className="title">Welcome to Machinarchy</h1>
            <p className="small muted">
              You are invited to <code>{window.location.host}</code>. Choose {name ? "a password" : "a username and a password"}, and you are in.
            </p>
          </div>
          <label>
            Your username
            <input
              className="field"
              autoComplete="username"
              autoCapitalize="off"
              spellCheck={false}
              required
              maxLength={64}
              readOnly={!!name}
              autoFocus={!name}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </label>
          <label>
            Password
            <input
              className="field"
              type="password"
              autoComplete="new-password"
              required
              autoFocus={!!name}
              aria-describedby={`${id}-rules`}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </label>
          <p id={`${id}-rules`} className="small muted">
            {passwordRules}
          </p>
          <label>
            Password again
            <input className="field" type="password" autoComplete="new-password" required value={again} onChange={(e) => setAgain(e.target.value)} />
          </label>
          {problem && (
            <p className="small" role="alert">
              {problem}
            </p>
          )}
          <button type="submit" className="btn btn-primary" disabled={state === "busy"}>
            Create my account
          </button>
        </form>
      )}
    </Doorway>
  );
}
