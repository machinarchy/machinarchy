// What a plan would change: one row for each change with the hosts it is for,
// so the same change on 50 hosts is read once.
import { Fragment } from "react";
import type { ConfigPlan } from "../api";
import { Table } from "../components/Table";
import { visible } from "../visible";
import { changeWords } from "./format";

type Item = NonNullable<ConfigPlan["hosts"][number]["items"]>[number];

/** What a plan found about an item on a host, in words. */
export const itemWords: Record<string, string> = {
  drifted: "Would change",
  failed: "Could not be checked",
  skipped: "Not checked",
  unknown: "Not known",
  compliant: "Already right",
};
// So many hosts are named at once; of more, how many they are.
const NAMED = 3;

/** Equal findings about the same item are one row. The rows keep the order of the configuration. */
export function changeRows(hosts: ConfigPlan["hosts"]): { key: string; item: Item; hosts: string[] }[] {
  const rows = new Map<string, { key: string; item: Item; place: number; hosts: string[] }>();
  for (const host of hosts) {
    host.items?.forEach((item, place) => {
      if (item.status === "compliant") return;
      const { type, id, status, error, changes, truncated, conflicts } = item;
      const key = JSON.stringify([type, id, status, error, changes, truncated, conflicts]);
      const row = rows.get(key);
      if (row) row.hosts.push(host.name);
      else rows.set(key, { key, item, place, hosts: [host.name] });
    });
  }
  return [...rows.values()].sort((a, b) => a.place - b.place);
}

/** The hosts something is about: a few by name, many as a number that opens. */
export function HostNames({ names, all }: { names: string[]; all: number }) {
  const list = (
    <span className="mono">
      {names.map((name, i) => (
        <Fragment key={name + i}>
          {i > 0 && ", "}
          <span className="nowrap">{visible(name)}</span>
        </Fragment>
      ))}
    </span>
  );
  if (names.length <= NAMED) return list;
  return (
    <details>
      <summary>{names.length === all ? `all ${all} hosts` : `${names.length} hosts`}</summary>
      {list}
    </details>
  );
}

export function PlanChanges({ hosts }: { hosts: ConfigPlan["hosts"] }) {
  const rows = changeRows(hosts);
  if (rows.length === 0) return null;
  return (
    <>
      <Table label="What would change">
        <thead>
          <tr className="label">
            <th>Item</th>
            <th>Now → after</th>
            <th>Hosts</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(({ key, item, hosts: names }) => (
            <tr key={key} className="needs">
              <td>
                <span className="chip-type mono">{item.type}</span> <span className="mono">{visible(item.id)}</span>
              </td>
              <td className="small mono">
                {item.status !== "drifted" && (
                  <div>
                    {itemWords[item.status] ?? item.status}
                    {item.error && `: ${visible(item.error.message || item.error.class || "")}`}
                  </div>
                )}
                {item.changes?.map((change) => (
                  <div key={change.property}>{visible(changeWords(change))}</div>
                ))}
                {item.truncated && <div className="muted">changes cut short</div>}
                {item.conflicts?.map((c) => (
                  <div key={c.assignmentName + c.otherItemId} className="muted">
                    also in assignment {visible(c.assignmentName)}, item {visible(c.otherItemId)}
                  </div>
                ))}
              </td>
              <td className="small">
                <HostNames names={names} all={hosts.length} />
              </td>
            </tr>
          ))}
        </tbody>
      </Table>
      {rows.some(({ item }) => item.changes?.some((c) => !c.from && !c.to)) && (
        <p className="small muted">What is in a file on a host is not shown, because it can be a secret.</p>
      )}
    </>
  );
}
