import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { api, type ComplianceReport } from "../api";
import { quote } from "../config/format";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { unknownWords } from "../reasons";
import { type LampState } from "../status";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";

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
          <p className="small muted">Do your hosts keep a list of known good settings? Built from the last checks; no host is contacted.</p>
        </div>
      </header>
      {packs.error && <Failure title="Couldn't load baselines" error={packs.error} onRetry={() => void packs.refetch()} />}
      {packs.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60]} />
          </div>
        </Skeleton>
      )}
      {packs.data && items.length === 0 && (
        <EmptyState title="No baselines" pose="look">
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
          <p>{pack.title}</p>
          <InTerminal commands={[`machinarchy compliance report ${quote(pack.name)}`]} />
          {(pack.warnings ?? []).map((w) => (
            <p key={w} className="small muted">{w}</p>
          ))}
          <Report key={pack.name} pack={pack.name} />
        </>
      )}
    </div>
  );
}

const order = ["fail", "unknown", "pass"];

function Report({ pack }: { pack: string }) {
  const [picked, setPicked] = useState<string>();
  const [cursors, setCursors] = useState<string[]>([""]);
  const report = useQuery({ queryKey: ["compliance-report", pack, cursors], queryFn: () => walk(pack, cursors) });
  const r = report.data;
  const rows = (r?.hosts ?? [])
    .flatMap((h) => h.checks.map((c) => ({ h, c })))
    .sort((a, b) => order.indexOf(a.c.result) - order.indexOf(b.c.result));
  const count = (result: string) => rows.filter(({ c }) => c.result === result).length;
  // What needs somebody first; the many that pass are one press away.
  const filter = picked ?? (count("fail") > 0 ? "fail" : "all");
  return (
    <section aria-label="Report" className="report">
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
          {(r.environments ?? []).length > 0 && (r.environments ?? []).every((e) => e.checks.every((c) => c.pass + c.fail === 0)) && (
            <div className="card note">
              <p>No host has an answer yet, because nothing checks this list. Save it as a file, publish it as a configuration and assign it to hosts.</p>
              <CopyCommand command={`machinarchy compliance packs show ${quote(pack)} > ${pack}.yaml`} />
            </div>
          )}
          {(r.environments ?? []).length > 0 && (
            <Table label="Environments">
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
            </Table>
          )}
          {(r.hosts ?? []).length === 0 && <p className="muted">No host is in this report.</p>}
          {rows.length > 0 && (
            <div className="chips" role="group" aria-label="Show">
              {["all", ...order].map((f) => (
                <button key={f} type="button" className={f === filter ? "chip on" : "chip"} aria-pressed={f === filter} onClick={() => setPicked(f)}>
                  {f === "all" ? "All" : look(f).label} <span className="count">{f === "all" ? rows.length : count(f)}</span>
                </button>
              ))}
            </div>
          )}
          {rows.length > 0 && (
            <Table label="Hosts">
              <thead>
                <tr className="label">
                  <th>Host</th>
                  <th>Check</th>
                  <th>Result</th>
                  <th>Why</th>
                </tr>
              </thead>
              <tbody>
                {rows
                  .filter(({ c }) => filter === "all" || c.result === filter)
                  .map(({ h, c }) => {
                    const l = look(c.result);
                    return (
                      <tr key={`${h.hostId}-${c.checkId}`} className={c.result === "fail" ? "needs" : undefined} title={c.doesNotProve && `This does not prove ${c.doesNotProve}.`}>
                        <td className="host-name">{h.name}</td>
                        <td className="small">{c.title}</td>
                        <td>
                          <Lamp state={l.lamp} label={l.label} />
                        </td>
                        <td className="small">{c.reason ? unknownWords(c.reason) : ""}</td>
                      </tr>
                    );
                  })}
              </tbody>
            </Table>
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
