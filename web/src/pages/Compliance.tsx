import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { api, type ComplianceReport } from "../api";
import { quote } from "../config/format";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { type LampState } from "../status";
import { Ago } from "../components/Ago";

const look = (result: string): { lamp: LampState; label: string } =>
  result === "pass" ? { lamp: "ok", label: "Pass" } : result === "fail" ? { lamp: "attention", label: "Fail" } : { lamp: "idle", label: "Unknown" };

export function Compliance() {
  const packs = useQuery({ queryKey: ["compliance-packs"], queryFn: api.compliancePacks });
  const items = packs.data?.items ?? [];
  const [picked, setPicked] = useState("");
  const pack = items.find((p) => p.name === picked) ?? items[0];

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Compliance</h1>
          <p className="small muted">What the drift checks say about a baseline's checks. Read when you open it; no host is contacted.</p>
        </div>
      </header>
      <p className="small muted">This page reads the report; assigning a baseline is done in the CLI.</p>
      {packs.error && <Failure title="Couldn't load baselines" error={packs.error} onRetry={() => void packs.refetch()} />}
      {packs.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60]} />
          </div>
        </Skeleton>
      )}
      {packs.data && items.length === 0 && (
        <EmptyState title="No baselines">
          <p>This server has no built-in baseline packs.</p>
        </EmptyState>
      )}
      {pack && (
        <>
          <div className="chips" role="group" aria-label="Baselines">
            {items.map((p) => (
              <button key={p.name} type="button" className={p.name === pack.name ? "chip on" : "chip"} aria-pressed={p.name === pack.name} onClick={() => setPicked(p.name)}>
                {p.name}
              </button>
            ))}
          </div>
          <p className="cli mono">machinarchy compliance report {quote(pack.name)}</p>
          <p className="small muted">{pack.title}</p>
          {(pack.warnings ?? []).map((w) => (
            <p key={w} className="small muted">{w}</p>
          ))}
          <Report key={pack.name} pack={pack.name} />
        </>
      )}
    </div>
  );
}

function Report({ pack }: { pack: string }) {
  const [cursors, setCursors] = useState<string[]>([""]);
  const report = useQuery({ queryKey: ["compliance-report", pack, cursors], queryFn: () => walk(pack, cursors) });
  const r = report.data;
  return (
    <section aria-label="Report">
      {report.error && <Failure title="Couldn't load the report" error={report.error} onRetry={() => void report.refetch()} />}
      {report.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[62, 48, 70]} />
          </div>
        </Skeleton>
      )}
      {r && (
        <>
          <p className="small muted">Computed <Ago at={r.generatedAt} /></p>
          {r.incomplete && <p className="small" role="status">This report is incomplete: {(r.incompleteReasons ?? []).join("; ") || "some results are missing"}.</p>}
          {(r.environments ?? []).length > 0 && (
            <table className="card table" aria-label="Environments">
              <thead>
                <tr className="label">
                  <th>Environment</th>
                  <th>Hosts</th>
                  <th>Check</th>
                  <th>Pass</th>
                  <th>Fail</th>
                  <th>Unknown</th>
                </tr>
              </thead>
              <tbody>
                {(r.environments ?? []).flatMap((e) =>
                  e.checks.map((c) => (
                    <tr key={`${e.environmentId}-${c.checkId}`}>
                      <td className="small">{e.name ?? e.environmentId}</td>
                      <td className="small">{e.hosts}</td>
                      <td className="small mono">{c.checkId}</td>
                      <td className="small">{c.pass}</td>
                      <td className="small">{c.fail}</td>
                      <td className="small">{c.unknown}</td>
                    </tr>
                  )),
                )}
              </tbody>
            </table>
          )}
          {(r.hosts ?? []).length === 0 && <p className="muted">No host is in this report.</p>}
          {(r.hosts ?? []).length > 0 && (
            <table className="card table" aria-label="Hosts">
              <thead>
                <tr className="label">
                  <th>Host</th>
                  <th>Check</th>
                  <th>Result</th>
                  <th>Why</th>
                </tr>
              </thead>
              <tbody>
                {(r.hosts ?? []).flatMap((h) =>
                  h.checks.map((c) => {
                    const l = look(c.result);
                    return (
                      <tr key={`${h.hostId}-${c.checkId}`} title={c.doesNotProve}>
                        <td className="host-name">{h.name}</td>
                        <td className="small">{c.title}</td>
                        <td>
                          <Lamp state={l.lamp} label={l.label} />
                        </td>
                        <td className="small">{c.reason ?? ""}</td>
                      </tr>
                    );
                  }),
                )}
              </tbody>
            </table>
          )}
          <p className="small muted">A pass means the drift check found the items as set; it does not prove more than each check says.</p>
          {r.nextCursor && (
            <button type="button" className="btn" onClick={() => setCursors([...cursors, r.nextCursor ?? ""])}>
              Show more hosts
            </button>
          )}
        </>
      )}
    </section>
  );
}

// Pages are read one after the other and shown together.
async function walk(pack: string, cursors: string[]): Promise<ComplianceReport> {
  const pages: ComplianceReport[] = [];
  for (const cursor of cursors) pages.push(await api.complianceReport(pack, cursor));
  const last = pages[pages.length - 1];
  return { ...last, hosts: pages.flatMap((p) => p.hosts ?? []), incomplete: pages.some((p) => p.incomplete), incompleteReasons: [...new Set(pages.flatMap((p) => p.incompleteReasons ?? []))] };
}
