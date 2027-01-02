import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { api, type AssignmentBody, type ConfigAssignment, type PauseBody, type TargetRule } from "../api";
import { Dialog } from "../components/Dialog";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { useUnsaved } from "../components/Unsaved";
import { quote } from "../run/shared";
import { useMay } from "../may";

// The server lets an owner or an operator write an assignment and pause it; a
// reader sees who can (ADR-110 §3).
export function useCanWriteAssignments() {
  return useMay().somewhere;
}

export const ASSIGNMENT_WRITERS_NOTE = "An owner or an operator can create, change and pause assignments.";

const list = (text: string) =>
  text
    .split(",")
    .map((t) => t.trim())
    .filter((t) => t !== "");

/** Whether a form holds something else than it opened with. */
function useChanged(fields: unknown[]): boolean {
  const now = JSON.stringify(fields);
  const [before] = useState(now);
  return now !== before;
}

// The rule is what the boxes say, field by field; the server parses the
// selector and checks the combination (ADR-110 §2).
function ruleOf(f: { selector: string; names: string; groups: string; exclude: string; all: boolean }): TargetRule {
  const rule: TargetRule = {};
  if (f.all) rule.all = true;
  if (f.selector.trim()) rule.selector = f.selector.trim();
  if (list(f.names).length) rule.include = list(f.names);
  if (list(f.groups).length) rule.groups = list(f.groups);
  if (list(f.exclude).length) rule.exclude = list(f.exclude);
  return rule;
}

function Head({ title, note, onClose }: { title: string; note: string; onClose: () => void }) {
  return (
    <header className="modal-head">
      <div>
        <h2 className="heading">{title}</h2>
        <p className="small muted">{note}</p>
      </div>
      <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
        <Icon name="close" />
      </button>
    </header>
  );
}

// AssignmentForm creates an assignment, or with `existing` replaces its
// definition. As the CLI does, it previews the hosts first and sends the hash
// of what was shown, so a rule that matches other hosts by then is refused.
export function AssignmentForm({ existing, onClose }: { existing?: ConfigAssignment; onClose: () => void }) {
  const queries = useQueryClient();
  const navigate = useNavigate();
  const configurations = useQuery({ queryKey: ["configurations"], queryFn: api.configurations });
  const [name, setName] = useState("");
  const [configurationId, setConfigurationId] = useState(existing?.configurationId ?? "");
  const [revision, setRevision] = useState(existing ? String(existing.revision) : "");
  const [mode, setMode] = useState(existing?.mode ?? "detect");
  const [maxTargets, setMaxTargets] = useState(existing ? String(existing.maxTargets) : "");
  const [selector, setSelector] = useState(existing?.targets.selector ?? "");
  const [names, setNames] = useState((existing?.targets.include ?? []).join(", "));
  const [groups, setGroups] = useState((existing?.targets.groups ?? []).join(", "));
  const [exclude, setExclude] = useState((existing?.targets.exclude ?? []).join(", "));
  const [all, setAll] = useState(existing?.targets.all ?? false);
  const unsaved = useUnsaved(useChanged([name, configurationId, revision, mode, maxTargets, selector, names, groups, exclude, all]), onClose);

  const rule = ruleOf({ selector, names, groups, exclude, all });
  const ruleKey = JSON.stringify(rule);
  const [previewed, setPreviewed] = useState<{ key: string; hash: string; hosts: string[]; unknown: string[] } | null>(null);
  const preview = useMutation({
    mutationFn: () => api.previewTargets(rule),
    onSuccess: (set) => setPreviewed({ key: ruleKey, hash: set.targetsHash, hosts: (set.hosts ?? []).map((h) => h.metadata.name), unknown: set.unknownIncludes ?? [] }),
  });
  const fresh = previewed !== null && previewed.key === ruleKey;

  const chosen = (configurations.data ?? []).find((c) => c.id === configurationId);
  const pinned = Number(revision) || chosen?.latestRevision || 0;
  const body: AssignmentBody = {
    ...(existing ? { expectedResourceVersion: existing.resourceVersion } : { name: name.trim() }),
    configurationId,
    revision: pinned,
    mode,
    targets: rule,
    maxTargets: Number(maxTargets),
    // What the form does not ask about stays as it was (the CLI keeps the stored definition).
    ...(existing?.maxBatchSize ? { maxBatchSize: existing.maxBatchSize } : {}),
    ...(existing?.confirmEnvironment?.length ? { confirmEnvironment: existing.confirmEnvironment } : {}),
    ...(existing?.localConvergence ? { localConvergence: true, localIntervalSeconds: existing.localIntervalSeconds, localWindowSeconds: existing.localWindowSeconds } : {}),
    expectTargetsHash: previewed?.hash ?? "",
  };
  const save = useMutation<ConfigAssignment, Error>({
    mutationFn: () => (existing ? api.updateAssignment(existing.id, body) : api.createAssignment(body)),
    onSuccess: (saved) => {
      void queries.invalidateQueries({ queryKey: ["assignments"] });
      void queries.invalidateQueries({ queryKey: ["assignment"] });
      void queries.invalidateQueries({ queryKey: ["assignment-drift"] });
      unsaved.saved();
      onClose();
      void navigate(`/assignments/${encodeURIComponent(saved.name)}`);
    },
  });

  const filled = (existing !== undefined || name.trim() !== "") && configurationId !== "" && Number(maxTargets) > 0 && Object.keys(rule).length > 0;
  const message = save.error?.message ?? preview.error?.message;
  const aboutName = !existing && save.error !== null && /\bname\b/i.test(save.error.message);
  const on = [selector.trim(), list(names).join(",")].filter(Boolean).join(",") || (all ? "all" : "");
  const cli = existing
    ? `machinarchy assignments update ${quote(existing.name)} --revision ${pinned} --mode ${mode} --max-targets ${maxTargets || "N"}${on ? ` --on ${quote(on)}` : ""}`
    : `machinarchy assignments create ${quote(name.trim() || "NAME")} --configuration ${quote(chosen?.name ?? "NAME")} --revision ${pinned || "N"} --mode ${mode}${on ? ` --on ${quote(on)}` : ""}${list(groups).map((g) => ` --group ${quote(g)}`).join("")}${list(exclude).length ? ` --except ${quote(list(exclude).join(","))}` : ""} --max-targets ${maxTargets || "N"}`;
  const title = existing ? `Change ${existing.name}` : "New assignment";

  const send = (event: FormEvent) => {
    event.preventDefault();
    if (filled && fresh && !save.isPending) save.mutate();
  };

  return (
    <>
      <Dialog label={title} className="modal" onClose={unsaved.close}>
        <Head
          title={title}
          note={existing ? "Replaces the whole definition. No host is changed until a plan is applied." : "Pins one revision to hosts. No host is changed until a plan is applied."}
          onClose={unsaved.close}
        />
        <form className="modal-form" onSubmit={send}>
          {!existing && (
            <label>
              Name
              <input className="field mono" data-autofocus value={name} onChange={(e) => setName(e.target.value)} aria-invalid={aboutName} />
              {aboutName ? <span className="alert" role="alert">{save.error?.message}</span> : <span className="muted">Letters, digits, _ . and -.</span>}
            </label>
          )}
          <label>
            Configuration
            <select className="field" value={configurationId} onChange={(e) => setConfigurationId(e.target.value)}>
              <option value="">Choose…</option>
              {(configurations.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            Revision
            <input className="field mono" inputMode="numeric" placeholder={chosen ? `latest (${chosen.latestRevision})` : "latest"} value={revision} onChange={(e) => setRevision(e.target.value.replace(/\D/g, ""))} />
            <span className="muted">The revision stays pinned: publishing a new one moves nothing.</span>
          </label>
          <label>
            Mode
            <select className="field" value={mode} onChange={(e) => setMode(e.target.value)}>
              <option value="detect">detect: report only</option>
              <option value="enforce">enforce: apply drift on its own</option>
            </select>
          </label>
          <label>
            Tag selector
            <input className="field mono" placeholder="tier=web" value={selector} onChange={(e) => setSelector(e.target.value)} />
          </label>
          <label>
            Host names
            <input className="field mono" placeholder="web-01, web-02" value={names} onChange={(e) => setNames(e.target.value)} />
          </label>
          <label>
            Groups
            <input className="field mono" placeholder="db" value={groups} onChange={(e) => setGroups(e.target.value)} />
          </label>
          <label>
            Except
            <input className="field mono" placeholder="web-03" value={exclude} onChange={(e) => setExclude(e.target.value)} />
          </label>
          <label className="check">
            <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> Every host
          </label>
          <label>
            Most hosts it may match
            <input className="field mono" inputMode="numeric" value={maxTargets} onChange={(e) => setMaxTargets(e.target.value.replace(/\D/g, ""))} />
            <span className="muted">A larger match is refused, never cut short.</span>
          </label>
          <div className="chips">
            <button type="button" className="btn" disabled={Object.keys(rule).length === 0 || preview.isPending} onClick={() => preview.mutate()}>
              Preview hosts
            </button>
            {fresh && (
              <span className="small" role="status">
                Matches {previewed.hosts.length} {previewed.hosts.length === 1 ? "host" : "hosts"}
                {previewed.hosts.length > 0 ? `: ${previewed.hosts.join(", ")}` : ""}
                {previewed.unknown.length > 0 ? `. No such host: ${previewed.unknown.join(", ")}` : ""}
              </span>
            )}
            {previewed && !fresh && <span className="small muted">The hosts changed: preview again.</span>}
          </div>
          {message !== undefined && !aboutName && (
            <span className="alert" role="alert">
              {message}
            </span>
          )}
          <InTerminal commands={[cli]} />
          <div className="chips">
            <button type="submit" className="btn btn-primary" disabled={!filled || !fresh || save.isPending}>
              {existing ? "Save assignment" : "Create assignment"}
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

// PauseForm stops enforcing for a while: a suppression that starts now (all
// hosts or one), or a maintenance window for the whole assignment.
export function PauseForm({ assignment, hosts, onClose }: { assignment: string; hosts: { hostId: string; name: string }[]; onClose: () => void }) {
  const queries = useQueryClient();
  const [kind, setKind] = useState<"suppression" | "window">("suppression");
  const [hostId, setHostId] = useState("");
  const [from, setFrom] = useState("");
  const [until, setUntil] = useState("");
  const [reason, setReason] = useState("");
  const unsaved = useUnsaved(useChanged([kind, hostId, from, until, reason]), onClose);
  const iso = (local: string) => new Date(local).toISOString();
  const body = (): PauseBody => ({
    kind,
    ...(kind === "window" ? { startsAt: iso(from) } : {}),
    endsAt: iso(until),
    ...(kind === "suppression" && hostId ? { hostId } : {}),
    reason: reason.trim(),
  });
  const save = useMutation<unknown, Error>({
    mutationFn: () => api.pauseAssignment(assignment, body()),
    onSuccess: () => {
      void queries.invalidateQueries({ queryKey: ["assignment-drift"] });
      unsaved.saved();
      onClose();
    },
  });
  const ready = until !== "" && reason.trim() !== "" && (kind === "suppression" || from !== "") && !Number.isNaN(new Date(until).getTime());
  const host = hosts.find((h) => h.hostId === hostId)?.name;
  const cli = `machinarchy assignments pause ${quote(assignment)}${kind === "window" ? " --from TIME" : host ? ` --host ${quote(host)}` : ""} --until TIME --reason TEXT`;

  return (
    <>
      <Dialog label="Pause enforcement" className="modal" onClose={unsaved.close}>
        <Head title="Pause enforcement" note="Drift is still checked and reported; nothing is applied while the pause holds. Times are your local time." onClose={unsaved.close} />
        <form
          className="modal-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (ready && !save.isPending) save.mutate();
          }}
        >
          <label>
            Kind
            <select className="field" data-autofocus value={kind} onChange={(e) => setKind(e.target.value as "suppression" | "window")}>
              <option value="suppression">Suppression: starts now</option>
              <option value="window">Maintenance window: whole assignment</option>
            </select>
          </label>
          {kind === "suppression" && (
            <label>
              Host
              <select className="field" value={hostId} onChange={(e) => setHostId(e.target.value)}>
                <option value="">All hosts</option>
                {hosts.map((h) => (
                  <option key={h.hostId} value={h.hostId}>
                    {h.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          {kind === "window" && (
            <label>
              From
              <input className="field" type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />
            </label>
          )}
          <label>
            Until
            <input className="field" type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} />
          </label>
          <label>
            Why
            <input className="field" value={reason} onChange={(e) => setReason(e.target.value)} />
            <span className="muted">Kept in the audit log.</span>
          </label>
          {save.error && (
            <span className="alert" role="alert">
              {save.error.message}
            </span>
          )}
          <InTerminal commands={[cli]} />
          <div className="chips">
            <button type="submit" className="btn btn-primary" disabled={!ready || save.isPending}>
              Pause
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
