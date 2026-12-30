import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { ApiError, api, type FactorSetup, type Me } from "../api";
import { Ago } from "../components/Ago";
import { CopyButton } from "../components/CopyButton";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { Rivet } from "../components/Rivet";
import { Lines, Skeleton } from "../components/Skeleton";
import { QrCode } from "../components/QrCode";
import { usePreference } from "../prefs";
import { useQuiet } from "../quiet";
import { visible } from "../visible";
import { may } from "../may";

const lost = "The server did not answer. Open this page again to see whether it was done.";
const says = (error: unknown) => (error instanceof ApiError ? error.message : lost);

/** The account's second factor (ADR-123): what there is, and the way to set it up, replace it or turn it off. */
export function TwoFactor() {
  const { me } = useShell();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const [, setLater] = usePreference("two-factor", "ask");
  const factor = useQuery({ queryKey: ["second-factor"], queryFn: api.secondFactor, retry: false });
  const [doing, setDoing] = useState<"replace" | "remove">();
  const [codes, setCodes] = useState<string[]>();

  const changed = () => {
    void queries.invalidateQueries({ queryKey: ["second-factor"] });
    void queries.invalidateQueries({ queryKey: ["members"] });
    void queries.invalidateQueries({ queryKey: ["me"] });
  };
  if (codes)
    return (
      <RecoveryCodes
        codes={codes}
        onDone={() => {
          setCodes(undefined);
          setDoing(undefined);
        }}
      />
    );
  const setup = (replaces: boolean, notNow: ReactNode) => (
    <SetUp
      me={me}
      replaces={replaces}
      notNow={notNow}
      onCodes={(made) => {
        setCodes(made);
        changed();
      }}
    />
  );
  if (factor.data && !factor.data.enabled)
    return setup(
      false,
      <button
        type="button"
        className="btn btn-ghost"
        onClick={() => {
          setLater("later");
          navigate("/hosts");
        }}
      >
        Not now
      </button>,
    );
  if (factor.data && doing === "replace")
    return setup(
      true,
      <button type="button" className="btn btn-ghost" onClick={() => setDoing(undefined)}>
        Cancel
      </button>,
    );

  return (
    <div className="page">
      <Head text="Machinarchy asks for a code from your phone too, so a stolen password is not enough." />
      {factor.error && <Failure title="Couldn't load your second factor" error={factor.error} onRetry={() => void factor.refetch()} />}
      {factor.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60]} />
          </div>
        </Skeleton>
      )}
      {factor.data &&
        (doing === "remove" ? (
          <TurnOff
            me={me}
            onCancel={() => setDoing(undefined)}
            onDone={() => {
              setDoing(undefined);
              changed();
            }}
          />
        ) : (
          <section className="card password-form" aria-label="Your second factor">
            <div>
              <h2>
                It is on
                {factor.data.since && (
                  <span className="small muted">
                    {" "}
                    · set up <Ago at={factor.data.since} />
                  </span>
                )}
              </h2>
              <p className="small">
                {factor.data.recoveryCodesLeft === 1 ? "1 recovery code is" : `${factor.data.recoveryCodesLeft} recovery codes are`} left.
                {factor.data.recoveryCodesLeft < 4 && " Set it up again before they run out: that gives you 10 new ones."}
              </p>
              {!may(me).owner && <p className="small muted">Only owners are asked for a code when they sign in. Yours is ready for the day you become one.</p>}
            </div>
            {factor.data.codesStoppedUntil && (
              <p className="alert" role="alert">
                Too many wrong codes were entered, so codes are stopped until {new Date(factor.data.codesStoppedUntil).toLocaleString()}. A recovery code still works. If that was not you,{" "}
                <Link to="/account/password">change your password</Link>: whoever did it knows the password or uses a session of yours.
              </p>
            )}
            <div className="chips">
              <button type="button" className="btn btn-primary" onClick={() => setDoing("replace")}>
                New phone or new recovery codes
              </button>
              <button type="button" className="btn" onClick={() => setDoing("remove")}>
                Turn it off
              </button>
            </div>
            <p className="small muted">Setting it up again replaces both: the old phone and the old recovery codes stop at once.</p>
          </section>
        ))}
    </div>
  );
}

function Head({ title = "Two-factor sign-in", text, action, focus }: { title?: string; text: ReactNode; action?: ReactNode; focus?: boolean }) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);
  return (
    <header className="page-head">
      <div>
        <h1 className="title" ref={heading} tabIndex={focus ? -1 : undefined}>
          {title}
        </h1>
        <p className="small muted">{text}</p>
      </div>
      {action}
    </header>
  );
}

/** What proves who is asking: the password, and a code where there is a second factor. */
function Proof({ me, withCode, password, code, onPassword, onCode }: { me: Me; withCode: boolean; password: string; code: string; onPassword: (v: string) => void; onCode: (v: string) => void }) {
  const id = useId();
  return (
    <>
      <input type="text" name="username" autoComplete="username" value={me.username} readOnly hidden />
      <label>
        Your password
        <input className="field" type="password" autoComplete="current-password" required value={password} onChange={(e) => onPassword(e.target.value)} />
      </label>
      {withCode && (
        <>
          <label>
            Code from your app, or a recovery code
            <input className="field mono" autoComplete="one-time-code" autoCapitalize="off" spellCheck={false} required aria-describedby={`${id}-code`} value={code} onChange={(e) => onCode(e.target.value)} />
          </label>
          <p id={`${id}-code`} className="small muted">
            No phone any more? Use one of your recovery codes.
          </p>
        </>
      )}
    </>
  );
}

/** The three steps. The server gives the key only for the right password, so that comes before the picture. */
export function SetUp({ me, replaces, notNow, onCodes }: { me: Me; replaces: boolean; notNow?: ReactNode; onCodes: (codes: string[]) => void }) {
  const [password, setPassword] = useState("");
  const [proof, setProof] = useState("");
  const [setup, setSetup] = useState<FactorSetup>();
  const [code, setCode] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);

  // The picture is what comes next: to the code field it would scroll out of sight on a phone.
  const scan = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (setup) scan.current?.focus();
  }, [setup]);

  const act = async (event: FormEvent, action: () => Promise<void>) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      await action();
    } catch (error) {
      setProblem(says(error));
      if (error instanceof ApiError && error.code === "second_factor_setup_expired") setSetup(undefined);
    } finally {
      setBusy(false);
    }
  };
  const begin = (event: FormEvent) =>
    act(event, async () => {
      setSetup(await api.startSecondFactor(password, proof));
      setPassword("");
      setProof("");
    });
  const confirm = (event: FormEvent) =>
    act(event, async () => {
      const { recoveryCodes } = await api.confirmSecondFactor(code);
      onCodes(recoveryCodes);
    });
  const alert = problem && (
    <p className="alert" role="alert">
      {problem}
    </p>
  );

  return (
    <div className="page">
      <Head text="Machinarchy then also asks for a code from your phone, so a stolen password is not enough." action={notNow} />
      <div className="members">
        <ol className="card steps factor-steps">
          <li>
            <h2>1. Open an authenticator app</h2>
            <p className="small muted">Any of them works, also the one inside your phone or your password manager.</p>
            {!setup && (
              <form className="factor-form" onSubmit={(e) => void begin(e)}>
                <Proof me={me} withCode={replaces} password={password} code={proof} onPassword={setPassword} onCode={setProof} />
                {alert}
                <button type="submit" className="btn btn-primary" disabled={busy}>
                  Show the picture to scan
                </button>
              </form>
            )}
          </li>
          <li>
            <h2 ref={scan} tabIndex={-1}>
              2. Scan this
            </h2>
            {setup ? (
              <div className="factor-scan">
                <QrCode text={setup.uri} label="QR code for your authenticator app" />
                <div>
                  <p>Can't scan? Type this key into the app instead.</p>
                  <p className="get-command mono" tabIndex={0} aria-label="The key">
                    {setup.key.replace(/(.{4})(?=.)/g, "$1 ")}
                  </p>
                  <CopyButton text={setup.key}>It is shown only now.</CopyButton>
                  <p className="small muted">The picture is drawn in your browser and goes to no other server.</p>
                </div>
              </div>
            ) : (
              <p className="small muted">The picture comes here.</p>
            )}
          </li>
          <li>
            <h2>3. Check that it works</h2>
            {setup ? (
              <form className="factor-form" onSubmit={(e) => void confirm(e)}>
                <label>
                  The 6 digits you see now
                  <input className="field mono factor-code" inputMode="numeric" autoComplete="one-time-code" required maxLength={7} value={code} onChange={(e) => setCode(e.target.value)} />
                </label>
                {alert}
                <button type="submit" className="btn btn-primary" disabled={busy}>
                  Turn it on
                </button>
              </form>
            ) : (
              <p className="small muted">You type the 6 digits that the app then shows.</p>
            )}
          </li>
        </ol>
        <aside className="card factor-notes" aria-label="Good to know">
          <h2 className="heading">Good to know</h2>
          <ul className="small muted">
            <li>Next you get 10 recovery codes, for the day the phone is gone.</li>
            <li>You are signed out everywhere else.</li>
            <li>API tokens work as before. They never ask for a code.</li>
            {may(me).owner && <li>A script that signs in with your password stops working. Give it an API token before.</li>}
            {!may(me).owner && <li>Only owners are asked for a code when they sign in.</li>}
          </ul>
        </aside>
      </div>
    </div>
  );
}

/** The recovery codes, the only time anybody sees them. */
export function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const [quiet] = useQuiet();
  const [safe, setSafe] = useState(false);
  const text = codes.join("\n") + "\n";
  const save = () => {
    const address = URL.createObjectURL(new Blob([`Machinarchy recovery codes for ${window.location.host}\nEach works once.\n\n${text}`], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = address;
    link.download = "machinarchy-recovery-codes.txt";
    link.click();
    URL.revokeObjectURL(address);
  };
  return (
    <div className="page">
      <Head focus title="Keep these codes" text="Two-factor sign-in is on. These are for the day your phone is gone: each code signs you in once." />
      <div className="members">
        <section className="card factor-codes" aria-label="Recovery codes">
          <ol className="mono">
            {codes.map((code) => (
              <li key={code}>{code}</li>
            ))}
          </ol>
          <div className="chips no-print">
            <CopyButton text={text} label="Copy all" />
            <button type="button" className="btn" onClick={save}>
              <Icon name="download" size={16} />
              Save as a file
            </button>
            <button type="button" className="btn" onClick={() => window.print()}>
              Print
            </button>
          </div>
          <div className="no-print">
            <p className="small">
              <strong>They are shown only now.</strong> Anyone who has one and your password can sign in, so keep them away from this computer: in your password manager, or on paper.
            </p>
            <label className="check">
              <input type="checkbox" checked={safe} onChange={(e) => setSafe(e.target.checked)} />I have put them somewhere safe
            </label>
            <button type="button" className="btn btn-primary" disabled={!safe} onClick={onDone}>
              Done
            </button>
          </div>
        </section>
        <aside className="card factor-notes no-print" aria-label="Lost them later?">
          {!quiet && <Rivet pose="cheer" size={88} />}
          <p className="small muted">Lost them later? Set two-factor sign-in up again in your account: that makes 10 new ones, and the old ones stop at once.</p>
        </aside>
      </div>
    </div>
  );
}

function TurnOff({ me, onDone, onCancel }: { me: Me; onDone: () => void; onCancel: () => void }) {
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      await api.removeSecondFactor(password, code);
      onDone();
    } catch (error) {
      setBusy(false);
      setProblem(says(error));
    }
  };
  return (
    <form className="card password-form" aria-label={`Turn it off for ${visible(me.username)}`} onSubmit={(e) => void submit(e)}>
      <h2>Turn two-factor sign-in off?</h2>
      <p className="small">Your password alone signs in then, for you and for anyone who has it. The recovery codes stop working too.</p>
      <Proof me={me} withCode password={password} code={code} onPassword={setPassword} onCode={setCode} />
      {problem && (
        <p className="alert" role="alert">
          {problem}
        </p>
      )}
      <div className="chips">
        <button type="submit" className="btn btn-danger" disabled={busy}>
          Turn it off
        </button>
        <button type="button" className="btn btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

/** Where the server requires a second factor and this owner has none: the session can do nothing else. */
export function MustSetUp({ me, onDone }: { me: Me; onDone: () => void }) {
  const [codes, setCodes] = useState<string[]>();
  return (
    <main className="must-set-up">
      {codes ? (
        <RecoveryCodes codes={codes} onDone={onDone} />
      ) : (
        <>
          <p className="alert" role="status">
            This server requires a second factor of its owners. Set one up to go on.
          </p>
          <SetUp
            me={me}
            replaces={false}
            onCodes={setCodes}
            notNow={
              <button type="button" className="btn btn-ghost" onClick={() => void api.logout().finally(() => window.location.assign("/"))}>
                Sign out
              </button>
            }
          />
        </>
      )}
    </main>
  );
}
