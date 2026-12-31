import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import { api, type FileEntry } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { Table } from "../components/Table";
import { quote } from "../config/format";
import { fileLook, filePath, revisions } from "../files";
import { visible } from "../visible";

const states: FileEntry["state"][] = ["drift", "error", "unknown"];

/** Every file that a configuration names (ADR-132). No text, and nothing is read on a host. */
export function Files() {
  const { hosts } = useShell();
  const [params] = useSearchParams();
  const hostId = params.get("host") ?? "";
  const host = hosts.find((h) => h.metadata.id === hostId)?.metadata.name ?? hostId;
  const files = useQuery({ queryKey: ["files", hostId], queryFn: () => api.files(hostId) });
  const [text, setText] = useState("");
  const [state, setState] = useState<FileEntry["state"]>();
  const all = files.data ?? [];
  const wanted = text.trim().toLowerCase();
  const shown = all.filter((f) => (!state || f.state === state) && (f.path.toLowerCase().includes(wanted) || f.configuration.toLowerCase().includes(wanted)));
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Files</h1>
          <p className="small muted">Every file that a configuration names, and where it is. Machinarchy reads no others on a server.</p>
        </div>
      </header>
      <InTerminal commands={hostId ? [`machinarchy files --host ${quote(host)}`] : ["machinarchy files", "machinarchy files show PATH"]} />
      {hostId && (
        <p>
          Only those of <span className="mono">{host}</span>. <Link to="/files">Show all files</Link>
        </p>
      )}
      {files.error && <Failure title="Couldn't load the files" error={files.error} onRetry={() => void files.refetch()} />}
      {files.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[60, 80, 70]} />
          </div>
        </Skeleton>
      )}
      {files.data && all.length === 0 && (
        <EmptyState title={hostId ? "No files on this host" : "No files yet"} pose="list">
          <p>A file is here when a configuration has an item of the type file.</p>
          <Link to="/configurations" className="btn">
            See the configurations
          </Link>
        </EmptyState>
      )}
      {all.length > 0 && (
        <>
          <div className="chips">
            <input className="field find" type="search" aria-label="Find a file" placeholder="Find by path or configuration" value={text} onChange={(e) => setText(e.target.value)} />
            <button type="button" className={state ? "chip" : "chip on"} aria-pressed={!state} onClick={() => setState(undefined)}>
              All <span className="count">{all.length}</span>
            </button>
            {states.map((s) => {
              const count = all.filter((f) => f.state === s).length;
              return (
                count > 0 && (
                  <button key={s} type="button" className={state === s ? "chip on" : "chip"} aria-pressed={state === s} onClick={() => setState(state === s ? undefined : s)}>
                    {fileLook(s).label} <span className="count">{count}</span>
                  </button>
                )
              );
            })}
          </div>
          {shown.length === 0 ? (
            <p className="muted">No file matches.</p>
          ) : (
            <Table label="Files">
              <thead>
                <tr className="label">
                  <th>File</th>
                  <th>Configuration</th>
                  <th>In use</th>
                  <th>Hosts</th>
                  <th>Last check</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((f) => {
                  const look = fileLook(f.state);
                  return (
                    <tr key={`${f.configurationId}/${f.path}`} className={f.state === "drift" || f.state === "error" ? "needs" : undefined}>
                      <td>
                        <Link to={filePath(f.path)} className="host-name mono file-name">
                          {visible(f.path)}
                        </Link>
                      </td>
                      <td className="mono">{f.configuration}</td>
                      <td>
                        <Uses file={f} />
                      </td>
                      <td>{f.hosts}</td>
                      <td>
                        <Lamp state={look.lamp} label={look.label} />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </Table>
          )}
        </>
      )}
    </div>
  );
}

function Uses({ file }: { file: FileEntry }) {
  if (!file.environments?.length) return <span className="muted">On no host yet</span>;
  return (
    <span className="uses">
      {file.environments.map((e) => (
        <span key={e.environment} className="nowrap">
          {e.environment} <span className="small muted mono">{revisions(e.versions)}</span>
        </span>
      ))}
    </span>
  );
}
