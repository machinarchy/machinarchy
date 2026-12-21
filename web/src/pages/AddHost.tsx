import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router";
import { api, type AccessProfile, type GeneratedProfile, type Host, type HostCheck, type NewHost } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { quote } from "../run/shared";
import type { LampState } from "../status";

// The server lets only an owner bind an access profile to a host, and a host
// without one cannot be reached (the CLI's `hosts add` is owner only too).
function useCanAdd() {
  return useShell().me.role === "owner";
}

// note={false} leaves out who can add, where the page already says it.
export function AddHostButton({ primary = false, note = true }: { primary?: boolean; note?: boolean }) {
  const { openAddHost, hosts, hostsLoaded } = useShell();
  const navigate = useNavigate();
  const canAdd = useCanAdd();
  // The first host has more to do (a sign-in, a key), so it gets the page of steps.
  const first = hostsLoaded && hosts.length === 0;
  return (
    <>
      <button type="button" className={primary ? "btn btn-primary" : "btn"} disabled={!canAdd} onClick={first ? () => navigate("/hosts/new") : openAddHost}>
        Add host
      </button>
      {!canAdd && note && <span className="small muted">An owner can add hosts.</span>}
    </>
  );
}

// endpoint adds the SSH port to an address that names none, as the CLI does.
export function endpoint(address: string): string {
  const value = address.trim();
  if (value.startsWith("[")) return value.endsWith("]") ? `${value}:22` : value;
  const colons = value.split(":").length - 1;
  if (colons > 1) return `[${value}]:22`;
  return colons === 1 ? value : `${value}:22`;
}

// parseLabels reads "role=web, env=production"; null when a part is not key=value.
export function parseLabels(text: string): Record<string, string> | null {
  const labels: Record<string, string> = {};
  for (const part of text.split(/[\s,]+/).filter(Boolean)) {
    const at = part.indexOf("=");
    if (at < 1) return null;
    labels[part.slice(0, at)] = part.slice(at + 1);
  }
  return labels;
}

// useAddedHost holds the host just added and its connection test, so the dialog
// and the steps page test a host the same way.
export function useAddedHost() {
  const queries = useQueryClient();
  const [added, setAdded] = useState<Host | null>(null);
  const check = useMutation({ mutationFn: (id: string) => api.checkHost(id) });
  const onAdded = (host: Host) => {
    setAdded(host);
    void queries.invalidateQueries({ queryKey: ["hosts"] });
    check.mutate(host.metadata.id);
  };
  return { added, check, onAdded };
}

// HostForm asks for a name, an address, how to sign in and labels, and adds the
// host with the body the CLI's `hosts add` sends.
export function HostForm({
  profiles,
  onAdded,
  onCancel,
  submit = "Add and test connection",
}: {
  profiles: AccessProfile[];
  onAdded: (host: Host) => void;
  onCancel?: () => void;
  submit?: string;
}) {
  const { environment } = useShell();
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [picked, setPicked] = useState("");
  const [labelsText, setLabels] = useState("");
  const create = useMutation({ mutationFn: (body: NewHost) => api.createHost(body), onSuccess: onAdded });

  const profile = profiles.find((p) => p.id === picked) ?? profiles[0];
  const labels = parseLabels(labelsText);
  const badName = /\s/.test(name.trim());
  const ready = name.trim() !== "" && !badName && address.trim() !== "" && labels !== null && profile !== undefined;

  const cli = [
    "machinarchy hosts add",
    quote(name.trim() || "NAME"),
    quote(address.trim() || "ADDRESS"),
    "--access",
    profile ? quote(profile.name) : "ACCESS",
    ...Object.entries(labels ?? {}).map(([key, value]) => `--tag ${quote(`${key}=${value}`)}`),
    environment ? `--env ${quote(environment.name)}` : "",
  ]
    .filter(Boolean)
    .join(" ");

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (!ready || create.isPending) return;
    create.mutate({
      name: name.trim(),
      environmentId: environment?.id,
      labels: labels ?? undefined,
      spec: { accessProfileId: profile.id, accessTarget: { endpoint: endpoint(address) } },
    });
  };

  return (
    <form className="modal-form" onSubmit={send}>
      <label>
        Name
        <input className="field mono" data-autofocus value={name} onChange={(e) => setName(e.target.value)} />
        <span className="muted">{badName ? "A name has no spaces." : "How you'll find it."}</span>
      </label>
      <label>
        Address
        <input className="field mono" value={address} onChange={(e) => setAddress(e.target.value)} />
        <span className="muted">IP or DNS name. Port 22 unless you add :port.</span>
      </label>
      <label>
        Sign in with
        <select className="field mono" value={profile?.id ?? ""} onChange={(e) => setPicked(e.target.value)}>
          {profiles.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <span className="muted">An access profile your team set up.</span>
      </label>
      <label>
        Labels
        <input className="field mono" placeholder="role=web" value={labelsText} onChange={(e) => setLabels(e.target.value)} />
        <span className="muted">{labels ? "Optional." : "Write each label as key=value."}</span>
      </label>
      {environment && <p className="small muted">It is added to the {environment.name} environment.</p>}
      {create.error && (
        <p className="alert" role="alert">
          {create.error.message}
        </p>
      )}
      <CopyCommand command={cli} />
      <div className="chips">
        <button type="submit" className="btn btn-primary" disabled={!ready || create.isPending}>
          {submit}
        </button>
        {onCancel && (
          <button type="button" className="btn btn-ghost" onClick={onCancel}>
            Cancel
          </button>
        )}
      </div>
    </form>
  );
}

export function AddHost({ onClose }: { onClose: () => void }) {
  const profiles = useQuery({ queryKey: ["access-profiles"], queryFn: api.accessProfiles });
  // Kept here so a refetch of the profiles cannot hide the new key before it is copied.
  const [made, setMade] = useState<GeneratedProfile | null>(null);
  const { added, check, onAdded } = useAddedHost();

  return (
    <Dialog label="Add a host" className="modal" onClose={onClose}>
      <header className="modal-head">
        <div>
          <h2 className="heading">Add a host</h2>
          <p className="small muted">Machinarchy connects over SSH. Nothing is installed and nothing changes on the machine.</p>
        </div>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>

      {added ? (
        <ConnectionTest host={added} check={check} onClose={onClose} />
      ) : profiles.isPending ? (
        <Spinner size="sm" label="Loading access profiles…" />
      ) : made || profiles.data?.length === 0 ? (
        <NewKeyProfile made={made} onMade={setMade} onContinue={() => void profiles.refetch().then(() => setMade(null))} />
      ) : profiles.error ? (
        <Failure title="Couldn't load access profiles" error={profiles.error} onRetry={() => void profiles.refetch()} />
      ) : (
        <HostForm profiles={profiles.data ?? []} onAdded={onAdded} onCancel={onClose} />
      )}
    </Dialog>
  );
}

// verdict names a check's answer. A key that changed or was refused is danger;
// one not yet approved is waiting for a person.
function verdict(check: HostCheck): { state: LampState; label: string } {
  if (check.ready) return { state: "ok", label: "Signed in. The host is ready." };
  switch (check.reason) {
    case "HostKeyPendingApproval":
    case "HostKeyNotTrusted":
      return { state: "attention", label: "Its host key needs your check" };
    case "HostKeyChanged":
    case "HostKeyRejected":
      return { state: "danger", label: "The host key was not accepted" };
  }
  return { state: "danger", label: "Not ready" };
}

export function ConnectionTest({
  host,
  check,
  onClose,
}: {
  host: Host;
  check: ReturnType<typeof useMutation<HostCheck, Error, string>>;
  onClose: () => void;
}) {
  const id = host.metadata.id;
  const name = host.metadata.name;
  const answer = check.data && verdict(check.data);
  const { me, openTrust } = useShell();
  return (
    <>
      <p>
        <span className="mono">{name}</span> is added.
      </p>
      <section className="card note" aria-label="Connection test" aria-live="polite">
        <h3 className="small">Test connection</h3>
        {check.isPending && <Spinner size="sm" label="Connecting…" />}
        {check.error && <Failure title="Couldn't test the connection" error={check.error} onRetry={() => check.mutate(id)} />}
        {!check.isPending && answer && check.data && (
          <>
            <p>
              <Lamp state={answer.state} label={answer.label} />
            </p>
            <p className="small muted">
              <span className="mono">{check.data.reason}</span>
              {check.data.message ? `: ${check.data.message}` : ""}
            </p>
            {answer.state === "attention" && (
              <>
                <p className="small">Compare the fingerprint with the machine's own, then approve it:</p>
                {me.role === "owner" && check.data.reason === "HostKeyPendingApproval" && (
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    onClick={() => {
                      onClose();
                      openTrust(id);
                    }}
                  >
                    Check the key
                  </button>
                )}
                <CopyCommand command={`machinarchy hosts trust ${quote(name)}`} />
              </>
            )}
          </>
        )}
      </section>
      <div className="chips">
        <button type="button" className="btn" disabled={check.isPending} onClick={() => check.mutate(id)}>
          Test again
        </button>
        <Link className="btn" to={`/hosts/${id}`} onClick={onClose}>
          Open the host
        </Link>
        <button type="button" className="btn btn-ghost" onClick={onClose}>
          Done
        </button>
      </div>
    </>
  );
}

// installCommand is the one command ADR-108 §2 shows, as the CLI prints it.
export function installCommand(publicKey: string): string {
  return `umask 077 && mkdir -p ~/.ssh && echo ${quote(publicKey)} >> ~/.ssh/authorized_keys`;
}

// NewKeyProfile makes an access profile whose key the server generates. The
// private key stays in the server's secret store; only the public key comes
// back (ADR-108). Owners only, as the CLI's `access add`.
export function NewKeyProfile({
  made,
  onMade,
  onContinue,
}: {
  made: GeneratedProfile | null;
  onMade: (profile: GeneratedProfile) => void;
  onContinue: () => void;
}) {
  const owner = useShell().me.role === "owner";
  const [user, setUser] = useState("");
  const name = `${user.trim()}-key`;
  const create = useMutation({
    mutationFn: () =>
      api.createKeyProfile({
        name,
        spec: { connectorKind: "ssh", enabled: true, username: user.trim(), authenticationMethod: "private-key", hostKeyPolicy: "approve" },
        generateKey: true,
      }),
    onSuccess: onMade,
  });
  const badUser = /\s/.test(user.trim());
  const ready = user.trim() !== "" && !badUser;
  const cli = `machinarchy access add ${quote(name)} --how ssh-key --user ${quote(user.trim() || "USER")} --generate-key`;

  if (made) {
    return (
      <>
        <p>
          <span className="mono">{made.name}</span> is made. Install its public key on the machine, signed in as{" "}
          <span className="mono">{user.trim()}</span>:
        </p>
        <CopyCommand command={installCommand(made.publicKey)} />
        <p className="small muted">
          Fingerprint <span className="mono">{made.fingerprint}</span>. Machinarchy keeps the private key and never shows it.
        </p>
        <div className="chips">
          <button type="button" className="btn btn-primary" onClick={onContinue}>
            Continue to add the host
          </button>
        </div>
      </>
    );
  }
  if (!owner) return <p>There is no access profile yet. An owner can make one.</p>;
  return (
    <form
      className="modal-form"
      onSubmit={(event) => {
        event.preventDefault();
        if (ready && !create.isPending) create.mutate();
      }}
    >
      <p>There is no access profile yet. It says how Machinarchy signs in. Machinarchy can make the key for you.</p>
      <label>
        User name on the machine
        <input className="field mono" data-autofocus value={user} onChange={(e) => setUser(e.target.value)} />
        <span className="muted">{badUser ? "A user name has no spaces." : "The account Machinarchy signs in as."}</span>
      </label>
      {create.error && (
        <p className="alert" role="alert">
          {create.error.message}
        </p>
      )}
      <CopyCommand command={cli} />
      <div className="chips">
        <button type="submit" className="btn btn-primary" disabled={!ready || create.isPending}>
          Generate key
        </button>
        <button type="button" className="btn btn-ghost" onClick={onContinue}>
          Check again
        </button>
      </div>
    </form>
  );
}
