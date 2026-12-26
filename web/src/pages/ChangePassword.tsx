import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { ApiError, api, type PasswordChange } from "../api";
import { useShell } from "../components/Frame";
import { passwordRules, passwordSlip } from "../password";
import { forgetHosts } from "../recent";

// What can be told without the server. Nothing is sent then, so a slip here is
// not counted as a failed sign-in. The server checks all of it again.
const problemWith = (current: string, next: string, again: string): string =>
  passwordSlip(next, again) || (next === current ? "The new password must differ from the current one." : "");

const tokens = (count: number) => (count === 1 ? "1 API token" : `${count} API tokens`);

/** What the sign-in page says after a change. */
function changed({ revokedTokens, liveTokens }: PasswordChange): string {
  let text = "Password changed. Every sign-in of your account was ended, so sign in with the new one.";
  if (revokedTokens > 0) text += ` ${tokens(revokedTokens)} ${revokedTokens === 1 ? "was" : "were"} ended.`;
  if (liveTokens > 0) text += ` ${tokens(liveTokens)} still ${liveTokens === 1 ? "works" : "work"}.`;
  return text;
}

export function ChangePassword({ onChanged }: { onChanged: (notice: string) => void }) {
  const { me } = useShell();
  const queries = useQueryClient();
  const id = useId();
  const currentField = useRef<HTMLInputElement>(null);
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [endTokens, setEndTokens] = useState(false);
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const slip = problemWith(current, next, again);
    setProblem(slip);
    if (slip) return;
    setBusy(true);
    try {
      const change = await api.changePassword(current, next, endTokens);
      forgetHosts();
      onChanged(changed(change));
    } catch (error) {
      setBusy(false);
      if (!(error instanceof ApiError)) {
        setProblem("The server did not answer, so your password may have changed. Sign out, then try the new password first.");
        return;
      }
      setProblem(error.message);
      // The session ended meanwhile: asking who is signed in opens the sign-in page.
      if (error.status === 401) void queries.invalidateQueries({ queryKey: ["me"] });
      if (error.status === 403) {
        setCurrent("");
        currentField.current?.focus();
      }
    }
  };

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Change password</h1>
          <p className="small muted">
            For your account, <strong>{me.username}</strong>, on this server.
          </p>
        </div>
      </header>
      <form className="card password-form" onSubmit={submit}>
        {/* Tells a password manager which account this is. */}
        <input type="text" name="username" autoComplete="username" value={me.username} readOnly hidden />
        <div>
          <label htmlFor={`${id}-current`}>Current password</label>
          <input
            ref={currentField}
            id={`${id}-current`}
            className="field"
            type="password"
            autoComplete="current-password"
            required
            aria-describedby={`${id}-current-hint`}
            value={current}
            onChange={(e) => setCurrent(e.target.value)}
          />
          <p id={`${id}-current-hint`} className="small muted">
            A wrong one counts as a failed sign-in. After several you have to wait.
          </p>
        </div>
        <div>
          <label htmlFor={`${id}-next`}>New password</label>
          <input
            id={`${id}-next`}
            className="field"
            type="password"
            autoComplete="new-password"
            required
            aria-describedby={`${id}-rules`}
            value={next}
            onChange={(e) => setNext(e.target.value)}
          />
          <p id={`${id}-rules`} className="small muted">
            {passwordRules}
          </p>
        </div>
        <div>
          <label htmlFor={`${id}-again`}>New password again</label>
          <input
            id={`${id}-again`}
            className="field"
            type="password"
            autoComplete="new-password"
            required
            value={again}
            onChange={(e) => setAgain(e.target.value)}
          />
        </div>
        <section aria-label="What happens">
          <h2>What happens</h2>
          <ul className="small">
            <li>The change ends every sign-in of your account, on every computer and in the CLI, this one too. You sign in again.</li>
            <li>API tokens keep working, also those a computer got from “stay signed in”, unless you end them here.</li>
            <li>Schedules you made while signed in with your password keep running. Look through them if someone else knew it.</li>
          </ul>
        </section>
        <div>
          <label className="check">
            <input
              type="checkbox"
              checked={endTokens}
              aria-describedby={`${id}-tokens-hint`}
              onChange={(e) => setEndTokens(e.target.checked)}
            />
            Also end my API tokens
          </label>
          <p id={`${id}-tokens-hint`} className="small muted">
            Choose this if someone else may know your password. Every script and computer that uses one of your tokens needs a new one, and
            schedules made with one stop.
          </p>
        </div>
        {problem && (
          <p className="small" role="alert">
            {problem}
          </p>
        )}
        <button type="submit" className="btn btn-primary" disabled={busy}>
          Change password
        </button>
      </form>
    </div>
  );
}
