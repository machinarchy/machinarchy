import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { ApiError, api, type SignInSession } from "../api";
import { Ago } from "../components/Ago";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Lines, Skeleton } from "../components/Skeleton";
import { Table } from "../components/Table";
import { forgetHosts } from "../recent";
import { visible } from "../visible";
import { ChangePassword } from "./ChangePassword";

/** The person's own account: the password, and where it is signed in. onSignedOut opens the sign-in page with a line that says why. */
export function Account({ onSignedOut }: { onSignedOut: (notice: string) => void }) {
  const { me } = useShell();
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Your account</h1>
          <p className="small muted">
            <strong>{me.username}</strong>, on this server. <Link to="/settings/members">{me.role === "owner" ? "Who may do what" : "What you may do"}</Link>
          </p>
        </div>
      </header>
      <div className="account">
        <ChangePassword onChanged={onSignedOut} />
        <SignIns onSignedOut={onSignedOut} />
      </div>
    </div>
  );
}

const madeWith = (session: SignInSession) => (session.client ? visible(session.client) : "Unknown");

function SignIns({ onSignedOut }: { onSignedOut: (notice: string) => void }) {
  const queries = useQueryClient();
  const [asking, setAsking] = useState(false);
  const sessions = useQuery({ queryKey: ["sessions"], queryFn: api.sessions, retry: false });
  const leave = (notice: string) => {
    forgetHosts();
    onSignedOut(notice);
  };
  const end = useMutation({
    mutationFn: (session: SignInSession) => api.endSession(session.id),
    onSuccess: (_, session) => {
      if (session.current) leave("You signed out.");
    },
    onSettled: (_, error, session) => {
      if (error || !session.current) void queries.invalidateQueries({ queryKey: ["sessions"] });
      // This sign-in ended meanwhile: asking who is signed in opens the sign-in page.
      if (error instanceof ApiError && error.status === 401) void queries.invalidateQueries({ queryKey: ["me"] });
    },
  });
  // One that is gone already is what was asked for.
  const problem = end.error instanceof ApiError && end.error.status === 404 ? null : end.error;
  return (
    <section className="sign-ins" aria-label="Where you're signed in">
      <h2 className="heading">Where you're signed in</h2>
      {sessions.error && <Failure title="Couldn't load your sign-ins" error={sessions.error} onRetry={() => void sessions.refetch()} />}
      {sessions.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60]} />
          </div>
        </Skeleton>
      )}
      {problem && (
        <p className="alert" role="alert">
          {problem.message}
        </p>
      )}
      {sessions.data && (
        <>
          <Table label="Where you're signed in">
            <thead>
              <tr>
                <th scope="col">Signed in with</th>
                <th scope="col">Address</th>
                <th scope="col">Since</th>
                <th scope="col">
                  <span className="sr">Sign out</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {sessions.data.map((session) => (
                <tr key={session.id}>
                  <td>
                    {madeWith(session)}
                    {session.current && <div className="small this-browser">This browser</div>}
                  </td>
                  <td className="mono small">{session.clientIp ? visible(session.clientIp) : "Unknown"}</td>
                  <td>
                    <Ago at={session.createdAt} />
                  </td>
                  <td className="end">
                    <button
                      type="button"
                      className="btn btn-ghost btn-sm nowrap"
                      aria-label={`Sign out ${madeWith(session)}${session.clientIp ? `, ${visible(session.clientIp)}` : ""}`}
                      disabled={end.isPending}
                      onClick={() => end.mutate(session)}
                    >
                      Sign out
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
          <p className="small muted">
            Something here you don't know? Sign it out and change your password. API tokens are not in this list, also those a computer got from “stay signed in”: an owner sees theirs with{" "}
            <code>machinarchy tokens</code>.
          </p>
          <button type="button" className="btn" onClick={() => setAsking(true)}>
            Sign out everywhere
          </button>
        </>
      )}
      {asking && <Everywhere onClose={() => setAsking(false)} onDone={() => leave("Every sign-in of your account was ended, on every computer. API tokens still work.")} />}
    </section>
  );
}

function Everywhere({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const all = useMutation({ mutationFn: api.endAllSessions, onSuccess: onDone });
  const title = "Sign out everywhere?";
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <h2 className="heading">{title}</h2>
      <p>Every sign-in of your account ends, in every browser and in the CLI, this one too. You sign in again. API tokens keep working.</p>
      {all.error && (
        <p className="alert" role="alert">
          {all.error.message}
        </p>
      )}
      <div className="chips">
        <button type="button" className="btn btn-primary" disabled={all.isPending} onClick={() => all.mutate()}>
          Sign out everywhere
        </button>
        <button type="button" className="btn btn-ghost" data-autofocus onClick={onClose}>
          Cancel
        </button>
      </div>
    </Dialog>
  );
}
