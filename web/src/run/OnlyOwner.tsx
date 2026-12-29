// The only owner of a workspace releases a held change with a fresh code,
// because nobody else could say yes (ADR-123 §6).
import { useQuery, type UseMutationResult } from "@tanstack/react-query";
import { useId, useState } from "react";
import { Link } from "react-router";
import { api, ApiError } from "../api";
import { FactorNeeded, FreshCode, useFreshCode } from "../components/FreshCode";
import { useShell } from "../components/Frame";
import { may } from "../may";
import { visible } from "../visible";

type Decision = Pick<UseMutationResult<unknown, Error, { id: string }>, "error" | "variables">;

/** The server answered a decision with something about the code: the only owner sees that in the form for it. */
export const aboutCode = (error: unknown) => error instanceof ApiError && /^(fresh_code|second_factor)_/.test(error.code ?? "");

/**
 * Whether the signed-in owner has to confirm this change instead of approving
 * it: they are alone and asked for it, or the server asked them for a code,
 * which it does here for nothing else.
 */
export function useOnlyOwner(id: string, mine: boolean, decision: Decision) {
  const { me } = useShell();
  const members = useQuery({ queryKey: ["members"], queryFn: api.members, enabled: may(me).owner, retry: false });
  const [asked, setAsked] = useState(false);
  if (!asked && decision.variables?.id === id && aboutCode(decision.error)) setAsked(true);
  const alone = may(me).owner && members.data?.filter((member) => member.role === "owner").length === 1;
  return { members: members.data, alone, confirms: asked || (alone && mine) };
}

export function OnlyOwner({
  confirm,
  mine,
  disabled,
  action = "Confirm and run",
  onReject,
  rejectLabel,
  word,
}: {
  confirm: (code?: string) => Promise<unknown>;
  mine: boolean;
  /** Not everything it would do is on the page. */
  disabled: boolean;
  action?: string;
  /** Turns it down instead; the page cannot always. */
  onReject?: () => void;
  rejectLabel?: string;
  /** To be typed too, where the change gives root. */
  word?: string;
}) {
  const [closed, setClosed] = useState(false);
  const change = useFreshCode(confirm, () => undefined, true);
  const [typed, setTyped] = useState("");
  const named = word === undefined || typed === word;
  const title = useId();
  return (
    <form
      className="only-owner"
      aria-labelledby={title}
      onSubmit={(e) => {
        e.preventDefault();
        if (!named) return;
        setClosed(false);
        change.send();
      }}
    >
      <p id={title}>
        {mine
          ? "You are the only owner, so nobody else can say yes. Confirm it yourself with a fresh code."
          : "You are the only owner and set up the account that asked, so this is yours to confirm, with a fresh code."}
      </p>
      {word !== undefined && (
        <label>
          Type <span className="mono">{visible(word)}</span> to confirm
          <input className="field mono" autoComplete="off" autoCapitalize="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
        </label>
      )}
      <FreshCode change={change} />
      <div className="chips decide">
        <button type="submit" className="btn btn-primary" disabled={disabled || !named || change.waiting || change.busy}>
          {action}
        </button>
        {onReject && (
          <button type="button" className="btn btn-ghost" disabled={change.busy} onClick={onReject}>
            {rejectLabel}
          </button>
        )}
      </div>
      <p className="small muted">
        The history will say <strong className="ink">confirmed by the only owner</strong>, not approved. <Link to="/settings/members">Invite a second owner</Link>, and this
        goes away: then they decide.
      </p>
      {change.needsFactor && !closed && <FactorNeeded what="Confirming a change alone" onClose={() => setClosed(true)} />}
    </form>
  );
}
