import { useMutation } from "@tanstack/react-query";
import { useRef, useState, type DragEvent } from "react";
import { Link } from "react-router";
import { api, type ImportList } from "../api";
import { CopyButton } from "../components/CopyButton";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { inKib, looksLikeImport, MAX_BYTES, mistakesOf, sizeOf, sortFiles, textOf, type Chosen } from "../imports";
import { useMay } from "../may";
import { visible } from "../visible";
import { counts, ImportReview, Mistakes, Saved } from "./ImportReview";
import { IMPORTERS_NOTE } from "./Imports";

const EXAMPLE = `name: shop

hosts:
  - name: web-01
    address: 203.0.113.11
    env: staging
    tags: {tier: web}
`;

/** Choose a file, see the list, Save (ADR-128 §8). The browser reads only the files that a person chooses. */
export function ImportFile() {
  const can = useMay().somewhere;
  const [files, setFiles] = useState<Chosen[]>([]);
  // Which file is the import, when a person said so.
  const [picked, setPicked] = useState<Chosen>();
  const [notText, setNotText] = useState<string[]>([]);
  const [saved, setSaved] = useState<ImportList>();
  const main = files.find((f) => f === picked) ?? files.find((f) => looksLikeImport(f.text)) ?? files[0];
  const { sent, missing, unused } = main ? sortFiles(main, files.filter((f) => f !== main)) : { sent: [], missing: [], unused: [] };
  const bytes = main ? [main, ...sent.map((s) => s.file)].reduce((sum, f) => sum + sizeOf(f.text), 0) : 0;
  const body = main && { file: { name: main.name, text: main.text }, files: sent.map(({ name, file }) => ({ name, text: file.text })) };
  const look = useMutation({ mutationFn: () => api.importFile({ ...body!, validateOnly: true }) });

  const add = async (chosen: File[], wanted?: string) => {
    const texts = await Promise.all(chosen.map(async (file) => ({ name: file.name, size: file.size, text: file.size > MAX_BYTES ? undefined : await textOf(file) })));
    setNotText(texts.filter((f) => f.text === undefined).map((f) => (f.size > MAX_BYTES ? `${f.name} is larger than 1 MiB.` : `${f.name} is not a text file.`)));
    const good = texts.flatMap((f): Chosen[] => (f.text === undefined ? [] : [{ name: f.name, text: f.text, for: wanted }]));
    // The same file again is its newer text.
    setFiles((now) => [...now.filter((f) => !good.some((g) => (wanted ? f.for === wanted : g.name === f.name && !f.for))), ...good]);
    // A corrected import has the name of the one before it.
    setPicked((now) => (now && good.find((g) => !g.for && g.name === now.name)) ?? now);
    look.reset();
  };
  const again = () => look.reset();
  const mistakes = mistakesOf(look.error);
  const list = look.data;

  const crumbs = (
    <nav aria-label="Breadcrumb" className="crumbs small muted">
      <Link to="/imports">Imports</Link> / {list ? `${list.name}, number ${list.number}` : "a file"}
    </nav>
  );

  if (saved)
    return (
      <div className="page">
        {crumbs}
        <header className="page-head">
          <h1 className="title">
            Saved {saved.name}, number {saved.number}
          </h1>
          <Link to={`/imports/${encodeURIComponent(saved.name)}`} className="btn">
            See the import
          </Link>
        </header>
        <Saved list={saved} />
      </div>
    );

  if (list)
    return (
      <div className="page">
        {crumbs}
        <header className="page-head">
          <div>
            <h1 className="title">
              Import {list.name}, number {list.number}
            </h1>
            <p className="small muted">
              From <span className="mono">{[main!.name, ...sent.map((s) => s.name)].join(", ")}</span>. {counts(list.lines ?? [])}.
            </p>
          </div>
        </header>
        <ImportReview
          list={list}
          send={(step) => api.importFile({ ...body!, ...step })}
          onSaved={setSaved}
          other={
            <button type="button" className="btn btn-ghost" onClick={again}>
              Choose another file
            </button>
          }
        />
        <InTerminal commands={["machinarchy import FILE --diff"]} />
      </div>
    );

  return (
    <div className="page">
      {crumbs}
      <header className="page-head">
        <div>
          <h1 className="title">Import a file</h1>
          <p className="small muted">Hosts, templates, configurations and assignments from one file.</p>
        </div>
      </header>
      {!can ? (
        <p className="muted">{IMPORTERS_NOTE}</p>
      ) : (
        <>
          {mistakes && <Mistakes mistakes={mistakes} />}
          <div className="split">
            <section className="card section" aria-label="The file">
              <Drop onFiles={(chosen) => void add(chosen)} />
              {notText.map((problem) => (
                <p key={problem} className="alert" role="alert">
                  {visible(problem)}
                </p>
              ))}
              {main && (
                <ul className="picked" aria-label="Files">
                  <Row file={main} about={`the import, ${inKib(sizeOf(main.text))}`} onRemove={() => setFiles(files.filter((f) => f !== main))} />
                  {sent.map(({ name, file }) => (
                    <Row key={name} file={file} as={name} about={`named in the import, ${inKib(sizeOf(file.text))}`} onRemove={() => setFiles(files.filter((f) => f !== file))} />
                  ))}
                  {missing.map((name) => (
                    <li key={name} className="needs">
                      <span className="mono">{visible(name)}</span>
                      <Lamp state="attention" label="Missing: the import names it" />
                      <PickButton label={`Add ${visible(name)}`} onFiles={(chosen) => void add(chosen, name)} />
                    </li>
                  ))}
                  {unused.map((file, n) => (
                    <Row key={`${file.name}-${n}`} file={file} about="not named in the import, so it is not sent" onRemove={() => setFiles(files.filter((f) => f !== file))}>
                      <button type="button" className="btn btn-ghost btn-sm" onClick={() => setPicked(file)}>
                        This is the import
                      </button>
                    </Row>
                  ))}
                </ul>
              )}
              {bytes > MAX_BYTES && (
                <p className="alert" role="alert">
                  These files are together larger than 1 MiB, which is the most that one import takes.
                </p>
              )}
              {look.error && !mistakes && (
                <p className="alert" role="alert">
                  {look.error.message}
                </p>
              )}
              <div className="chips">
                <button type="button" className={missing.length > 0 ? "btn" : "btn btn-primary"} disabled={!main || bytes > MAX_BYTES || look.isPending} onClick={() => look.mutate()}>
                  {look.isPending ? "Reading…" : "See what it would do"}
                </button>
              </div>
              <p className="small muted">Nothing is saved yet. You see a list first.</p>
            </section>
            <section className="card" aria-label="What stands in the file">
              <h2 className="section-title">What stands in the file</h2>
              <pre className="document mono">{EXAMPLE}</pre>
              <div className="under">
                <p className="small muted">A name and one host make a whole file. No passwords and no keys stand in it.</p>
                <CopyButton text={EXAMPLE} label="Copy the example" />
              </div>
            </section>
          </div>
        </>
      )}
      <InTerminal commands={["machinarchy import --example", "machinarchy import FILE"]} />
    </div>
  );
}

function Row({ file, as, about, onRemove, children }: { file: Chosen; as?: string; about: string; onRemove: () => void; children?: React.ReactNode }) {
  const name = visible(as ?? file.name);
  return (
    <li>
      <span className="mono">{name}</span>
      <span className="small muted">{about}</span>
      <span className="picked-do">
        {children}
        <button type="button" className="btn btn-ghost btn-sm" aria-label={`Take ${name} off the list`} onClick={onRemove}>
          Take off
        </button>
      </span>
    </li>
  );
}

function PickButton({ label, onFiles }: { label: string; onFiles: (files: File[]) => void }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <span className="picked-do">
      <input
        ref={input}
        type="file"
        hidden
        aria-label={label}
        onChange={(e) => {
          onFiles([...(e.target.files ?? [])]);
          e.target.value = "";
        }}
      />
      <button type="button" className="btn btn-primary btn-sm" onClick={() => input.current?.click()}>
        {label}
      </button>
    </span>
  );
}

function Drop({ onFiles }: { onFiles: (files: File[]) => void }) {
  const [over, setOver] = useState(false);
  const drag = (event: DragEvent, inside: boolean) => {
    event.preventDefault();
    setOver(inside);
  };
  return (
    <label
      className={over ? "drop over" : "drop"}
      onDragOver={(e) => drag(e, true)}
      onDragLeave={(e) => drag(e, false)}
      onDrop={(e) => {
        drag(e, false);
        onFiles([...e.dataTransfer.files]);
      }}
    >
      <Icon name="download" size={28} />
      <strong>Drop the file here, or choose it</strong>
      <span className="small muted">YAML or JSON. Up to 1 MiB, with the files it names.</span>
      <input
        type="file"
        multiple
        className="sr"
        aria-label="Choose files"
        onChange={(e) => {
          onFiles([...(e.target.files ?? [])]);
          // The same file can be chosen again after it was corrected.
          e.target.value = "";
        }}
      />
      <span className="btn" aria-hidden="true">
        Choose files
      </span>
    </label>
  );
}
