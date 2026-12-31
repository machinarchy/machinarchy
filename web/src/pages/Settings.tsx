import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { Failure } from "../components/Failure";
import { Lamp } from "../components/Lamp";
import { Lines, Skeleton } from "../components/Skeleton";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { Table } from "../components/Table";
import { may, rolesInWords } from "../may";

// Owner-only areas. A Reader sees that they exist and who to ask, never their
// data: nothing here calls an owner-only endpoint (98.2).
const ownerOnly: { name: string; what: string; cli?: string; to?: string }[] = [
  { name: "Members", what: "who can sign in, their roles, and invitations", to: "/settings/members" },
  { name: "Secrets", what: "stored credentials; values are never shown", cli: "machinarchy secret" },
  { name: "Audit", what: "the record of who changed what", cli: "machinarchy audit" },
];

export function SettingsWorkspace() {
  const { me, hosts, hostsLoaded } = useShell();
  const environments = useQuery({ queryKey: ["environments"], queryFn: api.environments });
  const owner = may(me).owner;
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Workspace</h1>
          <p className="small muted">The workspace you are signed in to. This page only reads.</p>
        </div>
      </header>
      <section className="card" aria-label="You">
        <h2 className="section-title">You</h2>
        <dl className="facts">
          <dt className="label">Signed in as</dt>
          <dd>{me.username}</dd>
          {me.email && (
            <>
              <dt className="label">Email</dt>
              <dd>{me.email}</dd>
            </>
          )}
          <dt className="label">Role</dt>
          <dd>{rolesInWords(me)}</dd>
          <dt className="label">Hosts</dt>
          <dd>{hostsLoaded ? hosts.length : "…"}</dd>
        </dl>
      </section>
      <section aria-label="Environments">
        <h2 className="heading">Environments</h2>
        {environments.error && <Failure title="Couldn't load environments" error={environments.error} onRetry={() => void environments.refetch()} />}
        {environments.isPending && (
          <Skeleton>
            <div className="card skel-block">
              <Lines widths={[40, 60]} />
            </div>
          </Skeleton>
        )}
        {environments.data && environments.data.length === 0 && <p className="small muted">No environments. Hosts are not split into environments.</p>}
        {environments.data && environments.data.length > 0 && (
          <Table label="Environments">
            <thead>
              <tr className="label">
                <th>Name</th>
                <th>Protected</th>
              </tr>
            </thead>
            <tbody>
              {environments.data.map((e) => (
                <tr key={e.id}>
                  <td className="host-name">{e.name}</td>
                  <td>
                    {e.protected ? (
                      <span className="protected">
                        <Icon name="lock" size={14} /> Protected
                      </span>
                    ) : (
                      <span className="muted">Not protected</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </section>
      <section aria-label="Owner-only areas">
        <h2 className="heading">Owner only</h2>
        <Table label="Owner-only areas">
          <thead>
            <tr className="label">
              <th>Area</th>
              <th>What it holds</th>
              <th>{owner ? "Where" : "Access"}</th>
            </tr>
          </thead>
          <tbody>
            {ownerOnly.map((a) => (
              <tr key={a.name}>
                <td className="host-name">{a.name}</td>
                <td className="small">{a.what}</td>
                <td className="small">{!owner ? <span className="muted">Owner only. Ask a workspace owner.{a.to === "/settings/members" && <> <Link to={a.to}>See your own rights</Link></>}</span> : a.to ? <Link to={a.to}>Open {a.name}</Link> : <span className="mono">{a.cli}</span>}</td>
              </tr>
            ))}
          </tbody>
        </Table>
      </section>
    </div>
  );
}

export function SettingsServer() {
  const status = useQuery({
    queryKey: ["server-status"],
    queryFn: async () => ({ ready: await api.ready(), version: (await api.version()).version }),
    refetchInterval: 30_000,
    retry: false,
  });
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Server</h1>
          <p className="small muted">The server this page talks to.</p>
        </div>
      </header>
      {status.isError && <Failure title="Server not reachable" error={status.error} onRetry={() => void status.refetch()} />}
      {status.isPending && (
        <Skeleton>
          <div className="card skel-block">
            <Lines widths={[40, 60]} />
          </div>
        </Skeleton>
      )}
      {status.data && (
        <section className="card" aria-label="Server details">
          <dl className="facts">
            <dt className="label">Release</dt>
            <dd className="mono">{status.data.version}</dd>
            <dt className="label">Ready</dt>
            <dd>{status.data.ready ? <Lamp state="ok" label="Ready" /> : <Lamp state="danger" label="Not ready" />}</dd>
          </dl>
        </section>
      )}
      <p className="small muted">Build details, uptime, queue and database state: not available yet.</p>
    </div>
  );
}
