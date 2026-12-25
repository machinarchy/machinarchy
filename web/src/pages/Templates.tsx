import { useQuery } from "@tanstack/react-query";
import { api } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lines, Skeleton } from "../components/Skeleton";
import { quote } from "../config/format";
import { TemplateChanges } from "./TemplateChanges";

export function Templates() {
  const list = useQuery({ queryKey: ["run-templates"], queryFn: api.runTemplates });
  const templates = list.data ?? [];
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Templates</h1>
          <p className="small muted">Saved runs with named parameters. Arguments stay hidden from a Reader.</p>
        </div>
      </header>
      <p className="small muted">This page reads templates; creating and publishing are done in the CLI.</p>
      <p className="cli mono">machinarchy templates</p>
      {list.error && <Failure title="Couldn't load templates" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && templates.length === 0 && (
        <EmptyState title="No templates yet">
          <p>A template saves a run to start again. Create one in the CLI.</p>
        </EmptyState>
      )}
      {templates.length > 0 && (
        <table className="card table" aria-label="Templates">
          <thead>
            <tr className="label">
              <th>Name</th>
              <th>About</th>
              <th>Revision</th>
              <th>CLI</th>
            </tr>
          </thead>
          <tbody>
            {templates.map((t) => (
              <tr key={t.id}>
                <td className="host-name">{t.name}</td>
                <td className="small">{t.description}</td>
                <td className="small mono">r{t.latestRevision}</td>
                <td className="small mono muted">machinarchy templates show {quote(t.name)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <TemplateChanges templates={templates} />
    </div>
  );
}
