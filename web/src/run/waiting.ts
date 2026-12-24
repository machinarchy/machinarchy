// What waits for a second person, read for the Approvals page and the bell.
// There is no stream of these lists. What you started yourself waits for someone
// else, so it does not count as waiting for you.
import { useQuery } from "@tanstack/react-query";
import { api, type WaitingWorkflowRun } from "../api";

export function useWaiting(me: number) {
  const runs = useQuery({ queryKey: ["approvals"], queryFn: api.pendingRuns, refetchInterval: 10_000 });
  // These two read one resource at a time, so they are asked less often.
  const workflows = useQuery({ queryKey: ["approvals-workflows"], queryFn: api.waitingWorkflowRuns, refetchInterval: 60_000 });
  const enforcement = useQuery({ queryKey: ["approvals-enforcement"], queryFn: api.waitingEnforcement, refetchInterval: 60_000 });
  const rollouts = useQuery({ queryKey: ["approvals-rollouts"], queryFn: api.pendingRollouts, refetchInterval: 10_000 });
  const count = (runs.data?.length ?? 0) + (rollouts.data?.length ?? 0) + (workflows.data?.items.length ?? 0) + (enforcement.data?.items.length ?? 0);
  const runsForYou = (runs.data ?? []).filter((r) => r.createdBy?.userId !== me);
  const rolloutsForYou = (rollouts.data ?? []).filter((r) => r.actor?.userId !== me);
  // Neither whoever started a workflow run nor whoever last resumed it may decide.
  const yours = (r: WaitingWorkflowRun) => r.createdByUserId === me || r.actor?.userId === me;
  const workflowsForYou = (workflows.data?.items ?? []).filter((r) => !yours(r));
  const workflowsYours = (workflows.data?.items ?? []).filter(yours);
  // Whoever last changed an assignment asked for its enforcement.
  const enforcementForYou = (enforcement.data?.items ?? []).filter((a) => a.updatedBy !== me);
  const forYou = runsForYou.length + rolloutsForYou.length + workflowsForYou.length + enforcementForYou.length;
  return { runs, rollouts, workflows, enforcement, count, runsForYou, rolloutsForYou, workflowsForYou, workflowsYours, enforcementForYou, forYou };
}
