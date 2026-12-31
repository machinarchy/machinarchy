// The list of an import and what follows from it: Save, and what is left to do.
// The server makes the list, so it says what the CLI says (ADR-128 §5).
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { api, type ImportLine, type ImportList, type ImportMistake, type ImportStep } from "../api";
import { quote } from "../config/format";
import { CopyCommand } from "../components/CopyCommand";
import { allTyped, ConfirmNames } from "../components/ConfirmNames";
import { useShell } from "../components/Frame";
import { kindName, mistakesOf, newListOf, thingPath } from "../imports";
import { useMay } from "../may";
import { visible } from "../visible";

const words: Record<ImportLine["action"], string> = { new: "new", changed: "changed", same: "same", taken: "taken in", left: "left out" };

/** A few names, and how many more there are. */
export const some = (names: string[], most = 5) => (names.length <= most ? names.join(", ") : `${names.slice(0, most).join(", ")} and ${names.length - most} more`);

/** One line: what happens to one thing. */
export function ThingLine({ word, quiet, kind, name, env, children, more }: { word: string; quiet?: boolean; kind: ImportLine["kind"]; name: ReactNode; env?: string; children?: ReactNode; more?: ReactNode }) {
  return (
    <li>
      <span className={quiet ? "tag imp-act" : "tag imp-act on"}>{word}</span>
      <span className="imp-what">
        <span className="small muted">{kindName(kind)}</span> <strong className="mono">{name}</strong>
        {env && <span className="small muted"> · {env}</span>}
      </span>
      <span className="small imp-say">{children}</span>
      {more}
    </li>
  );
}

export function ImportLines({ lines }: { lines: ImportLine[] }) {
  const { hosts } = useShell();
  const same = lines.filter((l) => l.action === "same");
  const name = (l: ImportLine) => {
    const id = l.kind === "host" ? hosts.find((h) => h.metadata.name === l.name)?.metadata.id : undefined;
    const to = l.action === "new" ? undefined : thingPath(l.kind, l.name, id);
    return to ? <Link to={to}>{l.name}</Link> : l.name;
  };
  const show = (l: ImportLine) => (
    <ThingLine key={`${l.kind}/${l.env ?? ""}/${l.name}`} word={words[l.action] ?? l.action} quiet={l.action === "left" || l.action === "same"} kind={l.kind} name={name(l)} env={l.env} more={!!l.changes?.length && <Changed line={l} />}>
      {l.action === "left" ? "Not in the file any more. It stays here, and is no longer part of the import." : (l.what ?? []).map(visible).join(", ")}
    </ThingLine>
  );
  return (
    <ul className="card imp" aria-label="What the import does">
      {lines.filter((l) => l.action !== "same").map(show)}
      {same.length > 0 && (
        <li className="imp-same">
          <details>
            <summary className="small muted">{same.length === 1 ? "1 thing is the same" : `${same.length} things are the same`}</summary>
            <ul className="small">
              {same.map((l) => (
                <li key={`${l.kind}/${l.env ?? ""}/${l.name}`}>
                  <span className="muted">{kindName(l.kind)}</span> <span className="mono">{l.name}</span>
                </li>
              ))}
            </ul>
          </details>
        </li>
      )}
    </ul>
  );
}

function Changed({ line }: { line: ImportLine }) {
  return (
    <div className="card diff imp-diff" tabIndex={0} role="group" aria-label={`Changed lines of ${line.name}`}>
      {line.changes!.map((change, n) => {
        const sign = change[0] === "+" || change[0] === "-" ? change[0] : " ";
        return (
          <div key={n} className={sign === "+" ? "added" : sign === "-" ? "removed" : undefined}>
            <span aria-hidden="true">{sign}</span>
            {sign !== " " && <span className="sr">{sign === "+" ? "added: " : "removed: "}</span>}
            <code>{visible(sign === " " ? change : change.slice(1))}</code>
          </div>
        );
      })}
      {line.changesCut && <p className="small muted">… and more than can be shown here</p>}
    </div>
  );
}

export function Mistakes({ mistakes }: { mistakes: ImportMistake[] }) {
  return (
    <>
      <section className="card failure" role="alert">
        <h2 className="heading">{mistakes.length === 1 ? "1 thing to fix in the file" : `${mistakes.length} things to fix in the file`}</h2>
        <p>Nothing was saved.</p>
      </section>
      <ul className="card mis" aria-label="What to fix">
        {mistakes.map((m, n) => (
          <li key={n}>
            <span className="mono small muted">
              {visible(m.file)}
              {m.line ? `, line ${m.line}` : ""}
            </span>
            <span>
              {m.thing && (
                <>
                  <strong>{visible(m.thing)}</strong>
                  <br />
                </>
              )}
              {visible(m.message)}
            </span>
          </li>
        ))}
      </ul>
    </>
  );
}

/** "1 new, 3 changed, 1 no longer in the file". */
export function counts(lines: ImportLine[]): string {
  const of = (action: ImportLine["action"]) => lines.filter((l) => l.action === action).length;
  const parts = [
    [of("new"), "new"],
    [of("changed"), "changed"],
    [of("taken"), "taken into the import as it is"],
    [of("left"), "no longer in the file"],
  ].filter(([n]) => n);
  return parts.map(([n, word]) => `${n} ${word}`).join(", ") || "Nothing differs";
}

interface ReviewProps {
  list: ImportList;
  /** Sends the same files again, now to save them. */
  send: (step: ImportStep) => Promise<ImportList>;
  onSaved: (saved: ImportList) => void;
  /** The way back, beside Save. */
  other: ReactNode;
}

/** Shows the list and asks for Save. Saving changes no server. */
export function ImportReview({ list: first, send, onSaved, other }: ReviewProps) {
  const queries = useQueryClient();
  // A list that somebody else's change made old is replaced by the new one.
  const [newer, setNewer] = useState<ImportList>();
  const list = newer ?? first;
  const [typed, setTyped] = useState<Record<string, string>>({});
  const names = list.confirmEnvironment ?? [];
  const save = useMutation({
    mutationFn: () => send({ expectHash: list.hash, confirmEnvironment: names }),
    onSuccess: (saved) => {
      // An import can touch everything that is shown. Its own list is done with.
      void queries.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "import-back" });
      onSaved(saved);
    },
    onError: (error) => {
      const now = newListOf<ImportList>(error);
      if (!now) return;
      setNewer(now);
      setTyped({});
    },
  });
  const mistakes = mistakesOf(save.error);
  const changedMeanwhile = !!newListOf(save.error);
  return (
    <>
      {changedMeanwhile && (
        <p className="alert" role="alert">
          Something changed since the list was made, so nothing was saved. This is the list now.
        </p>
      )}
      <ImportLines lines={list.lines ?? []} />
      {(list.notes ?? []).map((note) => (
        <p key={note} className="small muted">
          {visible(note)}
        </p>
      ))}
      {mistakes && <Mistakes mistakes={mistakes} />}
      {!list.changes ? (
        <>
          <p>
            <strong>Nothing to save:</strong> everything is as the file says.
          </p>
          <LeftToDo list={list} />
          <div className="chips">{other}</div>
        </>
      ) : (
        <form
          className="card section"
          aria-label="Save"
          onSubmit={(event) => {
            event.preventDefault();
            if (allTyped(names, typed)) save.mutate();
          }}
        >
          {(list.afterwards ?? []).map((effect, n) => (
            <p key={n}>
              <strong>Afterwards, by itself:</strong> {effectWords(effect)}
            </p>
          ))}
          <p className="small muted">No server is changed now. {list.afterwards?.length ? "Anything else" : "A change"} reaches the servers with a plan.</p>
          <ConfirmNames names={names} verb="save" typed={typed} onType={setTyped} />
          {save.error && !mistakes && !changedMeanwhile && (
            <p className="alert" role="alert">
              {save.error.message}
            </p>
          )}
          <div className="chips">
            <button type="submit" className="btn btn-primary" disabled={save.isPending || !allTyped(names, typed)}>
              {save.isPending ? "Saving…" : "Save"}
            </button>
            {other}
          </div>
        </form>
      )}
    </>
  );
}

function effectWords({ kind, name, hosts = [] }: NonNullable<ImportList["afterwards"]>[number]): string {
  const where = some(hosts);
  const what = `${kind === "schedule" ? "the schedule" : "the assignment"} ${name ?? "that you may not see"}`;
  if (kind === "schedule") return `${what} also runs on ${where}.`;
  return where ? `${what} also changes ${where}, because it corrects hosts by itself.` : `${what} brings its change to its hosts, because it corrects them by itself.`;
}

/** What nobody does by itself: the same steps that the CLI names after an import. */
export function LeftToDo({ list }: { list: ImportList }) {
  const { hosts, openTrust } = useShell();
  const allowed = useMay();
  const navigate = useNavigate();
  const plan = useMutation({
    mutationFn: api.planAssignment,
    onSuccess: (made) => void navigate(`/plans/${encodeURIComponent(made.id)}`),
  });
  const steps = (list.leftToDo ?? []).flatMap((todo): { title: ReactNode; about: string; do?: ReactNode }[] => {
    const names = <span className="mono">{some(todo.names)}</span>;
    switch (todo.kind) {
      case "access":
        return [{ title: <>Say how to reach {names}</>, about: "Put access: and the name of an access entry into the file, and import it again." }];
      case "trust": {
        const host = todo.names.length === 1 ? hosts.find((h) => h.metadata.name === todo.names[0]) : undefined;
        return [
          {
            title: <>Approve the SSH key of {names}</>,
            about: `Compare its fingerprint once. Until then nothing runs there.${allowed.owner ? "" : " An owner does this."}`,
            do:
              allowed.owner && host ? (
                <button type="button" className="btn" onClick={() => openTrust(host.metadata.id)}>
                  Look at the key
                </button>
              ) : (
                <Link to="/hosts?view=needs" className="btn">
                  See the hosts
                </Link>
              ),
          },
        ];
      }
      case "prepare": {
        const agent = todo.agent ?? [];
        const ssh = todo.names.filter((name) => !agent.includes(name));
        const lists = (of: string[]) => of.slice(0, 3).map((name) => <CopyCommand key={name} command={`machinarchy assignments allow-list ${quote(name)}`} />);
        const touched = (list.lines ?? []).filter((l) => l.kind === "assignment" && l.action !== "left").map((l) => l.name);
        const found = [];
        if (ssh.length > 0)
          found.push({
            title: (
              <>
                Prepare <span className="mono">{some(ssh)}</span> for configurations
              </>
            ),
            about: todo.assignments?.length ? "ENTRY is an access entry whose login can use sudo. An owner does this." : "What to allow there:",
            do: todo.assignments?.length ? todo.assignments.slice(0, 3).map((name) => <CopyCommand key={name} command={`machinarchy hosts prepare --for ${quote(name)} --access ENTRY`} />) : lists(touched),
          });
        if (agent.length > 0)
          found.push({
            title: (
              <>
                Add lines to the list of <span className="mono">{some(agent)}</span> by hand
              </>
            ),
            about: "These hosts have the agent. What the lines are:",
            do: lists(todo.agentAssignments ?? touched),
          });
        return found;
      }
      case "plan":
        return todo.names.map((name) => ({
          title: (
            <>
              Look at what <span className="mono">{name}</span> would change on its servers
            </>
          ),
          about: "A plan only looks. You apply it afterwards.",
          do: (
            <button type="button" className="btn" aria-label={`Make a plan of ${name}`} disabled={plan.isPending} onClick={() => plan.mutate(name)}>
              {plan.isPending && plan.variables === name ? "Making the plan…" : "Make a plan"}
            </button>
          ),
        }));
    }
    return [];
  });
  if (steps.length === 0) return null;
  return (
    <section className="card" aria-label="Left to do">
      <h2 className="section-title">Left to do</h2>
      {plan.error && (
        <p className="alert" role="alert">
          {plan.error.message}
        </p>
      )}
      <ol className="steps">
        {steps.map((step, n) => (
          <li key={n}>
            <div className="todo">
              <div>
                <strong>{step.title}</strong>
                <p className="small muted">{step.about}</p>
              </div>
              {step.do && <div className="todo-do">{step.do}</div>}
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

/** After Save, for a new file and for going back to an earlier number. */
export function Saved({ list }: { list: ImportList }) {
  return (
    <>
      <p role="status">{counts(list.lines ?? [])}. No server was changed.</p>
      <LeftToDo list={list} />
    </>
  );
}
