// What a waiting rollout would change, and the owner's decision on the stage it
// waits for. Approve stays disabled until all of it is on the page.
import { useMutation, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { api, type Rollout } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Spinner } from "../components/Spinner";
import { Items, visible } from "./Approval";
import { OnlyOwner, useOnlyOwner } from "./OnlyOwner";
import { Refusal } from "./Refusal";

type Vars = { id: string; decision: "approve" | "reject"; stage: number; code?: string };
export type RolloutDecision = UseMutationResult<Rollout, Error, Vars>;

export function useRolloutDecision(): RolloutDecision {
  const queries = useQueryClient();
  return useMutation({
    mutationFn: ({ id, decision, code, stage }: Vars) => api.decideRollout(id, decision, stage, code),
    onSettled: (_rollout, _error, { id }) =>
      Promise.all([["approvals-rollouts"], ["rollout", id]].map((queryKey) => queries.invalidateQueries({ queryKey }))),
  });
}

export function RolloutApproval({ rollout, decision }: { rollout: Rollout; decision: RolloutDecision }) {
  const { me } = useShell();
  const canSee = me.role === "owner" || me.role === "operator";
  // The server also refuses whoever created a rollout that someone else resumed,
  // which a rollout read does not say.
  const starter = rollout.actor.userId === me.id;
  const owner = me.role === "owner" && !starter;
  const { confirms } = useOnlyOwner(rollout.id, starter, decision);
  const assignment = useQuery({ queryKey: ["assignment", rollout.assignmentId], queryFn: () => api.assignment(rollout.assignmentId) });
  const plan = useQuery({ queryKey: ["config-plan", rollout.planId], queryFn: () => api.configPlan(rollout.planId), enabled: canSee });
  const revision = useQuery({
    queryKey: ["revision", plan.data?.configurationId, plan.data?.revision],
    queryFn: () => api.configurationRevision(plan.data!.configurationId, plan.data!.revision),
    enabled: canSee && !!plan.data,
  });
  const items = revision.data?.document?.items ?? [];
  const seen =
    canSee &&
    !!plan.data &&
    plan.data.state === "complete" &&
    items.length > 0 &&
    rollout.hosts.every((h) => {
      const found = plan.data!.hosts.find((p) => p.hostId === h.hostId)?.items;
      return !!found?.length && found.every((f) => items.some((item) => item.id === f.id));
    });
  const failed = plan.error ?? revision.error;
  // Stage 2 is asked for only after the canary of a two stage rollout.
  const stage = rollout.secondApproval ? 2 : 1;
  const expires = (rollout.secondApproval ?? rollout.approval)?.expiresAt;
  const send = (verb: "approve" | "reject") => decision.mutate({ id: rollout.id, decision: verb, stage });
  const name = assignment.data?.name;
  const command = (verb: string) => `machinarchy assignments rollout ${verb} ${rollout.id}${stage === 2 ? " --stage 2" : ""}`;

  return (
    <>
      <p className="small muted">
        {name && `${visible(name)} · `}
        {rollout.hosts.length} {rollout.hosts.length === 1 ? "host" : "hosts"}, up to {rollout.batchSize} at a time · pauses at{" "}
        {rollout.failureThreshold} failed
        {!!rollout.canarySize && " · batch 1 is a canary"}
        {rollout.healthGate && " · each batch is checked before the next"}
        {expires && ` · cancelled if nobody decides by ${new Date(expires).toLocaleString()}`}
      </p>
      {rollout.twoStages && (
        <p className="small">
          {stage === 1
            ? "Stage 1 of 2: approves the canary only. The other hosts need a second approval."
            : "Stage 2 of 2: the canary has run. Approves the other hosts."}
        </p>
      )}
      <ul className="small">
        {rollout.batches.map((batch) => (
          <li key={batch.number}>
            Batch {batch.number}
            {batch.succeeded + batch.failed > 0 && ` (${batch.succeeded} succeeded, ${batch.failed} failed)`}:{" "}
            <span className="mono">
              {rollout.hosts
                .filter((h) => h.batch === batch.number)
                .map((h) => visible(h.name || h.hostId))
                .join(", ")}
            </span>
          </li>
        ))}
      </ul>
      {!canSee ? (
        <p className="small muted">What would be applied is shown to operators and owners.</p>
      ) : failed ? (
        <Failure
          title="Couldn't load what this rollout would change"
          error={failed}
          onRetry={() => [plan, revision].forEach((q) => q.error && void q.refetch())}
        />
      ) : !plan.data || !revision.data ? (
        <Spinner size="sm" label="Loading the changes…" />
      ) : (
        <>
          <p className="small muted">
            Revision {plan.data.revision}, plan <span className="mono">{plan.data.id}</span>
          </p>
          {!seen && (
            <p className="alert" role="alert">
              What the plan observed is no longer all there, so it can't be approved here. Reject it and plan again.
            </p>
          )}
          <Items
            items={items}
            hosts={rollout.hosts.map((h) => ({ hostId: h.hostId, displayName: h.name || h.hostId }))}
            plan={plan.data}
          />
        </>
      )}
      {(!confirms || decision.variables?.decision === "reject") && <Refusal id={rollout.id} decision={decision} />}
      {confirms ? (
        <OnlyOwner
          mine={starter}
          disabled={!seen}
          action={rollout.twoStages && stage === 1 ? "Confirm canary" : "Confirm and run"}
          confirm={(code) => decision.mutateAsync({ id: rollout.id, decision: "approve", stage, code })}
          onReject={starter ? undefined : () => send("reject")}
          rejectLabel="Reject"
        />
      ) : (
        <div className={owner ? "chips decide" : "chips"}>
          <button type="button" className="btn btn-primary" disabled={!owner || !seen || decision.isPending} onClick={() => send("approve")}>
            {rollout.twoStages && stage === 1 ? "Approve canary" : "Approve rollout"}
          </button>
          <button type="button" className="btn" disabled={!owner || decision.isPending} onClick={() => send("reject")}>
            Reject
          </button>
        </div>
      )}
      <p className="small muted">
        {!owner &&
          !confirms &&
          (starter ? "You started or resumed this, so another owner must decide it. " : "An owner who didn't start this can approve or reject it. ")}
        {confirms && starter
          ? `To drop it instead: machinarchy assignments rollout abort ${rollout.id}`
          : stage === 1
            ? "Rejecting ends the rollout; nothing was sent." : "Rejecting ends the rollout; the canary hosts stay changed."}
      </p>
      <InTerminal commands={[command("approve"), command("reject")]} />
    </>
  );
}
