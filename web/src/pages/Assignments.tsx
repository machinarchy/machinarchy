import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { api, type ConfigAssignment, type TargetRule } from "../api";
import { driftLook } from "../config/format";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { ASSIGNMENT_WRITERS_NOTE, AssignmentForm, useCanWriteAssignments } from "./AssignmentForm";
import { Ago } from "../components/Ago";

// The rule in words, as far as it fits a row.
export function targetsText(t: TargetRule): string {
  if (t.all) return "all hosts";
  const parts = [t.selector && `selector ${t.selector}`, t.groups?.length && `groups ${t.groups.join(", ")}`, t.include?.length && `${t.include.length} named`].filter(Boolean);
  return parts.length ? parts.join(" · ") : "no hosts";
}

export function Assignments() {
  const canWrite = useCanWriteAssignments();
  const [creating, setCreating] = useState(false);
  const list = useQuery({ queryKey: ["assignments"], queryFn: api.assignments });
  const assignments = list.data ?? [];
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Assignments</h1>
          <p className="small muted">Which configuration revision applies to which hosts, and whether they still match it.</p>
        </div>
        <div className="chips">
          <button type="button" className="btn btn-primary" disabled={!canWrite} onClick={() => setCreating(true)}>
            New assignment
          </button>
          {!canWrite && <span className="small muted">{ASSIGNMENT_WRITERS_NOTE}</span>}
        </div>
      </header>
      <p className="small muted">The command next to each action does the same in the CLI. Nothing changes on a host until a plan is applied.</p>
      {creating && <AssignmentForm onClose={() => setCreating(false)} />}
      <p className="cli mono">machinarchy assignments create NAME --configuration NAME --on TARGET --max-targets N</p>
      {list.error && <Failure title="Couldn't load assignments" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[62, 48, 70]} />
          </div>
        </Skeleton>
      )}
      {list.data && assignments.length === 0 && (
        <EmptyState title="No assignments yet">
          <p>An assignment ties a configuration revision to hosts. Create one with the button above or in the CLI.</p>
        </EmptyState>
      )}
      {assignments.length > 0 && (
        <table className="card table" aria-label="Assignments">
          <thead>
            <tr className="label">
              <th>Assignment</th>
              <th>Revision</th>
              <th>Mode</th>
              <th>Hosts</th>
              <th>State</th>
            </tr>
          </thead>
          <tbody>
            {assignments.map((a) => (
              <Row key={a.id} assignment={a} />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

function Row({ assignment: a }: { assignment: ConfigAssignment }) {
  const drift = useQuery({ queryKey: ["assignment-drift", a.id], queryFn: () => api.assignmentDrift(a.id) });
  const look = drift.data ? driftLook(drift.data.state) : undefined;
  return (
    <tr>
      <td>
        <Link className="host-name" to={`/assignments/${encodeURIComponent(a.name)}`}>
          {a.name}
        </Link>
      </td>
      <td className="small mono">r{a.revision}</td>
      <td className="small">{a.mode ?? "detect"}</td>
      <td className="small">{targetsText(a.targets)}</td>
      <td>
        {look && <Lamp state={look.lamp} label={look.label} />}
        {drift.isPending && <span className="small muted">Reading…</span>}
        {drift.error && <span className="small muted">Couldn't read the state</span>}
        {drift.data?.checkedAt && <div className="small muted">checked <Ago at={drift.data.checkedAt} /></div>}
      </td>
    </tr>
  );
}

