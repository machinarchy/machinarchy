# Security Assessment

This assessment describes the repository state on 2026-12-02. It is an engineering threat model, not a claim of certification or a complete security audit. Reassess it when execution, imports or agents change. To report a vulnerability, follow the [disclosure policy](../../.github/SECURITY.md).

## Assets and trust boundaries

- **SSH credentials and host trust data:** passwords, private keys, passphrases, and pinned host-key fingerprints stored by the database adapter.
- **Managed hosts:** remote systems that Machinarchy reaches over SSH (from the Control Manager or monolith, and from the API for on-demand host checks).
- **Inventory and operational records:** hosts, environments, host facts and package inventories, and Operations with their arguments and output.
- **Account and signing material:** user password hashes, the keys of second factors (sealed with the encryption secret like run output), recovery codes (SHA-256 hashes of 80 random bits), JWT signing secret, and API-token secrets. API tokens are stored only as SHA-256 hashes.
- **Control-plane infrastructure:** SQLite/PostgreSQL, an optional message broker (NATS or RabbitMQ), HTTP listeners, telemetry, and deployment secrets.

Trust boundaries are the public HTTP listener, authenticated API routes, database/broker connections, and outbound SSH connections. The operator controls the deployment network and secrets; an API caller may submit host addresses and SSH authentication data. Remote SSH servers and their output are untrusted.

## Threats and current controls

| Threat | Current control | Remaining gap |
| --- | --- | --- |
| Unauthenticated API use | Protected `/api/v1` routes validate JWT signature, issuer, age, expiry, and algorithm. Signup defaults off in production and can be explicitly enabled with `MACHINARCHY_SIGNUP_ENABLED=true`. | An operator must bootstrap the first trusted owner deliberately; an enabled signup endpoint creates read-only accounts in the shared workspace and does not replace an invitation/account lifecycle. |
| Broken object-level authorization | Authenticated users have workspace membership; inventory and Operation storage queries are scoped to the principal's workspace. Cross-workspace host/environment references are rejected. | Owners can list members, change roles, remove members and invite people by email or add them with a one-time activation token (`/api/v1/members`, ADR-060). No temporary passwords exist. In the web UI that token is a link with the token behind `#`, which no server or proxy sees; whoever opens it first has the account, and it ends after 24 hours (ADR-130). All new accounts share one workspace. The store contract suite runs on SQLite and PostgreSQL (CI requires PostgreSQL), and a route authorization matrix and HTTP denial-path tests exist; this is not an external penetration test. |
| Over-privileged automation credentials | API tokens are workspace-bound, limited to `operator` or `reader`, can be limited to some environments with a role in each (ADR-111 §5), and effective permissions are intersected with the issuing user's current workspace role. Token management requires a human owner session. | No service accounts exist, and a token's permissions cannot be chosen one by one. Tokens inherit the issuer's identity; audit events record the token ID as well. |
| SSH man-in-the-middle | Host keys follow the `tofu`, `approve`, `pinned` or `ca` policy, and verification fails closed on a mismatch. | Acquisition (scan), owner review and rotation (`hosts trust`, `--replace`) exist; `hosts check` verifies on demand without trusting or sending anything. |
| Credential disclosure | Storage adapters encrypt SSH credential fields; host credential fields are excluded from ordinary JSON serialization. | Protect DB files, backups, encryption keys, debug dumps, and all error/log paths. Owner-only credential rotation (`access rotate`) and explicit secret-version retirement (`secret retire-version`) exist (ADR-064); external secret managers and automatic rotation are not implemented. Host `Ready` reason names are a documented, tested contract (`docs/operator/runbook.md`). |
| Arbitrary internal network reachability / SSRF | Every SSH dial goes through `pkg/netpolicy`: hostnames are resolved once, every answer must be permitted, and the validated IP is the address dialed (DNS-rebinding safe). Loopback, link-local, metadata, multicast, unspecified, and zoned addresses are denied by default; private ranges and explicit allow/deny CIDRs are configurable. Literal IPs are rejected before any SSH capacity is spent. | The policy limits destinations but is not a network control: keep egress restrictions at the network layer. Allowed private ranges remain reachable by anyone who can register hosts (owners/operators). Registration, import and update refuse a denied IP literal or numeric port (agent hosts are exempt: they are never dialed); hostnames are resolved and checked only at dial. TCP ports are denied unless listed in the runtime setting `ssh.allowedPorts`; a new server lists 22 (`MACHINARCHY_SSH_ALLOWED_PORTS` replaces it, ADR-117). |
| Resource exhaustion | HTTP body limit, token-bucket rate limiter per user, API token or client network (per replica), database-backed login throttling, a limit of open event streams and of running config policy tests per user and in total (per replica), SSH semaphore, output cap, database pool limits. | Limits are partly process-local; replicas multiply capacity. Environment lists are unpaginated. Fleet-wide admission control does not exist. |
| Command injection / remote command abuse | Execution is off by default (`MACHINARCHY_EXECUTION_ENABLED`) and, when on, only programs named in `MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS` may run (`*` must be explicit). A command is an argument list, not a shell string: the program must be a plain name or path, arguments may not contain control characters, and the list travels on stdin to the executor on the host, which starts the program without a shell. Starting runs needs the separate `runs:execute` permission, targets are pinned to the previewed hosts, and every run is audited. Registration never executes anything. | Templates restrict arguments, but `PROGRAM *` and an allowed interpreter (`sh *`, `python3 *`) can still run anything, so prefer narrow templates. The login shell still starts the fixed command that launches the executor, so whoever controls it controls the host side. Operators hold both inventory write and `runs:execute`; pinning by host ID and previews limit what relabeling can do but do not make operators equivalent to read-only users. |
| Audit tampering or missing attribution | Sensitive inventory and access changes (account creation, role changes, host create/update/delete, label patches, API token create/revoke) write an append-only `audit_events` row in the same transaction as the change, so an event cannot exist without its change or the reverse. Each event records the actor (user, API token, request ID, entry point), target, and non-secret details, and events of a workspace form a SHA-256 hash chain verified by `GET /api/v1/audit/verify`. Database triggers reject UPDATE and DELETE, except that events at or below an owner's prune checkpoint can be deleted (ADR-061). | Someone who can alter the schema or disable the triggers can rewrite history and recompute the chain; the chain detects edits, removals in the middle, and reordering, but not removal of the newest events unless the reported head hash is recorded outside the database. Denied permissions, failed logins and attributable rejected tokens are recorded, rate-bounded (see "Audit trail"); reads, successful logins and host status changes are not. Nothing is pruned unless an owner runs `audit prune` after an export; a pruned range is covered only by the exported archive and a checkpoint hash, and someone who can write to the database can replace a checkpoint just as they can recompute the chain.
| Database and event failures | Context-aware SQL operations, startup migrations, DB and broker readiness, graceful shutdown, and a transactional outbox for Host changes (ADR-017) exist. | Delivery is at least once and there is no consumer inbox table, so consumers must tolerate duplicates. |

## Immediate deployment guidance

1. In production, leave `MACHINARCHY_SIGNUP_ENABLED` unset or set it to `false`. If account registration is required, enable it deliberately and disable it afterward.
2. Keep signup disabled in production. New accounts join the shared workspace as read-only members and owners promote them through the members API, but public signup is not a substitute for an invitation and account lifecycle process.
3. Use a random `MACHINARCHY_SESSION_SIGNING_KEY` of at least 32 characters and an independent, stable `MACHINARCHY_ENCRYPTION_SECRET`. Back up both through a secret-management process; loss/change of the latter makes encrypted SSH credentials unreadable.
4. Require PostgreSQL `sslmode=verify-full` in production, exact CORS origins, TLS termination with trusted configuration, restrictive database/broker credentials, and private network placement.
5. Apply outbound network policy to every process that dials SSH (Control Manager or monolith, and the API). Permit only intended SSH destinations and block cloud metadata and other sensitive control-plane ranges unless the operator has an explicit need and compensating controls.
6. Protect SQLite files, PostgreSQL backups, NATS credentials, `/metrics`, Scalar, and telemetry endpoints. Metrics and diagnostics may reveal topology or operational data. `/metrics` needs no sign-in: in production the API port does not serve it, unless `MACHINARCHY_METRICS_LISTEN_ADDR=api` asks for that. Give it an address that only your monitoring reaches. The Control Manager uses that address too; without one, or with `api`, it serves `/metrics` on its own `MACHINARCHY_LISTEN_ADDR`, so keep that port private.
7. Let every owner set up a second factor, and set `MACHINARCHY_OWNER_SECOND_FACTOR=required` when they have one: see [login sessions](settings.md#login-sessions). An owner without one is protected by the password alone, and whoever has that password can set up the second factor first. A code can still be phished within 30 seconds, and a stolen session needs none for most work, only for the [dangerous changes](settings.md#a-fresh-code-for-dangerous-changes): a company login at a reverse proxy adds to it, see [deploy](deploy.md#company-login-in-front-of-owner-sign-in).
8. Never send passwords, private keys, passphrases, bearer tokens, or the encryption/JWT secrets in logs, command-line arguments, support bundles, or issue reports.

## Workspace authorization and API tokens

The current baseline uses workspace memberships and three roles:

- **Owner:** full workspace permissions, including API-token management.
- **Operator:** inventory read/write and operations read.
- **Reader:** inventory and operations read-only.

New accounts join the shared default workspace as `reader`; the first owner comes from the bootstrap configuration and owners promote others with `PUT /api/v1/members/{id}/role`. Human JWT authorization reloads the membership role on each request, so deleted memberships and role downgrades take effect without waiting for the JWT to expire. Current API-token creation is restricted to `operator` and `reader`; token creation, listing, and revocation require an owner authenticated by a human JWT session. A token's effective role is the less-privileged of its configured role and the current membership role.

API tokens use a random `mch_pat_` secret, are returned only when created, and are stored as SHA-256 hashes. They default to a 30-day lifetime, have a maximum lifetime of 365 days, and can be revoked. Token resolution checks expiry and revocation against storage on every request. Treat the plaintext token like a password: store it in a secret manager, send it only in an HTTPS `Authorization: Bearer` header, and never put it in source control, URLs, shell history, logs, or support bundles. Rotate and revoke immediately after suspected exposure. Cookie authentication is not accepted for API-token credentials.

Create a read-only token with a human owner JWT, then use it for API automation:

The shell variables below should be injected from your secret manager at runtime; do not persist token values in shell startup files or project `.env` files.

```sh
curl -X POST http://localhost:8080/api/v1/tokens \
  -H "Authorization: Bearer $MACHINARCHY_USER_JWT" \
  -H 'Content-Type: application/json' \
  -d '{"name":"ci-read","role":"reader","expiresInHours":168}'

curl http://localhost:8080/api/v1/managed/hosts \
  -H "Authorization: Bearer $MACHINARCHY_API_TOKEN"

curl -X DELETE http://localhost:8080/api/v1/tokens/123 \
  -H "Authorization: Bearer $MACHINARCHY_USER_JWT"
```

The first response contains the token's plaintext exactly once. Copy it directly into a secret manager; do not save it in a shell variable or file with broad permissions.

This implementation is not a full collaborative organization system. Invitations, member removal (ADR-060), a tamper-evident audit trail with export and owner-run pruning (ADR-061) exist; multiple workspaces and workspace switching do not. All accounts share one workspace.

### Existing databases

The schema starts from one baseline per dialect, followed by numbered migrations. A database older than the baseline (including one with legacy `hosts`, `jobs` and `runs` tables and per-account workspaces) is refused at startup and must be recreated; there is no data migration for it. Take a backup first if anything in it matters.

Do not rely on hidden UI controls, unguessable IDs, or disabling signup as the authorization boundary. Repository scoping remains authoritative even when the CLI or UI hides resources.

### Two accounts of one person

A second person's approval means little if one person holds both accounts. An owner can add an account, get its activation link and make it an owner. So for an approval, accounts that one person set up in the last 7 days count as one person (ADR-122, [run approval](execution.md#run-approval)). Who added, invited or raised an account, or gave out a new activation link for it, is stored in the same transaction as the change (`member_grants`), and stays when a member is removed. Runs and applies, rollouts, workflow runs and enforcement ask the same check, and an approval fails when it cannot be read.

A workspace with one owner has no second person. There the owner may confirm a held change with a fresh code of their authenticator app (ADR-123 §6, [details](execution.md#a-workspace-with-one-owner)). This is weaker than an approval on purpose: it stops a stolen session or token, not that person. So it has its own decision (`confirmed`), its own audit actions and a note, and nothing that asks for a second person accepts it; `executor.prepare` refuses it. It is refused while another owner exists and for 7 days after one was removed or lost the role (`workspaces.owner_lost_at`, written in the same transaction), so that removing the other owner is no quick way around them. The store counts the owners again in the transaction that writes the confirmation, under the lock that role changes take, so an owner who comes or goes in between makes it fail. The code is checked last and used up once, so a refused confirmation costs none, except when the owners change in that moment.

Residual risks: the rule makes this way around slow and visible in the member list and the audit trail, not impossible. It does not stop two real people who agree with each other, accounts set up within 24 hours after the first account of the server, an account older than 7 days, an only owner who confirms their own change, or somebody who can write to the database. The author of a configuration revision or run template is not looked at when somebody else starts it.

## Fleet targeting

Targeting decides which hosts an operation may touch, so it is deliberately conservative. A target rule must name something: an empty selector, a blank selector, or a rule with only an exclude list is rejected, and targeting every host requires an explicit `all=true` that cannot be combined with a selector or include list, so a typo or a missing parameter can never widen a rule to the whole fleet. Exclude entries always win. Include and exclude entries are resolved by host ID or name inside the caller's workspace only, and entries that match nothing are reported rather than ignored. Selectors have no regular expressions (wildcards are matched without backtracking), and their length, requirement count, set size, and value length are capped, so a hostile selector cannot make evaluation expensive. Label keys and values are validated and bounded when written, and the names of built-in selector fields are reserved so a label cannot shadow `environment` or `status`. Previews copy only non-secret host fields and are limited to 500 listed hosts with an exact total. Previews and listings need inventory read permission; label changes need inventory write permission.

Residual risks: a selector is evaluated against the inventory at the moment of the request, so hosts added or relabeled between a preview and a later execution can change the target set, and execution must therefore re-resolve and compare or pin the previewed host IDs; anyone with inventory write permission can relabel hosts and thereby change what a label-based rule selects, so execution permissions must be separate from labeling; and label changes are recorded in the audit trail but cannot yet be attributed to a reviewed change request.

`facts.` selectors rely on what the host's agent reported, so a compromised host can move itself into or out of a fact-based selection, and facts may be stale. Do not use facts as a security boundary: scope risky runs by environment or by operator-set labels as well, and review the preview. Absent facts satisfy no `!=` or `notin` requirement; only `!facts.<name>` selects hosts without a value. `!facts.package.<name>` is stricter: it needs a complete inventory, so a host with a missing or truncated one is not selected as lacking a package. That inventory is still the host's claim, and a misspelled package name selects every complete one.

Workflow versions and runs (ADR-088) are created through `/api/v1/managed/workflows` and `machinarchy workflows`. Writing one needs `runs:execute` and applies the execution policy to every command. The document is sealed like Operation data and covered by key rewrap; arguments, task input and the digest are hidden without `runs:execute`, and audit events record the name and version only. A run starts each step as an ordinary Operation, rechecking the execution policy, the stored actor, the approvals and the Host before it; an approval is never given by whoever created or last resumed the run. An `apply` step sends only the changes of a plan the caller reviewed, and configuration secrets reach a Host only for a running run's check or an apply of that plan, under the same Host acceptance as a rollout. Run records and their audit events hold no arguments or task input.

Schedules (ADR-073) are stored through `/api/v1/managed/schedules` and fired by the Control Manager. Writing one needs `runs:execute`, and create, update and enable apply the execution policy, target and Access Profile checks and protected environment confirmation to the Hosts selected at that moment; they do not apply run approval, which is meant for each firing. The definition, including arguments, is sealed like Operation data and covered by key rewrap; arguments and capability input are hidden without `runs:execute`. Each change is audited in the same transaction without arguments, and the checksum leaves arguments and capability input out, so it does not show that only those changed (the revision does). At each firing the principal is rebuilt from the current membership and API token and the Operation passes the submission checks and the approval policy of the Control Manager's own settings; lost access suspends the schedule. A revocation in the instant between that check and the write can still let one firing through, and does not cancel an Operation already created. A schedule made with a login session survives logout and password change.

Host Groups (ADR-071) are managed through `/api/v1/managed/groups`; target rules (`groups`) and the Host list (`group`) resolve them on each request, and the resolved Hosts go through the same `targetsHash`, protected environment and run approval checks as any selection. Reading a group needs `inventory:read`; creating, replacing and deleting need `inventory:write`, so an operator can change a group that other people use. Each change is audited in the same transaction with the name, revision and a checksum of the definition, not the definition itself. Writes in one workspace are serialized, so concurrent writes cannot form an include cycle, and counts, includes, depth and reach are bounded. A group never includes a group of another workspace. An unknown group, a stored cycle or an exceeded bound fails the request. Residual risks: a server without group support drops `groups` and `group`, so a client that does not require the preview's `groups` echo, send `expectTargetsHash` and read the group before filtering the list can select, and run on, more Hosts than it asked for; and an Operation records Host IDs only, so which group definitions chose them cannot be reconstructed (the audit trail holds a checksum of each definition, not the definition).

Agents are authenticated by signed messages. A TLS client certificate for the same identity key can also authenticate the connection (ADR-069), but it is enforced with `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required`, the default in production when the gRPC listener is served (`optional` elsewhere; ADR-100); agents from 0.2.0 send one over TLS, and secret values are given only with it. Agents get no database or broker access or credential: a broker, if used, is for controller processes only and carries command row IDs, never task input (ADR-082). It does not protect against a stolen identity key, and the identity stays long-lived.

A copied state file is noticed while both machines run (ADR-134): the server compares the lease each renewal names, and gives an identity that two machines use no command, catalog or secret, and refuses new work for its host. It is detection, not proof: the two machines are not told apart, a copy that runs only while the original is off is not seen, and whoever holds a stolen state file can stop the work on that host by using it. Hosts over SSH are not covered.

An agent result is stored only while the host binding its command was issued under is current and the agent is not revoked (ADR-069), so a replaced or revoked machine cannot report output or facts for the host. It does not stop an already published command from running there until it expires. The same holds for what an agent reports about a signed catalog (ADR-095): its local runs and its answers are stored only while the host is bound to it, and a queued `catalog.install` is not sent to a replaced agent. A revoked agent is sent no `catalog.remove` either; a replaced one is revoked (ADR-134 §5) and stops. A machine that is offline keeps its catalog until it connects again or the catalog ends, and a machine whose agent ignores the revocation does the same.

## Import files

`POST /api/v1/managed/imports` reads a file with environments, hosts, run templates, configurations and assignments, and the files that it names (ADR-128, ADR-132 §1). With `validateOnly` it answers what is new and what changes, and saves nothing. A save names the hash of that list and is one transaction: when anything changed since, or two save at once, nothing is saved.

- The file is untrusted input: at most 1 MiB for the request, 100 hosts, 100 other things and 100 files, no aliases, anchors or tags in YAML, a bounded depth, and unknown fields are refused. A file name is only a name: the server opens nothing on its own disk and downloads nothing.
- Each line needs the right that its own command needs, in its environment, and the answer lists every right that is missing. Only an owner names an access entry or an SSH key for a host, or changes the address of a host that has an access entry, because its credential would go to another machine. Whoever is no owner is not told which access entries exist.
- The list is made by doing the work in one transaction and undoing it, so it cannot differ from a save. Nothing of it stays: no row, no audit event and no message to a controller.
- A text that holds a private key is refused, with the way to make a secret of it. Another secret that is typed into a file cannot be detected.
- The answer holds the changed lines of configurations and templates, only for callers with `runs:execute` in at least one environment. Whoever keeps the answer, such as a CI job, keeps these lines.
- A thing belongs to one import at most. A file cannot change a thing of another import, and who may not change everything that an import holds cannot save under its name. A line that is gone deletes nothing.
- The server keeps the files of the last 10 numbers of an import, encrypted (`import_numbers`). They hold the programs of templates, so reading them needs `runs:execute`; who has it in some environments only reads a file whose things all stand in them. Everybody with `inventory:read` sees the names, the numbers, who saved them and when, and what belongs to an import.
- Every changed thing has its usual audit event, which also names the import and its number (`import`, `import_number`), and the import has `import.saved`. A removal has `import.removed` with how many things went and stayed; the usual event of each deleted thing names the import too.
- A token that is limited to some environments, or that can only import, makes, saves and reads imports, and can neither go back to a number, nor take an import back, nor export.
- A token limited to some environments does not learn what stands outside them, with one exception: whether a name is in use. The name of an import, host or assignment that it may not see is "taken", also of an import that holds nothing any more and that somebody else saved. An assignment has to name its configuration, so the token can also test names of configurations and which versions they have. It never sees their content.
- Taking an import back needs the right to delete each thing, the name of each protected environment that something goes from, and the hash of the list. It is one transaction as well.

## Configurations and config assignments

`/api/v1/managed/configurations` and `/api/v1/managed/config-assignments` store desired state (ADR-076 to ADR-079). A requested plan observes Hosts with `config.observe`; a plan changes no Host. An `enforce` assignment lets the Control Manager apply drifted items on its own (see [observability](observability.md#enforce-mode)); it fails closed: where a policy asks approval or a Host is in a protected environment it acts as detect until an owner other than the last editor approves it (a standing approval bound to the assignment version, the revision's SHA-256, `maxTargets` and, in protected environments, the exact Hosts; any change ends it), it never enforces secret references yet, and the assignment's last editor must still hold `runs:execute`. The plan's fingerprint key is stored only in the encrypted task input and is removed from every Operation response. A result from a Host is accepted only if it answers exactly the items asked. Secret-bearing revisions are planned on SSH Hosts only (see below).

| Action | Needs |
|---|---|
| Read Configurations and revisions: names, versions, digests, and the name, type and target of each item | `inventory:read` |
| Read the text of a revision, also in `explain` | the above and `runs:execute` in at least one environment (ADR-132 §4) |
| Read assignments | `inventory:read`, `operations:read` |
| Create, publish or delete a Configuration | `inventory:write` |
| Create, change or delete an assignment | `inventory:write`, `runs:execute` |
| Request a plan | `inventory:write`, `runs:execute` |
| Read a plan's statuses | `inventory:read`, `operations:read`; changes, messages and the plan hash also `runs:execute` |
| Publish a revision with a secret reference; create or change an assignment that has or gets one | the above and an owner session (no API token) |

- The text of every version is stored encrypted, bound to its version (AAD), as are the signed catalogs made from it and those that wait for their agent (ADR-132 §3): a copy of the database without the encryption secret holds names, digests and authors, not texts. A text moved to another version does not open, and the digest and the other columns of a version cannot be changed. SQLite is rewritten once after the upgrade, because it keeps replaced texts in free pages; backups, WAL archives and replicas from before the upgrade still hold readable texts.
- A reference names a version of a secret with purpose `configuration-item`; other purposes are refused. Revisions hold references, never values. A secret typed as ordinary content cannot be detected, and everybody who may read the text sees it: owners, operators, and operators of a single environment, not readers.
- An assignment is checked as the rule matches at the write: 1 to `maxTargets` Hosts, never truncated, with every protected environment among them named in its stored `confirmEnvironment`.
- For a revision with secret references the write needs `expectTargetsHash` from a target preview, and stores those Hosts with a digest of their connector, endpoint, trust material and agent binding. Reading one assignment lists in `acceptanceRequired` the accepted Hosts that are gone or whose digest changed; replacing the assignment accepts again. A plan of such a revision observes only the accepted Hosts whose digest is unchanged; any other matched Host is `failed` with `acceptance_required` and is sent nothing. - At dispatch each value is resolved for one Host and Operation and only while the assignment is unchanged since the plan and the Host's digest still holds; otherwise the target fails with `secret_access_denied`. A retired or unreadable secret is not sent, and the Host refuses that item (`secret_unavailable`).
- The signed task input holds a fresh salt and `SHA-256(salt || value)` per value; the values travel on the SSH session's standard input. Neither the values nor the salts are stored, and they enter no outbox or broker.
- An agent Host's command row holds references only. The gateway binds the values when it signs the command, and the agent then asks for them with `Secrets`. It is answered, signed with the controller key held in the process, only for a request signed by that agent, sent within the clock skew, naming its live lease, over TLS with its client certificate (required here even when `CLIENT_CERT=optional`), for an unexpired command sent to it whose binding is current and whose target is still running, and only while the acceptance above still holds. The agent account on that Host can read the values.
- An agent target records `secret.resolved` when the command is sent (again for each resend), when the values are asked for and when the result is masked, so there are at least three entries where an SSH target has one. When a value cannot be read again for masking, no free text of that result is kept.
- From the answer of a task that was sent values, the controller masks them (ADR-072 forms), keeps no error message and no content values for secret-backed items, and keeps no free text at all when a value is too long to mask. Masking cannot stop a Host that holds a value from returning it encoded another way; root and the SSH login account there can read it.
- The Host's root executor service, and on an agent Host the agent, must be version 0.7.0 or later; an older one is refused the task.
- The last editor and API token are stored, and each write is audited in the same transaction without the document.
- What acts later in the name of an API token (enforcement, catalogs, rollouts, workflow runs, schedules) has the limits of that token as they are then: its environments, its role and what its creator still holds. A Host that left those environments is not changed.
- Retiring a secret version does not check whether a revision refers to it.

## Agent gateway before identity

The agent gRPC listener reads a message before it knows who sent it, so it bounds what an unknown caller can make the Control Manager hold. A refused call is turned away before its message is read. A call holds a place until the service has verified the agent (`Register`: until the agent is stored) or the call ends: 2048 places, 512 per client address, each at most a 64 KiB window and 8 KiB of headers. Of these, 128 at a time, 32 per address, have their message of up to 512 KiB read and held; the others wait their turn. That is about **210 MiB** in all. A unary call ends after 30 seconds, an unopened stream after 10. A verified agent has its own rate limit for each kind of call, 20 a second with a burst of 40. A call that ends without a verified agent, or over the agent's own limit, counts against its connection (a burst of 10, then one per 10 seconds) and its address (20 a second, burst 40), and a new call is refused only when both are spent. So junk calls do not use up the limit of agents that share the address, as long as those have connections of their own.

Connections are limited to 10000, 1000 per address; an idle one costs under 80 KiB (under 800 MiB in all), a TLS handshake has 20 seconds and a connection without a call is closed after 5 minutes.

A lease renewal is accepted only when the agent sent it within 2 minutes of the server's time, like the request that opens a stream. A captured renewal can still be sent again within those 2 minutes: it extends the lease once more and gives the sender neither commands nor secrets, but the agent's next stream is refused until its own next renewal. Capturing one needs a listener without TLS, or a proxy that reads the traffic; with client certificates required it cannot be sent again without the agent's key.

Residual risks: the limits protect memory, not availability. A caller with four addresses can take every place by leaving calls unfinished, and with ten every connection, so agents cannot renew, send results or fetch secrets while it keeps them. Each new connection buys a caller ten more checks (a signature and a lookup of the agent), for the price of a TLS handshake. Results are sent again, but a refused secrets request is not: the items that need one fail as `secret_unavailable`; watch `machinarchy_agent_gateway_grpc_refused_total`. Agents that share an address with the caller share its places and connections. Behind a proxy that puts several callers on one connection they share its rate limit too: junk calls through it then block them. Let the proxy pass TLS through, or limit callers there. Restrict who can reach the listener.

## Member administration

`GET /api/v1/members` and `PUT /api/v1/members/{id}/role` require a human owner session: the routes use the `members:manage` permission (owner only) plus the same human-session guard as token management, and the service repeats both checks, so API tokens can never list or change roles. Roles are `owner`, `operator`, and `reader`. The target must already be a member of the caller's workspace, and the workspace comes from the authenticated principal, never from the request. A workspace cannot be left without an owner: the store enforces this atomically with the update (a single guarded statement in SQLite, a transaction that locks the owner rows in PostgreSQL), so two owners demoting each other concurrently cannot both succeed. Role changes apply on the member's next request, and API tokens never exceed the current membership role. Each change is logged as a structured `audit` event with actor, target, previous role, and new role. `PUT` and `DELETE /api/v1/members/{id}/environments/{environmentId}/role` set and remove a member's role in one environment (ADR-111) under the same owner-and-human guards; owners take none, and the change is an audit event (`member.environment_role_changed`). The server enforces it for human sessions: `JWTAuth` is followed by a middleware that loads the member's environment roles for non-owners (one query per request; a failed lookup answers 500, never a request with fewer checks), and the services ask one function, `Principal.AllowsIn(permission, environmentID)`, for host create, update, move (both environments), label, delete, check and batch create, for runs and target rules (every host's environment must pass, the refusal names the missing ones), and for saving schedules and Configuration assignments (every environment the rule matches at that moment; hosts that join later are not re-checked, ADR-111 §6). Stored work (schedules, enforcement, catalogs, rollouts, workflow runs) rebuilds its saver from storage at every action, with their environment roles as they are then, and stops, naming the lost environment, when the roles no longer cover its hosts or the member is gone (103.4c). API tokens can carry an environment allow-list instead (ADR-111 §5): `POST /api/v1/tokens` takes `environments` (names resolved to IDs in the creating transaction, a role never above the token's, no repeats); `ResolveAPIToken` caps each listed role by the creator's current role there and returns `Principal.TokenEnvironments`; a scoped token whose environments were all deleted keeps `environment_scoped` and sees none. The services answer for a scoped token through `AllowsIn`, hosts are filtered or answer not found, and the middleware `ScopedTokenRoutes` closes every route outside a short allow-list (me, environments, host list and read, run submit and preview, run list, run read, run output, making and saving an import, and reading imports) with 403 and a `scoped_token_route` denial, so a route that does not filter by environment cannot leak one. A token made with `only: "import"` (ADR-128 §7) may call the five import routes and nothing else, by the same middleware (`limited_token_route`), whatever its role; a word that the server does not know closes every route. An import refuses a scoped token everything that belongs to no environment before it looks it up, names nothing outside its environments in a list or a mistake, and shows it only imports that hold nothing outside of them. A rule from a scoped token is resolved over its listed environments only (preview, targets hash and run alike), so a hidden host appears in no list, count, hash or error and a name pointing at one is an unknown include; a replay of an idempotency key goes through the same visibility and redaction as reading the run (120.2). A member with environment roles is still refused naming the environment it lacks. A scoped token reads a run only when every target Host is in a listed environment now (`operationEnvironments`): a run with a Host in an unlisted environment, a deleted Host or no targets is left out of the list and answers not found by ID or output, and a list page is filled from later pages so it is never short while a cursor remains; arguments and output need `runs:execute` in every one of those environments (103.5b). A member's role in one environment also covers the work there (ADR-131 §2). Planning, applying, rolling out, pausing, promoting and rolling back need it in the environment that every host concerned is in at the time of the request: a plan checks the matched hosts before anything is stored or sent, an apply and a rollout check the plan's hosts before its results are read, and nothing is skipped. The arguments, output and export of a run, and the changes and hash of a plan, follow the same rule, so a host that moves takes them with it and a host that is gone leaves them to the workspace role. Output can hold secrets: whoever may run commands in an environment also reads what the commands of others printed there. Making and publishing configurations needs the role in one environment at least; it changes no server, because an assignment names its version, but a bad version can be published for a configuration that another environment uses too, and whoever moves that assignment sees who published it. The same role reads configurations, run templates and workflows in full. A config apply that waits for approval is not released when whoever asked for it no longer may run on its hosts. Deleting configurations, writing templates, workflows, groups and relationships, secrets, approvals and members keep the workspace role or an owner, and a token limited to environments gets none of this.

Residual risks: role changes and authorization denials (`authz.denied`, deduplicated) are in the audit trail, as are failed logins of existing accounts and rejected tokens tied to a workspace, but failed logins for unknown accounts, unattributable 401s (both only logged or counted) and service-level refusals are not; there is no step-up authentication or confirmation for promoting an owner; and an owner can demote themselves while another owner exists.

## SSH target policy

Implemented in `pkg/netpolicy` and applied by `pkg/sshclient` to every outbound SSH connection (Host reconciliation, on-demand checks, key scans, fact collection and runs). A caller cannot opt out: when no dialer is supplied the client uses `netpolicy.Default()`.

Rules, in order: unspecified, multicast, broadcast, "this network", zoned, and cloud-metadata addresses (169.254.169.254, 169.254.170.2, 100.100.100.200, fd00:ec2::254) are always denied, even inside an allowed range. Addresses in `MACHINARCHY_SSH_DENIED_CIDRS` are denied. Addresses in `MACHINARCHY_SSH_ALLOWED_CIDRS` are allowed; a loopback, link-local or private address is opened only by an entry that lies wholly inside such a range (`10.0.0.0/8` does, `0.0.0.0/0` does not). Otherwise loopback is denied unless `MACHINARCHY_SSH_ALLOW_LOOPBACK=true`; link-local is denied; private ranges (RFC 1918, CGNAT, fc00::/7) are denied unless `MACHINARCHY_SSH_ALLOW_PRIVATE=true`. A list that is not empty limits public addresses to its entries. An empty list allows every public address in development; production refuses to start without the variable, refuses to publish or roll back to an empty `ssh.allowedCIDRs`, and reaches no public address under a stored empty one (ADR-099). `0.0.0.0/0,::/0` means every public address. IPv4-mapped IPv6 addresses are unmapped before checking. A hostname is permitted only if all of its addresses are permitted, and the connection is made to the validated IP rather than the hostname.

Residual risks: the policy is not a substitute for network egress controls; permitted private ranges stay reachable by users who can register hosts; registration, batch import and update refuse a denied IP literal or numeric port (400, naming the rule that refused and its setting, never a setting's value or an allowed or blocked range), but a hostname is not resolved at save time, so one that points to a denied address is stored and reports `TargetNotAllowed` when dialed, as does a stored endpoint that a later policy change denies; the Host condition names the rule too, so whoever registers a hostname can learn from it that the name resolves to, for example, a private or loopback address as seen by the server (not the address itself); and the host fingerprint check still decides whether a reachable server is trusted.

## Audit trail

`audit_events` records who changed what. Writes happen inside the stores, in the same database transaction as the mutation: account creation (self-registration or bootstrap), member role changes (only when the role actually changes), host create, update, and delete, host label patches, and API token create and revoke. Operations that fail or change nothing leave no event. The actor is taken from the request context, which the API attaches after authentication (user, username, API token ID, request ID, entry point `api`); self-registration is attributed to the new account (`signup`), and bootstrap changes to `bootstrap`. A mutation without an actor is attributed to the system (zero user ID).

Runtime-configuration and Secret Store changes are on the same chain, in the default workspace because they are installation-wide (ADR-083): `runtime_config.seeded` (the first revision, entry point `bootstrap`), `runtime_config.published` (with `restored_from` on a rollback), `secret.created` (with the purpose), `secret.rotated`, `secret.version_retired`, `secret.retired`, `secret.dek_rewrapped` and `secret.key_generated` (an SSH key the server generated, ADR-108: the version and the public key's fingerprint, never the key). Details hold revisions, versions, checksums, purposes and key IDs only: never secret values, ciphertext, wrapped keys, configuration documents, secret names or change notes. A change whose event cannot be written is rolled back. A configuration secret sent to a Host is recorded in its workspace as `secret.resolved` (version, Host and Operation IDs) before it is sent; nothing is sent when that event cannot be written. Other reads and resolutions of secrets, refused changes and the rewrap of Operation data are not recorded. Like every event, these can be removed by an owner's prune.

Details are a small, typed set of non-secret strings (names, addresses, ports, roles, label keys) that are sanitized when written: bounded count and length, lower-case keys, control characters removed. Passwords, private keys, passphrases, token secrets and token hashes, and host key fingerprints are never recorded; tests assert this against real data.

Integrity: each event stores the previous event's hash and its own SHA-256 over every field (length-prefixed) plus the exact timestamp text, per workspace. Appends are serialized per workspace (a single connection in SQLite, a transaction-scoped advisory lock in PostgreSQL) so the chain cannot fork. Database triggers abort UPDATE and DELETE, so application bugs or injected SQL cannot rewrite history. `GET /api/v1/audit/verify` recomputes the chain and reports the first broken event; `GET /api/v1/audit/events` lists events newest first with `action`, `before_id`, and `limit` (maximum 500). Both require a human owner session and refuse API tokens. `POST /api/v1/audit/prune` (owner session too) removes events below a cutoff only when the newest is at least 30 days old and the caller's archive hash and count match what the server recomputes from the range and its chain; it first writes an append-only `audit_checkpoints` row holding the newest removed hash (the delete trigger permits removal only at or below a checkpoint of the same workspace), and `verify` then starts from that hash. The events are deleted after that in parts; the Control Manager deletes what a stop leaves, and only below a checkpoint. The prune is itself an `audit.pruned` event.

Residual risks: a database administrator can disable the triggers and rewrite the chain consistently, and removing the newest events leaves a valid shorter chain, so record the `headHash` from verification in a system the database operator cannot write to, or turn on the external anchor (`MACHINARCHY_AUDIT_ANCHOR_SINK`, ADR-063), which writes it for you to storage the database operator does not control (the file sink is only as strong as the mount or shipper you put behind it; a compromised controller can still write false anchors); failed logins are recorded only for the first failure of an existing account per throttle window, and rejected tokens only when tied to a workspace, at most one per API token (or per user, for sessions) and reason per 15 minutes, so the trail is evidence that attempts happened, not a count of them; failed logins for unknown accounts and unattributable 401s are only logged and, for tokens, counted; requests with no token, service-level refusals, successful logins, reads, bulk-import summaries, and system-driven progress are not recorded: a reconcile's host status, an Operation starting, target transitions, detached launches and capability dispatch (their state is in the rows themselves; every append takes the workspace chain lock, so auditing them made the chain a bottleneck under load). Every intent is recorded, as are an Operation's creation, cancel request and outcome, a host presenting a changed key, and TOFU pins; the table has no retention or archival policy; and the trail is only as complete as the list of audited mutations, so every new mutating store method must write an event.

## One control manager per SQLite file

SQLite has no leases, so a control manager (standalone or in the monolith) takes an exclusive advisory lock on `<database>.manager.lock` and fails at startup if another process holds it (ADR-047).

Residual risks: the lock is advisory and covers one machine and builds that include it; it does not make a network filesystem safe, hard links to the database are not detected, and deleting the lock file while a manager runs lets a second one start. A separate API process on the same file is not restricted.

## Command execution

Runs execute a command on a pinned set of SSH hosts in the background of the Control Manager (or the monolith); the standalone API only records them. The controls, in the order a request meets them:

1. **Switched off by default, then allowed command by command.** `MACHINARCHY_EXECUTION_ENABLED` must be true and the policy must list argument templates such as `systemctl is-active {unit}` (see [execution policy](settings.md#execution-policy)). A bare program name allows it with no arguments; any arguments need an explicit `PROGRAM *`, and any program an explicit `*`. Placeholders never accept a value that starts with `-`. Enabling without a list stops the server at startup. A refused request gets 403 `execution_not_allowed` before the inventory is read.
2. **Separate permission.** `runs:execute` (owners and operators) is distinct from inventory write and from read access. Readers see run status, counts, exit codes, and errors, never the arguments or output. API tokens work for operators; tokens of reader role cannot start runs.
3. **No shell.** The request carries `argv`. The program must match a plain-name pattern (so it cannot be shell syntax); at most 64 arguments, 4 KiB each and 16 KiB in total, valid UTF-8, no control characters. The list is sent inside a signed request on the session's stdin, never on the SSH command line, and the executor on the host passes it to `execve` (ADR-075), so `$(...)`, backticks, `;`, `|`, `*`, and `~` reach the program as plain text. An allowed program may itself be a shell.
4. **Pinned, reviewable targets.** The rule (selector, include, exclude, or explicit `all`) is resolved once when the run is accepted, limited to 200 hosts, and stored as host IDs. A request may carry the `targetsHash` from a preview; if the rule no longer yields exactly those hosts, the run is refused with 409 and the new hash. At execution time each host is reloaded and refused if its address or port changed since submission, so re-pointing a host cannot redirect an approved command.
5. **Network policy and host keys.** Every connection goes through the SSH target policy and the pinned host key; a host presenting another key never receives credentials or the command.
6. **Bounded work.** At most 20 hosts at once per run (default 5), a per-host timeout of at most 15 minutes (default 60 seconds), at most 4 runs executing per process, the shared SSH capacity limiter (runs wait for a slot within their timeout), and stored output capped per host.
7. **Untrusted output.** Output is combined stdout and stderr, stripped of terminal escape sequences and control characters, made valid UTF-8, and truncated with a marker. Before it is encrypted, the target's own credential is masked (below).
8. **No retries unless asked, and honest outcomes.** A submit may carry an `Idempotency-Key`, so sending it again returns the same Operation instead of running twice (ADR-072); the request it stands for is stored encrypted and compared only for the same user. A workflow start takes a key too; its request holds no arguments and is stored in the clear, as the run itself is. A server without the feature ignores the header, so clients require the echoed `idempotencyKey`. A command is never retried unless the caller marks the run safe to repeat with `retry` (attached runs, at most 5 attempts), because a timeout does not prove it did not run. Host key, authentication and egress refusals are never retried; the Host, Access Profile, execution policy and cancellation are checked again before each attempt; a restarted worker does not resume. Statuses distinguish `succeeded`, `failed` (with the exit code), `timed_out`, `cancelled`, and `interrupted`; the messages say when a command "may still be running" or "may or may not have run". Cancellation stops new hosts and closes running sessions but cannot kill a remote process.
9. **Recovery.** A run heartbeats while executing. A run whose executor stopped (crash, shutdown) is marked `interrupted`, with its unfinished hosts, by the recovery sweep that runs at startup and periodically, including for runs started by another instance. Shutdown interrupts runs in flight and records the outcome before the database closes.
10. **Audit.** `run.created` (program, argument count, a digest prefix of the arguments, host count, targets hash, limits), `run.cancel_requested`, `run.finished` (status and per-status host counts), and `run.interrupted` are written transactionally. The arguments and output are never in the audit trail. They are stored with the run: the arguments encrypted with the installation key, the output as sanitized text.

**Executor (ADR-075 §2, §3).** Command, detached and facts tasks run through a pinned `machinarchy-agent` build in the SSH account's state directory. The build is refused unless it matches the checksum compiled into the controller; the host-side checksum is compared before every start, and a mismatch fails the target. The commands sent are fixed scripts whose only arguments are a validated state root, version, checksums and host ID. Each request is signed with the controller key, names host, Operation, target and attempt, expires, and is refused if replayed. The controller sends its public key in the same session, so the signature guards against mix-ups and replay only: whoever controls the login account, its shell or its `PATH` controls these checks on that host. Replies are not signed; they are as trustworthy as the host and the host-key-checked channel. Processes without the agent gateway also load (or create) the controller signing key from the Secret Store.

Residual risks: arguments may contain secrets and are visible to every operator and owner who can read the run (and to the remote host's process list); output may contain secrets; it is encrypted at rest and kept as long as the run (a year by default, ADR-119) unless `MACHINARCHY_RUN_OUTPUT_RETENTION` clears it earlier, which new databases do after 30 days (ADR-066); the program allow list cannot judge what an allowed program does with its arguments; a run's capacity and availability are those of the Control Managers; cancellation and shutdown cannot stop a command already running remotely; second-person approval is opt-in and off by default (ADR-066), and read-only capability runs are held only when listed by name (ADR-069); finished runs can be exported (audited).

### Output masking

For attached and detached runs and SSH `system.facts`, the controller replaces the target's own SSH password or private key with `*` before output is encrypted, so storage, the output endpoint and export only see masked text (ADR-072). It matches the exact value, its standard and URL-safe base64 with and without padding, and each line of at least 16 characters of a multi-line value (except `BEGIN` and `END` lines). Offsets and sizes do not change. It is always on. If the credential cannot be resolved, nothing read is stored. Where output was cut (the capture cap, or bytes a detached poll skipped) the bytes next to the cut are dropped. A running detached target holds back its last bytes (one less than the longest form), so live output lags; if it ends without a final read (lost, unreachable), they are never stored.

It guards against accidental disclosure only. Limits:

- Anyone who may run commands can defeat it on purpose: reversing, splitting, compressing or re-encoding the value (including line-wrapped base64, as `base64` prints long input, or hex) is not matched.
- A full correct guess that a program echoes comes back masked, which confirms the guess; the stars also show the value's length.
- Not masked: values or base64 forms shorter than 6 bytes, key lines shorter than 16 characters, other secrets and other targets' credentials, argv and capability input, agent results, a partial value at the end of a file the host itself cut, and output stored before the upgrade.
- A weak password that is a common word is masked wherever that word appears.
- If any form is longer than 12 KiB (a credential of about 9 KiB, such as a 16384-bit RSA key), it cannot be matched across polls: no output of that target is stored.

## Package inventory

`system.packages` (ADR-070) is read-only, so the run approval target count does not hold it. The inventory is the host's claim: at most 200 KiB and 5000 packages are accepted, names and versions are bounded, control characters refused, and a rejected report is neither stored nor logged. It is a detailed picture of a host (it shows which versions are installed, so what may be vulnerable) and is read with the permission that reads the host. The same list, cut to the run output bound, is also part of the run's output.

## Privileged tasks

**Trust model (ADR-075 §4).** On a host with the root executor service, **the
controller's signing key is root for every task the host allows**. Whoever holds
that key, or controls the controller, can run those tasks as root on every such
host; with `exec.run` in an allow list that is any command. Protect the key and
the controller accordingly.

- The host's allow list is a local veto the controller cannot override. It is
  empty after installation.
- The service verifies each request with its own root-owned key and host-ID
  files, never with anything the caller sends, and refuses expired, replayed and
  wrongly addressed requests. Whoever controls the agent's user or an SSH login
  in `machinarchy-exec` can submit requests, delay them and read what they carry,
  but cannot forge, replay or redirect them. A host access entry that gets
  another user name does not take the old login out of that group; the result of
  `hosts prepare` names it.
- The controller marks a task privileged by its name only; input cannot raise
  it. A privileged request never runs unprivileged: an older executor refuses it,
  and an older agent is not sent it.
- The agent unit keeps `NoNewPrivileges=true`; no `sudo` or setuid program is
  involved.
- **Logging in over SSH as root is weaker.** The uploaded executor then runs
  ordinary tasks as root with no host-side key or allow list, so the account's
  credential and the controller are trusted completely. Prefer an unprivileged
  login plus the service.
- Replies are the host's claim, as for other tasks. The `RootExecutor` condition
  is derived from them.

**`executor.prepare` uses `sudo` once (ADR-075 §4.4, ADR-133).** It runs a fixed script as
root over SSH with a separate access entry, so that login is root on the hosts it
is prepared for, and an owner who asks and another who approves can add lines to
the host's allow list.

- **What becomes wider.** A line says which file, package, service or account may
  be changed as root, not with what content. Everybody who may apply there can use
  it afterwards, and approval of applies is off by default. The command and the
  approval say so.
- **The veto of the host.** The signing key alone cannot change the list. Whoever
  controls the server can, for as long as an access entry with `sudo` is stored.
  Remove it after preparing (`machinarchy access remove`).
- The run carries the whole lists and is checked again wherever it is read, so
  what is shown, approved and written is the same. The host writes only when the
  SHA-256 of its list is the one that was looked at. A login that lies in the look
  is caught by that.
- The host's own login that joins `machinarchy-exec` is shown and approved, with the
  revision of its access entry; a changed entry refuses the host.
- Known ways to root (the group `sudo`, files below `/etc/systemd` and others) are
  marked. This is a help and not a guarantee.
- Folder lines, `exec.run` and `executor.upgrade` are never added.

- Owner only, and never without a second yes: another owner's approval, or in a
  workspace with one owner that owner's confirmation with a fresh code, for at
  most 10 hosts (ADR-133 §5). The store, the credential authorizer and the
  dispatcher each check it on their own, and the store counts the owners where it
  writes the confirmation. A stolen session of the only owner can leave a run
  waiting, and without a code it changes no host. A code that was phished covers
  one run. No rule that asks for a second person accepts a confirmation.
- The credential authorizer releases an Access Profile that is not the Host's own
  only to the dispatcher, for a running `executor.prepare`, approved or confirmed, that
  names that profile and captured that Host generation.
- Only the list (as base64) and its SHA-256, the host ID, the login user name and
  the controller's public key reach the command line. The build is read from standard
  input into a root-owned file and checksummed there.
- The server keeps the last allow list seen on each host (`managed_host_allow_lists`,
  lines without comments). It is not encrypted and no API returns it; only the
  names of hosts and assignments that are derived from it are answered, to those
  who may import. It decides nothing: whoever changes it in the database can only
  change what is suggested.
- The audit event holds no credential. The host's `sudo` log shows the script,
  which holds no secret.
- The access entry itself is not limited to this task: do not bind hosts to it.

## SSH fact collection

`system.facts` on an SSH host runs through the same executor and provider as on an agent host and works with execution disabled (ADR-057, amendment). It takes no argument or input, so a caller chooses only the hosts, never what runs. **It writes to the host:** a missing executor build is uploaded into the account's state directory, and the executor records a ledger entry and a log line (owner decision, 2026-12-04). Submitting it needs `runs:execute`; with `MACHINARCHY_FACTS_REFRESH_SSH` the Control Manager also submits it for every SSH host. Network policy, host keys and the credential authorizer apply as above. The reply is the host's claim: it is bounded, strictly decoded and validated, and rejected replies are neither stored nor logged. It also reads `/etc/machinarchy/facts.d/*.facts` as data (ADR-070), only from a root-owned directory and regular files not writable by group or others. Custom facts are visible to everyone who can read the host and must not hold secrets. Residual risk: a host can misreport its facts and so join or leave a `facts.` selection.

## Dependency vulnerabilities

`make vuln` (and CI) runs `scripts/security/govulncheck.sh`. It fails when
the code calls a vulnerable function, unless
`scripts/security/govulncheck-allowlist.txt` has an unexpired entry for that
advisory and no fixed version exists. To accept an advisory:

1. Confirm it is not exploitable in this deployment and record why.
2. Add `<ID> <expires YYYY-MM-DD> <reason>` with an expiry of at most 90 days.
3. Remove the entry once a fixed version is adopted. The script notes entries
   that no longer match anything.

Accepted today: none. The Echo advisories GO-2026-6875 and GO-2026-6872 were
accepted until Echo v4.16.6 fixed them (ADR-058). Client IPs come from
`echo.ExtractIPDirect`, or, when `MACHINARCHY_TRUSTED_PROXIES` is set, from
`echo.ExtractIPFromXFFHeader` with loopback, link-local and private trust
turned off and only the listed proxies trusted.

## Validation status

What the test suite shows today (2026-11-25):

- **Authorization:** `internal/bootstrap/authz_matrix_test.go` drives the fully wired API server and checks every documented route against every kind of principal (no credential, owner, operator, reader, and API tokens of each role). A route missing from the matrix fails the test.
- **Both database engines:** the store contract tests run on SQLite and PostgreSQL. With `MACHINARCHY_REQUIRE_POSTGRES_TESTS=1` a missing PostgreSQL fails the run instead of skipping it.
- **SSH policy:** the egress policy (loopback, private ranges, allowed ports), host-key trust (`tofu`, `approve`, `pinned`, `ca`) and the execution policy templates have unit and end-to-end tests against real SSH servers.
- **Multiple replicas under failure:** `test/ha` (opt-in, see CONTRIBUTING) runs two API replicas and two Control Managers through a Control Manager crash, a PostgreSQL restart, a broker partition (broker delivery), SIGTERM and SIGKILL during an outbox burst, and a short load profile, and checks that both agent gateways share agent traffic.
- **Dependencies and static analysis:** `make vuln` (govulncheck) finds no vulnerability in called code with an empty allowlist, and `make lint` runs gosec with no issues.

Not shown: load on production-like hardware (the `test/ha` numbers come from a laptop), an external penetration test, and the alerting paths other than readiness failures.
