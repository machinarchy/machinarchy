import { useQuery } from "@tanstack/react-query";
import { api } from "../api";
import { Dialog } from "./Dialog";
import { Icon } from "./Icon";

export const REPOSITORY = "https://github.com/machinarchy/machinarchy";

/** A release as people write it: v0.57.0. A build of one's own has a name instead. */
const named = (version: string) => (/^\d/.test(version) ? `v${version}` : version);

/**
 * The bug form with the server's version in its field "control-plane-version"
 * (.github/ISSUE_TEMPLATE/bug_report.yml). Nothing else goes into the address:
 * no host, no command, no output and not the address of this server.
 */
export function bugForm(version?: string): string {
  const query = new URLSearchParams({ template: "bug_report.yml" });
  if (version && /^[\w.+-]{1,64}$/.test(version)) query.set("control-plane-version", named(version));
  return `${REPOSITORY}/issues/new?${query}`;
}

/** Says what leaves this server before the form opens. This page itself asks GitHub for nothing. */
export function ReportProblem({ details, onClose }: { /** The page shows a request ID to copy. */ details?: boolean; onClose: () => void }) {
  const version = useQuery({ queryKey: ["version"], queryFn: api.version, retry: false, staleTime: 60_000 }).data?.version;
  return (
    <Dialog label="Report a problem" className="modal" onClose={onClose}>
      <header className="modal-head">
        <h2 className="heading">Report a problem</h2>
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <p>
        The form is on GitHub, where you need an account. It opens in a new tab.{" "}
        {version ? (
          <>
            Only the version of this server is filled in: <code>{named(version)}</code>.
          </>
        ) : (
          "The version of this server could not be read, so please write it in yourself."
        )}
      </p>
      <p>Everybody can read what you write there. Leave out the names and addresses of your hosts, passwords and keys.</p>
      {details && <p>“Copy” beside the request ID gives you the time, the page and the ID for the form.</p>}
      <div className="chips">
        <a className="btn btn-primary" data-autofocus href={bugForm(version)} target="_blank" rel="noreferrer" onClick={onClose}>
          Open the form
        </a>
        <button type="button" className="btn btn-ghost" onClick={onClose}>
          Cancel
        </button>
      </div>
      <p className="small muted">
        Could somebody use it to get in, or to see what they should not?{" "}
        <a href={`${REPOSITORY}/security/advisories/new`} target="_blank" rel="noreferrer">
          Report it privately
        </a>{" "}
        instead.
      </p>
    </Dialog>
  );
}
