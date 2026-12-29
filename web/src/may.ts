import type { Me } from "./api";
import { useShell } from "./components/Frame";

// What the signed-in person may do (ADR-131 §2, §3). The server decides every
// request; this only says which buttons are on and what is shown.
export function may(me: Me) {
  const owner = me.role === "owner";
  // The operator role in the whole workspace.
  const operate = owner || me.role === "operator";
  const raised = (me.environmentRoles ?? []).filter((r) => r.role === "operator");
  return {
    owner,
    operate,
    // The operator role in one environment at least: enough for a button.
    somewhere: operate || raised.length > 0,
    in: (environmentId?: number) => operate || raised.some((r) => r.environmentId === environmentId),
  };
}

/** "reader, and operator in staging". */
export function rolesInWords(me: Me) {
  const names = me.role === "reader" ? (me.environmentRoles ?? []).filter((r) => r.role === "operator").map((r) => r.environment) : [];
  if (names.length === 0) return me.role ?? "unknown";
  const last = names.pop()!;
  return `${me.role}, and operator in ${names.length ? `${names.join(", ")} and ${last}` : last}`;
}

export function useMay() {
  const { me, hosts } = useShell();
  const allowed = may(me);
  return {
    ...allowed,
    // In every environment of these hosts. A host that is gone needs the
    // whole workspace.
    onHosts: (ids: string[]) => allowed.operate || (ids.length > 0 && ids.every((id) => allowed.in(hosts.find((h) => h.metadata.id === id)?.metadata.environmentId))),
  };
}
