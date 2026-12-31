// Who may do what (ADR-131 §4). The server says it; nothing here is worked out
// from a role's name, and nothing is changed here.
import { useQuery } from "@tanstack/react-query";
import { api, type RightsLine, type RightsSubject } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { InTerminal } from "../components/InTerminal";
import { Lines, Skeleton } from "../components/Skeleton";
import { Table } from "../components/Table";
import { visible } from "../visible";

const roleNames: Record<string, string> = { owner: "Owner", operator: "Operator", reader: "Reader" };
const roleName = (role: string) => roleNames[role] ?? role;

const useRights = (enabled = true) => useQuery({ queryKey: ["rights"], queryFn: api.rights, enabled, retry: false });

/** Each environment that somebody has a role in, in the order the server gives them. */
function environmentsIn(subjects: RightsSubject[]): { id: number; name: string }[] {
  const found = new Map<number, string>();
  for (const s of subjects) for (const e of s.environments ?? []) if (!found.has(e.environmentId)) found.set(e.environmentId, e.environment);
  return [...found].map(([id, name]) => ({ id, name }));
}

const Loading = () => (
  <Skeleton>
    <div className="card skel-block">
      <Lines widths={[40, 60, 50]} />
    </div>
  </Skeleton>
);

function EnvironmentTitle({ id, name }: { id: number; name: string }) {
  const { environments } = useShell();
  return (
    <span className="nowrap">
      {visible(name)}{" "}
      {environments.find((e) => e.id === id)?.protected && (
        <span title="Protected">
          <Icon name="lock" size={12} />
        </span>
      )}
    </span>
  );
}

/** A role that counts only here stands out from the one of the whole workspace. */
function RoleHere({ role, from }: { role: string; from: string }) {
  if (from !== "environment") return <>{roleName(role)}</>;
  return (
    <>
      <strong>{roleName(role)}</strong>
      <span className="small muted given"> given here</span>
    </>
  );
}

/** For an owner: everybody and every API token, a column for each environment. */
export function WhoMayDoWhat() {
  const { me } = useShell();
  const rights = useRights();
  if (rights.error) return <Failure title="Couldn't load who may do what" error={rights.error} onRetry={() => void rights.refetch()} />;
  if (!rights.data) return <Loading />;
  const { items, may } = rights.data;
  const environments = environmentsIn(items);
  // With one environment and no token the list above says all of it.
  const table = environments.length > 1 || items.some((s) => s.kind === "token");
  return (
    <>
      {table && (
        <section aria-label="Who may do what, and where" className="stack">
          <div>
            <h2 className="heading">Who may do what, and where</h2>
            <p className="small muted">The role that counts in each environment. It only shows: you change a role in the list above.</p>
          </div>
          <div className="wide-table">
            <Table label="Who may do what">
              <thead>
                <tr className="label">
                  <th>Name</th>
                  {environments.map((e) => (
                    <th key={e.id}>
                      <EnvironmentTitle {...e} />
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {items.map((s) => (
                  <tr key={`${s.kind}/${s.id}`}>
                    <td>
                      <strong className={s.kind === "token" ? "mono" : undefined}>{visible(s.name)}</strong>
                      <span className="small muted">
                        {s.kind === "token" ? ` token of ${visible(s.user ?? "")}${s.only === "import" ? ", only imports" : s.only ? `, only ${s.only}` : ""}` : s.id === me.id ? " you" : ""}
                      </span>
                    </td>
                    {environments.map((e) => {
                      const here = s.environments?.find((r) => r.environmentId === e.id);
                      return <td key={e.id}>{here ? <RoleHere {...here} /> : <span className="muted">Nothing</span>}</td>;
                    })}
                  </tr>
                ))}
              </tbody>
            </Table>
          </div>
        </section>
      )}
      <details className="card may">
        <summary>
          <strong>What each role may do</strong>
        </summary>
        <div className="may-lines">
          <MayList title="Everybody" lines={may.filter((l) => l.needs === "reader")} />
          <MayList title="Operators, where they are operator" lines={may.filter((l) => l.needs === "operator" && l.where === "environments")} />
          <MayList title="Operators in at least one environment" lines={may.filter((l) => l.needs === "operator" && l.where === "somewhere")} />
          <MayList title="Operators in the whole workspace" lines={may.filter((l) => l.needs === "operator" && l.where === "workspace")} />
          <MayList title="Owners" lines={may.filter((l) => l.needs === "owner")} />
        </div>
        <p className="small muted may-foot">Operators may also do what everybody may, and owners all of it.</p>
      </details>
    </>
  );
}

function MayList({ title, lines, can }: { title: string; lines: RightsLine[]; can?: boolean }) {
  if (lines.length === 0) return null;
  return (
    <section>
      <h3>{title}</h3>
      <ul className={can === undefined ? "small" : can ? "small can" : "small can muted"}>
        {lines.map((l) => (
          <li key={l.text}>
            {can && <Icon name="check" size={14} />}
            <span>{l.text}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

const inWords = (names: string[]) => (names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`);

/** For everybody else: their own role in each environment and what it allows. */
export function OwnRights() {
  const rights = useRights();
  const { me } = useShell();
  const own = rights.data?.items.find((s) => s.kind === "member" && s.id === me.id);
  const may = rights.data?.may ?? [];
  const environments = own?.environments ?? [];
  const everywhere = own?.role === "operator" || own?.role === "owner";
  const operator = environments.filter((e) => e.role === "operator").map((e) => visible(e.environment));
  const allowed = (l: RightsLine) => l.needs === "reader" || own?.role === "owner" || (l.needs === "operator" && (everywhere || (l.where === "somewhere" && operator.length > 0)));
  const here = (l: RightsLine) => !allowed(l) && l.needs === "operator" && l.where === "environments" && operator.length > 0;
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">Your rights</h1>
          {own && (
            <p className="small muted">
              You are {own.role === "reader" ? "a reader" : `an ${own.role}`}
              {!everywhere && operator.length > 0 && `, and operator in ${inWords(operator)}`}. An owner can change that.
            </p>
          )}
        </div>
      </header>
      {rights.error && <Failure title="Couldn't load your rights" error={rights.error} onRetry={() => void rights.refetch()} />}
      {rights.isPending && <Loading />}
      {own && (
        <>
          {environments.length > 1 && (
            <Table label="Your role in each environment" className="narrow">
              <thead>
                <tr className="label">
                  <th>Environment</th>
                  <th>Your role</th>
                </tr>
              </thead>
              <tbody>
                {environments.map((e) => (
                  <tr key={e.environmentId}>
                    <td>
                      <strong>
                        <EnvironmentTitle id={e.environmentId} name={e.environment} />
                      </strong>
                    </td>
                    <td>
                      <RoleHere {...e} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </Table>
          )}
          <section className="card may" aria-label="What you may do">
            <h2 className="section-title">What you may do</h2>
            <div className="may-lines">
              <MayList title="Everywhere" lines={may.filter(allowed)} can />
              <MayList title={`In ${inWords(operator)}`} lines={may.filter(here)} can />
              <MayList title="Not with your role" lines={may.filter((l) => !allowed(l) && !here(l))} can={false} />
            </div>
          </section>
          <InTerminal commands={["machinarchy rights"]} />
        </>
      )}
    </div>
  );
}
