import type { ConfigPlan } from "../api";

const hostCount = (n: number) => `${n} ${n === 1 ? "host" : "hosts"}`;

// The first line of a plan, the same as the CLI prints (PlanSummary in internal/cli/commands/shared).
// An item counts as right only when its host was observed and the server said compliant.
export function planSummary(hosts: { state?: string; items: { status: string }[] | null }[]): string {
  if (hosts.length === 0) return "No hosts in this plan.";
  let change = 0;
  let right = 0;
  let failed = 0;
  let unchecked = 0;
  let silent = 0;
  for (const host of hosts) {
    const observed = host.state === "observed";
    const items = host.items ?? [];
    if (!observed || items.length === 0) silent++;
    for (const { status } of items) {
      if (!observed || ["not_run", "skipped", "unknown"].includes(status)) unchecked++;
      else if (status === "drifted") change++;
      else if (status === "compliant") right++;
      else failed++;
    }
  }
  const noResult = `No result from ${hostCount(silent)}.`;
  if (change + right + failed + unchecked === 0) return noResult;
  const parts = [`${change} to change`, `${right} already right`];
  if (failed > 0) parts.push(`${failed} failed`);
  if (unchecked > 0) parts.push(`${unchecked} not checked`);
  return `${parts.join(" · ")}, on ${hostCount(hosts.length)}.${silent > 0 ? ` ${noResult}` : ""}`;
}

export function PlanSummary({ plan }: { plan: ConfigPlan }) {
  return <p>{planSummary(plan.hosts)}</p>;
}
