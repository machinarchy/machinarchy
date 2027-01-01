// What a held run or apply would do, and the owner's decision on it. Approve
// stays disabled until everything it would do is on the page.
import { useMutation, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { Fragment } from "react";
import { Link } from "react-router";
import { api, type ConfigPlan, type ConfigTaskItem, type Operation } from "../api";
import { useShell } from "../components/Frame";
import { Failure } from "../components/Failure";
import { InTerminal } from "../components/InTerminal";
import { Spinner } from "../components/Spinner";
import { useWhere, Where } from "../components/Where";
import { changeWords } from "../config/format";
import { HostNames, itemWords } from "../config/PlanChanges";
import { until } from "../status";
import { Careful } from "./Careful";
import { roleMissingIn, SEES } from "./asking";
import { caution, commandOf } from "./caution";
import { OnlyOwner, useOnlyOwner } from "./OnlyOwner";
import { confirmWord, MAX_PREPARE_ALONE, PREPARE, Preparation } from "./Preparation";
import { Refusal } from "./Refusal";
import { ShareRun } from "./ShareRun";
import { shortRun } from "./states";
import { WhyItWaits } from "./WhyItWaits";
import { quote } from "./shared";
import { visible } from "../visible";
import { may } from "../may";

const APPLY = "config.apply";

type Chosen = { id: string; decision: "approve" | "reject"; code?: string; roleMissingIn?: string[] };
type Decision = UseMutationResult<Operation, Error, Chosen>;

// The page keeps the decision, so a refusal stays shown after the run has left
// the waiting state.
export function useDecision(): Decision {
  const queries = useQueryClient();
  return useMutation({
    mutationFn: ({ id, decision, code, roleMissingIn }: Chosen) => api.decideRun(id, decision, code, roleMissingIn),
    // Also after a refusal: someone else decided, the window closed, or whoever
    // asked lost the right to run it and the owner has to read that first.
    onSettled: (_run, _error, { id }) =>
      Promise.all([["approvals"], ["runs"], ["run", id]].map((queryKey) => queries.invalidateQueries({ queryKey }))),
  });
}

// Kept here for the other approval views.
export { visible };

export function Approval({ operation, decision }: { operation: Operation; decision: Decision }) {
  const { me } = useShell();
  const starter = operation.createdBy?.userId === me.id;
  // Whoever asked for a run reads what they asked for.
  const canSee = may(me).somewhere || (starter && !!operation.requested);
  const task = operation.spec?.task;
  const apply = useApply(operation, canSee);
  const owner = may(me).owner && !starter;
  // An owner may read who the members are: who asked, and whether another owner exists.
  const { members, alone, confirms: codeAsked } = useOnlyOwner(operation.id, starter, decision);
  const asker = members?.find((member) => member.id === operation.createdBy?.userId)?.username;
  // One confirmation gives root on few hosts only; more need a second owner.
  const tooMany = task?.name === PREPARE && operation.status.targets.length > MAX_PREPARE_ALONE;
  const confirms = codeAsked && !tooMany;
  const queries = useQueryClient();
  const withdraw = useMutation({
    mutationFn: () => api.cancelRun(operation.id),
    onSettled: () => Promise.all([["approvals"], ["runs"], ["run", operation.id]].map((queryKey) => queries.invalidateQueries({ queryKey }))),
  });
  const seen = canSee && !!task && (task.name === APPLY ? apply.complete : task.name === PREPARE ? !!task.input?.lists?.every((l) => l.login) : !!task.input || task.name !== "exec.run");
  const about = canSee && caution(commandOf(task));
  const expires = operation.status.approval?.expiresAt;
  // What stands on the page goes with the yes.
  const missing = roleMissingIn(operation.spec?.approvalReasons);
  const send = (verb: "approve" | "reject") => decision.mutate({ id: operation.id, decision: verb, roleMissingIn: missing });
  const hosts = operation.status.targets.map((t) => visible(t.spec.displayName));
  const where = useWhere(operation.status.targets.map((t) => t.spec.hostId));
  const left = expires && until(expires);

  return (
    <>
      <p className="small muted">
        {starter ? "Asked by you · " : asker && `Asked by ${visible(asker)} · `}
        <strong className="ink">
          {hosts.length} {hosts.length === 1 ? "host" : "hosts"}
          <Where environments={where} />
        </strong>
        :{" "}
        <span className="mono">
          {hosts.map((host, i) => (
            <Fragment key={host + i}>
              {i > 0 && ", "}
              <span className="nowrap">{host}</span>
            </Fragment>
          ))}
        </span>
      </p>
      {may(me).owner && <WhyItWaits operation={operation} asker={starter ? undefined : asker} />}
      {operation.spec?.reason && <p>Reason: {visible(operation.spec.reason)}</p>}
      {!canSee ? (
        <p className="small muted">What would run is shown to operators and owners.</p>
      ) : task?.name === APPLY ? (
        <Changes operation={operation} apply={apply} />
      ) : task?.name === PREPARE && task.input?.lists ? (
        <Preparation operation={operation} />
      ) : (
        task && <Task operation={operation} task={task} />
      )}
      {about && <Careful about={about} hosts={hosts} environments={where} />}
      {(!confirms || decision.variables?.decision === "reject") && <Refusal id={operation.id} decision={decision} />}
      {confirms ? (
        <OnlyOwner
          mine={starter}
          disabled={!seen}
          word={task?.name === PREPARE ? confirmWord(operation) : undefined}
          confirm={(code) => decision.mutateAsync({ id: operation.id, decision: "approve", code, roleMissingIn: missing })}
          onReject={() => (starter ? withdraw.mutate() : send("reject"))}
          rejectLabel={starter ? "Cancel the request" : "Reject"}
        />
      ) : (
        <div className={owner ? "chips decide" : "chips"}>
          <button type="button" className="btn btn-primary" disabled={!owner || !seen || decision.isPending} onClick={() => send("approve")}>
            {task?.name === APPLY ? "Approve changes" : "Approve run"}
          </button>
          <button type="button" className="btn" disabled={!owner || decision.isPending} onClick={() => send("reject")}>
            Reject
          </button>
        </div>
      )}
      {withdraw.error && (
        <p className="alert" role="alert">
          {visible(withdraw.error.message)}
        </p>
      )}
      {expires && (
        <p className="small muted" title={new Date(expires).toLocaleString()}>
          Cancelled {left || "soon"} if nobody decides.
        </p>
      )}
      {!owner && !confirms && (
        <p className="small muted">
          {starter ? (operation.requested ? `You asked for this, and an owner decides. ${SEES}` : "You started this, so another owner must decide it.") : "An owner who didn't start this can approve or reject it."}
        </p>
      )}
      {starter && !alone && <ShareRun id={operation.id} />}
      {alone && tooMany && (
        <p className="alert" role="alert">
          The only owner confirms at most {MAX_PREPARE_ALONE} hosts at once. Ask again with fewer, or <Link to="/settings/members">add a second owner</Link>.
        </p>
      )}
      <InTerminal commands={["--approve", "--reject"].map((flag) => `machinarchy run ${shortRun(operation.id)} ${flag}`)} />
    </>
  );
}

function Task({ operation, task }: { operation: Operation; task: NonNullable<NonNullable<Operation["spec"]>["task"]> }) {
  const argv = task.input?.argv;
  const template = operation.spec?.template;
  const retryOf = operation.spec?.retryOf;
  const tries = operation.spec?.retry?.maxAttempts;
  return (
    <>
      <pre className="command" tabIndex={0} aria-label="What would run">
        {visible(argv ? argv.map(quote).join(" ") : `${task.name} ${task.input ? JSON.stringify(task.input) : ""}`)}
      </pre>
      <p className="small muted">
        Up to {task.timeoutSeconds} s on each host
        {task.input?.detach && " · keeps running after the connection closes"}
        {template && ` · from template ${visible(template.name)}, revision ${template.revision}`}
        {retryOf && ` · retry of ${retryOf}`}
      </p>
      {!!tries && tries > 1 && (
        <p className="small">
          A host that fails is tried again: this can run <strong>up to {tries} times</strong> on each host.
        </p>
      )}
    </>
  );
}

// useApply reads what the plan of a held apply observed on its hosts.
function useApply(operation: Operation, canSee: boolean) {
  const isApply = canSee && operation.spec?.task?.name === APPLY;
  const provenance = useQuery({
    queryKey: ["provenance", operation.id],
    queryFn: () => api.provenance(operation.id),
    enabled: isApply,
  });
  const planId = provenance.data?.plan.id;
  const plan = useQuery({ queryKey: ["config-plan", planId], queryFn: () => api.configPlan(planId!), enabled: isApply && !!planId });
  const items = operation.spec?.task?.input?.items ?? [];
  const complete =
    plan.data?.state === "complete" &&
    items.length > 0 &&
    operation.status.targets.every((t) => items.every((item) => observed(plan.data!, t.spec.hostId, item)));
  return { provenance, plan, items, complete };
}

const observed = (plan: ConfigPlan, hostId: string, item: ConfigTaskItem) =>
  plan.hosts.find((h) => h.hostId === hostId)?.items?.find((i) => i.id === item.id);

function Changes({ operation, apply }: { operation: Operation; apply: ReturnType<typeof useApply> }) {
  const { provenance, plan, items, complete } = apply;
  const error = provenance.error ?? plan.error;
  if (error) {
    return (
      <Failure
        title="Couldn't load what this apply would change"
        error={error}
        onRetry={() => void (provenance.error ? provenance.refetch() : plan.refetch())}
      />
    );
  }
  if (!plan.data || !provenance.data) return <Spinner size="sm" label="Loading the changes…" />;
  const siblings = provenance.data.applies?.find((a) => a.operations.some((o) => o.id === operation.id))?.operations.length ?? 1;
  return (
    <>
      <p className="small muted">
        Configuration apply of revision {provenance.data.revision.number}, plan <span className="mono">{plan.data.id}</span>
        {siblings > 1 && ` · one of ${siblings} runs of this apply, each decided on its own`}
      </p>
      {!complete && (
        <p className="alert" role="alert">
          What the plan observed is no longer all there, so it can't be approved here. Reject it and plan again.
        </p>
      )}
      <Items items={items} hosts={operation.status.targets.map((t) => t.spec)} plan={plan.data} />
    </>
  );
}

function findings(item: ConfigTaskItem, hosts: { hostId: string; displayName: string }[], plan: ConfigPlan) {
  const groups = new Map<string, { key: string; found: ReturnType<typeof observed>; names: string[] }>();
  for (const host of hosts) {
    const found = observed(plan, host.hostId, item);
    const key = JSON.stringify([found?.status, found?.changes, found?.truncated]);
    const group = groups.get(key);
    if (group) group.names.push(host.displayName);
    else groups.set(key, { key, found, names: [host.displayName] });
  }
  // What is right already comes last.
  return [...groups.values()].sort((a, b) => +(a.found?.status === "compliant") - +(b.found?.status === "compliant"));
}

// Items shows each item's desired state and what the plan observed. Hosts with
// the same finding are one entry, so what is different on one of 50 is seen.
export function Items({
  items,
  hosts,
  plan,
}: {
  items: ConfigTaskItem[];
  hosts: { hostId: string; displayName: string }[];
  plan: ConfigPlan;
}) {
  return items.map((item) => (
    <section key={item.id} className="item" aria-label={`Item ${item.id}`}>
      <h3 className="mono">
        {visible(item.id)} <span className="muted small">{item.type}</span>
      </h3>
      <p className="label">Should be</p>
      <pre tabIndex={0} aria-label={`Desired ${item.id}`}>
        {visible(JSON.stringify(item.spec ?? {}, null, 2))}
      </pre>
      {findings(item, hosts, plan).map(({ key, found, names }) => (
        <div key={key} aria-label={`Changes on ${names.join(", ")}`} role="group">
          <div className="small">
            {found?.status && <span className="muted">{itemWords[found.status] ?? visible(found.status)}: </span>}
            <HostNames names={names} all={hosts.length} />
          </div>
          {found?.status !== "compliant" && (
            <ul className="small">
              {found?.changes?.map((c, i) => (
                <li key={i} className="mono">
                  {visible(changeWords(c))}
                </li>
              ))}
              {!found?.changes?.length && <li className="muted">No property changes recorded</li>}
            </ul>
          )}
          {found?.truncated && <p className="small muted">Part of the changes was not kept.</p>}
        </div>
      ))}
    </section>
  ));
}
