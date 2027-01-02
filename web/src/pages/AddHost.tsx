import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useCallback, useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router";
import { api, type GeneratedProfile, type Host, type HostCheck, type NewHost } from "../api";
import { CheckSteps } from "../components/CheckSteps";
import { CopyCommand } from "../components/CopyCommand";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { useUnsaved } from "../components/Unsaved";
import { quote } from "../run/shared";
import { explain, type LampState } from "../status";
import { KeyPicker, NewKey, noDraft } from "./KeyPicker";
import { may, useMay } from "../may";

// The server lets only an owner bind an access profile to a host, and a host
// without one cannot be reached (the CLI's `hosts add` is owner only too).
function useCanAdd() {
  return useMay().owner;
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

// useKeys reads the access profiles and keeps which one is picked, also while a
// new one is made beside the form.
export function useKeys() {
  const query = useQuery({ queryKey: ["access-profiles"], queryFn: api.accessProfiles });
  const [picked, setPicked] = useState("");
  const [creating, setCreating] = useState(false);
  // Kept here so a refetch of the profiles cannot hide the new key before it is copied.
  const [made, setMade] = useState<GeneratedProfile | null>(null);
  const [draft, setDraft] = useState(noDraft);
  const { refetch } = query;
  const refresh = useCallback(() => void refetch(), [refetch]);
  const done = useCallback(
    (id?: string) =>
      void refetch().then(() => {
        if (id) setPicked(id);
        setMade(null);
        setDraft(noDraft);
        setCreating(false);
      }),
    [refetch],
  );
  const profiles = query.data ?? [];
  return {
    query,
    profiles,
    profile: profiles.find((p) => p.id === picked) ?? profiles[0],
    pick: setPicked,
    creating: creating || made !== null || query.data?.length === 0,
    newKey: (
      <NewKey
        draft={draft}
        onDraft={setDraft}
        made={made}
        known={profiles}
        onMade={setMade}
        onDone={done}
        onRefresh={refresh}
        onBack={profiles.length > 0 ? () => setCreating(false) : undefined}
      />
    ),
    startNew: () => setCreating(true),
    /** A new key is described that the server does not have yet. */
    typed: made === null && (draft.user.trim() !== "" || !!draft.name?.trim()),
    refresh,
  };
}

// HostForm asks for a name, an address, a key and labels, and adds the host with
// the body the CLI's `hosts add` sends.
export function HostForm({
  keys,
  onAdded,
  onCancel,
  onChanged,
  page = false,
}: {
  keys: ReturnType<typeof useKeys>;
  onAdded: (host: Host) => void;
  onCancel?: () => void;
  /** Whether something is typed that would be lost (useUnsaved). */
  onChanged: (changed: boolean) => void;
  /** On a page of its own the summary stands beside the fields; in the window there is no room for it. */
  page?: boolean;
}) {
  const { environment } = useShell();
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [labelsText, setLabels] = useState("");
  const create = useMutation({ mutationFn: (body: NewHost) => api.createHost(body), onSuccess: onAdded });

  const changed = keys.typed || [name, address, labelsText].some((text) => text.trim() !== "");
  useEffect(() => {
    onChanged(changed);
    // An added host leaves no form behind.
    return () => onChanged(false);
  }, [changed, onChanged]);

  const { profile } = keys;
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

  const needed = [
    name.trim() === "" && "a name",
    address.trim() === "" && "an address",
    (keys.creating || !profile) && "a key",
  ].filter((part): part is string => !!part);
  const problem = create.error && (
    <p className="alert" role="alert">
      {create.error.message}
    </p>
  );
  const machine = (
    <div className="two">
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
    </div>
  );
  const key = <KeyPicker profiles={keys.profiles} value={profile} onChange={keys.pick} onNew={keys.startNew} onRefresh={keys.refresh} />;
  const labelsInput = (
    <input className="field mono" aria-label="Labels" placeholder="role=web" value={labelsText} onChange={(e) => setLabels(e.target.value)} />
  );
  const labelsHelp = labels ? "Optional. Groups, templates and schedules pick hosts by them." : "Write each label as key=value.";

  if (page) {
    const rows: [string, string | undefined][] = [
      ["Name", name.trim()],
      ["Address", address.trim() && endpoint(address)],
      ["Key", keys.creating ? undefined : profile?.name],
      ["Labels", labelsText.trim() || "none"],
      ["Environment", environment?.name],
    ];
    return (
      <div className="with-summary">
        <div className="sections">
          <section className="card section" aria-label="The machine">
            <h2>The machine</h2>
            {machine}
          </section>
          <section className="card section" aria-label="The key">
            <h2>The key</h2>
            <p className="small muted">How Machinarchy signs in. The same key can serve many hosts.</p>
            {keys.creating ? keys.newKey : key}
          </section>
          <section className="card section" aria-label="Labels">
            <h2>Labels</h2>
            <p className="small muted">{labelsHelp}</p>
            {labelsInput}
          </section>
        </div>
        <form className="card section summary" aria-label="Summary" onSubmit={send}>
          <h2>Summary</h2>
          <dl className="facts">
            {rows.map(
              ([term, value]) =>
                (value !== undefined || term !== "Environment") && (
                  <Fragment key={term}>
                    <dt className="small muted">{term}</dt>
                    <dd className={value ? "mono small" : "small muted"}>{value || "not yet"}</dd>
                  </Fragment>
                ),
            )}
          </dl>
          <h3>What happens then</h3>
          <ol className="small muted">
            <li>Machinarchy connects once. It runs nothing and installs nothing.</li>
            <li>You compare the machine's own key, so no other machine can pretend to be it.</li>
            <li>The host is ready for its first check.</li>
          </ol>
          {problem}
          <button type="submit" className="btn btn-primary" disabled={!ready || keys.creating || create.isPending}>
            Add the host
          </button>
          {needed.length > 0 && <p className="small muted">Still needed: {needed.join(", ")}.</p>}
          <InTerminal commands={[cli]} />
        </form>
      </div>
    );
  }

  return (
    <>
      {/* Hidden, not removed: what was typed is there again after a new key. */}
      <form className="modal-form" hidden={keys.creating} onSubmit={send}>
        {machine}
        {key}
        <label>
          Labels
          {labelsInput}
          <span className="muted">{labelsHelp}</span>
        </label>
        {environment && <p className="small muted">It is added to the {environment.name} environment.</p>}
        {problem}
        <CopyCommand label="In the terminal:" command={cli} />
        <div className="chips">
          <button type="submit" className="btn btn-primary" disabled={!ready || create.isPending}>
            Add and test connection
          </button>
          {onCancel && (
            <button type="button" className="btn btn-ghost" onClick={onCancel}>
              Cancel
            </button>
          )}
        </div>
      </form>
      {keys.creating && keys.newKey}
    </>
  );
}

export function AddHost({ onClose }: { onClose: () => void }) {
  const keys = useKeys();
  const { added, check, onAdded } = useAddedHost();
  const { query } = keys;
  const [changed, setChanged] = useState(false);
  const unsaved = useUnsaved(changed, onClose);

  return (
    <>
      <Dialog label="Add a host" className="modal" onClose={unsaved.close}>
        <header className="modal-head">
          <div>
            <h2 className="heading">{!added && keys.creating ? "New key" : "Add a host"}</h2>
            <p className="small muted">
              {!added && keys.creating
                ? "Machinarchy signs in to the machine with it. The same key can serve many hosts."
                : "Machinarchy connects over SSH. Nothing is installed and nothing changes on the machine."}
            </p>
          </div>
          <button type="button" className="icon-button" aria-label="Close" onClick={unsaved.close}>
            <Icon name="close" />
          </button>
        </header>

        {added ? (
          <ConnectionTest host={added} check={check} onClose={onClose} />
        ) : query.isPending ? (
          <Spinner size="sm" label="Loading your keys…" />
        ) : query.error && !query.data ? (
          <Failure title="Couldn't load the keys" error={query.error} onRetry={() => void query.refetch()} />
        ) : (
          <HostForm keys={keys} onAdded={onAdded} onCancel={unsaved.close} onChanged={setChanged} />
        )}
      </Dialog>
      {unsaved.question}
    </>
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
      <section className="card note connection" aria-label="Connection test" aria-live="polite">
        <h3>Test connection</h3>
        {check.isPending && <Spinner size="sm" label="Connecting…" />}
        {check.error && <Failure title="Couldn't test the connection" error={check.error} onRetry={() => check.mutate(id)} />}
        {!check.isPending && answer && check.data && (
          <>
            <p>
              <Lamp state={answer.state} label={answer.label} />
            </p>
            <CheckSteps check={check.data} />
            {!check.data.ready && <p className="small muted">{explain(check.data)}</p>}
            {answer.state === "attention" && (
              <>
                {may(me).owner && check.data.reason === "HostKeyPendingApproval" && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    onClick={() => {
                      onClose();
                      openTrust(id);
                    }}
                  >
                    Check the key
                  </button>
                )}
                <InTerminal commands={[`machinarchy hosts trust ${quote(name)}`]} />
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
