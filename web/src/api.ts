// The API client: the browser's session cookie authenticates every call, and
// no credential is kept in the page.

/** What the server says about an error code or a host reason. */
export interface Explanation {
  summary: string;
  /** Whether the task ran; a host condition has none. */
  ran?: "yes" | "no" | "unknown";
  why: string;
  next: string;
  command?: string;
}

export interface Condition {
  type: string;
  status: "True" | "False" | "Unknown";
  reason: string;
  message?: string;
  lastTransitionTime?: string;
  explanation?: Explanation;
}

export interface Capacity {
  totalBytes: number;
  availableBytes: number;
}

export interface HostFacts {
  collectedAt: string;
  osPlatform: string;
  osName?: string;
  osVersion?: string;
  kernel?: string;
  architecture: string;
  logicalCpus: number;
  memory?: Capacity;
  rootFs?: Capacity;
  /** Both missing from an older agent, a container or a system other than Linux. */
  disks?: (Capacity & { mount: string })[];
  interfaces?: { name: string; up: boolean; addresses?: string[] }[];
  /** What an administrator wrote down on the host itself. */
  custom?: Record<string, string>;
}

/** What the latest drift checks found on one host, per assignment that matches it. */
export interface HostDrift {
  state: string;
  assignments: { assignmentId: string; assignmentName: string; state: string; checkedAt?: string; errorClass?: string; driftedItems?: string[] }[] | null;
}

export interface ObservedHostKey {
  algorithm: string;
  fingerprint: string;
}

/** An agent, as far as the web UI needs it. The addresses are told only while
 * two machines use its identity. */
export interface Agent {
  id: string;
  hostname: string;
  hostId?: string;
  agentVersion?: string;
  /** The newer agent release the server carries, without a "v". */
  availableVersion?: string;
  revokedAt?: string;
  sharedSince?: string;
  address?: string;
  otherAddress?: string;
  canSettle?: boolean;
}

export interface Host {
  metadata: {
    id: string;
    name: string;
    environmentId?: number;
    /** Changes with every write of the host. */
    revision: number;
    /** Changes with the spec, not with status. */
    generation: number;
    labels?: Record<string, string>;
    createdAt: string;
    updatedAt: string;
  };
  spec: { accessProfileId?: string; accessTarget?: { endpoint?: string; trust?: string[] } };
  status: {
    phase: string;
    conditions?: Condition[];
    lastObservedAt?: string;
    observedHostKeys?: ObservedHostKey[];
  };
  facts?: HostFacts | null;
}

export interface Environment {
  id: number;
  name: string;
  protected: boolean;
}

export interface Me {
  id: number;
  username: string;
  email?: string;
  role?: string;
  /** Roles in single environments, which add to role (ADR-131 §3). */
  environmentRoles?: { environmentId: number; environment: string; role: string }[];
  /** Who may only look can ask an owner to run a command here (ADR-139). */
  runRequests?: boolean;
  /** The server requires a second factor of its owners, and this one has none: the session can only set it up. */
  secondFactorSetupRequired?: boolean;
}

/** Whether the caller has a second factor. Never the key or a code. */
export interface FactorState {
  enabled: boolean;
  since?: string;
  recoveryCodesLeft: number;
  codesStoppedUntil?: string;
}

/** A new key, which waits for its first code. The server shows it once. */
export interface FactorSetup {
  key: string;
  uri: string;
  expiresAt: string;
}

/** One of the caller's sign-ins with the password. */
export interface SignInSession {
  id: string;
  /** The one this browser uses. */
  current: boolean;
  createdAt: string;
  clientIp?: string;
  /** "Firefox on macOS" or "CLI on Linux". An older server does not say it. */
  client?: string;
}

/** The sign-in before the one just made, told to who made it. */
export interface PreviousSignIn {
  at: string;
  client: string;
  clientIp?: string;
  /** Refused since then for a wrong password or code. */
  failedTries: number;
}

/** What a password change left of the caller's API tokens. */
export interface PasswordChange {
  revokedTokens: number;
  liveTokens: number;
}

/** Somebody who may sign in. Only an owner reads the list. */
export interface Member {
  id: number;
  username: string;
  email?: string;
  role: string;
  createdAt?: string;
  /** The person has not used the link yet, so there is no password. */
  pending?: boolean;
  /** Missing from an older server. */
  secondFactor?: boolean;
  environmentRoles?: { environmentId: number; environment: string; role: string }[] | null;
}

/** A one-time token for a new account. The server shows it once. */
export interface MemberLink {
  id: number;
  username?: string;
  role?: string;
  token: string;
  expiresAt: string;
}

/** An invitation sent by email that nobody has used yet. */
export interface Invitation {
  id: number;
  email: string;
  role: string;
  invitedBy?: string;
  expiresAt: string;
}

export interface AccessProfile {
  id: string;
  name: string;
  description?: string;
}

/** One access profile as an owner reads it. The key itself is never in it. */
export interface AccessProfileDetail extends AccessProfile {
  spec?: { connectorKind: string; username?: string; authenticationMethod?: string; enabled?: boolean };
  /** Only for a key the server made: it never saw the public half of another one. */
  publicKey?: string;
  fingerprint?: string;
}

/** A profile the server made a key for: only the public half exists here (ADR-108). */
export interface GeneratedProfile {
  id: string;
  name: string;
  publicKey: string;
  fingerprint: string;
}

/** The body the CLI sends for `access add --generate-key` (ADR-108 §1). */
export interface NewKeyProfile {
  name: string;
  spec: { connectorKind: "ssh"; enabled: true; username: string; authenticationMethod: "private-key"; hostKeyPolicy: "approve" };
  generateKey: true;
}

/** One step of a host check, in the order they happen. */
export interface CheckStep {
  name: string;
  state: "ok" | "failed" | "notChecked";
  reason?: string;
  /** Set when the server did not look now. */
  lastKnownAt?: string;
  explanation?: Explanation;
}

export interface HostCheck {
  hostId: string;
  ready: boolean;
  reachable: boolean;
  reason: string;
  message?: string;
  explanation?: Explanation;
  /** None for an agent host, nor from an older server. */
  steps?: CheckStep[];
}

/** What the server says about agents that join. */
export interface AgentServer {
  /** The address it tells agents, when it knows one. */
  agentUrl?: string;
  /** Where it hands out the installer, and the checksum of it. An older server hands out none. */
  installUrl?: string;
  installSha256?: string;
}

export interface NewHost {
  name: string;
  environmentId?: number;
  labels?: Record<string, string>;
  spec: { accessProfileId: string; accessTarget: { endpoint: string } };
}

export interface TargetResult {
  exitCode?: number;
  errorClass?: string;
  explanation?: Explanation;
}

export interface RunTemplate {
  id: string;
  name: string;
  description?: string;
  latestRevision: number;
}

export interface TargetRule {
  selector?: string;
  include?: string[];
  exclude?: string[];
  all?: boolean;
  groups?: string[];
}

export interface RunTemplateParam {
  name: string;
  label?: string;
  type: "unit" | "word" | "int" | "path" | "any";
  default?: string;
  /** The only values a run may give. */
  allowed?: string[];
}

export interface RunTemplateRevision {
  number: number;
  spec: {
    program: string;
    args?: { value?: string; param?: RunTemplateParam }[];
    targets?: TargetRule;
    timeoutSeconds: number;
    concurrency?: number;
    retry?: { maxAttempts: number };
  };
}

/** Which runs to list. The states are alternatives; the times are RFC 3339. */
export interface RunFilter {
  states?: string[];
  host?: string;
  createdAfter?: string;
  createdBefore?: string;
}

export interface OperationSummary {
  id: string;
  task: string;
  state: string;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  /** Who asked for it. */
  createdBy?: { userId?: number; apiTokenId?: number };
  /** Their name, sent only to who may know it. */
  createdByName?: string;
  /** Set on a run a schedule started. */
  scheduleId?: string;
  /** The command, cut when long; titleHidden says there is one this person may not see. */
  title?: string;
  titleHidden?: boolean;
  /** The template that built the run. */
  template?: { id: string; name: string; revision: number };
  /** Whoever asked had no right to run it and asked an owner. */
  requested?: boolean;
  /** How many of the run's hosts are in each state. */
  targets: Record<string, number>;
}

/** One item a config.apply sends; spec is what the Host should have. */
/** One line of a host's allow list, as hosts prepare shows it. */
export interface AllowLine {
  line: string;
  /** Why it is added (assignment, allow) or who wrote it (hand, machinarchy). */
  from: string;
  /** A known way to all of root. */
  root?: boolean;
}

/** What hosts prepare changes on every host that has the same list. */
export interface PrepareList {
  hosts: string[];
  /** The hosts' own login: it joins or leaves the group of the root service. */
  login: { user: string; revision: number };
  service: boolean;
  keep: AllowLine[];
  add: AllowLine[];
  drop: string[];
  afterSha256: string;
}

export interface TaskInput {
  argv?: string[];
  detach?: boolean;
  items?: ConfigTaskItem[];
  /** Of executor.prepare: the access entry with sudo. An older run has only its ID. */
  profile?: string;
  access?: { name: string; user: string; revision: number };
  lists?: PrepareList[];
  assignments?: { id: string; name: string; revision: number }[];
  remove?: boolean;
}

export interface ConfigTaskItem {
  id: string;
  type: string;
  spec?: unknown;
}

export interface ConfigChange {
  property: string;
  from?: string;
  to?: string;
}

/** What a plan observed, per Host and item. */
export interface ConfigPlan {
  id: string;
  assignmentId?: string;
  state: string;
  configurationId: string;
  revision: number;
  hash?: string;
  createdAt?: string;
  createdBy?: { userId?: number; apiTokenId?: number };
  /** Hosts that depend on a host of the plan; blocks nothing. */
  impact?: { relationships: { id: string; from: { hostId: string; name: string }; to: { hostId: string; name: string }; distance: number }[]; truncated?: boolean };
  hosts: {
    hostId: string;
    name: string;
    /** "failed" for a host that could not be checked; errorClass says why. */
    state?: string;
    errorClass?: string;
    items:
      | {
          id: string;
          type: string;
          status: string;
          error?: { class?: string; message?: string };
          changes?: ConfigChange[] | null;
          truncated?: boolean;
          /** Other assignments that manage the same thing. */
          conflicts?: { assignmentName: string; otherItemId: string }[];
        }[]
      | null;
  }[];
}

/** The latest apply of a plan: one Operation per Host. */
export interface ConfigApply {
  planId: string;
  rolloutId?: string;
  /** "pending", "complete" or "expired" (the results were cleared after their time). */
  state: string;
  createdAt?: string;
  createdBy?: { userId?: number; apiTokenId?: number };
  /** Per host "pending", "applied" (it answered; an item may still have failed) or "failed". */
  hosts:
    | {
        hostId: string;
        name: string;
        operationId: string;
        state: string;
        errorClass?: string;
        items?: { id: string; type: string; status: string; error?: { class?: string; message?: string } }[] | null;
      }[]
    | null;
}

/** Where an apply Operation comes from. */
export interface Provenance {
  revision: { number: number };
  plan: { id: string };
  applies:
    | { createdAt?: string; createdBy?: { userId?: number }; rolloutId?: string; operations: { id: string; state?: string }[] }[]
    | null;
}

/** A host a run does not go to, and why. */
/** Why a run waits for a second person. */
export interface ApprovalReason {
  code: "program" | "program_unknown" | "hosts" | "root" | "asked" | "role";
  program?: string;
  /** With "role": where whoever asked may not run. */
  environments?: string[];
  moreThan?: number;
}

/** What the server would do with a run if it was sent now. */
export interface RunForecast {
  allowed: boolean;
  /** Why the program is not allowed. */
  refusal?: string;
  needsApproval: boolean;
  reasons?: ApprovalReason[];
  /** Who could let it go on; "self" is the only owner, with a fresh code. */
  approver?: "other" | "self" | "nobody";
  /** How long a held run waits before it is cancelled. */
  waitSeconds?: number;
}

/** A run as a submission names it: a task, or a template in its place. */
export type RunPreview =
  | { task: { name: "exec.run"; input: { argv: string[]; detach: boolean }; timeoutSeconds: number } }
  | { template: { ref: string; revision: number; values: Record<string, string>; detach: boolean; timeoutSeconds: number } };

export interface LeftOutHost {
  hostId: string;
  displayName: string;
  reason: string;
}

export interface Operation {
  id: string;
  createdAt?: string;
  /** When the work started, after any approval and queue. */
  startedAt?: string;
  finishedAt?: string;
  createdBy?: { userId?: number; apiTokenId?: number };
  /** Whoever asked had no right to run it: an owner decided. */
  requested?: boolean;
  /** Set on a run a schedule started. */
  scheduleId?: string;
  spec?: {
    template?: { id: string; name: string; revision: number };
    /** The input is left out for a reader. */
    task?: { name: string; input?: TaskInput; timeoutSeconds: number };
    concurrency?: number;
    /** A host that fails is tried again, up to this many times in all. */
    retry?: { maxAttempts: number };
    /** The run this one retries. */
    retryOf?: string;
    /** The hosts that cannot run its program, which it does not run on. */
    leftOut?: LeftOutHost[];
    /** Why it was started; left out for a reader. */
    reason?: string;
    /** Why it waits, or waited, for a second person. */
    approvalReasons?: ApprovalReason[];
  };
  status: {
    state: string;
    approval?: { expiresAt: string; decision?: string; decidedByUserId?: number; decidedAt?: string; note?: string };
    targets: {
      spec: { hostId: string; displayName: string };
      state: string;
      result?: TargetResult;
      outputExpired?: boolean;
    }[];
  };
}

export interface TargetOutput {
  hostId: string;
  stream: "stdout" | "stderr";
  text: string;
  truncated: boolean;
}

export interface WorkflowStep {
  id: string;
  kind: "run" | "capability" | "apply" | "health_check" | "approval";
  argv?: string[];
  task?: string;
  input?: unknown;
  assignment?: string;
  delaySeconds?: number;
  timeoutSeconds?: number;
  when?: { hostMatches: TargetRule };
  onFailure?: string;
  compensate?: WorkflowStep[];
}

export interface WorkflowVersion {
  /** Arguments and inputs are left out for a reader. */
  document?: { stages: { parallel?: boolean; steps: WorkflowStep[] }[] };
}

export interface WorkflowRun {
  id: string;
  workflowId: string;
  workflowName: string;
  workflowVersion: number;
  state: string;
  batchSize: number;
  failureThreshold: number;
  actor: { userId?: number };
  createdByUserId: number;
  approval?: { expiresAt: string };
  stepApprovals?: { stepId: string; approval: { expiresAt: string } }[];
  /** Set while it waits: the approval step, "" for the one before the first step. */
  waitingStep?: string;
  plans?: { stepId: string; planId: string; hash: string }[];
  hosts: { hostId: string; name: string; batch: number }[];
}

export interface Workflow {
  id: string;
  name: string;
  latestVersion: number;
  createdAt: string;
}

export interface WorkflowRunSummary {
  id: string;
  workflowVersion: number;
  state: string;
  reason?: string;
  hosts: number;
  totalFailures: number;
  createdByUserId: number;
  createdAt: string;
}

export interface Schedule {
  id: string;
  name: string;
  enabled: boolean;
  /** Hidden from a reader: it can hold arguments. */
  spec?: { description?: string; timetable?: { cron: string; timeZone?: string }; task?: { name: string } };
  runsAs?: { userId?: number; apiTokenId?: number };
  status?: { nextFireAt?: string; suspendedReason?: string; lastFiring?: { scheduledFor: string; outcome: string; reason?: string; operationId?: string }; lastRun?: { operationId: string; state: string } };
  updatedAt: string;
}

export interface HostGroup {
  id: string;
  name: string;
  description?: string;
  selector?: string;
  includes: string[] | null;
  updatedAt: string;
}

export interface HostRelationship {
  id: string;
  from: { hostId: string; service?: string };
  to: { hostId: string; service?: string };
  createdAt: string;
}

export interface Rollout {
  id: string;
  assignmentId: string;
  planId: string;
  state: string;
  batchSize: number;
  failureThreshold: number;
  canarySize?: number;
  healthGate?: object;
  /** Whoever started or last resumed it. */
  actor: { userId?: number };
  approval?: { expiresAt: string };
  twoStages?: boolean;
  /** Set once the second stage is asked for. */
  secondApproval?: { expiresAt: string };
  reason?: string;
  releasedBatch?: number;
  totalFailures?: number;
  createdAt?: string;
  batches: { number: number; state?: string; hosts?: number; succeeded: number; failed: number; gate?: RolloutGate }[];
  hosts: { hostId: string; name: string; batch: number; state?: string; errorClass?: string }[];
}

export interface RolloutGate {
  state?: string;
  checks?: { kind?: string; state?: string; message?: string }[];
  [key: string]: unknown;
}

export interface RolloutSummary {
  id: string;
  createdAt: string;
  /** Whoever started or last resumed it. */
  actor?: { userId?: number };
  assignmentId?: string;
  planId?: string;
  state?: string;
  reason?: string;
  hosts?: number;
  releasedBatch?: number;
  totalFailures?: number;
  canarySize?: number;
}

/** A plan in a list: counts, no hosts, items or changes. */
export interface ConfigPlanSummary {
  id: string;
  assignmentId: string;
  configurationId: string;
  revision: number;
  createdAt: string;
  createdBy?: { userId?: number };
  items: number;
  hosts: number;
  applied: boolean;
}

export type Cursor<T> = { items: T[] | null; nextCursor?: string };

export interface ConfigAssignment {
  id: string;
  name: string;
  configurationId: string;
  revision: number;
  mode?: string;
  targets: TargetRule;
  maxTargets: number;
  localConvergence?: boolean;
  localIntervalSeconds?: number;
  localWindowSeconds?: number;
  maxBatchSize?: number;
  confirmEnvironment?: string[];
  resourceVersion: number;
  updatedBy: number;
  /** Computed only when one assignment is read. */
  enforcement?: { state: string; message?: string };
}

/** What the server takes to create (name) or replace (expectedResourceVersion) an assignment. */
export interface AssignmentBody {
  name?: string;
  expectedResourceVersion?: number;
  configurationId: string;
  revision: number;
  mode: string;
  targets: TargetRule;
  maxTargets: number;
  maxBatchSize?: number;
  confirmEnvironment?: string[];
  localConvergence?: boolean;
  localIntervalSeconds?: number;
  localWindowSeconds?: number;
  expectTargetsHash: string;
}

export interface PauseBody {
  kind: "suppression" | "window";
  startsAt?: string;
  endsAt: string;
  hostId?: string;
  reason: string;
}

export interface ConfigurationRevision {
  number?: number;
  sha256?: string;
  createdAt?: string;
  createdBy?: number;
  source?: { repository: string; commit: string; path: string };
  review?: { url: string; approvers: string[] };
  /** The canonical document; the revisions list leaves it out. */
  document?: { items: ConfigTaskItem[] };
  /** There is a text that this person may not read; items says what it is about. */
  textHidden?: boolean;
  itemNames?: ConfigItemName[];
}

/** What an item is about, without its text. */
export interface ConfigItemName {
  id: string;
  type: string;
  target?: string;
}

export interface Configuration {
  id: string;
  name: string;
  latestRevision: number;
  createdAt: string;
}

/** The drift of one assignment, as the server classifies it (statuses and classes only). */
export interface ConfigDrift {
  assignmentId: string;
  name: string;
  state: string;
  checkedAt?: string;
  message?: string;
  hosts: { hostId: string; name: string; state: string; errorClass?: string; driftedItems?: string[] }[] | null;
  history: { id: string; startedAt: string; outcome: string; message?: string }[] | null;
  suspended: { hostId: string; itemId: string; attempts: number; since: string; reason: string }[] | null;
  pauses: { id: string; kind: string; hostId?: string; startsAt: string; endsAt: string; reason: string }[] | null;
  local: { hostId: string; delivery: string; notConvergingLocally: boolean; catalogSuspended: boolean }[] | null;
}

export interface ConfigExplanation {
  entries: {
    hostId: string;
    hostName: string;
    assignment: { name: string; mode: string };
    revision: { number: number };
    matched: boolean;
    desired: ConfigTaskItem[] | null;
    textHidden?: boolean;
    itemNames?: ConfigItemName[];
    lastPlan?: { host: { items?: { id: string; status: string; changes?: { property: string; from?: unknown; to?: unknown }[] }[] } };
    reasons: { source: string; itemId?: string; class: string; message?: string; blockedBy?: string[] }[] | null;
  }[];
}

export interface ConfigPolicy {
  id: string;
  name: string;
  latestRevision: number;
  createdAt: string;
}

export interface ConfigPolicyRevision {
  policyId: string;
  number: number;
  mode?: string;
  /** The rules; the revisions list leaves them out. */
  document?: unknown;
  sha256: string;
  createdAt: string;
}

export interface ConfigPolicyDecision {
  id: string;
  assignmentVersion: number;
  planId?: string;
  path: string;
  outcome: string;
  decidedAt: string;
  policies: { policyId: string; name: string; revision: number; notEvaluated?: boolean }[] | null;
  violations: { name: string; revision: number; ruleId: string; check: string; itemId?: string }[] | null;
  totalViolations: number;
  hosts: { hostId: string; name: string; blocked: boolean }[] | null;
}

export interface CompliancePack {
  name: string;
  title: string;
  warnings?: string[];
  checks: { id: string; title: string; doesNotProve: string }[];
}

export interface ComplianceEvidence {
  itemId: string;
  status: string;
  reason?: string;
  errorClass?: string;
  assignmentName?: string;
  revision?: number;
  observedAt?: string;
}

export interface ComplianceReport {
  pack: string;
  generatedAt: string;
  incomplete: boolean;
  incompleteReasons?: string[];
  environments: { environmentId: number; name?: string; hosts: number; checks: { checkId: string; pass: number; fail: number; unknown: number }[] }[] | null;
  hosts:
    | {
        hostId: string;
        name: string;
        environment?: string;
        checks: { checkId: string; title: string; doesNotProve: string; result: string; reason?: string; items: ComplianceEvidence[] | null }[];
      }[]
    | null;
  nextCursor?: string;
}

/** What a bounded walk over a list found; truncated says it did not see all. */
export interface Waiting<T> {
  items: T[];
  truncated: boolean;
}

export interface WaitingWorkflowRun {
  id: string;
  workflowName: string;
  createdAt: string;
  createdByUserId?: number;
  /** Whoever started or last resumed it. */
  actor?: { userId?: number };
}

/** A member or an API token, with the role that counts in each environment (ADR-131 §4). */
export interface RightsSubject {
  kind: "member" | "token";
  id: number;
  name: string;
  /** Whose token it is. */
  user?: string;
  role: string;
  only?: string;
  limited?: boolean;
  environments: { environmentId: number; environment: string; role: string; from: "workspace" | "environment" | "token" }[] | null;
}

export interface RightsLine {
  text: string;
  needs: "reader" | "operator" | "owner";
  where: "workspace" | "somewhere" | "environments";
}

/** One file of one configuration, without its text (ADR-132). */
export interface FileEntry {
  path: string;
  configurationId: string;
  configuration: string;
  latestVersion: number;
  environments: { environment: string; versions: number[] | null; hosts: number }[] | null;
  hosts: number;
  state: "compliant" | "drift" | "error" | "unknown";
  checkedAt?: string;
}

export interface FileOfConfiguration extends FileEntry {
  /** The newest revision that has the file; text, mode, owner and group are of this one. */
  version: number;
  text?: string;
  textHidden?: boolean;
  fromSecret?: boolean;
  mode?: string;
  owner?: string;
  group?: string;
  changes: { version: number; change: "added" | "changed" | "removed"; at: string; by?: string; commit?: string }[] | null;
  olderVersionsLeftOut?: boolean;
}

/** One text with the name it has beside the import (ADR-128). */
export interface NamedFile {
  name: string;
  text: string;
}

export type ImportKind = "env" | "host" | "template" | "config" | "assignment";

/** One save of an import. */
export interface ImportNumber {
  number: number;
  createdAt: string;
  createdBy?: { userId?: number; apiTokenId?: number };
  new: number;
  changed: number;
  source?: { repository: string; commit: string; path: string };
}

export interface ImportSummary {
  id: string;
  name: string;
  latest: ImportNumber;
  /** Which of the things that were asked for belong to it. */
  holds?: string[];
}

export interface ImportDetail extends ImportSummary {
  things: { kind: ImportKind; id: string; name: string; env?: string; existed?: boolean }[] | null;
}

export interface ImportLine {
  action: "new" | "changed" | "same" | "taken" | "left";
  kind: ImportKind;
  name: string;
  env?: string;
  what?: string[];
  changes?: string[];
  changesCut?: boolean;
}

/** What an import would do, or did. */
export interface ImportList {
  name: string;
  number: number;
  changes: boolean;
  lines: ImportLine[] | null;
  afterwards?: { kind: "schedule" | "assignment"; name?: string; hosts?: string[] }[];
  leftToDo?: { kind: "access" | "trust" | "prepare" | "plan"; names: string[]; assignments?: string[]; agent?: string[]; agentAssignments?: string[] }[];
  confirmEnvironment?: string[];
  notes?: string[];
  hash: string;
}

export interface ImportNumberDetail extends ImportNumber {
  name: string;
  textHidden?: boolean;
  fileGone?: boolean;
  file?: NamedFile;
  files?: NamedFile[];
  lines?: ImportLine[];
}

export interface ImportMistake {
  file: string;
  line?: number;
  thing?: string;
  message: string;
}

export interface ImportRemoval {
  name: string;
  lines: { action: "goes" | "stays"; kind: ImportKind; name: string; env?: string; why?: string }[] | null;
  confirmEnvironment?: string[];
  hash: string;
}

export interface ImportExport {
  file: NamedFile;
  leftOut?: { kind: ImportKind; name: string; env?: string; why: string }[];
  notes?: string[];
}

/** Without a hash the server only makes the list; with the hash of that list it does it. */
export interface ImportStep {
  validateOnly?: boolean;
  expectHash?: string;
  confirmEnvironment?: string[];
}

export class ApiError extends Error {
  /** When the answer came, to find it in the server log. */
  readonly at = new Date();

  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
    /** The server's X-Request-ID, which its log line holds too. */
    readonly requestId?: string,
    /** The whole answer: a refused import says in it what to fix. */
    readonly body?: unknown,
  ) {
    super(message);
  }
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body) headers.set("Content-Type", "application/json");
  const response = await fetch(path, { ...init, headers, credentials: "same-origin" });
  const text = await response.text();
  let body: unknown;
  try {
    body = text ? JSON.parse(text) : undefined;
  } catch {
    body = undefined;
  }
  if (!response.ok) {
    const problem = (body ?? {}) as { detail?: string; title?: string; message?: string; error?: string; code?: string };
    throw new ApiError(
      response.status,
      problem.detail ?? problem.message ?? problem.error ?? problem.title ?? `Request failed (${response.status})`,
      problem.code,
      response.headers.get("X-Request-ID") ?? undefined,
      body,
    );
  }
  return body as T;
}

// A code of the authenticator app for this one request (ADR-123).
const fresh = (code?: string): HeadersInit => (code ? { "Machinarchy-Code": code } : {});

// PAGE_LIMIT bounds how many pages a list reads (100 items each).
const PAGE_LIMIT = 20;
/** The most hosts that a list shows; a server can have more. */
export const HOSTS_LIMIT = PAGE_LIMIT * 100;

async function list<T>(path: string, query: Record<string, string> = {}): Promise<T[]> {
  const items: T[] = [];
  const params = new URLSearchParams({ limit: "100", ...query });
  for (let page = 0; page < PAGE_LIMIT; page++) {
    const result = await request<{ items: T[] | null; nextCursor?: string }>(`${path}?${params}`);
    items.push(...(result.items ?? []));
    if (!result.nextCursor) break;
    params.set("cursor", result.nextCursor);
  }
  return items;
}

// The server looks up this many things at once.
const THINGS = 100;

/** The import that each of these things belongs to, by the ID of the thing. */
async function importsOf(kind: ImportKind, ids: string[]): Promise<Map<string, ImportSummary>> {
  const found = new Map<string, ImportSummary>();
  for (let from = 0; from < ids.length; from += THINGS) {
    const query = new URLSearchParams({ kind });
    for (const id of ids.slice(from, from + THINGS)) query.append("thing", id);
    const page = await request<{ items: ImportSummary[] | null }>(`/api/v1/managed/imports?${query}`);
    // An older server answers with every import, and without holds.
    for (const one of page.items ?? []) for (const id of one.holds ?? []) found.set(id, one);
  }
  return found;
}

// The server limits requests per client; a walk over many resources reads them
// one at a time and waits when it is told to slow down.
async function patient<T>(path: string): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    try {
      return await request<T>(path);
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 429) || attempt >= 5) throw error;
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  }
}

type Page<T> = { items: T[] | null; nextCursor?: string };

// Bounds of the two walks below.
const WAITING_LIMIT = 50;
// How far back a short run ID is looked up: the largest page, as in the CLI.
const NEWEST_RUNS = 500;
// A workflow run starts nothing, and is aborted, a day after it was created.
const RUN_LIFETIME_MS = 24 * 3600_000;

// There is no list of waiting runs: each workflow's runs are read, newest first.
async function waitingWorkflowRuns(): Promise<Waiting<WaitingWorkflowRun>> {
  const workflows = await patient<Page<{ id: string; name: string }>>(`/api/v1/managed/workflows?limit=${WAITING_LIMIT}`);
  const found: Waiting<WaitingWorkflowRun> = { items: [], truncated: !!workflows.nextCursor };
  for (const workflow of workflows.items ?? []) {
    const runs = await patient<Page<{ id: string; state: string; createdAt: string; createdByUserId?: number; actor?: { userId?: number } }>>(
      `/api/v1/managed/workflows/${encodeURIComponent(workflow.id)}/runs?limit=100`,
    );
    const items = runs.items ?? [];
    for (const run of items) {
      if (run.state === "pending_approval")
        found.items.push({
          id: run.id,
          workflowName: workflow.name,
          createdAt: run.createdAt,
          createdByUserId: run.createdByUserId,
          actor: run.actor,
        });
    }
    const oldest = items[items.length - 1];
    if (runs.nextCursor && oldest && Date.now() - Date.parse(oldest.createdAt) < RUN_LIFETIME_MS) found.truncated = true;
  }
  return found;
}

// Whether enforcement waits is computed only when one assignment is read.
async function waitingEnforcement(): Promise<Waiting<ConfigAssignment>> {
  const list = await patient<Page<ConfigAssignment>>("/api/v1/managed/config-assignments?limit=500");
  const enforcing = (list.items ?? []).filter((a) => a.mode === "enforce");
  const found: Waiting<ConfigAssignment> = {
    items: [],
    truncated: !!list.nextCursor || enforcing.length > WAITING_LIMIT,
  };
  for (const { id } of enforcing.slice(0, WAITING_LIMIT)) {
    const assignment = await patient<ConfigAssignment>(`/api/v1/managed/config-assignments/${encodeURIComponent(id)}`);
    const state = assignment.enforcement?.state;
    if (state === "awaiting_approval" || state === "approval_outdated") found.items.push(assignment);
  }
  return found;
}

/** An owner gets everybody, anybody else their own line. */
async function rights(): Promise<{ items: RightsSubject[]; may: RightsLine[] }> {
  const items: RightsSubject[] = [];
  const params = new URLSearchParams({ limit: "100" });
  for (let page = 0; ; page++) {
    const found = await request<{ items: RightsSubject[] | null; may: RightsLine[] | null; nextCursor?: string }>(`/api/v1/rights?${params}`);
    items.push(...(found.items ?? []));
    if (!found.nextCursor || page + 1 === PAGE_LIMIT) return { items, may: found.may ?? [] };
    params.set("cursor", found.nextCursor);
  }
}

export const api = {
  rights,
  files: (host?: string) => list<FileEntry>("/api/v1/managed/files", host ? { host } : {}),
  file: (path: string) => request<{ path: string; configurations: FileOfConfiguration[] | null }>(`/api/v1/managed/files/entry?${new URLSearchParams({ path })}`),
  me: () => request<Me>("/api/v1/me"),
  version: () => request<{ version: string }>("/api/v1/version"),
  // Not under /api: a 503 here is an answer (a dependency is down), not a failure to reach the server.
  ready: (signal?: AbortSignal) =>
    fetch("/healthz/ready", { signal }).then((response) => {
      // A proxy answers for a server that is gone.
      if (response.status === 502 || response.status === 504) throw new ApiError(response.status, `Request failed (${response.status})`);
      return response.ok;
    }),
  /** An owner with a second factor also sends a code; without one the server answers `second_factor_required`. Gives the sign-in before this one. */
  login: (login: string, password: string, code?: string) =>
    request<{ previousSignIn?: PreviousSignIn } | undefined>("/api/auth/login", {
      method: "POST",
      body: JSON.stringify({ ...(login.includes("@") ? { email: login } : { username: login }), password, code }),
    }).then((answer) => answer?.previousSignIn),
  logout: () => request("/api/auth/logout", { method: "POST" }),
  /** Where the caller is signed in. API tokens are not among them. */
  sessions: () => request<{ items: SignInSession[] }>("/api/v1/sessions").then((found) => found.items),
  endSession: (id: string) => request(`/api/v1/sessions/${encodeURIComponent(id)}`, { method: "DELETE" }),
  /** Ends every login session of the caller, this one included. */
  endAllSessions: () => request("/api/v1/sessions", { method: "DELETE" }),
  /** Ends every login session of the caller, this one included. */
  changePassword: (currentPassword: string, newPassword: string, revokeTokens: boolean) =>
    request<PasswordChange>("/api/v1/me/password", { method: "POST", body: JSON.stringify({ currentPassword, newPassword, revokeTokens }) }),
  environments: async () => {
    const found = await request<Environment[] | { items: Environment[] }>("/api/v1/environments");
    return Array.isArray(found) ? found : found.items;
  },
  hosts: (environmentId?: number) =>
    list<Host>("/api/v1/managed/hosts", environmentId ? { environment: String(environmentId) } : {}),
  host: (id: string) => request<Host>(`/api/v1/managed/hosts/${encodeURIComponent(id)}`),
  accessProfiles: () => list<AccessProfile>("/api/v1/managed/access-profiles"),
  accessProfile: (id: string) => request<AccessProfileDetail>(`/api/v1/managed/access-profiles/${encodeURIComponent(id)}`),
  createKeyProfile: (body: NewKeyProfile) =>
    request<GeneratedProfile>("/api/v1/managed/access-profiles", { method: "POST", body: JSON.stringify(body) }),
  createHost: (body: NewHost) => request<Host>("/api/v1/managed/hosts", { method: "POST", body: JSON.stringify(body) }),
  checkHost: (id: string) => request<HostCheck>(`/api/v1/managed/hosts/${encodeURIComponent(id)}/check`, { method: "POST" }),
  // There is no `replace` here: a changed key is only replaced with the CLI.
  trustHost: (id: string, body: { generation: number; fingerprints: string[]; confirmEnvironment?: string[] }) =>
    request<Host>(`/api/v1/managed/hosts/${encodeURIComponent(id)}/trust`, { method: "POST", body: JSON.stringify(body) }),
  agents: () => list<Agent>("/api/v1/agents"),
  agentServer: () => request<AgentServer>("/api/v1/agents/controller-key"),
  createAgentProfile: () =>
    request<AccessProfile>("/api/v1/managed/access-profiles", {
      method: "POST",
      body: JSON.stringify({ name: "agents", description: "Agent-reached hosts", spec: { connectorKind: "agent", enabled: true } }),
    }),
  createAgentHost: (body: { name: string; environmentId?: number; spec: { accessProfileId: string } }) =>
    request<Host>("/api/v1/managed/hosts", { method: "POST", body: JSON.stringify(body) }),
  /** The token is in this answer only. */
  createEnrollmentToken: (hostId: string) =>
    request<{ token: string; expiresAt: string }>("/api/v1/agents/enrollment-tokens", { method: "POST", body: JSON.stringify({ hostId, ttlSeconds: 3600 }) }),
  trustAgent: (id: string, body: { expectedRevision: number; agentId: string; expectedAddress: string; confirmEnvironment?: string[] }) =>
    request<Host>(`/api/v1/managed/hosts/${encodeURIComponent(id)}/trust-agent`, { method: "POST", body: JSON.stringify(body) }),
  runTemplates: () => list<RunTemplate>("/api/v1/managed/run-templates"),
  runTemplateRevision: (id: string, number: number) =>
    request<RunTemplateRevision>(`/api/v1/managed/run-templates/${encodeURIComponent(id)}/revisions/${number}`),
  /** With the task, the hosts that cannot run it come apart, in leftOut. */
  previewTargets: (targets: TargetRule, task?: "exec.run") =>
    request<{ hosts: Host[] | null; leftOut?: LeftOutHost[]; unknownIncludes?: string[] | null; targetsHash: string }>(
      "/api/v1/managed/operations/preview",
      { method: "POST", body: JSON.stringify({ targets, task }) },
    ),
  /** The same for a run as it would be sent: `run` says what the server would do with it. An older server answers 400. */
  previewRun: (targets: TargetRule, run: RunPreview) =>
    request<{ run?: RunForecast }>("/api/v1/managed/operations/preview", { method: "POST", body: JSON.stringify({ targets, run }) }),
  // One page at a time, newest first: a workspace keeps many runs.
  runs: (cursor: string, { states = [], ...filter }: RunFilter = {}) => {
    const query = new URLSearchParams(cursor ? { limit: "50", cursor } : { limit: "50" });
    for (const [key, value] of Object.entries(filter)) if (value) query.set(key, value);
    for (const state of states) query.append("state", state);
    return request<{ items: OperationSummary[] | null; nextCursor?: string }>(`/api/v1/managed/operations?${query}`);
  },
  newestRunsLimit: NEWEST_RUNS,
  /** The latest runs one host took part in. */
  hostRuns: (id: string) => request<Page<OperationSummary>>(`/api/v1/managed/operations?host=${encodeURIComponent(id)}&limit=5`).then((page) => page.items ?? []),
  newestRuns: () => request<Page<OperationSummary>>(`/api/v1/managed/operations?limit=${NEWEST_RUNS}`).then((page) => page.items ?? []),
  run: (id: string) => request<Operation>(`/api/v1/managed/operations/${encodeURIComponent(id)}`),
  retries: (id: string) => list<OperationSummary>("/api/v1/managed/operations", { retryOf: id }),
  /** The key names the run: sent again with the same key it does not run twice. */
  submitRun: (body: unknown, key: string) =>
    request<Operation>("/api/v1/managed/operations", { method: "POST", headers: { "Idempotency-Key": key }, body: JSON.stringify(body) }),
  runningRuns: () => list<OperationSummary>("/api/v1/managed/operations", { state: "Running" }),
  pendingRuns: () => list<OperationSummary>("/api/v1/managed/operations", { state: "PendingApproval" }),
  // Owner only (a session, not a token): who asked for a held run, and whether anyone else could decide it.
  secondFactor: () => request<FactorState>("/api/v1/me/second-factor"),
  /** The code is for an account that has a second factor already. */
  startSecondFactor: (password: string, code: string) =>
    request<FactorSetup>("/api/v1/me/second-factor", { method: "POST", body: JSON.stringify({ password, code: code || undefined }) }),
  confirmSecondFactor: (code: string) => request<{ recoveryCodes: string[] }>("/api/v1/me/second-factor/confirm", { method: "POST", body: JSON.stringify({ code }) }),
  removeSecondFactor: (password: string, code: string) => request("/api/v1/me/second-factor/remove", { method: "POST", body: JSON.stringify({ password, code }) }),
  removeMemberSecondFactor: (id: number, code?: string) => request(`/api/v1/members/${id}/second-factor`, { method: "DELETE", headers: fresh(code) }),
  members: () => request<Member[]>("/api/v1/members"),
  /** Creates an account without a password; the link lets the person choose one. */
  addMember: (username: string, role: string) => request<MemberLink>("/api/v1/members", { method: "POST", body: JSON.stringify({ username, role }) }),
  /** A new link for an account that has no password yet. The old one stops working. */
  newMemberLink: (id: number) => request<MemberLink>(`/api/v1/members/${id}/link`, { method: "POST" }),
  /** The owner role needs a fresh code. */
  setMemberRole: (id: number, role: string, code?: string) =>
    request<Member>(`/api/v1/members/${id}/role`, { method: "PUT", headers: fresh(code), body: JSON.stringify({ role }) }),
  removeMember: (id: number) => request(`/api/v1/members/${id}`, { method: "DELETE" }),
  invitations: () => request<Invitation[]>("/api/v1/members/invitations"),
  revokeInvitation: (id: number) => request(`/api/v1/members/invitations/${id}`, { method: "DELETE" }),
  /** Public: the token is what lets a person in, once. */
  join: (token: string, username: string, password: string) =>
    request<{ username: string }>("/api/auth/invitations/accept", { method: "POST", body: JSON.stringify({ token, username, password }) }),
  // Here and in the three others like it, a code confirms the change as the only owner.
  /** roleMissingIn: where whoever asked may not run, as the page showed it. The server refuses an approval that leaves one out. */
  decideRun: (id: string, decision: "approve" | "reject", code?: string, roleMissingIn: string[] = []) =>
    request<Operation>(`/api/v1/managed/operations/${encodeURIComponent(id)}/${decision}`, {
      method: "POST",
      headers: fresh(code),
      ...(decision === "approve" && roleMissingIn.length > 0 ? { body: JSON.stringify({ roleMissingIn }) } : {}),
    }),
  planProvenance: (id: string) => request<Provenance>(`/api/v1/managed/config-plans/${encodeURIComponent(id)}/provenance`),
  provenance: (id: string) => request<Provenance>(`/api/v1/managed/operations/${encodeURIComponent(id)}/provenance`),
  // One page at a time, newest first: a workspace keeps many plans and rollouts.
  configPlans: (cursor: string) =>
    request<Cursor<ConfigPlanSummary>>(`/api/v1/managed/config-plans?${new URLSearchParams(cursor ? { limit: "50", cursor } : { limit: "50" })}`),
  rollouts: (cursor: string) =>
    request<Cursor<RolloutSummary>>(`/api/v1/managed/config-rollouts?${new URLSearchParams(cursor ? { limit: "50", cursor } : { limit: "50" })}`),
  // Observes the matched hosts and changes none; the plan starts pending (ADR-110 §4).
  planAssignment: (assignment: string) =>
    request<ConfigPlan>(`/api/v1/managed/config-assignments/${encodeURIComponent(assignment)}/plans`, { method: "POST" }),
  // Names the reviewed plan by its hash, as the CLI does; the server refuses it when the hosts changed since.
  applyPlan: (id: string, body: { hash: string; confirmEnvironment?: string[] }) =>
    request<ConfigApply>(`/api/v1/managed/config-plans/${encodeURIComponent(id)}/apply`, { method: "POST", body: JSON.stringify(body) }),
  configApply: (id: string) => request<ConfigApply>(`/api/v1/managed/config-plans/${encodeURIComponent(id)}/apply`),
  configPlan: (id: string) => request<ConfigPlan>(`/api/v1/managed/config-plans/${encodeURIComponent(id)}`),
  waitingWorkflowRuns,
  workflowRun: (id: string) => request<WorkflowRun>(`/api/v1/managed/workflow-runs/${encodeURIComponent(id)}`),
  workflowVersion: (id: string, number: number) =>
    request<WorkflowVersion>(`/api/v1/managed/workflows/${encodeURIComponent(id)}/versions/${number}`),
  // An empty step is the approval before the first one.
  decideWorkflowRun: (id: string, decision: "approve" | "reject", stepId: string, code?: string) =>
    request<WorkflowRun>(`/api/v1/managed/workflow-runs/${encodeURIComponent(id)}/${decision}`, {
      method: "POST",
      headers: fresh(code),
      body: JSON.stringify(stepId ? { stepId } : {}),
    }),
  waitingEnforcement,
  pendingRollouts: () => list<RolloutSummary>("/api/v1/managed/config-rollouts", { state: "pending_approval" }),
  rollout: (id: string) => request<Rollout>(`/api/v1/managed/config-rollouts/${encodeURIComponent(id)}`),
  // Refused when the rollout no longer waits for that stage.
  decideRollout: (id: string, decision: "approve" | "reject", stage: number, code?: string) =>
    request<Rollout>(`/api/v1/managed/config-rollouts/${encodeURIComponent(id)}/${decision}`, {
      method: "POST",
      headers: fresh(code),
      body: JSON.stringify({ stage }),
    }),
  workflows: () => list<Workflow>("/api/v1/managed/workflows"),
  workflowRuns: (id: string) =>
    request<{ items: WorkflowRunSummary[] | null }>(`/api/v1/managed/workflows/${encodeURIComponent(id)}/runs?limit=20`).then((r) => r.items ?? []),
  schedules: () => list<Schedule>("/api/v1/managed/schedules"),
  hostGroups: () => list<HostGroup>("/api/v1/managed/groups"),
  hostRelationships: () => list<HostRelationship>("/api/v1/managed/host-relationships"),
  configurations: () => list<Configuration>("/api/v1/managed/configurations"),
  configuration: (id: string) => request<Configuration>(`/api/v1/managed/configurations/${encodeURIComponent(id)}`),
  // The document is sent as the text the person typed, as the CLI sends a file's text (ADR-110 §2).
  createConfiguration: (name: string, document: string) =>
    request<Configuration>("/api/v1/managed/configurations", { method: "POST", body: JSON.stringify({ name, document }) }),
  // Refused with 409 when expectedRevision is no longer the latest.
  publishConfigurationRevision: (id: string, expectedRevision: number, document: string) =>
    request<ConfigurationRevision>(`/api/v1/managed/configurations/${encodeURIComponent(id)}/revisions`, {
      method: "POST",
      body: JSON.stringify({ expectedRevision, document }),
    }),
  configurationRevisions: (id: string) =>
    list<ConfigurationRevision>(`/api/v1/managed/configurations/${encodeURIComponent(id)}/revisions`),
  assignments: () => list<ConfigAssignment>("/api/v1/managed/config-assignments"),
  // The body is the one the CLI sends: the whole definition and the hash of the previewed hosts (ADR-110 §2).
  createAssignment: (body: AssignmentBody) =>
    request<ConfigAssignment>("/api/v1/managed/config-assignments", { method: "POST", body: JSON.stringify(body) }),
  // Replaces the whole definition; refused with 409 when the assignment changed since it was read.
  updateAssignment: (id: string, body: AssignmentBody) =>
    request<ConfigAssignment>(`/api/v1/managed/config-assignments/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(body) }),
  pauseAssignment: (assignment: string, body: PauseBody) =>
    request<unknown>(`/api/v1/managed/config-assignments/${encodeURIComponent(assignment)}/pauses`, { method: "POST", body: JSON.stringify(body) }),
  resumeAssignment: (assignment: string, pauseId: string) =>
    request<unknown>(`/api/v1/managed/config-assignments/${encodeURIComponent(assignment)}/pauses/${encodeURIComponent(pauseId)}`, { method: "DELETE" }),
  hostDrift: (id: string) => request<HostDrift>(`/api/v1/managed/hosts/${encodeURIComponent(id)}/drift`),
  assignmentDrift: (id: string) => request<ConfigDrift>(`/api/v1/managed/config-assignments/${encodeURIComponent(id)}/drift`),
  explainItem: (id: string, item: string) =>
    request<ConfigExplanation>(
      `/api/v1/managed/config-assignments/${encodeURIComponent(id)}/items/${encodeURIComponent(item)}/explain`,
    ),
  assignment: (id: string) => request<ConfigAssignment>(`/api/v1/managed/config-assignments/${encodeURIComponent(id)}`),
  configurationRevision: (id: string, number: number) =>
    request<ConfigurationRevision>(`/api/v1/managed/configurations/${encodeURIComponent(id)}/revisions/${number}`),
  // Refused when the assignment changed since it was read.
  approveEnforcement: (id: string, expectedResourceVersion: number, code?: string) =>
    request<ConfigAssignment>(`/api/v1/managed/config-assignments/${encodeURIComponent(id)}/approval`, {
      method: "POST",
      headers: fresh(code),
      body: JSON.stringify({ expectedResourceVersion }),
    }),
  configPolicies: () => list<ConfigPolicy>("/api/v1/managed/config-policies"),
  configPolicyRevisions: (id: string) =>
    list<ConfigPolicyRevision>(`/api/v1/managed/config-policies/${encodeURIComponent(id)}/revisions`),
  configPolicyRevision: (id: string, number: number) =>
    request<ConfigPolicyRevision>(`/api/v1/managed/config-policies/${encodeURIComponent(id)}/revisions/${number}`),
  // Newest first; the server keeps the latest 100 per assignment.
  policyDecisions: (assignment: string) =>
    request<ConfigPolicyDecision[] | null>(`/api/v1/managed/config-assignments/${encodeURIComponent(assignment)}/decisions`),
  imports: () => list<ImportSummary>("/api/v1/managed/imports"),
  importsOf,
  import: (ref: string) => request<ImportDetail>(`/api/v1/managed/imports/${encodeURIComponent(ref)}`),
  importNumbers: (ref: string) => list<ImportNumber>(`/api/v1/managed/imports/${encodeURIComponent(ref)}/numbers`),
  importNumber: (ref: string, number: number) => request<ImportNumberDetail>(`/api/v1/managed/imports/${encodeURIComponent(ref)}/numbers/${number}`),
  // As the CLI sends it: the list first, then the same files with the hash of that list.
  importFile: (body: ImportStep & { file: NamedFile; files: NamedFile[] }) =>
    request<ImportList>("/api/v1/managed/imports", { method: "POST", body: JSON.stringify(body) }),
  rollbackImport: (ref: string, body: ImportStep & { to: number }) =>
    request<ImportList>(`/api/v1/managed/imports/${encodeURIComponent(ref)}/rollback`, { method: "POST", body: JSON.stringify(body) }),
  removeImport: (ref: string, body: ImportStep) =>
    request<ImportRemoval>(`/api/v1/managed/imports/${encodeURIComponent(ref)}/remove`, { method: "POST", body: JSON.stringify(body) }),
  exportImport: (ref: string) => request<ImportExport>(`/api/v1/managed/export?${new URLSearchParams({ name: ref })}`),
  compliancePacks: () => request<{ items: CompliancePack[] | null }>("/api/v1/managed/compliance-packs"),
  // One page of hosts at a time; the report is computed when read and contacts no host.
  complianceReport: (pack: string, cursor: string) =>
    request<ComplianceReport>(`/api/v1/managed/compliance-report?${new URLSearchParams(cursor ? { pack, limit: "50", cursor } : { pack, limit: "50" })}`),
  cancelRun: (id: string) =>
    request<Operation>(`/api/v1/managed/operations/${encodeURIComponent(id)}/cancel`, { method: "POST" }),
};
