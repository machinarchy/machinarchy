import { useMutation } from "@tanstack/react-query";
import { useId, useState } from "react";
import { Link } from "react-router";
import { ApiError } from "../api";
import { Dialog } from "./Dialog";

/**
 * A change that the server makes only with a fresh code (ADR-123). It is sent
 * without one first: the refusal says whether a code is needed, and nothing has
 * happened then. Where it is known that one is needed, it is asked for at once. A code goes with one request and is kept nowhere else.
 */
export function useFreshCode(change: (code?: string) => Promise<unknown>, onDone: () => void, known = false) {
  const [code, setCode] = useState("");
  const [asked, setAsked] = useState(known);
  const send = useMutation({
    mutationFn: () => change(code.trim() || undefined),
    onSuccess: onDone,
    onError: (error) => {
      setCode("");
      if (why(error) === "fresh_code_required") setAsked(true);
    },
  });
  const reason = why(send.error);
  return {
    asked,
    /** Asked after a click, the field is what comes next. On a page that shows it from the start, it leaves the focus alone. */
    focus: !known,
    code,
    setCode,
    /** The account has nothing that shows codes: show <FactorNeeded> instead. */
    needsFactor: reason === "fresh_code_needs_second_factor",
    problem:
      !send.error || reason === "fresh_code_required"
        ? ""
        : reason === "second_factor_invalid"
          ? "That code is wrong or was already used. Wait for the next one."
          : send.error.message,
    busy: send.isPending,
    waiting: asked && !code.trim(),
    send: () => send.mutate(),
  };
}

const why = (error: unknown) => (error instanceof ApiError ? error.code : undefined);

/** The field for the code, once the server has asked for one, and what went wrong. */
export function FreshCode({ change }: { change: ReturnType<typeof useFreshCode> }) {
  const id = useId();
  return (
    <>
      {change.asked && (
        <div className="fresh-code">
          <label>
            Code from your authenticator app
            <input
              className="field mono"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={12}
              autoFocus={change.focus}
              aria-describedby={id}
              value={change.code}
              onChange={(e) => change.setCode(e.target.value)}
            />
          </label>
          <p id={id} className="small muted">
            This needs a fresh code, so a stolen session can't do it. A recovery code doesn't work here.
          </p>
        </div>
      )}
      {change.problem && (
        <p className="alert" role="alert">
          {change.problem}
        </p>
      )}
    </>
  );
}

/** For an owner who has not set up a second factor. */
export function FactorNeeded({ what, onClose }: { what: string; onClose: () => void }) {
  const title = "Two-factor sign-in comes first";
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <h2 className="heading">{title}</h2>
      <p>{what} asks for a code from your phone, and you have not set that up yet. It takes about a minute.</p>
      <p className="small muted">Nothing has changed.</p>
      <div className="chips">
        <Link className="btn btn-primary" data-autofocus to="/account/two-factor">
          Set it up
        </Link>
        <button type="button" className="btn btn-ghost" onClick={onClose}>
          Not now
        </button>
      </div>
    </Dialog>
  );
}
