// What waits for a second person, read for the Approvals page and the bell.
// There is no stream of these lists. What you started yourself waits for someone
// else, so it does not count as waiting for you, unless you are the only owner:
// then it is yours to confirm.
import { useQuery } from "@tanstack/react-query";
import { api, type Me, type OperationSummary, type WaitingWorkflowRun } from "../api";

export function useWaiting({ id: me, role }: Pick<Me, "id" | "role">) {
  const runs = useQuery({ queryKey: ["approvals"], queryFn: api.pendingRuns, refetchInterval: 10_000 });
  // These two read one resource at a time, so they are asked less often.
  const workflows = useQuery({ queryKey: ["approvals-workflows"], queryFn: api.waitingWorkflowRuns, refetchInterval: 60_000 });
  const enforcement = useQuery({ queryKey: ["approvals-enforcement"], queryFn: api.waitingEnforcement, refetchInterval: 60_000 });
  const rollouts = useQuery({ queryKey: ["approvals-rollouts"], queryFn: api.pendingRollouts, refetchInterval: 10_000 });
  const count = (runs.data?.length ?? 0) + (rollouts.data?.length ?? 0) + (workflows.data?.items.length ?? 0) + (enforcement.data?.items.length ?? 0);
  const members = useQuery({ queryKey: ["members"], queryFn: api.members, enabled: role === "owner" && count > 0, retry: false });
  const alone = role === "owner" && members.data?.filter((member) => member.role === "owner").length === 1;
  const [runsForYou, runsYours] = split(runs.data && byPerson(runs.data), (r) => alone || r.createdBy?.userId !== me);
  const [rolloutsForYou, rolloutsYours] = split(rollouts.data, (r) => alone || r.actor?.userId !== me);
  // Neither whoever started a workflow run nor whoever last resumed it may decide.
  const yours = (r: WaitingWorkflowRun) => r.createdByUserId === me || r.actor?.userId === me;
  const [workflowsForYou, workflowsYours] = split(workflows.data?.items, (r) => alone || !yours(r));
  // Whoever last changed an assignment asked for its enforcement.
  const [enforcementForYou, enforcementYours] = split(enforcement.data?.items, (a) => alone || a.updatedBy !== me);
  const forYou = runsForYou.length + rolloutsForYou.length + workflowsForYou.length + enforcementForYou.length;
  return {
    runs, rollouts, workflows, enforcement, count, alone, forYou,
    runsForYou, rolloutsForYou, workflowsForYou, enforcementForYou,
    runsYours, rolloutsYours, workflowsYours, enforcementYours,
  };
}

/** The runs of one person stand together, each person where their newest run was. */
function byPerson(runs: OperationSummary[]): OperationSummary[] {
  const people = new Map<unknown, OperationSummary[]>();
  for (const run of runs) {
    const who = run.createdBy?.userId ?? run.id;
    people.set(who, [...(people.get(who) ?? []), run]);
  }
  return [...people.values()].flat();
}

function split<T>(items: T[] | undefined, forYou: (item: T) => boolean): [T[], T[]] {
  const all = items ?? [];
  return [all.filter(forYou), all.filter((item) => !forYou(item))];
}
