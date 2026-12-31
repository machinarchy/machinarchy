import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, type ImportNumber } from "../api";
import { shortCommit } from "../config/format";
import { Ago } from "../components/Ago";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { InTerminal } from "../components/InTerminal";
import { Lines, Skeleton } from "../components/Skeleton";
import { Table } from "../components/Table";
import { importPath, whatItDid } from "../imports";
import { useMay } from "../may";
import { useWho } from "../people";

export const IMPORTERS_NOTE = "An operator or owner can import a file.";

/** The way to the page that takes a file. */
export function ImportButton() {
  const can = useMay().somewhere;
  return can ? (
    <Link to="/imports/new" className="btn btn-primary">
      Import a file
    </Link>
  ) : (
    <span className="small muted">{IMPORTERS_NOTE}</span>
  );
}

/** Where the file of a number came from. */
export function CameFrom({ source }: Pick<ImportNumber, "source">) {
  if (!source) return <span className="muted">a file</span>;
  return (
    <span title={`${source.repository} · ${source.path}`}>
      <span className="muted">commit</span> <span className="mono">{shortCommit(source.commit)}</span>
    </span>
  );
}

/** Every import, with its newest number (ADR-128 §6). */
export function Imports() {
  const imports = useQuery({ queryKey: ["imports"], queryFn: api.imports });
  const who = useWho();
  const list = [...(imports.data ?? [])].sort((a, b) => b.latest.createdAt.localeCompare(a.latest.createdAt));
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Imports</h1>
          <p className="small muted">One file holds your hosts and what should be on them. Import it again after a change: only what differs is changed.</p>
        </div>
        <div className="chips">
          <ImportButton />
        </div>
      </header>
      <InTerminal commands={["machinarchy imports", "machinarchy import FILE"]} />
      {imports.error && <Failure title="Couldn't load the imports" error={imports.error} onRetry={() => void imports.refetch()} />}
      {imports.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {imports.data && list.length === 0 && (
        <EmptyState title="No imports yet" pose="list">
          <p>Write your hosts, templates and configurations into one file, or export what is here already, and bring it in as often as you like.</p>
          <code>machinarchy import --example</code>
        </EmptyState>
      )}
      {list.length > 0 && (
        <Table label="Imports">
          <thead>
            <tr className="label">
              <th>Import</th>
              <th>Newest number</th>
              <th>Saved</th>
              <th>What it did</th>
              <th>From</th>
            </tr>
          </thead>
          <tbody>
            {list.map((one) => (
              <tr key={one.id}>
                <td>
                  <Link to={importPath(one)} className="host-name">
                    {one.name}
                  </Link>
                </td>
                <td>{one.latest.number}</td>
                <td>
                  <Ago at={one.latest.createdAt} /> <span className="small muted">by {who(one.latest.createdBy)}</span>
                </td>
                <td>{whatItDid(one.latest)}</td>
                <td>
                  <CameFrom source={one.latest.source} />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </div>
  );
}
