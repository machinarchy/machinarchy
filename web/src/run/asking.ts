// Who may only look can ask an owner for a run, where the server allows it
// (ADR-139). The server decides every request; this chooses the words.
import type { ApprovalReason, Host } from "../api";
import { useShell } from "../components/Frame";
import { may } from "../may";
import type { Forecast } from "./forecast";

/** What whoever asked sees of the run afterwards. */
export const SEES = "You see whether it worked, not what it printed.";

const byRole = (reasons?: ApprovalReason[]) => reasons?.find((r) => r.code === "role");

/** The environments where whoever asked may not run, as the server said them with the run. */
export const roleMissingIn = (reasons?: ApprovalReason[]) => byRole(reasons)?.environments ?? [];

export function useAsking() {
  const { me } = useShell();
  const allowed = may(me);
  const canAsk = me.runRequests === true;
  return {
    /** Runs, or asks for a run, somewhere. */
    canStart: allowed.somewhere || canAsk,
    /** Runs nothing by themselves, in no environment. */
    onlyAsks: canAsk && !allowed.somewhere,
    /** One host without the role makes the whole run a request. */
    mustAsk: (hosts: Host[]) => canAsk && (!allowed.somewhere || hosts.some((h) => !allowed.in(h.metadata.environmentId))),
  };
}

/** The server knows the roles of this moment; until it said them, what the page knows counts. */
export const asksForRole = (forecast: Forecast, known: boolean) => (forecast.state === "said" && forecast.run.allowed ? !!byRole(forecast.run.reasons) : known);
