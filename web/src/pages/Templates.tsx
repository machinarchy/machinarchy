import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Table } from "../components/Table";
import { useShell } from "../components/Frame";
import { Lines, Skeleton } from "../components/Skeleton";
import { importPath } from "../imports";
import { TemplateChanges } from "./TemplateChanges";
import { useCanRun } from "../run/shared";

export function Templates() {
  const list = useQuery({ queryKey: ["run-templates"], queryFn: api.runTemplates });
  const templates = list.data ?? [];
  // A hint beside the name: without it the list is still right.
  const ids = templates.map((t) => t.id);
  const imports = useQuery({ queryKey: ["import-of", "template", ids], queryFn: () => api.importsOf("template", ids), enabled: ids.length > 0, retry: false });
  const { openTemplate } = useShell();
  const canRun = useCanRun();
  const from = (id: string) => {
    const one = imports.data?.get(id);
    return (
      one && (
        <div className="small muted">
          from the import <Link to={importPath(one)}>{one.name}</Link>
        </div>
      )
    );
  };
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Templates</h1>
          <p className="small muted">Commands your team saved, with the parts a person may fill in. The Run window offers these first.</p>
        </div>
      </header>
      {templates.length > 0 && <CopyCommand label="New template:" command="machinarchy templates create NAME --file FILE" />}
      {list.error && <Failure title="Couldn't load templates" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && templates.length === 0 && (
        <EmptyState title="No templates yet" pose="list">
          <p>Save a command you run often, and anybody who may run can start it without typing it. The quickest way: save a run that worked.</p>
          <CopyCommand command="machinarchy templates create NAME --from-run RUN-ID" />
        </EmptyState>
      )}
      {templates.length > 0 && (
        <Table label="Templates">
          <thead>
            <tr className="label">
              <th>Name</th>
              <th>About</th>
              <th>Revision</th>
              <th>
                <span className="sr">Run it</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {templates.map((t) => (
              <tr key={t.id}>
                <td>
                  <span className="host-name">{t.name}</span>
                  {from(t.id)}
                </td>
                <td className="small">{t.description}</td>
                <td className="small mono">r{t.latestRevision}</td>
                <td className="end">
                  <button type="button" className="btn btn-sm" disabled={!canRun} aria-label={`Run ${t.name}`} onClick={() => openTemplate(t.id)}>
                    Run…
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      <TemplateChanges templates={templates} />
    </div>
  );
}
