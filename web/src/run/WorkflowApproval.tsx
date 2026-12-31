// What a waiting workflow run would do, and the owner's decision on it. The
// whole pinned version is shown, with the plans its apply steps act on.
import { useMutation, useQueries, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { api, type ConfigPlan, type ConfigurationRevision, type WorkflowRun, type WorkflowStep } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { useWhere } from "../components/Where";
import { InTerminal } from "../components/InTerminal";
import { Spinner } from "../components/Spinner";
import { Items, visible } from "./Approval";
import { Careful } from "./Careful";
import { caution, commandOf } from "./caution";
import { OnlyOwner, useOnlyOwner } from "./OnlyOwner";
import { Refusal } from "./Refusal";
import { quote } from "./shared";
import { may } from "../may";

type Vars = { id: string; decision: "approve" | "reject"; stepId: string; code?: string };
export type WorkflowDecision = UseMutationResult<WorkflowRun, Error, Vars>;

export function useWorkflowDecision(): WorkflowDecision {
  const queries = useQueryClient();
  return useMutation({
    mutationFn: ({ id, decision, code, stepId }: Vars) => api.decideWorkflowRun(id, decision, stepId, code),
    onSettled: (_run, _error, { id }) =>
      Promise.all([["approvals-workflows"], ["workflow-run", id]].map((queryKey) => queries.invalidateQueries({ queryKey }))),
  });
}

interface Planned {
  plan: ConfigPlan;
  revision: ConfigurationRevision;
}

export function WorkflowApproval({ run, decision }: { run: WorkflowRun; decision: WorkflowDecision }) {
  const { me } = useShell();
  const canSee = may(me).somewhere;
  const starter = run.actor.userId === me.id || run.createdByUserId === me.id;
  const owner = may(me).owner && !starter;
  const { confirms } = useOnlyOwner(run.id, starter, decision);
  const version = useQuery({
    queryKey: ["workflow-version", run.workflowId, run.workflowVersion],
    queryFn: () => api.workflowVersion(run.workflowId, run.workflowVersion),
    enabled: canSee,
  });
  const references = run.plans ?? [];
  const plans = useQueries({
    queries: references.map((p) => ({
      queryKey: ["config-plan", p.planId],
      queryFn: () => api.configPlan(p.planId),
      enabled: canSee,
    })),
  });
  const revisions = useQueries({
    queries: plans.map((q) => ({
      queryKey: ["revision", q.data?.configurationId, q.data?.revision],
      queryFn: () => api.configurationRevision(q.data!.configurationId, q.data!.revision),
      enabled: !!q.data,
    })),
  });
  const planned = new Map<string, Planned>();
  references.forEach((reference, i) => {
    const plan = plans[i]?.data;
    const revision = revisions[i]?.data;
    // The hash is what the run fixed; a plan that no longer has it is not it.
    if (
      plan?.state === "complete" &&
      plan.hash === reference.hash &&
      revision?.document?.items.length &&
      run.hosts.every((h) => plan.hosts.some((p) => p.hostId === h.hostId))
    ) {
      planned.set(reference.stepId, { plan, revision });
    }
  });
  const stages = version.data?.document?.stages;
  const steps = stages?.flatMap((s) => s.steps.flatMap((step) => [step, ...(step.compensate ?? [])])) ?? [];
  const seen = canSee && steps.length > 0 && steps.every((s) => !s.assignment || planned.has(s.id));
  const loading = version.isPending || plans.some((q) => q.isPending) || revisions.some((q, i) => q.isPending && !!plans[i]?.data);
  const failed = version.error ?? plans.find((q) => q.error)?.error ?? revisions.find((q) => q.error)?.error;
  const waitingStep = run.waitingStep ?? "";
  const expires = waitingStep
    ? run.stepApprovals?.find((a) => a.stepId === waitingStep)?.approval.expiresAt
    : run.approval?.expiresAt;
  const send = (verb: "approve" | "reject") => decision.mutate({ id: run.id, decision: verb, stepId: waitingStep });
  const batches = [...new Set(run.hosts.map((h) => h.batch))];

  return (
    <>
      <p className="small muted">
        {visible(run.workflowName)}, version {run.workflowVersion} · {run.hosts.length} {run.hosts.length === 1 ? "host" : "hosts"}, up
        to {run.batchSize} at a time · pauses at {run.failureThreshold} failed
        {expires && ` · cancelled if nobody decides by ${new Date(expires).toLocaleString()}`}
      </p>
      <ul className="small">
        {batches.map((batch) => (
          <li key={batch}>
            Batch {batch}:{" "}
            <span className="mono">
              {run.hosts
                .filter((h) => h.batch === batch)
                .map((h) => visible(h.name || h.hostId))
                .join(", ")}
            </span>
          </li>
        ))}
      </ul>
      {waitingStep && (
        <p className="small">
          Waits at step <span className="mono">{visible(waitingStep)}</span>: the steps before it have already run.
        </p>
      )}
      {!canSee ? (
        <p className="small muted">What would run is shown to operators and owners.</p>
      ) : failed ? (
        <Failure
          title="Couldn't load what this run would do"
          error={failed}
          onRetry={() => [version, ...plans, ...revisions].forEach((q) => q.error && void q.refetch())}
        />
      ) : loading ? (
        <Spinner size="sm" label="Loading the steps…" />
      ) : (
        <>
          {!seen && (
            <p className="alert" role="alert">
              Part of what this run would do can't be shown, so it can't be approved here. Reject it, or plan and start it again.
            </p>
          )}
          {stages?.map((stage, i) => (
            <section key={i} className="item" aria-label={`Stage ${i + 1}`}>
              <p className="label">
                Stage {i + 1}
                {stage.parallel && ", steps run together"}
              </p>
              {stage.steps.map((step) => (
                <Step key={step.id} step={step} run={run} planned={planned} />
              ))}
            </section>
          ))}
        </>
      )}
      {(!confirms || decision.variables?.decision === "reject") && <Refusal id={run.id} decision={decision} />}
      {confirms ? (
        <OnlyOwner
          mine={starter}
          disabled={!seen}
          action={"Confirm and run"}
          confirm={(code) => decision.mutateAsync({ id: run.id, decision: "approve", stepId: waitingStep, code })}
          onReject={starter ? undefined : () => send("reject")}
          rejectLabel="Reject"
        />
      ) : (
        <div className={owner ? "chips decide" : "chips"}>
          <button type="button" className="btn btn-primary" disabled={!owner || !seen || decision.isPending} onClick={() => send("approve")}>
            Approve step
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
        {confirms && starter ? `To drop it instead: machinarchy workflows abort ${run.id}` : "Rejecting ends the run; what it already changed stays."}
      </p>
      <InTerminal commands={["approve", "reject"].map((verb) => `machinarchy workflows ${verb} ${run.id}${waitingStep ? ` --step ${quote(waitingStep)}` : ""}`)} />
    </>
  );
}

function Step({ step, run, planned }: { step: WorkflowStep; run: WorkflowRun; planned: Map<string, Planned> }) {
  const found = planned.get(step.id);
  const about = caution(step.argv ?? commandOf(step.task ? { name: step.task, input: (step.input ?? {}) as object } : undefined));
  const where = useWhere(run.hosts.map((h) => h.hostId));
  const command = step.argv
    ? step.argv.map(quote).join(" ")
    : step.task && `${step.task} ${step.input === undefined ? "" : JSON.stringify(step.input)}`;
  const notes = [
    step.assignment && `Assignment ${visible(step.assignment)}`,
    step.kind === "health_check" && `checks ${step.delaySeconds ?? 0} s later, changes nothing`,
    step.timeoutSeconds && `up to ${step.timeoutSeconds} s on each host`,
    step.when && `only on hosts matching ${visible(JSON.stringify(step.when.hostMatches))}`,
    step.onFailure && `on failure: ${step.onFailure}`,
  ].filter(Boolean);
  return (
    <div role="group" aria-label={`Step ${step.id}`}>
      <h3 className="mono">
        {visible(step.id)} <span className="muted small">{step.kind}</span>
      </h3>
      {command && (
        <pre tabIndex={0} aria-label={`Step ${step.id} runs`}>
          {visible(command)}
        </pre>
      )}
      {/* Which hosts a condition fits is worked out when the step starts. */}
      {about && <Careful about={about} hosts={step.when ? [] : run.hosts.map((h) => h.name || h.hostId)} environments={step.when ? [] : where} />}
      {notes.length > 0 && <p className="small muted">{notes.join(" · ")}</p>}
      {step.kind === "apply" && found && (
        <Items
          items={found.revision.document!.items}
          hosts={run.hosts.map((h) => ({ hostId: h.hostId, displayName: h.name || h.hostId }))}
          plan={found.plan}
        />
      )}
      {step.compensate?.map((undo) => (
        <div key={undo.id} className="item">
          <p className="label">If it fails later</p>
          <Step step={undo} run={run} planned={planned} />
        </div>
      ))}
    </div>
  );
}
