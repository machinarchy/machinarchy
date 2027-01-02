import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { api, type Configuration, type ConfigurationRevision } from "../api";
import { Dialog } from "../components/Dialog";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { useUnsaved } from "../components/Unsaved";
import { quote } from "../run/shared";
import { useMay } from "../may";

// The server lets an owner or an operator write a configuration (inventory
// write); a reader sees who can (ADR-110 §3).
export function useCanWriteConfigurations() {
  return useMay().somewhere;
}

export const WRITERS_NOTE = "An owner or an operator can create and change configurations.";

// ConfigForm creates a configuration, or with `existing` publishes a new
// revision of it. The page checks only that a box is not empty; the server
// validates the document and the name (ADR-110 §2).
export function ConfigForm({
  existing,
  initialDocument = "",
  onClose,
}: {
  existing?: Configuration;
  initialDocument?: string;
  onClose: () => void;
}) {
  const queries = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const [document, setDocument] = useState(initialDocument);
  // The document that was there at first: a refetch may bring another one.
  const [before] = useState(initialDocument);
  const unsaved = useUnsaved(name.trim() !== "" || document !== before, onClose);
  const save = useMutation<Configuration | ConfigurationRevision, Error>({
    mutationFn: () =>
      existing
        ? api.publishConfigurationRevision(existing.id, existing.latestRevision, document)
        : api.createConfiguration(name.trim(), document),
    onSuccess: (result) => {
      void queries.invalidateQueries({ queryKey: ["configurations"] });
      void queries.invalidateQueries({ queryKey: ["configuration-revisions"] });
      void queries.invalidateQueries({ queryKey: ["configuration-revision"] });
      const target = existing?.name ?? (result as Configuration).name;
      unsaved.saved();
      onClose();
      void navigate(`/configurations/${encodeURIComponent(target)}`);
    },
  });

  const ready = (existing !== undefined || name.trim() !== "") && document.trim() !== "";
  const message = save.error?.message;
  // Where the server's answer names the name, it is shown beside the name.
  const aboutName = !existing && message !== undefined && /\bname\b/i.test(message);
  const cli = existing
    ? `machinarchy configs publish ${quote(existing.name)} --file FILE --expected-revision ${existing.latestRevision}`
    : `machinarchy configs create ${quote(name.trim() || "NAME")} --file FILE`;
  const title = existing ? `New revision of ${existing.name}` : "New configuration";

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (ready && !save.isPending) save.mutate();
  };

  return (
    <>
      <Dialog label={title} className="modal" onClose={unsaved.close}>
        <header className="modal-head">
          <div>
            <h2 className="heading">{title}</h2>
            <p className="small muted">
              {existing
                ? "A revision never changes. Assignments stay on the revision they use until you move them."
                : "Stored as revision 1. No host is affected until it is assigned and a plan is applied."}
            </p>
          </div>
          <button type="button" className="icon-button" aria-label="Close" onClick={unsaved.close}>
            <Icon name="close" />
          </button>
        </header>
        <form className="modal-form" onSubmit={send}>
          {!existing && (
            <label>
              Name
              <input className="field mono" data-autofocus value={name} onChange={(e) => setName(e.target.value)} aria-invalid={aboutName} />
              {aboutName ? (
                <span className="alert" role="alert">
                  {message}
                </span>
              ) : (
                <span className="muted">Letters, digits, _ . and -.</span>
              )}
            </label>
          )}
          <label>
            Document
            <textarea
              className="field mono"
              rows={14}
              spellCheck={false}
              data-autofocus={existing ? true : undefined}
              value={document}
              onChange={(e) => setDocument(e.target.value)}
              aria-invalid={message !== undefined && !aboutName}
            />
            {message !== undefined && !aboutName ? (
              <span className="alert" role="alert">
                {message}
              </span>
            ) : (
              <span className="muted">YAML or JSON. A secret is named, never typed here.</span>
            )}
          </label>
          <InTerminal commands={[cli]} />
          <div className="chips">
            <button type="submit" className="btn btn-primary" disabled={!ready || save.isPending}>
              {existing ? "Publish revision" : "Create configuration"}
            </button>
            <button type="button" className="btn btn-ghost" onClick={unsaved.close}>
              Cancel
            </button>
          </div>
        </form>
      </Dialog>
      {unsaved.question}
    </>
  );
}
