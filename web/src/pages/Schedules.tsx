import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { whoIs } from "../config/format";
import { failedRun } from "../schedules";
import { Ago } from "../components/Ago";

export function Schedules() {
  const list = useQuery({ queryKey: ["schedules"], queryFn: api.schedules });
  const schedules = list.data ?? [];
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Schedules</h1>
          <p className="small muted">Runs started on a timetable, as the person who last changed or enabled them.</p>
        </div>
      </header>
      <p className="small muted">This page reads schedules; creating, enabling and disabling are done in the CLI.</p>
      <p className="cli mono">machinarchy schedules</p>
      {list.error && <Failure title="Couldn't load schedules" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && schedules.length === 0 && (
        <EmptyState title="No schedules yet">
          <p>A schedule starts a task on a timetable. Create one in the CLI.</p>
        </EmptyState>
      )}
      {schedules.length > 0 && (
        <table className="card table" aria-label="Schedules">
          <thead>
            <tr className="label">
              <th>Name</th>
              <th>When</th>
              <th>State</th>
              <th>Next</th>
              <th>Last</th>
              <th>Runs as</th>
            </tr>
          </thead>
          <tbody>
            {schedules.map((s) => {
              const timetable = s.spec?.timetable;
              return (
                <tr key={s.id}>
                  <td className="host-name">{s.name}</td>
                  <td className="small mono">{timetable ? `${timetable.cron}${timetable.timeZone ? ` ${timetable.timeZone}` : ""}` : ""}</td>
                  <td>
                    {s.status?.suspendedReason ? (
                      <Lamp state="attention" label={`Suspended: ${s.status.suspendedReason}`} />
                    ) : s.enabled ? (
                      <Lamp state="ok" label="Enabled" />
                    ) : (
                      <Lamp state="idle" label="Disabled" />
                    )}
                  </td>
                  <td className="small">{s.enabled && s.status?.nextFireAt ? new Date(s.status.nextFireAt).toLocaleString() : ""}</td>
                  <td className="small">
                    {s.status?.lastFiring && (
                      <>
                        {s.status.lastFiring.operationId ? (
                          <Link to={`/runs/${s.status.lastFiring.operationId}`}>
                            {s.status.lastFiring.outcome} <Ago at={s.status.lastFiring.scheduledFor} focusable={false} />
                          </Link>
                        ) : (
                          <>
                            {s.status.lastFiring.outcome} <Ago at={s.status.lastFiring.scheduledFor} />
                          </>
                        )}
                        {s.status.lastFiring.reason && <div className="muted">{s.status.lastFiring.reason}</div>}
                      </>
                    )}
                    {failedRun(s) && (
                      <div>
                        <Link to={`/runs/${failedRun(s)}`}>last finished run failed</Link>
                      </div>
                    )}
                  </td>
                  <td className="small">{whoIs(s.runsAs)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
}
