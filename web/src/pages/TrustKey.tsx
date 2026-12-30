import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, type Host, type ObservedHostKey } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { Dialog } from "../components/Dialog";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { Spinner } from "../components/Spinner";
import { protectedNames, quote, useConfirmation } from "../run/shared";
import { hostHelp, hostState, keyPending } from "../status";
import { useMay } from "../may";

// How many characters at the end of a fingerprint a person types. The page
// hides them, so they can only be read on the machine.
export const SUFFIX = 8;
// internal/domain/resource.ValidFingerprint: a key that does not look like
// this cannot be compared, so it is never trusted.
const FINGERPRINT = /^SHA256:[A-Za-z0-9+/]{43}$/;

interface Reviewed {
  generation: number;
  keys: ObservedHostKey[];
}

// keyFile names the public key on the machine that belongs to an algorithm.
function keyFile(algorithm: string): string | undefined {
  const kind = algorithm === "ssh-ed25519" ? "ed25519" : algorithm === "ssh-rsa" ? "rsa" : algorithm.startsWith("ecdsa-") ? "ecdsa" : "";
  return kind ? `/etc/ssh/ssh_host_${kind}_key.pub` : undefined;
}

const sameKeys = (a: ObservedHostKey[], b: ObservedHostKey[]) =>
  a.length === b.length && a.every((key) => b.some((other) => other.fingerprint === key.fingerprint));

// TrustKey approves a host's first SSH keys. Every key the server saw is
// compared, because it trusts them together. A key that changed is never
// replaced here: that stays `hosts trust --replace`.
export function TrustKey({ id, onClose }: { id: string; onClose: () => void }) {
  const owner = useMay().owner;
  const query = useQuery({
    queryKey: ["host", id],
    queryFn: () => api.host(id),
    // The key is recorded when the server first connects, shortly after adding.
    // After the key is trusted, the same read shows when the host is ready.
    refetchInterval: (q) => {
      const host = q.state.data;
      if (!host) return false;
      const settled = host.spec.accessTarget?.trust?.length ? hostState(host).lamp === "ok" : host.status.observedHostKeys?.length;
      return settled ? false : 2_000;
    },
  });
  const host = query.data;
  const name = host?.metadata.name;
  return (
    <Dialog label="Check the host key" className="modal" onClose={onClose}>
      <header className="modal-head">
        <div>
          <h2 className="heading">{name ? `Is this really ${name}?` : "Check the host key"}</h2>
          <p className="small muted">Check its key once, so nobody else can pretend to be this machine later.</p>
        </div>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      {query.error && <Failure title="Couldn't load this host" error={query.error} onRetry={() => void query.refetch()} />}
      {query.isPending && <Spinner size="sm" label="Loading host…" />}
      {host && <Check host={host} owner={owner} onClose={onClose} />}
    </Dialog>
  );
}

function Check({ host, owner, onClose }: { host: Host; owner: boolean; onClose: () => void }) {
  const queries = useQueryClient();
  const { openRun, environments } = useShell();
  const id = host.metadata.id;
  const name = host.metadata.name;
  const observed = host.status.observedHostKeys ?? [];
  const trusted = host.spec.accessTarget?.trust ?? [];
  const [reviewed, setReviewed] = useState<Reviewed>();
  const [typed, setTyped] = useState<Record<string, string>>({});
  const [mismatch, setMismatch] = useState(false);
  const confirmation = useConfirmation();
  const trust = useMutation({
    mutationFn: (review: Reviewed) =>
      api.trustHost(id, {
        generation: review.generation,
        fingerprints: review.keys.map((k) => k.fingerprint),
        ...confirmation.body,
      }),
    onSettled: () => {
      void queries.invalidateQueries({ queryKey: ["hosts"] });
      void queries.invalidateQueries({ queryKey: ["host", id] });
    },
  });

  const close = (label: string) => (
    <div className="chips">
      <button type="button" className="btn" onClick={onClose}>
        {label}
      </button>
    </div>
  );

  if (trust.isSuccess) {
    const ready = hostState(host).lamp === "ok";
    // The old answer stands until the server has tried again.
    const problem = !keyPending(host) && hostHelp(host);
    return (
      <>
        <p role="status">
          {ready ? (
            <>
              <span className="mono">{name}</span> is ready.
            </>
          ) : problem ? (
            `The key is trusted, but the host is not ready. ${problem}`
          ) : (
            <>
              The key is trusted. Machinarchy is signing in to <span className="mono">{name}</span>…
            </>
          )}
        </p>
        <div className="chips">
          <button
            type="button"
            className="btn btn-primary"
            disabled={!ready}
            onClick={() => {
              onClose();
              openRun([id], { argv: ["uptime"] });
            }}
          >
            Run uptime
          </button>
          <button type="button" className="btn btn-ghost" onClick={onClose}>
            Done
          </button>
        </div>
      </>
    );
  }
  if (trusted.length > 0) {
    return !observed.some((k) => !trusted.includes(k.fingerprint)) ? (
      <>
        <p>This host already trusts its key.</p>
        {close("Close")}
      </>
    ) : (
      <>
        <p className="alert" role="alert">
          The host presents a key that is not the trusted one. Nothing runs on it. Ask whoever runs the machine before you
          replace the key.
        </p>
        <CopyCommand command={`machinarchy hosts trust ${quote(name)} --replace`} />
        {close("Close")}
      </>
    );
  }
  if (observed.length === 0) {
    return (
      <>
        <Spinner size="sm" label="Waiting for the host's key…" />
        <p className="small muted">It appears when the server first reaches the machine. If it cannot, the host page says why.</p>
        {close("Not now")}
      </>
    );
  }
  if (!observed.every((k) => FINGERPRINT.test(k.fingerprint))) {
    return (
      <>
        <p className="alert" role="alert">
          The server sent a key that cannot be compared, so it cannot be trusted.
        </p>
        {close("Close")}
      </>
    );
  }
  if (!owner) {
    return (
      <>
        <p>An owner checks host keys.</p>
        {close("Close")}
      </>
    );
  }
  // What the person compares stays put; a host that now shows other keys starts
  // the comparison again.
  if (!reviewed) {
    setReviewed({ generation: host.metadata.generation, keys: observed });
    return null;
  }
  const changed = !sameKeys(reviewed.keys, observed) || reviewed.generation !== host.metadata.generation;
  const again = () => {
    setReviewed(undefined);
    setTyped({});
    setMismatch(false);
    trust.reset();
  };
  if (changed) {
    return (
      <>
        <p className="alert" role="alert">
          The host changed while you were checking. Nothing was trusted.
        </p>
        <div className="chips">
          <button type="button" className="btn" onClick={again}>
            Check again
          </button>
        </div>
      </>
    );
  }
  if (mismatch) {
    return (
      <>
        <p className="alert" role="alert">
          Nothing was trusted. Do not use this host until you know why the key differs: someone may be in the middle. Ask
          whoever set up the machine.
        </p>
        {close("Close")}
      </>
    );
  }

  const answer = (key: ObservedHostKey) => (typed[key.fingerprint] ?? "").trim();
  const matches = (key: ObservedHostKey) => answer(key) === key.fingerprint.slice(-SUFFIX);
  const ready = reviewed.keys.every(matches);
  const guarded = protectedNames([host], environments).length > 0;
  const protectedEnvironment =
    guarded || (trust.error && "code" in trust.error && trust.error.code === "protected_environment_confirmation_required");
  const send = (event: FormEvent) => {
    event.preventDefault();
    if (ready && !trust.isPending) trust.mutate(reviewed);
  };

  return (
    <form className="modal-form" onSubmit={send}>
      {reviewed.keys.map((key, i) => {
        const file = keyFile(key.algorithm);
        const value = answer(key);
        return (
          <section key={key.fingerprint} aria-label={`${key.algorithm} key`}>
            {file && (
              <>
                <p className="small">
                  On <span className="mono">{name}</span>, run this:
                </p>
                <CopyCommand command={`ssh-keygen -lf ${file}`} />
              </>
            )}
            <p className="small muted">Machinarchy saw this one ({key.algorithm}), shown without its end:</p>
            <code className="fingerprint mono">
              {key.fingerprint.slice(0, -SUFFIX)}
              <mark aria-label="hidden">{"•".repeat(SUFFIX)}</mark>
            </code>
            <label>
              Type the last {SUFFIX} characters you see on the machine
              <input
                className="field mono"
                data-autofocus={i === 0 ? true : undefined}
                maxLength={SUFFIX + 2}
                spellCheck={false}
                autoCapitalize="off"
                autoComplete="off"
                value={typed[key.fingerprint] ?? ""}
                onChange={(e) => setTyped({ ...typed, [key.fingerprint]: e.target.value })}
              />
              <span className="muted" role="status">
                {matches(key) ? "Matches" : value.length >= SUFFIX ? "Does not match" : ""}
              </span>
            </label>
          </section>
        );
      })}
      <p className="small muted">Can't reach the machine? Ask whoever set it up. Never trust a key you can't check.</p>
      {trust.error && (
        <p className="alert" role="alert">
          {trust.error.message}
        </p>
      )}
      {protectedEnvironment && (
        <label>
          Type the protected environment's name to confirm
          <input className="field mono" value={confirmation.confirm} onChange={(e) => confirmation.setConfirm(e.target.value)} />
        </label>
      )}
      <div className="chips">
        <button type="submit" className="btn btn-primary" disabled={!ready || (guarded && !confirmation.confirm.trim()) || trust.isPending}>
          Trust key
        </button>
        <button type="button" className="btn btn-ghost" onClick={onClose}>
          Not now
        </button>
        <button type="button" className="btn btn-ghost" onClick={() => setMismatch(true)}>
          The key doesn't match
        </button>
      </div>
    </form>
  );
}
