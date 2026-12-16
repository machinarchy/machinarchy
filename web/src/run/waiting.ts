// What waits for a second person, read for the Approvals page and the bell.
// There is no stream of these lists.
import { useQuery } from "@tanstack/react-query";
import { api } from "../api";

export function useWaiting() {
  const runs = useQuery({ queryKey: ["approvals"], queryFn: api.pendingRuns, refetchInterval: 10_000 });
  // These two read one resource at a time, so they are asked less often.
  const workflows = useQuery({ queryKey: ["approvals-workflows"], queryFn: api.waitingWorkflowRuns, refetchInterval: 60_000 });
  const enforcement = useQuery({ queryKey: ["approvals-enforcement"], queryFn: api.waitingEnforcement, refetchInterval: 60_000 });
  const rollouts = useQuery({ queryKey: ["approvals-rollouts"], queryFn: api.pendingRollouts, refetchInterval: 10_000 });
  const count = (runs.data?.length ?? 0) + (rollouts.data?.length ?? 0) + (workflows.data?.items.length ?? 0) + (enforcement.data?.items.length ?? 0);
  return { runs, rollouts, workflows, enforcement, count };
}
