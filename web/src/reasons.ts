// What a code of the server means in a few words, where the answer carries no
// explanation of its own: a plan, a drift check, a rollout, an apply, a report.
// The words are the summaries of internal/domain/resource/explanation_catalogue.go.
const words: Record<string, string> = {
  privileged_executor_missing: "The host has no root service.",
  privileged_executor_denied: "The host's root service does not accept this user.",
  task_not_allowed_on_host: "The host does not allow this task.",
  privileged_reply_lost: "The host's root service did not answer.",
  unsupported_platform: "The host's root service cannot do this on the host's system.",
  capability_unavailable: "The agent does not offer this task.",
  agent_not_bound: "No agent belongs to this host.",
  items_failed: "Some items of the configuration failed.",
  items_skipped: "Some items of the configuration were skipped.",
  secret_denied: "The task may not use one of its secrets.",
  secret_unavailable: "One of the task's secrets could not be read.",
  // An apply's host also carries how its run ended.
  cancelled: "It was cancelled, refused or not approved in time. Nothing was sent.",
  timedout: "It took longer than its time limit and was stopped.",
  interrupted: "The server stopped while it ran. The next plan shows how the host is now.",
  lost: "No answer came back. The next plan shows how the host is now.",
  timed_out: "It took longer than its time limit and was stopped.",
};

// Why a compliance report does not know (ADR-093 §3). The same code can mean
// something else there than on a host.
const unknown: Record<string, string> = {
  not_assigned: "Nothing checks this on the host yet.",
  not_observed: "Not checked yet.",
  stale: "The last check is too old.",
  error: "The last check failed.",
  unsupported_platform: "Not made for the host's system, or the system is not known yet.",
};
export const unknownWords = (code: string): string => unknown[code] ?? code;

// Where a policy looked at a change (ADR-092 §5).
const paths: Record<string, string> = {
  manual_apply: "Applying a plan",
  approval: "Approving an apply",
  rollout_start: "Starting a rollout",
  rollout_approval: "Approving a rollout",
  rollout_resume: "Going on with a rollout",
  rollout_batch: "The next batch of a rollout",
  workflow_start: "Starting a workflow",
  workflow_step: "A step of a workflow",
  enforce_mode: "Correcting by itself",
  agent_catalog: "The list an agent works from",
};
export const pathWords = (code: string): string => paths[code] ?? code;

/** The words for a code, or the code itself. */
export const reasonWords = (code: string): string => words[code] ?? code;

/** What to do about a host that could not be checked, when one step fits. */
export const reasonNext: Record<string, string> = {
  privileged_executor_missing: "Ask an owner to install it: machinarchy hosts prepare --for ASSIGNMENT --access ENTRY. On an agent host leave --access out: it prints a command to paste there.",
  privileged_executor_denied: "Add the user to the machinarchy-exec group on the host, then sign it in again.",
  task_not_allowed_on_host: "Ask an owner to add what is missing: machinarchy hosts prepare --for ASSIGNMENT --access ENTRY. On an agent host leave --access out: it prints a command to paste there.",
};
