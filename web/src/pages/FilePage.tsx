import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import { api, type FileOfConfiguration } from "../api";
import { Ago } from "../components/Ago";
import { CopyButton } from "../components/CopyButton";
import { DiffLines } from "../components/CompareRevisions";
import { Failure } from "../components/Failure";
import { Icon } from "../components/Icon";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Spinner } from "../components/Spinner";
import { Table } from "../components/Table";
import { diffLines } from "../config/diff";
import { quote, shortCommit, TEXT_HIDDEN } from "../config/format";
import { fileLook, revisions } from "../files";
import { visible } from "../visible";

const hostCount = (n: number) => `${n} ${n === 1 ? "host" : "hosts"}`;
const changeWords: Record<string, string> = { added: "Added", changed: "Changed", removed: "Removed" };

/** One path in every configuration that names it (ADR-132 §2). */
export function FilePage() {
  const [params] = useSearchParams();
  const path = params.get("path") ?? "";
  const file = useQuery({ queryKey: ["file", path], queryFn: () => api.file(path), enabled: !!path });
  const found = file.data?.configurations ?? [];
  return (
    <div className="page">
      <nav aria-label="Breadcrumb" className="crumbs small muted">
        <Link to="/files">Files</Link> / {visible(path.slice(path.lastIndexOf("/") + 1))}
      </nav>
      <header className="page-head">
        <h1 className="title mono path">{visible(path)}</h1>
      </header>
      {!path && <p className="muted">No file was named. Choose one on the page Files.</p>}
      {file.error && <Failure title="Couldn't load this file" error={file.error} onRetry={() => void file.refetch()} />}
      {path && file.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[60, 80, 70]} />
          </div>
        </Skeleton>
      )}
      {found.length > 1 && <p>{found.length} configurations name this file. Each has its own text.</p>}
      {found.map((f) => (
        <OfConfiguration key={f.configurationId} path={path} file={f} titled={found.length > 1} />
      ))}
      {path && <InTerminal commands={[`machinarchy files show ${quote(path)}`]} />}
    </div>
  );
}

function OfConfiguration({ path, file, titled }: { path: string; file: FileOfConfiguration; titled: boolean }) {
  const { environments } = useShell();
  const look = fileLook(file.state);
  const owner = file.owner || file.group ? `${file.owner ?? ""}${file.group ? `:${file.group}` : ""}` : "";
  return (
    <section className="stack" aria-label={`In ${file.configuration}`}>
      {titled && <h2 className="heading">In {file.configuration}</h2>}
      <section className="card" aria-label="Where it is">
        <dl className="fx">
          <div>
            <dt className="small muted">Configuration</dt>
            <dd>
              <Link to={`/configurations/${encodeURIComponent(file.configuration)}`} className="mono">
                {file.configuration}
              </Link>
            </dd>
          </div>
          {(file.environments ?? []).map((e) => (
            <div key={e.environment}>
              <dt className="small muted">
                {e.environment} {environments.find((x) => x.name === e.environment)?.protected && <Icon name="lock" size={12} />}
              </dt>
              <dd>
                <span className="mono">{revisions(e.versions)}</span> on {hostCount(e.hosts)}
              </dd>
            </div>
          ))}
          {!file.environments?.length && (
            <div>
              <dt className="small muted">In use</dt>
              <dd>On no host yet</dd>
            </div>
          )}
          {(file.mode || owner) && (
            <div>
              <dt className="small muted">Mode and owner</dt>
              <dd className="mono">{[file.mode, owner].filter(Boolean).map((x) => visible(x!)).join(" ")}</dd>
            </div>
          )}
          <div>
            <dt className="small muted">Last check</dt>
            <dd>
              <Lamp state={look.lamp} label={look.label} />{" "}
              {file.checkedAt && (
                <span className="small muted">
                  <Ago at={file.checkedAt} />
                </span>
              )}
            </dd>
          </div>
        </dl>
      </section>
      <div className="split even">
        <Text path={path} file={file} />
        <section className="stack" aria-label="Who changed it">
          <h2 className="heading">Who changed it</h2>
          <Table label="Versions">
            <thead>
              <tr className="label">
                <th>Revision</th>
                <th>Change</th>
                <th>When</th>
                <th>By</th>
                <th>Commit</th>
              </tr>
            </thead>
            <tbody>
              {(file.changes ?? []).map((c) => (
                <tr key={c.version}>
                  <td className="mono">r{c.version}</td>
                  <td>{changeWords[c.change] ?? c.change}</td>
                  <td>
                    <Ago at={c.at} />
                  </td>
                  <td>{c.by ? visible(c.by) : <span className="muted">unknown</span>}</td>
                  <td className="mono">{c.commit ? shortCommit(c.commit) : <span className="muted">none</span>}</td>
                </tr>
              ))}
            </tbody>
          </Table>
          {file.olderVersionsLeftOut && <p className="small muted">There are older revisions that are not in this list.</p>}
        </section>
      </div>
    </section>
  );
}

function Text({ path, file }: { path: string; file: FileOfConfiguration }) {
  const [changed, setChanged] = useState(false);
  if (file.textHidden)
    return (
      <section className="card section" aria-label="Text">
        <h2>The text is not shown to you</h2>
        <p className="small muted">{TEXT_HIDDEN} An owner can change your role.</p>
      </section>
    );
  if (file.text === undefined)
    return (
      <section className="card section" aria-label="Text">
        <h2>{file.fromSecret ? "The text is a secret" : "There is no text to show"}</h2>
        <p className="small muted">{file.fromSecret ? "The configuration takes it from a secret when it is applied. Machinarchy never shows it." : "The configuration does not say what stands in it."}</p>
      </section>
    );
  // The revision before the text that is shown.
  const before = (file.changes ?? []).find((c) => c.version < file.version && c.change !== "removed")?.version;
  return (
    <section className="card" aria-label="Text">
      <header className="lane-head">
        <h2>Text</h2>
        {before !== undefined && (
          <div className="chips">
            <button type="button" className={changed ? "chip" : "chip on"} aria-pressed={!changed} onClick={() => setChanged(false)}>
              r{file.version}
            </button>
            <button type="button" className={changed ? "chip on" : "chip"} aria-pressed={changed} onClick={() => setChanged(true)}>
              What changed
            </button>
          </div>
        )}
      </header>
      {changed && before !== undefined ? <Changed path={path} file={file} before={before} /> : <pre className="document mono top">{visible(file.text)}</pre>}
      <div className="under">
        <CopyButton text={file.text} label="Copy the text" />
      </div>
    </section>
  );
}

/** What changed in this file since the revision before. The server gives one text, so the older one comes from its revision. */
function Changed({ path, file, before }: { path: string; file: FileOfConfiguration; before: number }) {
  const old = useQuery({
    queryKey: ["file", path, file.configurationId, before],
    queryFn: async () => {
      const { document } = await api.configurationRevision(file.configurationId, before);
      const spec = document?.items.map((i) => i.spec as { path?: unknown; content?: unknown } | null).find((s) => s?.path === path);
      return typeof spec?.content === "string" ? spec.content : null;
    },
    // A revision never changes.
    staleTime: Infinity,
  });
  if (old.error)
    return (
      <div className="under">
        <Failure title="Couldn't load the revision before" error={old.error} onRetry={() => void old.refetch()} />
      </div>
    );
  if (old.isPending) return <Spinner size="sm" label="Comparing…" />;
  // The line break at the end of both is not a line that somebody wrote.
  const ends = !!old.data?.endsWith("\n") && file.text!.endsWith("\n");
  const lines = (text: string) => (ends ? text.slice(0, -1) : text).split("\n");
  if (old.data === null) return <p className="under small muted">The text of r{before} came from a secret or was not written down, so there is nothing to compare.</p>;
  return (
    <div className="under">
      <DiffLines diff={diffLines(lines(old.data), lines(file.text!))} from={before} to={file.version} />
    </div>
  );
}
