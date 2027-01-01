// Which key Machinarchy signs in with: one that is there already, or a new one,
// from the same place (owner, 2026-12-25). A private key never goes through the
// browser: the server makes it, or the CLI sends it (ADR-108, ADR-110 §4).
import { useMutation, useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { api, type AccessProfile, type GeneratedProfile } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { Spinner } from "../components/Spinner";
import { quote } from "../run/shared";
import { useMay } from "../may";

// installCommand is the one command ADR-108 §2 shows, as the CLI prints it.
export function installCommand(publicKey: string): string {
  return `umask 077 && mkdir -p ~/.ssh && echo ${quote(publicKey)} >> ~/.ssh/authorized_keys`;
}

const methods: Record<string, string> = { "private-key": "an SSH key", password: "a password" };

export function KeyPicker({
  profiles,
  value,
  onChange,
  onNew,
  onRefresh,
}: {
  profiles: AccessProfile[];
  value: AccessProfile | undefined;
  onChange: (id: string) => void;
  onNew: () => void;
  onRefresh: () => void;
}) {
  const detail = useQuery({ queryKey: ["access-profile", value?.id], queryFn: () => api.accessProfile(value!.id), enabled: !!value, retry: false });
  const { spec, publicKey, fingerprint } = detail.data ?? {};
  return (
    <div className="key-picker">
      <label htmlFor="key-picker">Key</label>
      <div className="key-row">
        <select id="key-picker" className="field mono" value={value?.id ?? ""} onChange={(e) => onChange(e.target.value)}>
          {profiles.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <button type="button" className="icon-button" aria-label="Read the keys again" title="Read the keys again" onClick={onRefresh}>
          <Icon name="refresh" />
        </button>
        <button type="button" className="btn" onClick={onNew}>
          <Icon name="plus" size={14} />
          New key
        </button>
      </div>
      <p className="small muted">
        {spec?.username ? (
          <>
            Signs in as <span className="mono ink">{spec.username}</span> with {methods[spec.authenticationMethod ?? ""] ?? "this entry"}.
          </>
        ) : (
          "How Machinarchy signs in to the machine."
        )}
        {fingerprint && (
          <>
            {" "}
            Fingerprint <span className="mono">{fingerprint}</span>
          </>
        )}
      </p>
      {publicKey && (
        <details className="in-terminal">
          <summary>Is its public half on the machine? Show the command that puts it there</summary>
          <CopyCommand command={installCommand(publicKey)} />
        </details>
      )}
    </div>
  );
}

export interface KeyDraft {
  own: boolean;
  user: string;
  /** Until something is typed here, the name follows the user. */
  name?: string;
}
export const noDraft: KeyDraft = { own: false, user: "" };

/**
 * A new key. The server makes it and keeps the private half, or the person adds
 * a file of their own with the CLI. known are the names that exist already, so
 * that the one the CLI adds is noticed.
 */
export function NewKey({
  draft,
  onDraft,
  made,
  known,
  onMade,
  onDone,
  onRefresh,
  onBack,
}: {
  /** What is typed, kept by the caller so that Back loses nothing. */
  draft: KeyDraft;
  onDraft: (draft: KeyDraft) => void;
  made: GeneratedProfile | null;
  known: AccessProfile[];
  onMade: (profile: GeneratedProfile) => void;
  onDone: (id?: string) => void;
  onRefresh: () => void;
  onBack?: () => void;
}) {
  const owner = useMay().owner;
  const { own, user, name: typedName } = draft;
  const setOwn = (own: boolean) => onDraft({ ...draft, own });
  const setUser = (user: string) => onDraft({ ...draft, user });
  const setName = (name: string) => onDraft({ ...draft, name });
  const name = typedName ?? (user.trim() ? `${user.trim()}-key` : "");
  const create = useMutation({
    mutationFn: () =>
      api.createKeyProfile({
        name: name.trim(),
        spec: { connectorKind: "ssh", enabled: true, username: user.trim(), authenticationMethod: "private-key", hostKeyPolicy: "approve" },
        generateKey: true,
      }),
    onSuccess: onMade,
  });

  // While the person is in the terminal, the list is read again until their key is there.
  const before = useRef(new Set(known.map((p) => p.id)));
  const added = known.find((p) => !before.current.has(p.id));
  useEffect(() => {
    if (!own || made) return;
    const timer = setInterval(onRefresh, 3_000);
    return () => clearInterval(timer);
  }, [own, made, onRefresh]);
  useEffect(() => {
    if (own && added) onDone(added.id);
  }, [own, added, onDone]);

  if (made) {
    return (
      <>
        <p>
          <span className="mono">{made.name}</span> is made. Put its public half on the machine. Run this there, signed in as{" "}
          <span className="mono">{user.trim()}</span>:
        </p>
        <CopyCommand command={installCommand(made.publicKey)} />
        <p className="small muted">
          Fingerprint <span className="mono">{made.fingerprint}</span>. Machinarchy keeps the private key and never shows it.
        </p>
        <div className="chips">
          <button type="button" className="btn btn-primary" onClick={() => onDone(made.id)}>
            Continue to add the host
          </button>
        </div>
      </>
    );
  }
  if (!owner) return <p>There is no key yet. An owner can make one.</p>;

  const badUser = /\s/.test(user.trim());
  const badName = /\s/.test(name.trim());
  const ready = user.trim() !== "" && name.trim() !== "" && !badUser && !badName;
  const cli = `machinarchy access add ${name.trim() && !badName ? quote(name.trim()) : "NAME"} --how ssh-key --user ${quote(user.trim() || "USER")}`;
  return (
    <form
      className="modal-form"
      onSubmit={(event) => {
        event.preventDefault();
        if (!own && ready && !create.isPending) create.mutate();
      }}
    >
      <div className="choices" role="radiogroup" aria-label="Where the key comes from">
        <label className={own ? "choice" : "choice on"}>
          <input type="radio" name="key-from" checked={!own} onChange={() => setOwn(false)} />
          <span>
            <strong>Machinarchy makes it</strong>
            <span className="small muted">Recommended. The private half stays in the server and is never shown.</span>
          </span>
        </label>
        <label className={own ? "choice on" : "choice"}>
          <input type="radio" name="key-from" checked={own} onChange={() => setOwn(true)} />
          <span>
            <strong>Use a key you already have</strong>
            <span className="small muted">From a file on your computer. You add it in the terminal, so it never goes through the browser.</span>
          </span>
        </label>
      </div>
      <div className="two">
        <label>
          User name on the machine
          <input className="field mono" data-autofocus autoFocus={known.length > 0} value={user} onChange={(e) => setUser(e.target.value)} />
          <span className="muted">{badUser ? "A user name has no spaces." : "The account Machinarchy signs in as."}</span>
        </label>
        <label>
          Key name
          <input className="field mono" value={name} onChange={(e) => setName(e.target.value)} />
          <span className="muted">{badName ? "A name has no spaces." : "How you'll find it for the next host."}</span>
        </label>
      </div>
      {create.error && (
        <p className="alert" role="alert">
          {create.error.message}
        </p>
      )}
      {/* The page never takes a private key, so for one of your own the command is the only way. */}
      {own ? <CopyCommand label="Run this on your computer:" command={`${cli} --key-file ~/.ssh/id_ed25519`} /> : <InTerminal commands={[`${cli} --generate-key`]} />}
      {own && <Spinner size="sm" label="Waiting for the key. It is picked by itself as soon as it is here." />}
      {(!own || onBack) && (
        <div className="chips">
          {!own && (
            <button type="submit" className="btn btn-primary" disabled={!ready || create.isPending}>
              Create key
            </button>
          )}
          {onBack && (
            <button type="button" className="btn btn-ghost" onClick={onBack}>
              Back
            </button>
          )}
        </div>
      )}
    </form>
  );
}
