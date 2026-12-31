import { useState } from "react";
import { useHref } from "react-router";

/** The link of a run that waits, for the person who asked: the server sends no messages. short is where the text beside it says the rest. */
export function ShareRun({ id, short }: { id: string; short?: boolean }) {
  const link = new URL(useHref(`/runs/${id}`), window.location.href).href;
  const [copied, setCopied] = useState<boolean>();
  // The clipboard exists only over HTTPS or on localhost.
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(link))
      .then(
        () => setCopied(true),
        () => setCopied(false),
      );
  return (
    <div className="share-run">
      {!short && <span className="small">An owner sees it at the bell. To be quicker, send them the link.</span>}
      <button type="button" className="btn btn-sm" onClick={() => void copy()}>
        {short ? "Copy a link for them" : "Copy the link"}
      </button>
      <span className="small" role="status">
        {copied && "Copied"}
        {copied === false && (
          <>
            Couldn't copy. This is the link: <span className="mono">{link}</span>
          </>
        )}
      </span>
    </div>
  );
}
