// One import (ADR-128 §6): its numbers, what belongs to it, one number with its
// file, going back to one, and taking the import back.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import { api, type ImportDetail, type ImportExport, type ImportList, type ImportRemoval } from "../api";
import { quote } from "../config/format";
import { Ago } from "../components/Ago";
import { allTyped, ConfirmNames } from "../components/ConfirmNames";
import { Failure } from "../components/Failure";
import { InTerminal } from "../components/InTerminal";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { Table } from "../components/Table";
import { importPath, kindName, kindNames, kindTitle, mistakesOf, newListOf, thingPath, whatItDid } from "../imports";
import { useMay } from "../may";
import { useWho } from "../people";
import { visible } from "../visible";
import { counts, ImportLines, ImportReview, Mistakes, Saved, ThingLine } from "./ImportReview";
import { CameFrom, ImportButton, IMPORTERS_NOTE } from "./Imports";

// The server keeps the files of the last numbers only.
const KEPT_FILES = 10;
const FIRST_THINGS = 30;

function Crumbs({ name, to, here }: { name: string; to?: string; here?: ReactNode }) {
  return (
    <nav aria-label="Breadcrumb" className="crumbs small muted">
      <Link to="/imports">Imports</Link> / {here ? <Link to={to!}>{name}</Link> : name}
      {here && <> / {here}</>}
    </nav>
  );
}

const Loading = () => (
  <Skeleton>
    <div className="card skel-block">
      <Lines widths={[40, 60, 50]} />
    </div>
  </Skeleton>
);

export function ImportPage() {
  const { name = "" } = useParams();
  const allowed = useMay();
  const who = useWho();
  const found = useQuery({ queryKey: ["import", name], queryFn: () => api.import(name) });
  const numbers = useQuery({ queryKey: ["import", name, "numbers"], queryFn: () => api.importNumbers(name) });
  const [notes, setNotes] = useState<ImportExport>();
  const file = useMutation({
    mutationFn: () => api.exportImport(name),
    onSuccess: (made) => {
      const url = URL.createObjectURL(new Blob([made.file.text], { type: "text/plain" }));
      const link = document.createElement("a");
      link.href = url;
      link.download = made.file.name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      setNotes(made);
    },
  });
  const one = found.data;
  const path = one && importPath(one);
  const newest = one?.latest.number ?? 0;
  return (
    <div className="page">
      <Crumbs name={one?.name ?? name} />
      <header className="page-head">
        <div>
          <h1 className="title">{one?.name ?? name}</h1>
          {one && (
            <p className="small muted">
              Number {newest}, saved <Ago at={one.latest.createdAt} /> by {who(one.latest.createdBy)}.
            </p>
          )}
        </div>
        <div className="chips">
          <ImportButton />
          {allowed.operate && one && (
            <button type="button" className="btn" disabled={file.isPending} onClick={() => file.mutate()}>
              Get the file
            </button>
          )}
        </div>
      </header>
      <InTerminal commands={[`machinarchy imports show ${quote(name)}`, `machinarchy imports rollback ${quote(name)} --to NUMBER`, `machinarchy export ${quote(name)}`]} />
      {found.error && <Failure title="Couldn't load the import" error={found.error} onRetry={() => void found.refetch()} />}
      {file.error && (
        <p className="alert" role="alert">
          {file.error.message}
        </p>
      )}
      {notes && <FileNotes made={notes} />}
      {numbers.error && !found.error && <Failure title="Couldn't load the numbers" error={numbers.error} onRetry={() => void numbers.refetch()} />}
      {(found.isPending || numbers.isPending) && <Loading />}
      {one && numbers.data && (
        <>
          <Table label="Numbers">
            <thead>
              <tr className="label">
                <th>Number</th>
                <th>Saved</th>
                <th>What it did</th>
                <th>From</th>
                <th>
                  <span className="sr">Open it</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {numbers.data.map((n) => (
                <tr key={n.number}>
                  <td>
                    <strong>{n.number}</strong> {n.number === newest && <span className="small muted">newest</span>}
                  </td>
                  <td>
                    <Ago at={n.createdAt} /> <span className="small muted">by {who(n.createdBy)}</span>
                  </td>
                  <td>{whatItDid(n)}</td>
                  <td>
                    <CameFrom source={n.source} />
                  </td>
                  <td className="end nowrap">
                    <Link to={`${path}/numbers/${n.number}`} className="btn btn-ghost btn-sm" aria-label={`See number ${n.number}`}>
                      See it
                    </Link>
                    {n.number < newest && n.number > newest - KEPT_FILES && allowed.somewhere && (
                      <Link to={`${path}/back/${n.number}`} className="btn btn-ghost btn-sm" aria-label={`Go back to number ${n.number}`}>
                        Go back to it
                      </Link>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
          <p className="small muted">The files of the last {KEPT_FILES} numbers are kept. Going back shows the list first and saves a new number.</p>
        </>
      )}
      {one && <Belongs things={one.things ?? []} />}
      {one && allowed.somewhere && (
        <div className="chips">
          <Link to={`${path}/remove`} className="btn btn-ghost">
            Remove this import…
          </Link>
        </div>
      )}
    </div>
  );
}

function FileNotes({ made }: { made: ImportExport }) {
  return (
    <section className="card section" aria-label="About the file" role="status">
      <p>
        <span className="mono">{visible(made.file.name)}</span> says how it is on the server now. Importing it again changes nothing.
      </p>
      {!!made.leftOut?.length && (
        <>
          <p>Left out, because a file cannot say it:</p>
          <ul className="small">
            {made.leftOut.map((l) => (
              <li key={`${l.kind}/${l.env ?? ""}/${l.name}`}>
                {kindName(l.kind)} <span className="mono">{l.name}</span>: {visible(l.why)}
              </li>
            ))}
          </ul>
        </>
      )}
      {(made.notes ?? []).map((note) => (
        <p key={note} className="small muted">
          {visible(note)}
        </p>
      ))}
    </section>
  );
}

type Thing = NonNullable<ImportDetail["things"]>[number];

function Belongs({ things }: { things: Thing[] }) {
  return (
    <section className="card" aria-label="What belongs to it">
      <h2 className="section-title">What belongs to it</h2>
      {things.length === 0 ? (
        <p className="under small muted">Nothing any more. Only the import with its numbers is left.</p>
      ) : (
        <ul className="belongs">
          {kindNames.map((kind) => {
            const some = things.filter((t) => t.kind === kind);
            return some.length > 0 && <Things key={kind} title={kindTitle(kind)} things={some} />;
          })}
        </ul>
      )}
    </section>
  );
}

function Things({ title, things }: { title: string; things: Thing[] }) {
  const [all, setAll] = useState(false);
  const shown = all ? things : things.slice(0, FIRST_THINGS);
  return (
    <li>
      <span className="small muted">{title}</span>
      <span className="things">
        {shown.map((t) => {
          const to = thingPath(t.kind, t.name, t.id);
          return (
            <span key={t.id}>
              {to ? (
                <Link to={to} className="mono">
                  {t.name}
                </Link>
              ) : (
                <span className="mono">{t.name}</span>
              )}
              {t.existed && <span className="small muted"> was here before</span>}
            </span>
          );
        })}
        {shown.length < things.length && (
          <button type="button" className="link small" onClick={() => setAll(true)}>
            Show all {things.length}
          </button>
        )}
      </span>
    </li>
  );
}

/** One number: the file as it was sent, and what it did. */
export function ImportNumberPage() {
  const { name = "", number = "" } = useParams();
  const found = useQuery({ queryKey: ["import", name, "number", number], queryFn: () => api.importNumber(name, Number(number)) });
  const who = useWho();
  const n = found.data;
  const files = n?.file ? [n.file, ...(n.files ?? [])] : [];
  return (
    <div className="page">
      <Crumbs name={n?.name ?? name} to={`/imports/${encodeURIComponent(name)}`} here={`number ${number}`} />
      <header className="page-head">
        <div>
          <h1 className="title">
            {n?.name ?? name}, number {number}
          </h1>
          {n && (
            <p className="small muted">
              Saved <Ago at={n.createdAt} /> by {who(n.createdBy)}. {whatItDid(n)}. From <CameFrom source={n.source} />.
            </p>
          )}
        </div>
      </header>
      {found.error && <Failure title="Couldn't load this number" error={found.error} onRetry={() => void found.refetch()} />}
      {found.isPending && <Loading />}
      {n?.fileGone && <p className="muted">Its file is no longer kept: the server keeps the last {KEPT_FILES}.</p>}
      {n?.textHidden && <p className="muted">The file is shown to those who may run commands in every environment it names.</p>}
      {!!n?.lines?.length && <ImportLines lines={n.lines} />}
      {files.map((file) => (
        <section key={file.name} className="card" aria-label={file.name}>
          <h2 className="section-title mono">{visible(file.name)}</h2>
          <pre className="document mono">{visible(file.text)}</pre>
        </section>
      ))}
    </div>
  );
}

/** Going back brings the file of an earlier number in again: the same list and the same Save. */
export function ImportBack() {
  const { name = "", number = "" } = useParams();
  const to = Number(number);
  const can = useMay().somewhere;
  const [saved, setSaved] = useState<ImportList>();
  const look = useQuery({
    queryKey: ["import-back", name, to],
    queryFn: () => api.rollbackImport(name, { to, validateOnly: true }),
    enabled: can && !saved,
    // A list is only good for the moment.
    gcTime: 0,
    staleTime: Infinity,
    retry: false,
  });
  const page = `/imports/${encodeURIComponent(name)}`;
  const mistakes = mistakesOf(look.error);
  return (
    <div className="page">
      <Crumbs name={name} to={page} here={`back to number ${number}`} />
      <header className="page-head">
        <div>
          <h1 className="title">{saved ? `Saved ${saved.name}, number ${saved.number}` : `Go back to number ${number}`}</h1>
          {!saved && look.data && (
            <p className="small muted">
              Its file is brought in again as number {look.data.number}. {counts(look.data.lines ?? [])}.
            </p>
          )}
        </div>
        {saved && (
          <Link to={page} className="btn">
            See the import
          </Link>
        )}
      </header>
      {!can && <p className="muted">{IMPORTERS_NOTE}</p>}
      {can && look.isPending && <Spinner size="sm" label="Making the list…" />}
      {mistakes ? <Mistakes mistakes={mistakes} /> : look.error && <Failure title="Couldn't make the list" error={look.error} onRetry={() => void look.refetch()} />}
      {saved ? (
        <Saved list={saved} />
      ) : (
        look.data && (
          <ImportReview
            list={look.data}
            send={(step) => api.rollbackImport(name, { ...step, to })}
            onSaved={setSaved}
            other={
              <Link to={page} className="btn btn-ghost">
                Leave it as it is
              </Link>
            }
          />
        )
      )}
      <InTerminal commands={[`machinarchy imports rollback ${quote(name)} --to ${to}`]} />
    </div>
  );
}

/** Takes an import back: what goes, what stays and why, and the name to type. */
export function ImportRemove() {
  const { name = "" } = useParams();
  const can = useMay().somewhere;
  const queries = useQueryClient();
  const page = `/imports/${encodeURIComponent(name)}`;
  const [newer, setNewer] = useState<ImportRemoval>();
  const [removed, setRemoved] = useState<ImportRemoval>();
  const [typed, setTyped] = useState<Record<string, string>>({});
  const [confirm, setConfirm] = useState("");
  const look = useQuery({
    queryKey: ["import-remove", name],
    queryFn: () => api.removeImport(name, { validateOnly: true }),
    enabled: can && !removed,
    gcTime: 0,
    staleTime: Infinity,
    retry: false,
  });
  const list = newer ?? look.data;
  const names = list?.confirmEnvironment ?? [];
  const remove = useMutation({
    mutationFn: () => api.removeImport(name, { expectHash: list!.hash, confirmEnvironment: names }),
    onSuccess: (gone) => {
      setRemoved(gone);
      void queries.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "import" && q.queryKey[0] !== "import-remove" });
    },
    onError: (error) => {
      const now = newListOf<ImportRemoval>(error);
      if (!now) return;
      setNewer(now);
      setTyped({});
      setConfirm("");
    },
  });
  const ready = !!list && confirm.trim() === list.name && allTyped(names, typed);
  const lines = list?.lines ?? [];

  if (removed) {
    const went = (removed.lines ?? []).filter((l) => l.action === "goes").length;
    return (
      <div className="page">
        <header className="page-head">
          <h1 className="title">Removed {removed.name}</h1>
          <Link to="/imports" className="btn">
            See the imports
          </Link>
        </header>
        <p role="status">
          {went} {went === 1 ? "thing" : "things"} went, {(removed.lines ?? []).length - went} stayed. No server was changed.
        </p>
      </div>
    );
  }
  return (
    <div className="page">
      <Crumbs name={list?.name ?? name} to={page} here="remove" />
      <header className="page-head">
        <div>
          <h1 className="title">Remove the import {list?.name ?? name}</h1>
          <p className="small muted">Takes out of Machinarchy what this import brought, with its numbers and files.</p>
        </div>
      </header>
      {!can && <p className="muted">An operator or owner can remove an import.</p>}
      {can && look.isPending && <Spinner size="sm" label="Making the list…" />}
      {look.error && <Failure title="Couldn't make the list" error={look.error} onRetry={() => void look.refetch()} />}
      {newer && (
        <p className="alert" role="alert">
          Something changed since the list was made, so nothing was removed. This is the list now.
        </p>
      )}
      {list && (
        <>
          {lines.length > 0 ? (
            <ul className="card imp" aria-label="What goes and what stays">
              {lines.map((l) => (
                <ThingLine key={`${l.kind}/${l.env ?? ""}/${l.name}`} word={l.action} quiet={l.action !== "goes"} kind={l.kind} name={l.name} env={l.env}>
                  {l.why && `${visible(l.why).charAt(0).toUpperCase()}${visible(l.why).slice(1)}.`}
                </ThingLine>
              ))}
            </ul>
          ) : (
            <p>Nothing belongs to it now. Only the import itself goes.</p>
          )}
          <form
            className="card section"
            aria-label="Confirm"
            onSubmit={(event) => {
              event.preventDefault();
              if (ready) remove.mutate();
            }}
          >
            <p>Nothing is removed from a server: files and programs stay there.</p>
            <ConfirmNames names={names} verb="go on" typed={typed} onType={setTyped} />
            <label className="confirm">
              <span>
                This cannot be undone. Type <strong className="mono">{list.name}</strong> to remove it.
              </span>
              <input className="field" autoComplete="off" autoCapitalize="off" spellCheck={false} value={confirm} onChange={(e) => setConfirm(e.target.value)} />
            </label>
            {remove.error && !newListOf(remove.error) && (
              <p className="alert" role="alert">
                {remove.error.message}
              </p>
            )}
            <div className="chips">
              <button type="submit" className="btn btn-danger" disabled={!ready || remove.isPending}>
                {remove.isPending ? "Removing…" : "Remove the import"}
              </button>
              <Link to={page} className="btn btn-ghost">
                Keep it
              </Link>
            </div>
          </form>
        </>
      )}
      <InTerminal commands={[`machinarchy imports remove ${quote(name)} --dry-run`]} />
    </div>
  );
}
