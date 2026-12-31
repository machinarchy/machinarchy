import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api } from "../api";
import { TEXT_HIDDEN, driftLook, quote, shouldBe } from "../config/format";
import { Failure } from "../components/Failure";
import { FromImport } from "../components/FromImport";
import { InTerminal } from "../components/InTerminal";
import { Lamp } from "../components/Lamp";
import { Spinner } from "../components/Spinner";
import { targetsText } from "./Assignments";
import { ASSIGNMENT_WRITERS_NOTE, AssignmentForm, PauseForm, useCanWriteAssignments } from "./AssignmentForm";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";
import { pathWords, reasonWords } from "../reasons";

type Filter = "all" | "differs" | "paused";

export function AssignmentPage() {
  const { name = "" } = useParams();
  const assignment = useQuery({ queryKey: ["assignment", name], queryFn: () => api.assignment(name) });
  const drift = useQuery({ queryKey: ["assignment-drift", name], queryFn: () => api.assignmentDrift(name) });
  const decisions = useQuery({ queryKey: ["policy-decisions", name], queryFn: () => api.policyDecisions(name) });
  const canWrite = useCanWriteAssignments();
  const queries = useQueryClient();
  const [form, setForm] = useState<"edit" | "pause" | null>(null);
  const resume = useMutation<unknown, Error, string>({
    mutationFn: (pauseId) => api.resumeAssignment(name, pauseId),
    onSuccess: () => void queries.invalidateQueries({ queryKey: ["assignment-drift"] }),
  });
  const navigate = useNavigate();
  const plan = useMutation({
    mutationFn: () => api.planAssignment(name),
    onSuccess: (made) => void navigate(`/plans/${encodeURIComponent(made.id)}`),
  });
  const [filter, setFilter] = useState<Filter>("all");
  const [explain, setExplain] = useState<{ host: string; item: string } | null>(null);
  const a = assignment.data;
  const d = drift.data;
  const pauses = d?.pauses ?? [];
  const pausedHosts = new Set(pauses.filter((p) => p.hostId).map((p) => p.hostId));
  const wholePause = pauses.some((p) => !p.hostId);
  const hosts = d?.hosts ?? [];
  const shown = hosts.filter((h) => (filter === "differs" ? h.state === "drift" : filter === "paused" ? wholePause || pausedHosts.has(h.hostId) : true));
  const q = quote(name);

  return (
    <div className="page">
      <p className="small muted">
        <Link to="/assignments">Assignments</Link> / {name}
      </p>
      {assignment.error && <Failure title="Couldn't load the assignment" error={assignment.error} onRetry={() => void assignment.refetch()} />}
      {assignment.isPending && <Spinner size="sm" label="Loading assignment…" />}
      {a && (
        <header className="page-head">
          <div>
            <h1 className="title">
              {a.name} r{a.revision}
            </h1>
            <p className="small muted">
              {a.mode === "enforce" ? "Corrects hosts by itself" : "Only reports what differs"} · {targetsText(a.targets)}
              {d?.checkedAt && <> · last check <Ago at={d.checkedAt} /></>}
              {d ? ` · ${hosts.filter((h) => h.state === "compliant").length} match, ${hosts.filter((h) => h.state === "drift").length} differ, ${pauses.length} paused` : ""}
            </p>
          </div>
        </header>
      )}
      {a && <FromImport kind="assignment" id={a.id} />}
      <div className="chips">
        <button type="button" className="btn" disabled={!canWrite || !a} onClick={() => setForm("edit")}>
          Change
        </button>
        <button type="button" className="btn" disabled={!canWrite || !d} onClick={() => setForm("pause")}>
          Pause
        </button>
        <button type="button" className="btn btn-primary" disabled={!canWrite || !a || plan.isPending} onClick={() => plan.mutate()}>
          Make a plan
        </button>
        {!canWrite && <span className="small muted">{ASSIGNMENT_WRITERS_NOTE}</span>}
      </div>
      {plan.error && (
        <p className="alert" role="alert">
          {plan.error.message}
        </p>
      )}
      <p className="small muted">A plan only looks at the hosts and changes none. Applying it is a separate step on the plan.</p>
      <InTerminal
        commands={[`machinarchy assignments plan ${q}`, `machinarchy assignments update ${q} --mode ${a?.mode === "enforce" ? "detect" : "enforce"}`, `machinarchy assignments decisions ${q}`]}
      />
      {form === "edit" && a && <AssignmentForm existing={a} onClose={() => setForm(null)} />}
      {form === "pause" && <PauseForm assignment={name} hosts={hosts} onClose={() => setForm(null)} />}
      {drift.error && <Failure title="Couldn't load the drift" error={drift.error} onRetry={() => void drift.refetch()} />}
      {d?.message && <p className="small muted">{d.message}</p>}
      {d && (
        <div className="chips">
          {(["all", "differs", "paused"] as Filter[]).map((f) => (
            <button key={f} type="button" className={f === filter ? "chip on" : "chip"} aria-pressed={f === filter} onClick={() => setFilter(f)}>
              {f === "all" ? "All" : f === "differs" ? "Differs" : "Paused"}{" "}
              <span className="count">{f === "all" ? hosts.length : f === "differs" ? hosts.filter((h) => h.state === "drift").length : hosts.filter((h) => wholePause || pausedHosts.has(h.hostId)).length}</span>
            </button>
          ))}
        </div>
      )}
      {d && hosts.length === 0 && <p className="muted">No host matched at the last check.</p>}
      {shown.length > 0 && (
        <Table label="Hosts">
          <thead>
            <tr className="label">
              <th>Host</th>
              <th>State</th>
              <th>Items that differ</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((h) => {
              const look = driftLook(h.state);
              return (
                <tr key={h.hostId} className={h.state === "drift" ? "needs" : undefined}>
                  <td className="host-name">{h.name}</td>
                  <td>
                    <Lamp state={look.lamp} label={look.label} />
                    {h.errorClass && <div className="small muted">{reasonWords(h.errorClass)}</div>}
                  </td>
                  <td>
                    {(h.driftedItems ?? []).map((item) => (
                      <button key={item} type="button" className="chip" onClick={() => setExplain({ host: h.name, item })}>
                        {item}
                      </button>
                    ))}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      )}
      {explain && <Explain assignment={name} host={explain.host} item={explain.item} onClose={() => setExplain(null)} />}
      {(d?.suspended ?? []).length > 0 && (
        <section aria-label="Stopped items">
          <h2 className="label">Enforcement stopped</h2>
          <Table>
            <tbody>
              {d?.suspended?.map((s) => (
                <tr key={`${s.hostId}/${s.itemId}`}>
                  <td className="mono">{s.itemId}</td>
                  <td className="small">{s.reason}</td>
                  <td className="small muted">after {s.attempts} tries, <Ago at={s.since} /></td>
                </tr>
              ))}
            </tbody>
          </Table>
        </section>
      )}
      <section aria-label="Pauses">
        <h2 className="label">Pauses</h2>
        {resume.error && (
          <p className="alert" role="alert">
            {resume.error.message}
          </p>
        )}
        {d && pauses.length === 0 && <p className="small muted">Nothing is paused.</p>}
        {pauses.length > 0 && (
          <Table>
            <thead>
              <tr className="label">
                <th>Pause</th>
                <th>Hosts</th>
                <th>Until</th>
                <th>Why</th>
                <th>Resume</th>
              </tr>
            </thead>
            <tbody>
              {pauses.map((p) => (
                <tr key={p.id}>
                  <td className="small">{p.kind === "suppression" ? "Paused by hand" : "Maintenance window"}</td>
                  <td className="small">{p.hostId ? (hosts.find((h) => h.hostId === p.hostId)?.name ?? p.hostId) : "all"}</td>
                  <td className="small">{new Date(p.endsAt).toLocaleString()}</td>
                  <td className="small">{p.reason}</td>
                  <td>
                    <button type="button" className="btn btn-sm" disabled={!canWrite || resume.isPending} onClick={() => resume.mutate(p.id)}>
                      Resume
                    </button>
                    <InTerminal commands={[`machinarchy assignments resume ${q} ${quote(p.id)}`]} />
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </section>
      <section aria-label="Policy decisions">
        <h2 className="label">Policy decisions</h2>
        {decisions.error && <Failure title="Couldn't load decisions" error={decisions.error} onRetry={() => void decisions.refetch()} />}
        {decisions.data && decisions.data.length === 0 && <p className="small muted">No policy has allowed or blocked a change to this assignment.</p>}
        {(decisions.data ?? []).length > 0 && (
          <Table label="Decisions">
            <thead>
              <tr className="label">
                <th>When</th>
                <th>Outcome</th>
                <th>For</th>
                <th>Blocked hosts</th>
                <th>Rules</th>
              </tr>
            </thead>
            <tbody>
              {(decisions.data ?? []).map((x) => (
                <tr key={x.id}>
                  <td className="small"><Ago at={x.decidedAt} /></td>
                  <td className="small">{x.outcome === "allowed" ? "Allowed" : x.outcome === "blocked" ? "Stopped" : x.outcome}</td>
                  <td className="small">{pathWords(x.path)}</td>
                  <td className="small">{(x.hosts ?? []).filter((h) => h.blocked).map((h) => h.name).join(", ") || "none"}</td>
                  <td className="small">
                    {(x.violations ?? []).map((v) => `${v.name} r${v.revision}: ${v.ruleId}${v.itemId ? ` (${v.itemId})` : ""}`).join("; ") || "no rule broken"}
                    {x.totalViolations > (x.violations ?? []).length ? ` … ${x.totalViolations} in all` : ""}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </section>
    </div>
  );
}

function Explain({ assignment, host, item, onClose }: { assignment: string; host: string; item: string; onClose: () => void }) {
  const query = useQuery({ queryKey: ["explain", assignment, item], queryFn: () => api.explainItem(assignment, item) });
  const entry = query.data?.entries.find((e) => e.hostName === host);
  const desired = entry?.desired?.find((i) => i.id === item);
  const found = entry?.lastPlan?.host.items?.find((i) => i.id === item);
  const reasons = (entry?.reasons ?? []).filter((r) => !r.itemId || r.itemId === item);
  return (
    <aside className="card explain" aria-label={`Explain ${item} on ${host}`}>
      <header className="page-head">
        <h2 className="title">
          Explain: {item} on {host}
        </h2>
        <button type="button" className="btn btn-ghost btn-sm" aria-label="Close" onClick={onClose}>
          ×
        </button>
      </header>
      {query.isPending && <Spinner size="sm" label="Reading…" />}
      {query.error && <Failure title="Couldn't explain" error={query.error} onRetry={() => void query.refetch()} />}
      {query.data && !entry && <p className="muted">The server has nothing on this item for {host}.</p>}
      {entry && (
        <>
          <p className="label">Should be (r{entry.revision.number})</p>
          {entry.textHidden ? <p className="small muted">{TEXT_HIDDEN}</p> : <pre className="mono document">{desired ? shouldBe(desired.spec) : "—"}</pre>}
          <p className="label">Found on the host</p>
          {found ? (
            <>
              <p className="small">{found.status}</p>
              {(found.changes ?? []).map((c) => (
                <pre key={c.property} className="mono document">
                  {c.property}: {String(JSON.stringify(c.from) ?? "")}
                </pre>
              ))}
            </>
          ) : (
            <p className="small muted">No plan has observed this item on the host yet.</p>
          )}
          {reasons.map((r, i) => (
            <p key={i} className="small">
              {r.source}: {r.class}
              {r.message ? ` — ${r.message}` : ""}
            </p>
          ))}
          <p className="small muted">{entry.assignment.mode === "enforce" ? "Enforce mode." : "Detect mode: Machinarchy only reports this. A fix is a plan, which still asks for approval."}</p>
          <InTerminal commands={[`machinarchy assignments plan ${quote(assignment)}`, `machinarchy assignments pause ${quote(assignment)} --host ${quote(host)} --until TIME --reason TEXT`]} />
        </>
      )}
    </aside>
  );
}
