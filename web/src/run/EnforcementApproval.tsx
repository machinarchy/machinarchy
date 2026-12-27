// What approving enforcement would let the controller apply on its own, and the
// owner's approval. There is no rejection: unapproved, it only records drift.
import { useMutation, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { api, type ConfigAssignment } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { InTerminal } from "../components/InTerminal";
import { Spinner } from "../components/Spinner";
import { visible } from "./Approval";
import { OnlyOwner, useOnlyOwner } from "./OnlyOwner";
import { Refusal } from "./Refusal";
import { quote } from "./shared";

type Vars = { id: string; version: number; code?: string };
export type EnforcementDecision = UseMutationResult<ConfigAssignment, Error, Vars>;

export function useEnforcementApproval(): EnforcementDecision {
  const queries = useQueryClient();
  return useMutation({
    mutationFn: ({ id, version, code }: Vars) => api.approveEnforcement(id, version, code),
    onSettled: () => queries.invalidateQueries({ queryKey: ["approvals-enforcement"] }),
  });
}

export function EnforcementApproval({ assignment, decision }: { assignment: ConfigAssignment; decision: EnforcementDecision }) {
  const { me } = useShell();
  const canSee = me.role === "owner" || me.role === "operator";
  const editor = assignment.updatedBy === me.id;
  const owner = me.role === "owner" && !editor;
  const { confirms } = useOnlyOwner(assignment.id, editor, decision);
  const environments = useQuery({ queryKey: ["environments"], queryFn: api.environments });
  const revision = useQuery({
    queryKey: ["revision", assignment.configurationId, assignment.revision],
    queryFn: () => api.configurationRevision(assignment.configurationId, assignment.revision),
    enabled: canSee,
  });
  const matched = useQuery({
    queryKey: ["enforcement-hosts", assignment.id, assignment.resourceVersion],
    queryFn: () => api.previewTargets(assignment.targets),
    // The approval records the protected hosts matched when it is given.
    refetchInterval: 60_000,
    enabled: canSee,
  });
  const items = revision.data?.document?.items ?? [];
  const hosts = matched.data?.hosts ?? [];
  const guarded = new Set(environments.data?.filter((e) => e.protected).map((e) => e.id));
  const seen = canSee && items.length > 0 && hosts.length > 0 && !!environments.data;
  const failed = revision.error ?? matched.error ?? environments.error;

  return (
    <>
      {assignment.enforcement?.message && <p className="small muted">{visible(assignment.enforcement.message)}</p>}
      <p className="small muted">
        Revision {assignment.revision}, at most {assignment.maxTargets} {assignment.maxTargets === 1 ? "host" : "hosts"}, matched by{" "}
        <span className="mono">{visible(JSON.stringify(assignment.targets))}</span>
        {assignment.localConvergence && ` · the agent also re-applies it on its own every ${assignment.localIntervalSeconds} s`}
      </p>
      {!canSee ? (
        <p className="small muted">What would be applied is shown to operators and owners.</p>
      ) : failed ? (
        <Failure
          title="Couldn't load what would be enforced"
          error={failed}
          onRetry={() => [revision, matched, environments].forEach((q) => q.error && void q.refetch())}
        />
      ) : !revision.data || !matched.data ? (
        <Spinner size="sm" label="Loading what would be enforced…" />
      ) : (
        <>
          <p className="small">
            {hosts.length} {hosts.length === 1 ? "host matches" : "hosts match"} now:{" "}
            <span className="mono">
              {hosts
                .map((h) => visible(h.metadata.name) + (guarded.has(h.metadata.environmentId!) ? " (protected)" : ""))
                .join(", ")}
            </span>
          </p>
          {items.map((item) => (
            <section key={item.id} className="item" aria-label={`Item ${item.id}`}>
              <h3 className="mono">
                {visible(item.id)} <span className="muted small">{item.type}</span>
              </h3>
              <p className="label">Should be</p>
              <pre tabIndex={0} aria-label={`Desired ${item.id}`}>
                {visible(JSON.stringify(item.spec ?? {}, null, 2))}
              </pre>
            </section>
          ))}
        </>
      )}
      {!confirms && <Refusal id={assignment.id} decision={decision} />}
      {confirms ? (
        <OnlyOwner
          mine={editor}
          disabled={!seen}
          action="Confirm enforcement"
          confirm={(code) => decision.mutateAsync({ id: assignment.id, version: assignment.resourceVersion, code })}
        />
      ) : (
        <div className={owner ? "chips decide" : "chips"}>
          <button
            type="button"
            className="btn btn-primary"
            disabled={!owner || !seen || decision.isPending}
            onClick={() => decision.mutate({ id: assignment.id, version: assignment.resourceVersion })}
          >
            Approve enforcement
          </button>
        </div>
      )}
      <p className="small muted">
        {!owner && !confirms && (editor ? "You last changed this, so another owner must approve it. " : "An owner who didn't last change it can approve it. ")}
        {confirms ? "Until then it only records drift." : "Until approved it only records drift. There is nothing to reject."}
      </p>
      <InTerminal commands={[`machinarchy assignments approve ${quote(assignment.name)}`]} />
    </>
  );
}
