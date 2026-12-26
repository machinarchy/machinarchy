import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useHref } from "react-router";
import { api } from "../api";
import { fileLink, installCommand, placeCommand, releasePage, systemHere, systems, tagOf, usualArch, type Arch, type System } from "../cli";
import { usePhone } from "../phone";
import { CopyButton } from "./CopyButton";
import { Dialog } from "./Dialog";
import { Icon } from "./Icon";
import { REPOSITORY } from "./ReportProblem";
import { Segmented } from "./Segmented";
import { Spinner } from "./Spinner";

// Which processor the file is for, and the words that lead to the other one.
const processors: Record<System, Record<Arch, [string, string]>> = {
  darwin: { arm64: ["For Apple silicon, M1 or newer", "Intel Mac?"], amd64: ["For a Mac with an Intel processor", "Apple silicon?"] },
  linux: { amd64: ["For Intel and AMD", "ARM?"], arm64: ["For ARM (arm64)", "Intel or AMD?"] },
  windows: { amd64: ["For Intel and AMD", "ARM?"], arm64: ["For ARM", "Intel or AMD?"] },
};

/**
 * How to get the CLI for one's own computer, before or after signing in. A
 * click comes first, one command is the switch beside it. The files are links to
 * GitHub, so this page itself asks GitHub for nothing.
 */
export function GetCli({ onClose }: { onClose: () => void }) {
  const phone = usePhone();
  const version = useQuery({ queryKey: ["version"], queryFn: api.version, retry: false, staleTime: 60_000 });
  const [system, setSystem] = useState<System>(() => systemHere());
  const [arch, setArch] = useState<Arch>(() => usualArch(system));
  const [way, setWay] = useState("click");
  const [started, setStarted] = useState(false);

  const tag = tagOf(version.data?.version);
  const name = systems.find((s) => s.value === system)!.label;
  const windows = system === "windows";
  const [chip, otherOne] = processors[system][arch];
  const click = way === "click";
  const paste = windows ? "Now paste it into PowerShell." : "Now paste it into a terminal.";
  const here = new URL(useHref("/cli"), window.location.href).href;
  const all = tag && (
    <a className="small get-all" href={releasePage(tag)} target="_blank" rel="noreferrer">
      All files of {tag}
    </a>
  );
  const pick = (next: System) => {
    setSystem(next);
    setArch(usualArch(next));
    setStarted(false);
  };

  return (
    <Dialog label="Get the CLI" className="modal get-cli" onClose={onClose}>
      <header className="modal-head">
        <h2 className="heading">Get the CLI</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      {phone ? (
        <>
          <p>The CLI is for a computer with macOS, Linux or Windows, not for this phone.</p>
          <p className="muted">Open this address on the computer. The steps are there, also before you sign in.</p>
          <p className="get-command get-link" tabIndex={0} aria-label="The address">
            {here}
          </p>
          <CopyButton text={here} label="Copy the address" primary>
            Or type it on the computer.
          </CopyButton>
        </>
      ) : (
        <>
          {version.isPending && <Spinner size="sm" label="Reading the version of this server…" />}
          {tag && (
            <div className="get-pick">
              <p className="small muted">Version {tag}, the same as this server.</p>
              <span>Your computer</span>
              <Segmented label="Your computer" options={systems} value={system} onChange={(value) => pick(value as System)} />
              <span>Get it with</span>
              <Segmented
                label="Get it with"
                options={[
                  { value: "click", label: "Download" },
                  { value: "command", label: windows ? "PowerShell" : "curl" },
                ]}
                value={way}
                onChange={setWay}
              />
            </div>
          )}
          {tag && click && (
            <>
              <section aria-label="Download the file">
                <h3>1. Download the file</h3>
                <div className="get-act">
                  <a className="btn btn-primary" href={fileLink(tag, system, arch)} target="_blank" rel="noreferrer" onClick={() => setStarted(true)}>
                    <Icon name="download" size={16} />
                    Download for {name}
                  </a>
                  <span className="small">{chip}</span>
                  <button
                    type="button"
                    className="link small"
                    onClick={() => {
                      setArch(arch === "arm64" ? "amd64" : "arm64");
                      setStarted(false);
                    }}
                  >
                    {otherOne}
                  </button>
                </div>
                <div className="get-act">
                  <span className="small muted" role="status">
                    {started ? "The download has started. Wait until it is done." : "It comes from GitHub and lands in your Downloads folder."}
                  </span>
                  {all}
                </div>
              </section>
              <section aria-label="Put it in place">
                <h3>2. Put it in place</h3>
                <p className="small">
                  {windows
                    ? "Paste this into PowerShell. It checks the file and installs it for you only. No administrator needed."
                    : "Paste this into a terminal. It checks the file, then asks for your computer's password."}
                  {system === "darwin" && " If macOS asks whether the terminal may open Downloads, allow it."}
                </p>
                <pre className="get-command" tabIndex={0} aria-label="Command that checks the file and puts it in place">
                  {placeCommand(tag, system, arch)}
                </pre>
                <CopyButton key={`${system}${arch}`} text={placeCommand(tag, system, arch)} copied={paste}>
                  {`It worked when you see “machinarchy ${tag}”.`}
                </CopyButton>
              </section>
            </>
          )}
          {tag && !click && (
            <section aria-label="Install it">
              <h3>1. Install it</h3>
              <p className="small">
                {windows
                  ? "Paste this into PowerShell. It downloads the right file, checks it and installs it for you only. No administrator needed."
                  : "Paste this into a terminal. It downloads the right file, checks it, and asks for your computer's password to install it."}
              </p>
              <pre className="get-command get-long" tabIndex={0} aria-label="Command that installs the CLI">
                {installCommand(tag, system)}
              </pre>
              <CopyButton key={system} text={installCommand(tag, system)} primary copied={paste}>
                {`It worked when you see “machinarchy ${tag}”.`}
              </CopyButton>
              {all}
            </section>
          )}
          {!tag && !version.isPending && (
            <section className="card note" aria-label="Install it">
              <p>
                {version.data
                  ? "This server is a development build, so it has no release of its own. Take the newest one, or build the CLI from the same source."
                  : "Couldn't read which version this server runs. The CLI should be the same version."}
              </p>
              <div className="chips">
                {version.error && (
                  <button type="button" className="btn" onClick={() => void version.refetch()}>
                    Try again
                  </button>
                )}
                <a className="btn" href={releasePage()} target="_blank" rel="noreferrer">
                  Open releases
                </a>
              </div>
            </section>
          )}
          <section aria-label="Sign in">
            <h3>{tag && click ? 3 : 2}. Sign in to this server</h3>
            <pre className="get-command" tabIndex={0} aria-label="Command that signs in">
              machinarchy login {window.location.origin}
            </pre>
            <CopyButton text={`machinarchy login ${window.location.origin}`}>It asks how you want to sign in, then for your password.</CopyButton>
          </section>
          <footer className="get-foot">
            <a className="small" href={`${REPOSITORY}/blob/main/docs/user/install-and-start.md`} target="_blank" rel="noreferrer">
              Install guide
            </a>
            <button type="button" className="btn" onClick={onClose}>
              Done
            </button>
          </footer>
        </>
      )}
    </Dialog>
  );
}
