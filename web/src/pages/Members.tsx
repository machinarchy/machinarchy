import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { Link } from "react-router";
import { api, ApiError, type Me, type Member, type MemberLink } from "../api";
import { Ago } from "../components/Ago";
import { CopyButton } from "../components/CopyButton";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { FactorNeeded, FreshCode, useFreshCode } from "../components/FreshCode";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { firstDay, mayApproveFrom } from "../people";
import { quote } from "../run/shared";
import { visible } from "../visible";
import { joinLink } from "./Join";
import { may } from "../may";
import { OwnRights, WhoMayDoWhat } from "./Rights";

const roles = [
  { value: "reader", name: "Reader", may: "Looks at hosts and runs. Changes nothing." },
  { value: "operator", name: "Operator", may: "Also runs commands and applies plans." },
  { value: "owner", name: "Owner", may: "Also invites people, manages keys and rules, and says yes to changes." },
];
// Where the server lets readers ask (ADR-139), they still start nothing alone.
const READER_ASKS = "Looks at hosts and runs. Can ask an owner to run a command, and starts nothing alone.";
const rolesFor = (me: Me) => roles.map((r) => (r.value === "reader" && me.runRequests ? { ...r, may: READER_ASKS } : r));
const roleName = (role: string) => roles.find((r) => r.value === role)?.name ?? role;

const time = (at: string) => new Date(at).toLocaleString(undefined, { weekday: "long", hour: "2-digit", minute: "2-digit" });

/** Who may sign in and what they may do (ADR-130). It sends what `machinarchy members` sends; every rule is the server's. */
export function Members() {
  const { me } = useShell();
  const queries = useQueryClient();
  const owner = may(me).owner;
  const members = useQuery({
    queryKey: ["members"],
    queryFn: api.members,
    enabled: owner,
    retry: false,
    // Somebody was sent a link: the page shows it when they have joined.
    refetchInterval: (query) => (query.state.data?.some((m) => m.pending) ? 15_000 : false),
  });
  const invitations = useQuery({ queryKey: ["invitations"], queryFn: api.invitations, enabled: owner, retry: false });
  const [link, setLink] = useState<MemberLink>();
  const [change, setChange] = useState<{ member: Member; role: string }>();
  const [removing, setRemoving] = useState<Member>();
  const [helping, setHelping] = useState<Member>();
  const again = useMutation({
    mutationFn: (member: Member) => api.newMemberLink(member.id),
    // The answer names nobody, and the link works only with this username.
    onSuccess: (made, { username, role }) => setLink({ ...made, username, role }),
  });
  const revoke = useMutation({ mutationFn: api.revokeInvitation, onSettled: () => void queries.invalidateQueries({ queryKey: ["invitations"] }) });

  const changed = () => {
    void queries.invalidateQueries({ queryKey: ["members"] });
    void queries.invalidateQueries({ queryKey: ["rights"] });
    // One's own role may have changed.
    void queries.invalidateQueries({ queryKey: ["me"] });
  };
  const head = (
    <header className="page-head">
      <div>
        <h1 className="title">Members</h1>
        <p className="small muted">Who can sign in to this server, and what they may do.</p>
      </div>
    </header>
  );
  if (!owner) return <OwnRights />;

  const list = members.data ?? [];
  const owners = list.filter((m) => m.role === "owner").length;
  const problem = again.error ?? revoke.error;

  return (
    <div className="page">
      {head}
      {members.error && <Failure title="Couldn't load the members" error={members.error} onRetry={() => void members.refetch()} />}
      {problem && (
        <p className="alert" role="alert">
          {problem.message}
        </p>
      )}
      <div className="members">
        <div className="members-main">
          {members.isPending && (
            <Skeleton>
              <div className="card skel-block">
                <Lines widths={[40, 60, 50]} />
              </div>
            </Skeleton>
          )}
          {members.data && (
            <ul className="card people" aria-label="Members">
              {list.map((m) => {
                const last = m.role === "owner" && owners === 1;
                const name = visible(m.username);
                return (
                  <li key={m.id}>
                    <span className="mx-menu-avatar" aria-hidden="true">
                      {m.username.slice(0, 1).toUpperCase()}
                    </span>
                    <div className="people-who">
                      <strong>{name}</strong>
                      {m.id === me.id && " (you)"}
                      {m.pending && <Lamp state="attention" label="Has not joined yet" />}
                      {m.role === "owner" && !m.pending && m.secondFactor === false && <Lamp state="attention" label="No two-factor sign-in" />}
                      <span className="small muted">
                        {[m.email && visible(m.email), ...(m.environmentRoles ?? []).map((r) => `${r.role} in ${visible(r.environment)}`)].filter(Boolean).map((about) => `${about} · `)}
                        {m.createdAt && (
                          <span className="nowrap">
                            added <Ago at={m.createdAt} />
                          </span>
                        )}
                      </span>
                    </div>
                    <select
                      className="field"
                      aria-label={`Role of ${name}`}
                      value={m.role}
                      disabled={last}
                      title={last ? "The only owner. Make somebody else an owner first." : undefined}
                      onChange={(e) => setChange({ member: m, role: e.target.value })}
                    >
                      {roles.map((r) => (
                        <option key={r.value} value={r.value} disabled={r.value === "owner" && m.pending}>
                          {r.name}
                          {r.value === "owner" && m.pending ? ", when they have joined" : ""}
                        </option>
                      ))}
                    </select>
                    <div className="people-do">
                      {m.pending && (
                        <button type="button" className="btn btn-sm" disabled={again.isPending} aria-label={`New link for ${name}`} onClick={() => again.mutate(m)}>
                          New link
                        </button>
                      )}
                      {m.secondFactor && m.id !== me.id && (
                        <button type="button" className="btn btn-ghost btn-sm" aria-label={`Remove the second factor of ${name}`} onClick={() => setHelping(m)}>
                          Lost their phone
                        </button>
                      )}
                      {m.role === "owner" && m.id === me.id && m.secondFactor === false && (
                        <Link to="/account/two-factor" className="btn btn-sm">
                          Set it up
                        </Link>
                      )}
                      {!last && (
                        <button type="button" className="btn btn-ghost btn-sm" aria-label={`Remove ${name}`} onClick={() => setRemoving(m)}>
                          Remove
                        </button>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
          {owners === 1 && (
            <p className="small muted">
              You are the only owner, so nobody else can say yes to a change you ask for: you confirm it with a fresh code. Invite someone, and make them an owner when they have joined
              {firstDay(list) ? ". People added on a server's first day can approve each other's changes at once; later each new one waits 7 days." : "."}
            </p>
          )}
          {!!invitations.data?.length && (
            <section aria-label="Invited by email">
              <h2 className="heading">Invited by email</h2>
              <ul className="card people">
                {invitations.data.map((i) => (
                  <li key={i.id} className="people-mail">
                    <div className="people-who">
                      <strong>{visible(i.email)}</strong>
                      <span className="small muted">
                        {roleName(i.role)}
                        {i.invitedBy && ` · by ${visible(i.invitedBy)}`} · works until {time(i.expiresAt)}
                      </span>
                    </div>
                    <button type="button" className="btn btn-ghost btn-sm" aria-label={`Take back the invitation of ${visible(i.email)}`} disabled={revoke.isPending} onClick={() => revoke.mutate(i.id)}>
                      Take back
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}
          {members.data && <WhoMayDoWhat />}
          <InTerminal commands={["machinarchy members", "machinarchy rights --env production", "machinarchy members add NAME --role operator", "machinarchy members env NAME ENVIRONMENT operator", "machinarchy members invite EMAIL --role operator"]} />
        </div>
        <Invite
          onInvited={(made) => {
            setLink(made);
            changed();
          }}
        />
      </div>
      {link && <SendLink link={link} onClose={() => setLink(undefined)} />}
      {change && <ChangeRole {...change} self={change.member.id === me.id} early={firstDay(list)} onChanged={changed} onClose={() => setChange(undefined)} />}
      {helping && <RemoveFactor member={helping} onChanged={changed} onClose={() => setHelping(undefined)} />}
      {removing && <Remove member={removing} self={removing.id === me.id} onChanged={changed} onClose={() => setRemoving(undefined)} />}
    </div>
  );
}

function Invite({ onInvited }: { onInvited: (link: MemberLink) => void }) {
  const id = useId();
  const [name, setName] = useState("");
  const [role, setRole] = useState("operator");
  const { me } = useShell();
  const invite = useMutation({
    mutationFn: () => api.addMember(name.trim(), role),
    onSuccess: (made) => {
      setName("");
      onInvited(made);
    },
  });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    invite.mutate();
  };
  return (
    <form className="card invite" aria-label="Invite someone" onSubmit={submit}>
      <h2 className="heading">Invite someone</h2>
      <label>
        Username
        <input
          className="field"
          required
          maxLength={64}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          placeholder="olena"
          aria-describedby={`${id}-name`}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </label>
      <p id={`${id}-name`} className="small muted">
        They sign in with it. No spaces and no @.
      </p>
      <div className="invite-roles" role="radiogroup" aria-label="Role">
        {rolesFor(me).map((r) => (
          <label key={r.value} className={role === r.value ? "choice on" : "choice"}>
            <input type="radio" name={`${id}-role`} value={r.value} checked={role === r.value} disabled={r.value === "owner"} onChange={() => setRole(r.value)} />
            <span>
              <strong>{r.name}</strong>
              <span className="small muted">{r.value === "owner" ? "Give it in the list, when they have joined. Only owners say yes to changes." : r.may}</span>
            </span>
          </label>
        ))}
      </div>
      {invite.error && (
        <p className="alert" role="alert">
          {invite.error.message}
        </p>
      )}
      <button type="submit" className="btn btn-primary" disabled={invite.isPending}>
        Make a link
      </button>
      <p className="small muted">You send the link yourself. They choose their own password.</p>
    </form>
  );
}

/** The link, the only time anybody sees it. */
function SendLink({ link, onClose }: { link: MemberLink; onClose: () => void }) {
  const name = visible(link.username ?? "");
  const address = joinLink(link.username ?? "", link.token);
  return (
    <Dialog label={`Send this link to ${name}`} className="modal" onClose={onClose}>
      <header className="modal-head">
        <h2 className="heading">Send this link to {name}</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <p>
        {name} opens it, chooses a password and is in as {roleName(link.role ?? "").toLowerCase()}.
      </p>
      <p className="get-command get-link" tabIndex={0} aria-label="The link">
        {address}
      </p>
      <CopyButton text={address} label="Copy the link" primary copied="Now send it.">
        {`It works once, until ${time(link.expiresAt)}.`}
      </CopyButton>
      <ul className="small">
        <li>You see it only now. If it gets lost, make a new one in the list.</li>
        <li>Whoever opens it first gets the account, so send it where only {name} reads it.</li>
      </ul>
      <div className="chips">
        <button type="button" className="btn" onClick={onClose}>
          Done
        </button>
      </div>
    </Dialog>
  );
}

function ChangeRole({ member, role, self, early, onChanged, onClose }: { member: Member; role: string; self: boolean; early: boolean; onChanged: () => void; onClose: () => void }) {
  const name = visible(member.username);
  const set = useFreshCode(
    (code) => api.setMemberRole(member.id, role, code),
    () => {
      onChanged();
      onClose();
    },
  );
  const to = rolesFor(useShell().me).find((r) => r.value === role)!;
  const title = self ? `Change your own role to ${role}?` : `Make ${name} ${role === "reader" ? "a reader" : `an ${role}`}?`;
  if (set.needsFactor) return <FactorNeeded what="Making somebody an owner" onClose={onClose} />;
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <h2 className="heading">{title}</h2>
      <p>
        {to.name}: {to.may.charAt(0).toLowerCase() + to.may.slice(1)}
      </p>
      {role === "owner" && (
        <p>
          {early
            ? `This is the server's first day, so ${name} can say yes to your changes at once.`
            : `${name} can say yes to your changes from ${mayApproveFrom()}. The 7 days keep one person from approving with a second account.`}
        </p>
      )}
      {self && <p className="alert">You stop being an owner, and only another owner can change that back.</p>}
      <form
        className="modal-form"
        onSubmit={(event) => {
          event.preventDefault();
          set.send();
        }}
      >
        <FreshCode change={set} />
        <div className="chips">
          <button type="submit" className="btn btn-primary" data-autofocus disabled={set.busy || set.waiting}>
            Change the role
          </button>
          <button type="button" className="btn btn-ghost" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
      <InTerminal commands={[`machinarchy members role ${quote(member.username)} ${role}`]} />
    </Dialog>
  );
}

/** For somebody who lost the phone and the recovery codes. */
function RemoveFactor({ member, onChanged, onClose }: { member: Member; onChanged: () => void; onClose: () => void }) {
  const name = visible(member.username);
  const remove = useFreshCode(
    (code) => api.removeMemberSecondFactor(member.id, code),
    () => {
      onChanged();
      onClose();
    },
  );
  const title = `Remove the second factor of ${name}?`;
  if (remove.needsFactor) return <FactorNeeded what="Removing somebody's second factor" onClose={onClose} />;
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <h2 className="heading">{title}</h2>
      <p>For the day the phone and the recovery codes are both gone. {name} is signed out everywhere, and the password alone signs in until they set up a new one.</p>
      <p>Ask {name} in person or by phone first. A message alone may come from somebody who has the password.</p>
      <form
        className="modal-form"
        onSubmit={(event) => {
          event.preventDefault();
          remove.send();
        }}
      >
        <FreshCode change={remove} />
        <div className="chips">
          <button type="submit" className="btn btn-danger" data-autofocus disabled={remove.busy || remove.waiting}>
            Remove it
          </button>
          <button type="button" className="btn btn-ghost" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function Remove({ member, self, onChanged, onClose }: { member: Member; self: boolean; onChanged: () => void; onClose: () => void }) {
  const name = visible(member.username);
  const [typed, setTyped] = useState("");
  const remove = useMutation({
    mutationFn: () => api.removeMember(member.id),
    onSuccess: () => {
      onChanged();
      onClose();
    },
    // Removed by somebody else meanwhile: the list says so.
    onError: (error) => error instanceof ApiError && error.status === 404 && onChanged(),
  });
  const title = self ? "Remove yourself?" : `Remove ${name}?`;
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <h2 className="heading">{title}</h2>
      <p>
        {member.pending ? (
          `${name} has not joined yet. The link stops working at once.`
        ) : (
          <>
            {self ? "You" : name} can sign in but {self ? "see" : "sees"} nothing any more, and {self ? "your" : "their"} API tokens stop working at once. Runs and the audit trail keep the name.
          </>
        )}
      </p>
      <form
        className="modal-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (typed === member.username) remove.mutate();
        }}
      >
        <label>
          <span>
            Type <span className="mono">{name}</span> to confirm
          </span>
          <input className="field mono" data-autofocus autoComplete="off" autoCapitalize="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
        </label>
        {remove.error && (
          <p className="alert" role="alert">
            {remove.error.message}
          </p>
        )}
        <div className="chips">
          <button type="submit" className="btn btn-danger" disabled={typed !== member.username || remove.isPending}>
            Remove
          </button>
          <button type="button" className="btn btn-ghost" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
      <InTerminal commands={[`machinarchy members remove ${quote(member.username)}`]} />
    </Dialog>
  );
}
