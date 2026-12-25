import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { CopyCommand } from "../components/CopyCommand";
import { EmptyState } from "../components/EmptyState";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { useWho } from "../people";
import { cronWords, failedRun } from "../schedules";
import { until } from "../status";
import { Ago } from "../components/Ago";
import { Table } from "../components/Table";

export function Schedules() {
  const list = useQuery({ queryKey: ["schedules"], queryFn: api.schedules });
  const schedules = list.data ?? [];
  const who = useWho();
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Schedules</h1>
          <p className="small muted">Runs that start by themselves at a set time, with the rights of the person who last changed them.</p>
        </div>
      </header>
      {schedules.length > 0 && <CopyCommand label="New schedule:" command="machinarchy schedules create NAME --cron '0 6 * * *' --on TAG -- PROGRAM" />}
      {list.error && <Failure title="Couldn't load schedules" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60, 50]} />
          </div>
        </Skeleton>
      )}
      {list.data && schedules.length === 0 && (
        <EmptyState title="No schedules yet" pose="clock">
          <p>A schedule runs a command by itself, for example a look at the disks every morning at 6.</p>
          <CopyCommand command="machinarchy schedules create morning-disks --cron '0 6 * * *' --on role=web --max-targets 20 -- df -h" />
        </EmptyState>
      )}
      {schedules.length > 0 && (
        <Table label="Schedules">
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
                  <td className="small">
                    {timetable && cronWords(timetable.cron) && (
                      <div className="nowrap">
                        {cronWords(timetable.cron)} {timetable.timeZone}
                      </div>
                    )}
                    {timetable && (
                      <div className="mono muted nowrap">
                        {timetable.cron} {!cronWords(timetable.cron) && timetable.timeZone}
                      </div>
                    )}
                  </td>
                  <td>
                    {s.status?.suspendedReason ? (
                      <Lamp state="attention" label={`Suspended: ${s.status.suspendedReason}`} />
                    ) : s.enabled ? (
                      <Lamp state="ok" label="Enabled" />
                    ) : (
                      <Lamp state="idle" label="Disabled" />
                    )}
                  </td>
                  <td className="small">
                    {s.enabled && s.status?.nextFireAt && (
                      <>
                        <div>{until(s.status.nextFireAt) || "now"}</div>
                        <div className="muted nowrap">{new Date(s.status.nextFireAt).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}</div>
                      </>
                    )}
                  </td>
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
                  <td className="small">{who(s.runsAs, true)}</td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      )}
    </div>
  );
}
