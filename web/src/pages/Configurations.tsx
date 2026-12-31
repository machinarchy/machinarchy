import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useParams } from "react-router";
import { api, type ConfigAssignment, type Configuration } from "../api";
import { TEXT_HIDDEN, shouldBe, quote, shortCommit } from "../config/format";
import { CompareRevisions } from "../components/CompareRevisions";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { FromImport } from "../components/FromImport";
import { InTerminal } from "../components/InTerminal";
import { Lines, Skeleton } from "../components/Skeleton";
import { ConfigForm, WRITERS_NOTE, useCanWriteConfigurations } from "./ConfigForm";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";
import { filePath } from "../files";
import { visible } from "../visible";

type Tab = "items" | "revisions" | "document" | "assigned";

export function Configurations() {
  const { name } = useParams();
  const canWrite = useCanWriteConfigurations();
  const [creating, setCreating] = useState(false);
  const list = useQuery({ queryKey: ["configurations"], queryFn: api.configurations });
  const configurations = list.data ?? [];
  const selected = configurations.find((c) => c.name === name) ?? (name ? undefined : configurations[0]);

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Configurations</h1>
          <p className="small muted">How hosts should be set up. Every change is a new revision; nothing touches a host until a plan is applied.</p>
        </div>
        <div className="chips">
          <button type="button" className="btn btn-primary" disabled={!canWrite} onClick={() => setCreating(true)}>
            New configuration
          </button>
          {!canWrite && <span className="small muted">{WRITERS_NOTE}</span>}
        </div>
      </header>
      <InTerminal commands={["machinarchy configs create NAME --file FILE"]} />
      {creating && <ConfigForm onClose={() => setCreating(false)} />}
      {list.error && <Failure title="Couldn't load configurations" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && configurations.length === 0 && (
        <EmptyState title="No configurations yet">
          <p>A configuration says how a host should be set up. Create one with the button above or in the CLI.</p>
        </EmptyState>
      )}
      {name && list.data && !selected && <p className="muted">No configuration is named {name}.</p>}
      {selected && (
        <div className="config-split">
          <nav aria-label="Configurations" className="config-list">
            {configurations.map((c) => (
              <Link key={c.id} to={`/configurations/${encodeURIComponent(c.name)}`} className={c.id === selected.id ? "card config-pick on" : "card config-pick"}>
                <span className="host-name">{c.name}</span>
                <span className="small muted mono">r{c.latestRevision}</span>
              </Link>
            ))}
          </nav>
          <Detail key={selected.id} configuration={selected} />
        </div>
      )}
    </div>
  );
}

function Detail({ configuration }: { configuration: Configuration }) {
  const canWrite = useCanWriteConfigurations();
  const [publishing, setPublishing] = useState(false);
  const [tab, setTab] = useState<Tab>("items");
  const [number, setNumber] = useState(configuration.latestRevision);
  const revision = useQuery({
    queryKey: ["configuration-revision", configuration.id, number],
    queryFn: () => api.configurationRevision(configuration.id, number),
  });
  const revisions = useQuery({
    queryKey: ["configuration-revisions", configuration.id],
    queryFn: () => api.configurationRevisions(configuration.id),
    enabled: tab === "revisions",
  });
  const assignments = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const using: ConfigAssignment[] = (assignments.data ?? []).filter((a) => a.configurationId === configuration.id);
  const hidden = !!revision.data?.textHidden;
  // What to show for each item: what it should be, or only what it is about.
  const items = hidden
    ? (revision.data?.itemNames ?? []).map((i) => ({ id: i.id, type: i.type, text: i.type === "file" ? "" : (i.target ?? ""), path: i.type === "file" ? i.target : undefined }))
    : (revision.data?.document?.items ?? []).map((i) => {
        const path = i.type === "file" && i.spec && typeof i.spec === "object" ? (i.spec as { path?: unknown }).path : undefined;
        if (typeof path !== "string") return { id: i.id, type: i.type, text: shouldBe(i.spec) };
        return { id: i.id, type: i.type, text: shouldBe({ ...(i.spec as object), path: undefined }), path };
      });
  const tabs: { id: Tab; name: string; count?: number }[] = [
    { id: "items", name: "Items", count: revision.data ? items.length : undefined },
    { id: "revisions", name: "Revisions", count: configuration.latestRevision },
    { id: "document", name: "Document" },
    { id: "assigned", name: "Assigned", count: assignments.data ? using.length : undefined },
  ];

  return (
    <section aria-label={configuration.name} className="config-detail">
      <h2 className="title">
        {configuration.name} <span className="small muted mono">r{number}</span>
        {revision.data?.source && <span className="small muted mono"> · from Git {shortCommit(revision.data.source.commit)}</span>}
      </h2>
      <FromImport kind="config" id={configuration.id} />
      <InTerminal commands={[`machinarchy configs show ${quote(configuration.name)}`, `machinarchy configs revisions ${quote(configuration.name)}`]} />
      <div className="chips">
        <button type="button" className="btn" disabled={!canWrite || !revision.data} onClick={() => setPublishing(true)}>
          New revision
        </button>
        {!canWrite && <span className="small muted">{WRITERS_NOTE}</span>}
      </div>
      {publishing && revision.data && (
        <ConfigForm
          existing={configuration}
          initialDocument={JSON.stringify(revision.data.document ?? { items: [] }, null, 2)}
          onClose={() => setPublishing(false)}
        />
      )}
      <div className="chips" role="tablist">
        {tabs.map((t) => (
          <button key={t.id} type="button" role="tab" aria-selected={t.id === tab} className={t.id === tab ? "chip on" : "chip"} onClick={() => setTab(t.id)}>
            {t.name} {t.count !== undefined && <span className="count">{t.count}</span>}
          </button>
        ))}
      </div>
      {revision.error && <Failure title="Couldn't load the revision" error={revision.error} onRetry={() => void revision.refetch()} />}
      {tab === "items" && revision.data && (
        <Table label="Items">
          <thead>
            <tr className="label">
              <th>Type</th>
              <th>Item</th>
              <th>{hidden ? "What" : "Should be"}</th>
            </tr>
          </thead>
          <tbody>
            {items.map((item) => (
              <tr key={item.id}>
                <td>
                  <span className="chip-type mono">{item.type}</span>
                </td>
                <td className="mono">{item.id}</td>
                <td className="small">
                  {item.path && (
                    <Link to={filePath(item.path)} className="mono">
                      {visible(item.path)}
                    </Link>
                  )}
                  {item.path && item.text && ", "}
                  {item.text}
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      {tab === "items" && hidden && <p className="small muted">{TEXT_HIDDEN}</p>}
      {tab === "revisions" && (
        <>
          <p className="small muted">A revision never changes; hosts get a new one only through a plan.</p>
          {revisions.error && <Failure title="Couldn't load revisions" error={revisions.error} onRetry={() => void revisions.refetch()} />}
          <ul className="card revision-list" aria-label="Revisions">
            {[...(revisions.data ?? [])]
              .sort((a, b) => (b.number ?? 0) - (a.number ?? 0))
              .map((r) => (
                <li key={r.number}>
                  <button type="button" className={r.number === number ? "revision on" : "revision"} onClick={() => { setNumber(r.number ?? number); setTab("items"); }}>
                    <span className="mono">r{r.number}</span>
                    <span className="small muted">
                      {r.createdAt ? <Ago at={r.createdAt} /> : ""}
                      {r.source ? ` · Git ${shortCommit(r.source.commit)}` : " · CLI"}
                      {r.review ? ` · reviewed by ${r.review.approvers.join(", ")}` : ""}
                    </span>
                  </button>
                </li>
              ))}
          </ul>
          {!hidden && <CompareRevisions latest={configuration.latestRevision} queryKey={["configuration", configuration.id]} read={async (n) => (await api.configurationRevision(configuration.id, n)).document} />}
        </>
      )}
      {tab === "document" && hidden && <p className="muted">{TEXT_HIDDEN}</p>}
      {tab === "document" && revision.data && !hidden && (
        <pre className="card document mono" aria-label="Document">
          {JSON.stringify(revision.data.document, null, 2)}
        </pre>
      )}
      {tab === "assigned" && (
        <>
          {assignments.error && <Failure title="Couldn't load assignments" error={assignments.error} onRetry={() => void assignments.refetch()} />}
          {assignments.data && using.length === 0 && <p className="muted">No assignment uses this configuration.</p>}
          {using.length > 0 && (
            <ul className="card revision-list" aria-label="Assigned">
              {using.map((a) => (
                <li key={a.id}>
                  <Link to={`/assignments/${encodeURIComponent(a.name)}`} className="revision">
                    <span className="host-name">{a.name}</span>
                    <span className="small muted">r{a.revision} · {a.mode ?? "detect"}</span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  );
}
