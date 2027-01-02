# ChangeLogAI

The last 7 days of changes. Older entries are moved to `docs/ai/changelogs/YYYY-MM.md`, which is local and not committed; Git history also holds them.

## 2027-01-02 — Seven branches combined and tested together

- Agents join with a join token (158.5a, migration 69), a reader asks for a run (125.7, migration 70), the warning before typed text is lost and the line without a connection (137.3 in part, 137.4), and the decisions ADR-127, 138 and 140 to 143. The entries below describe each.
- Resolved by hand: the upgrade notes, the ADR index, `newestMigration` (70) and the three lines under **What's new**. ADR-066, 111, 112 and 131 now say that ADR-139 is built.
- Still open: the guard for unsaved text in the Run window (137.3).

Checks on the combined code: all Go packages with the race detector on SQLite; `internal/store`, `internal/bootstrap`, `internal/service`, `internal/jobs` and `internal/agentgateway` on PostgreSQL 16; the short HA test with agent 0.16.0; type check, build and 699 web tests (three failed in a first run on a busy machine and passed in the second); lint, `make fmt-check`, `make api-docs`, `make api-compat` against 0.67.0. Not run: the long HA scenarios, `make security`, the end-to-end test, a real agent that joins with a token.

## 2027-01-02 — Only a tag keeps a joined server out of a rule by name

- **Fixed (docs):** the advice of the entry below, to name an environment or a tag beside a name, was too weak. A token for web servers in `prod` still reaches `environment=prod,name=db-*`, and the CLI adds only the environment by itself. The docs now say to select by a tag.
- They also name two limits: an import file that lists the name of a joined server gives it the tags of the file, and limiting selection by name is planned (phase 168), not built.
- Affected: `docs/user/join.md`, `docs/operator/threat-model.md`, ADR-129 §3 and its open question.

Checks: read in the code (`internal/cli/target/target.go`, `internal/service/managed_import_hosts.go`), not tried. Docs tests pass. Not run: everything else, no code changed.

## 2027-01-02 — Fixes after the security review of 158.5a

- **Fixed:** `--forget-after` removed an agent that was alive, and its key never got in again: one that came in between the passes but was away at each, and one that came back while a pass was busy. Silence now starts when the agent was last seen, and its last sight and lease are read again, locked, in the transaction that removes the host.
- **Fixed:** hosts whose check says nothing (`AgentNotEnrolled`) no longer count when the job asks whether most watched hosts are silent. Three of them beside three silent SSH hosts let it remove these during a network fault.
- **Fixed:** on PostgreSQL an agent whose request arrived twice at once on the last free place of a token got a final refusal, although it had a host. The registration now runs once more in a new transaction before it refuses, and the refusal is not counted.
- **Fixed (docs):** the threat model and ADR-129 said that only tags decide what a joined server receives. Rules that select by name or by `facts.` reach it too, over SSH and with an agent, and a machine chooses both. Such a rule should also name an environment or a tag. Whether to restrict this is an open question for the owner. The known limit of a change in the same instant now names the access entry.
- Affected: `internal/jobs/joinforget`, `internal/store/agents/join_tokens.go`, `internal/service/join_agent.go`, `internal/domain/resource/join.go`, `docs/operator/threat-model.md`, `docs/operator/agents.md`, `docs/user/join.md`, ADR-129.

Checks: each new test failed first, on SQLite and PostgreSQL 16 (the repeated request only on PostgreSQL). Lint and `make fmt` pass. With the race detector the tests of the touched packages pass on SQLite, and the forget and agent join tests on PostgreSQL; there all tests of store, bootstrap, service and jobs pass without it. Not run: the whole suite, a real agent process, e2e, HA.

## 2027-01-02 — Three corrections in the docs of 125.7

- Revoking an API token does not end its waiting runs: an owner can still start them, so reject them after a token leaked. The next approval of a rollout or workflow run that has begun is accepted after its author was removed, and it then pauses. Migration 69 can come after 70.
- Affected: `docs/operator/execution.md`, the entry of 125.7 below, the status line of ADR-139.

Checks: the tests of `docs`. That a missing version below the newest is applied was tried on PostgreSQL 16 with a temporary test, with 68 in the place of 69.

## 2027-01-02 — The approval says how often a command can run (125.7)

- Under the command of a run with retries, the web UI now says that a host that fails is tried again and how many times the command can run on each host. Only the CLI said it before.
- Affected: `web/src/run/Approval.tsx`, `web/src/api.ts`.

Checks: all web tests, type check and build pass; two tests are new. Seen on a real server: Approvals in the dark theme at 1280 px, the page of the run in the light theme at 390 px.

## 2027-01-02 — A waiting config plan needs the author's missing role named too (125.7)

- With `config.observe` in the approval program list, an owner could approve a waiting plan without naming where its author had lost the role. The exception of ADR-139 §6 now covers `config.apply` alone, which has a stricter check of its own.
- Affected: `internal/service/run_requests.go`.

Checks: `TestALostRoleHoldsAWaitingPlan` failed before the change and passes now, on SQLite and PostgreSQL. With the race detector on SQLite: `internal/service`, `internal/bootstrap` with the authorization matrix, `internal/domain`, `internal`, `docs`. Lint: 0 issues. Not run: the other Go packages, the rest of the suites on PostgreSQL.

## 2027-01-01 — Agents join with a join token (server half, roadmap 158.5a)

- **Added:** a join token may name an access entry for agents. An agent that registers with it becomes a host with the environment, tags and entry of the token; host, agent, binding and audit events come in one transaction, and the limit holds for agents that join at once. Agents of today need no change.
- Every refusal (full, over, revoked, maker no longer an owner, environment protected since, a token for SSH) is the answer for a wrong token. The same key with the same token gets its own host again. A token moves no host that came in another way.
- **Migration 69:** a token keeps whether it is for SSH or for agents (`connectorKind` in the API), so a later edit of its access entry does not turn it over. Tokens made before are for SSH.
- `--forget-after` also counts agents without a live lease, and asks for a witness that is reached the same way: another agent for an agent, an SSH host for an SSH host.
- `hosts join-tokens create` with an entry for agents prints only the token. **Not built yet:** the start script for agents and the installer that takes a join token (158.5b, 158.5).
- Affected: `internal/service/join_agent.go`, `internal/store/agents`, `internal/agentgateway`, `internal/jobs/joinforget`, `internal/cli/commands/hosts/jointokens.go`, docs and API docs.

Checks: each new test failed first. The full suite with the race detector passes on SQLite; its one failure, the size of `agents.go`, is fixed by moving the enrolment code to its own file, after which the tests of `internal`, `internal/store`, `internal/agentgateway` and the join tests were run again. The store tests and, with the race detector, the join tests pass on PostgreSQL 16. Lint, `make api-docs` and `make api-compat` (against 0.67.0) pass. Not run: a real agent process, e2e with agent and root executor, HA. The security review in a fresh session is open.

## 2027-01-01 — The docs name the release of each change

- **Fixed (docs):** 41 rows of the upgrade notes still said "next after" an older release, back to 0.48.0. Each now names the release that brought the change, found from Git tags; one note was written later than its change (migration 56, released in 0.56.0). Two rows moved, because the list goes from new to old. No other text in them changed.
- "What comes next" says that the pages for rights and files are in 0.66.0 and the agent with one paste in 0.67.0. The design notes name 125.7 for what a reader will see, because ADR-139 is accepted.
- Affected: `docs/operator/upgrade-notes.md`, `docs/product/next.md`, `docs/design/README.md`.

Checks: docs tests and `make fmt-check` pass; a comparison shows that the rows differ only in the release and the order. Not run: everything else, no code changed.

## 2027-01-01 — Docs for asking without the right to run (125.7)

- How it works, who sees what and the new checks at an approval: `docs/operator/execution.md`, the setting in `settings.md` and `.env.example`, what it opens up in `threat-model.md`, three upgrade notes. The user guide, the CLI pages, the CLI specification and the design parity page follow. ADR-139 is marked as implemented.

Checks: the tests of `docs` (links, ADR index) pass.

## 2027-01-01 — The web UI asks for a run, and an owner reads why (125.7)

- Run window: where somebody may only look, the button reads **Ask for approval** and the foot says that they see whether it worked, not what it printed. Templates are not offered to who can only ask. Without the setting nothing changes.
- The page of a run: the author sees the command, can cancel it and can **Ask again where it failed**.
- Approvals and the page of a run: that the author may only look, and where, is the first line. **Approve run** sends these environments; after a 409 the new reason is shown. Requests of one person stand together, decided one by one.
- Members says what a reader can do here. New lines under **What's new**.

Checks: all 676 web tests, type check and build pass; 13 of the tests are new. Tried on a real server with SQLite in a browser, as reader and as owner: asking, approving, a role given and taken while the page was open, both refusals without the right list, removing the author, asking again. Run window, run page and Approvals in both themes at 1280 and 390 px; Members only light at 1280 px. The hosts there did not answer over SSH, so a run that succeeds was not seen.

## 2027-01-01 — The CLI asks for a run and shows whose role is missing (125.7)

- `run --ask-approval` asks where one may only look. `run ID --retry-failed` takes `--ask-approval` and `--reason`.
- `run ID` and `--approve` say first that whoever asked may not run commands, and in which environments, also with `-q`. The approval sends back what was shown; if that changed, nothing starts. A command with unseen characters is pointed out.
- `server init` and `server settings` know `MACHINARCHY_RUN_REQUESTS_ENABLED`; the advanced questions ask for it.

Checks: see the entry "Somebody who may only look can ask for a run" of this day. The CLI was not tried by hand against a server.

## 2027-01-01 — Removing a member cancels what of theirs waits (125.7, ADR-139 §6)

- A waiting run survived the removal of its author, and an owner could still start it. Removing a member now cancels their runs, rollouts and workflow runs that wait for a decision and of which nothing has run, in the same transaction, each with an audit event and the reason `member_removed`. This holds with the setting off too. What has begun goes on by its own rules.
- Affected: `internal/store/accounts`, `internal/store/resources`.

Checks: see the entry "Somebody who may only look can ask for a run" of this day. `TestRemovingAMemberEndsWhatWaits` and `TestRolloutsAndWorkflowRunsOfARemovedMember` are new.

## 2027-01-01 — An open stream of runs or hosts follows a change of rights (125.7)

- A stream kept the rights its caller had when it was opened, for up to 20 seconds. Each step now resolves the session or API token again with its role in every environment. Lost rights end the output at the next step, and an ended session or a revoked token ends the stream.
- Affected: `internal/transport/http/middleware/auth.go`, `internal/transport/http/v1/managedresource/events.go`.

Checks: see the entry "Somebody who may only look can ask for a run" of this day. `TestAnOpenStreamLosesItsRights` is new.

## 2027-01-01 — Somebody who may only look can ask for a run (125.7, ADR-139)

- New permission `runs:request` and setting `MACHINARCHY_RUN_REQUESTS_ENABLED`, off by default. With it, a signed-in person without the right to run on a host can send a command with `askApproval`, and the whole run waits for an owner. Not with an API token, a template, a capability, an apply, a schedule or a workflow. Without `askApproval` the 403 names the way to ask.
- At most 1,000 bytes and no unseen characters; 5 wait at once and 20 in 24 hours, then 409 `run_request_limit`. The author sees their command and whether it worked, never the output, and can cancel.
- With and without the setting: whether the author of a waiting run may run is worked out again on each read (reason `role` with the environments) and at the approval. An approval names these environments in `roleMissingIn`, else 409 `author_role_missing`. An author who is no longer a member ends the run. A revoked token does not: the reason `role` names every environment of the run, and an owner can still start it. A task for owners only needs an author who still is one.
- Migration 70 adds `operations.requested`. Number 69 is taken by 158.5a and can come later: each version that is not recorded is applied, also below the newest. The upgrade test now starts from 0.67.0. Approve and reject moved to `approval.go`, the approval part of a run to `operation_approval.go`.
- Known limits: no message to the owner (phase 109), no templates. The security review in a fresh session is open.

Checks: `make fmt`, lint (0 issues), all Go packages with the race detector on SQLite, among them the authorization matrix with the setting on and off; `internal/store` on PostgreSQL 16, and the tests of requests, approvals, removal and rights of `internal/service` and `internal/bootstrap` there; `make api-docs`, and `make api-compat` against 0.67.0. `make test-postgres` itself stopped at Go's limit of 10 minutes on a busy machine; its tests passed in parts with a longer limit. Not run: the end-to-end, HA and load tests against real hosts, the rest of those two packages on PostgreSQL.

## 2027-01-01 — A form asks before something typed is lost (137.3)

- The forms for a host (the window and the page, over SSH and with an agent), a configuration, an assignment and a pause ask **Leave without saving?** at Esc, Close, Cancel, a click beside the form, a link and Back. A reload or a closed tab is asked about by the browser. An unchanged form, one that was put back as it was, and one that was saved do not ask.
- `useUnsaved` (`web/src/components/Unsaved.tsx`) does it for any form. The router can block only routes declared as data, so it stands in the way of the router's `push`, `replace` and `go`, and hears Back before the router. That listener is set when the file is loaded: a real browser calls the listeners of the window in the order they came, `capture` or not, which jsdom does not show.
- What is typed is written nowhere. In "New key" the button **Back** keeps the user and the name of the key while the form is open.
- Known limits: the Run window does not ask yet; a session that ends by itself leads to the sign-in page without a question.
- Affected: `web/src/components/Unsaved.tsx`, `web/src/pages/ConfigForm.tsx`, `AssignmentForm.tsx`, `AddHost.tsx`, `AddHostSteps.tsx`, `KeyPicker.tsx`, `web/src/news.ts`, `docs/user/web-ui.md`.

Checks: twelve failing tests first (`unsaved.test.tsx`); then all 684 web tests, type check, build of the UI and the demo, docs tests and lint. A run of the web tests beside lint and two builds had six timeouts of one second; alone everything passed. In a browser with a local server on SQLite: a new configuration in dark and a host with an agent in light, both at 1280 and 390 px, with Esc, Back or a link, and the server stopped and started with a name typed, which stayed. Not seen in a browser: the forms for an assignment and a pause, the question of the browser at a reload. Not run: the end-to-end tests, Firefox, Safari, a real phone.

## 2027-01-01 — Without a connection every page says so (137.4)

- A line under the top bar says that there is no connection, or that the server cannot read its data, and from when the page is. Until now only a run said it, and every other page looked live; without a network the foot of the menu even went on saying "Server ok".
- The line goes away by itself, but only after everything shown was read again, so old data never stands there without it.
- The foot of the menu, **Settings › Server** and the line share one check (`useServerStatus`): every 30 seconds, every 5 while the server is gone, and at once when the event stream breaks or the browser goes offline. No answer in 10 seconds counts as none. A server that is not ready but still gives its data, for example when only its agent gateway is down, shows no line.
- When only the event stream fails, for example behind a proxy, the hosts are read with every check instead.
- Reads no longer wait for what the browser thinks of the network (`networkMode: "always"`). `useRunEvents` is unchanged.
- Affected: `web/src/live.ts`, `web/src/components/ServerStatus.tsx`, `Frame.tsx`, `web/src/pages/Settings.tsx`, `web/src/api.ts`, `start.tsx`, `styles.css`, `news.ts`, `docs/user/web-ui.md`.

Checks: seven failing tests first (`connection.test.tsx`); then all 670 web tests, type check, build, docs tests and lint. In a browser with a local server on SQLite that was stopped and started again: the line came, and went without a reload, in both themes at 1280 and 390 px. Not run: the end-to-end tests, a real phone, a real proxy, a network that swallows everything (by test only).

## 2027-01-01 — ADR-127 and ADR-138 are accepted (134.6 in part, 107.6)

- The owner accepted both as proposed: one switch that stops new runs, and `machinarchy doctor`. For `doctor`, only owners may ask, and "execution off" is a warning. Nothing of either is built; that is 134.9 and 107.7.
- The CLI specification has decision D19, which reverses decision 11 for `doctor`. The product vision calls the connection test of a new host `hosts check`, its real name.
- Affected: `docs/adr/`, `docs/reference/cli-spec/01-summary.md`, `docs/product/`, `docs/design/README.md`, `docs/developer/design-parity.md`.

Checks: docs tests and the tests of the documented commands pass. Not run: everything else; only documents changed.

## 2027-01-01 — ADR-140 accepted: one webhook tells the team

- The owner accepted the ADR as proposed the same day: turning it on needs a fresh code, the channel sees names and counts, rollouts and workflow runs are included, and a broken schedule is told once and again after 24 hours. Nothing is built yet.
- Affected: `docs/adr/ADR-140-one-webhook-tells-the-team.md`, the index, and the "Amended by" lines of ADR-066, ADR-073 and ADR-123.

Checks: the docs tests pass. No code changed, so nothing else was run.

## 2027-01-01 — ADR-140 proposed: one webhook tells the team

- A draft for the owner to decide; nothing is built. A run that waits for approval expires when nobody looks, and nobody hears of a schedule that stopped. One address for the workspace gets a short message, with no arguments, output or typed reason.
- It differs from the first idea in one place: chat tools get `text` alone, because Google Chat is reported to refuse fields it does not know.
- Affected: `docs/adr/ADR-140-one-webhook-tells-the-team.md`, the index, and the "Amended by" lines of ADR-066, ADR-073 and ADR-123.

Checks: the docs tests pass. No code changed, so nothing else was run. The chat tools were read in their documentation, not tried.

## 2027-01-01 — Accepted: try one host first, and stop after N failed hosts

- The owner accepted ADR-141 as proposed and answered its five questions: an exact limit, one approval for both parts, the run ends when the first host fails, random hosts are the whole run, and schedules take no limit in the first version. Nothing is built yet.
- Affected: `docs/adr/`.

Checks: the docs tests pass. No product code changed, so no other tests were run.

## 2027-01-01 — A decision proposed: try one host first, and stop after N failed hosts

- ADR-141 is a proposal for the owner; nothing is built. A plain run gets two optional settings: a first host, after which it waits up to 24 hours for a person, and a limit on failed hosts that holds exactly.
- It stays one run with one approval, so a first host is no way round "more than N hosts". Hosts that were never reached are called "not started", and a retry takes them.
- ADR-066 names the amendment as proposed.
- Affected: `docs/adr/`.

Checks: the docs tests pass. No product code changed, so no other tests were run.

## 2027-01-01 — ADR-142 and ADR-143 accepted

- The owner accepted both and answered the nine open questions, each as recommended. A release key has to sign each agent release too; `sudo` stays without effect in programs that run over the agent.
- ADR-142 is built first. Nothing is built yet, and the agent repository did not change.
- Affected: both ADRs, the "Amended by" lines in ADR-075, ADR-081 and ADR-135, and the ADR index.

Checks: docs tests (links, ADR index). No code, so no other tests were run.

## 2027-01-01 — ADR-143 proposed: programs over the agent, as a user that the host names

- New, for the owner to decide; nothing is built. A host with the agent would run programs and templates as one normal user. Root on the host names it in the allow list; the message has no user.
- It says which users are refused, what a program inherits, and how a service of its own is protected, directive by directive. It also says what a stolen signing key could do then, alone and together with ADR-142.
- Four questions are open. ADR-075 and ADR-081 name it as a proposed amendment.
- Affected: `docs/adr/`. The agent repository would need the first part; nothing changed there.

Checks: docs tests (links, ADR index). Nothing of the design was tried: no systemd, no real host.

## 2027-01-01 — ADR-142 proposed: agents are updated from Machinarchy

- New, for the owner to decide; nothing is built. An owner updates the agents of a few hosts first and then the rest, only where the host allows it, and only the difference is sent.
- It asks for a second signature, made with a key that no server has: if the program came from the server with only the signing key behind it, a thief of that key would be root. It shows with times how a host is back on its old version within five minutes, and who puts the root service back.
- Five questions are open. ADR-075 and ADR-135 name it as a proposed amendment.
- Affected: `docs/adr/`. The agent repository would need the first part; nothing changed there.

Checks: docs tests (links, ADR index). The sizes from 0.13.4 and 0.12.0 to 0.13.5 were made again from the tags with `zstd`. Nothing of the design was tried: no systemd, no real host.

## 2027-01-01 — Three tests that failed only in CI

- The two tests of a slow download read through a 4 KiB receive buffer. Linux then sends a few bytes at a time, so the client was slow even while it read, and the server ended it rightly. The buffer is 64 KiB now.
- `FuzzReadDocument` still asked for an address that can be connected to. Reading the config checks only the form on purpose, and `http://0` is refused when it is used. The target checks the same, and has this address as a seed.
- The test of the install command looks for the mode `drwx------` of the private folder everywhere but on Windows, whose shells show no such mode.
- Only tests changed. Affected: `internal/transport/http/agent_install_test.go`, `internal/cli/profile/fuzz_test.go`, `internal/cli/commands/hosts/installline_test.go`.

Checks: both download tests failed in a Linux container as in CI; the install tests of the package pass there now, three times with the race detector. The tests of the two CLI packages, 20 seconds of the fuzz target, lint of the three packages and `go vet` for Windows pass. With the real limits, 5.3 MB arrived whole over lines of 1 Mbit/s, 400 and 256 kbit/s. Not run: the tests on Windows, the whole suite.

## 2027-01-01 — A cancelled host is not marked as failed in the Run window

- The red stripe of the page of a host also reached the cards of the Run window, because both use the class `bad`. It belongs to the host page alone now: in the Run window a cancelled host has the grey stripe, one with an unknown result the yellow, a failed one the red.
- Affected: `web/src/styles.css`.

Checks: all 663 web tests, type check and build pass. The four cards on a small page with the built styles, in a browser, dark, before and after. No test reads the styles. Not seen: a real cancelled run, the light theme.

## 2027-01-01 — The README installs the CLI from a private folder

- The steps for macOS and Linux are now the block of "Install and start" with the check of the attestation in it: they download to a private folder, stop at the first line that fails, and run as they are on both systems, amd64 and arm64.
- `TestShellInstallSteps` runs this block too, with a stand-in for `gh`: right, a wrong checksum, no attestation.
- Affected: `README.md`, `internal/cli/commands/install_unix_test.go`.

Checks: the test failed on the steps of before and passes now; docs tests and lint of the package pass. Not run: a real download with the real `gh`.

## 2026-12-31 — Quick clicks on "Cancel the run" cancel it

- Every click that the Run window did not take started its half second again, so somebody who clicked **Cancel the run** every 300 ms never got through. That button no longer starts the time again: it works half a second after it came, however fast somebody clicks (found by the second review of 125.6b).
- It sends one request. Before, it worked again until the server had said that the run is stopping, and each click sent another.
- "Cancelling" counts as something new in the window. On a phone **Open the run page** moves to the spot of **Cancel the run** then, and the next click would have left the window.
- Affected: `web/src/components/Dialog.tsx`, `web/src/run/RunDrawer.tsx`, `web/src/run/RunProgress.tsx`.

Checks: a failing test first; then all web tests, type check, build and docs tests. In a browser with three throwaway SSH containers, dark, at 1280 and 390 px: 14 clicks 300 ms apart on **Cancel the run** (by script) sent one request after 0.6 seconds and stayed in the window; a double click with the mouse on **Retry** started nothing, and one on **Run** started one run, left nothing and cancelled nothing. Not run: lint (no Go changed), the end-to-end tests, a real phone, light.

## 2026-12-31 — Four branches combined and tested together

- Phases 125 (the Run window to its end, ADR-139), 137 (sorted tables, the keys, two small faults), 162 (a machine joins with one paste) and 166 (a confirmed authority counts alone) are on one branch, on top of 0.66.0. Conflicts were only in the changelog, the ADR index, the upgrade notes, `design-parity.md` and `web/src/news.ts`.
- Five upgrade notes of phase 162 now say "next after 0.66.0", because 0.66.0 came out without them. What's new keeps three lines: the Run window, sorting, the keys.

Checks, on the combined branch: all 662 web tests, type check, build, lint, `go vet` (the CLI also for Windows), `make fmt-check`; `make api-docs` changed nothing before the last merge, which touches no API; the full Go suite with race (`TestManagedFilesWithManyAssignments` passed its limit of 5 s while everything ran at once; the package passed alone, and the test takes as long as on `main`); `test/e2e` with race and agent 0.16.0 (7 passed; 4 skipped: RabbitMQ, the Caddy container, the root executor, system facts over SSH). Not run on the combined branch: PostgreSQL, RabbitMQ, HA, a browser, the tests on Windows, a real server.

## 2026-12-31 — A confirmed fingerprint counts for every later command

- After a sign-in with `--ca-fingerprint`, or `yes` at the first one, only the saved authority counts for the server's address, in every command (`ca-only` in `config.yaml`; ADR-136 §5). Before, what the computer trusts counted too. `--ca-file` and public certificates work as before. Servers saved earlier change at the next sign-in with the fingerprint.
- New: `login NAME --forget-ca`, for a server that has a public certificate now.
- The CLI says so before it asks for a password when `--ca-file` goes without the saved authority. Messages about such a server no longer advise `--ca-file`, except behind an `https://` proxy.
- The alarm about a changed authority also comes when the certificate has another fault.
- A certificate that changes between the check of the fingerprint and the sign-in stops the sign-in with a message of its own.
- Addresses are compared as the connection reads them. A name, port or IP address that cannot be read so is refused when it is used (exit 2); a config that holds one still loads.
- Credentials are removed when the authority of a server changes, and when a new server is saved under a name that has old ones.
- An older CLI ignores `ca-only`, and drops it when it saves the config.
- Affected: `internal/cli/api`, `internal/cli/profile`, `internal/cli/commands` (`account`, `settings`), `internal/cli/msg`, ADR-136, CLI specification, threat model, upgrade notes, user docs.

Checks: the new tests failed before the change. The full suite with race (two tests of `internal/service` with time limits failed while the computer was busy, and the package passed alone), `test/e2e` with race and agent 0.16.0 (4 tests skipped), docs tests, `make lint`, `go vet` of the CLI for Windows, and the CLI by hand behind a local proxy. Not run: the tests on Windows, PostgreSQL, RabbitMQ, the Caddy container test, a real company proxy.

## 2026-12-31 — ADR-139: the four open details are decided

- The owner accepted them as proposed. An approval is refused once when the author's right went missing after the owner was shown the run. Requests that wait stay when the setting is turned off. Removing a member also cancels their rollouts and workflow runs that wait for a first approval. The limits of a token count, and a run that needs owner rights cannot be approved once its author is no longer an owner.
- Nothing is built. Affected: `docs/adr/ADR-139-a-reader-asks-an-owner-starts.md`, the ADR index.

Checks: docs tests. No code changed.

## 2026-12-31 — ADR-139 changed: no templates at first, and the right is checked again

- The owner decided two points that a review of the accepted text had found. Only a command can be asked for, because a reader cannot see which values a template asks for and a run does not keep them. Whether the author may run on each host is worked out again when an approval is shown and when it is given.
- Four details stand in the ADR as proposals, marked as open: a right lost between showing and approving, the setting turned off while requests wait, rollouts and workflow runs of a removed member, and rights lost through a token or the role owner.
- Nothing is built. Affected: `docs/adr/ADR-139-a-reader-asks-an-owner-starts.md`, the note in ADR-066, the ADR index.

Checks: docs tests. No code changed.

## 2026-12-31 — A lost connection is said while a run goes on

- When the server or the network goes away, the Run window, the page of a run and **Collect details** say "Live updates are paused" after 5 seconds, and take it back when the connection returns. Before, only a refused stream was told, and the window went on saying "Running" (found by the review of 125.3).
- A stream that ends as planned is back after about a second and is not told. The stream of the list of hosts connects again as before.
- Affected: `web/src/live.ts`, `web/src/pages/CollectDetails.tsx`, `docs/user/web-ui.md`, `docs/developer/design-parity.md`.

Checks: a failing test first; then all 636 web tests, type check, build, lint and docs tests, with the two fixes below. Not run: the end-to-end tests, all Go tests (only those of the changed package and of the routes), a real phone, a screen reader.

In a browser with a server built from this branch and three throwaway SSH containers, for this entry and the two below: a double click on **Retry** and on **Run** in light at 1280 px and in dark at 390 px, there on the edge that lies over **Cancel the run**; Enter three times on **Retry**, then once on **Run**; the server stopped while a run went on, seen in light at 1280 px and in dark at 390 px, and started again; the role taken away while a run went on and while one waited, in dark at 390 px and light at 1280 px. Not seen in a browser: the lost connection in **Collect details**, the other pairs of theme and width.

## 2026-12-31 — Output that is withheld is no longer told as "It printed nothing"

- When somebody loses the right to see the output while the Run window or the page of a run is open, it says "You may not see the output". Before, it said that the hosts printed nothing, and the window put them into one card as equal (found by the review of 125.3). No output was shown to anybody who may not see it.
- The stream of a run (`GET /api/v1/managed/operations/{id}/events`) says it in a new event: `access` with `{"output": true}` or `{"output": false}`, before the first `operation`. The web UI could tell it from the missing command today, but no longer when a reader can read the command of what they asked for (ADR-139 §7).
- Clients that do not know the event ignore it.
- Affected: `internal/transport/http/v1/managedresource/events.go`, `docs/api/`, `web/src/live.ts`, `web/src/run/`, `docs/user/web-ui.md`.

Checks: failing tests first, then the Go tests of the package and of the routes, the web tests of runs, type check and docs tests. The browser: see the entry about lost updates.

## 2026-12-31 — A double click in the Run window presses one button

- **Retry on N hosts** and **Run on N hosts** stand on the same spot, so a double click started the new run before anybody could read the form. The same way a second click on **Run** left the window through **Open the run page**, or pressed **Cancel the run** on a phone (found by the review of 125.3).
- When the Run window shows something new, it takes no click for half a second, and longer while somebody goes on clicking anywhere but on **Cancel the run**. After that the mouse, a finger and the keyboard work as before.
- Affected: `web/src/components/Dialog.tsx`, `web/src/run/RunDrawer.tsx`.

Checks: a failing test first, then the web tests of the Run window, type check and docs tests. The browser: see the entry about lost updates.

## 2026-12-31 — Accepted: a reader may ask for a run

- The owner accepted ADR-139 as proposed: any allowed command, off by default, no output for the person who asked, at most 5 requests waiting and 20 in 24 hours. Nothing is built yet.
- Affected: `docs/adr/`.

Checks: the docs tests. Not run: anything else, since no code changed.

## 2026-12-31 — Proposed: a reader may ask for a run

- ADR-139 is a proposal for the owner to accept, change or reject; nothing is built. Somebody who may only look could ask for a run, and an owner decides whether it starts. It is off until it is turned on, for signed-in people and commands only, and shows the person whether it worked, not what it printed.
- It says that a run that waits stays when its author is removed from the members, and proposes to cancel it. That is not changed here.
- Affected: `docs/adr/`.

Checks: the docs tests. Not run: anything else, since no code changed.

## 2026-12-31 — The Run window follows a run to its end

- After the button the same window says what happens now (125.3): who has to say yes and until when; a bar and a line for each host with the output as it comes; and how it ended. Equal answers are one, with the names of the hosts. What failed comes first, in one card for each kind of failure, with the errors before the output. A host whose result is unknown is yellow and not counted as failed.
- A run that is rejected, not answered in time or cancelled while the window is open says so in place of the waiting card. The design does not draw these three; they use the words of the run page, as the owner decided.
- Cancelling a waiting run goes back to the filled-in form. Cancelling a running one keeps the window until it has ended.
- **Retry on N hosts** fills in the form with the hosts that failed or timed out, and sends what the retry on the page of a run sends. Hosts with an unknown result, cancelled hosts and hosts that are no longer managed are left out and named. With another command or another host it is an ordinary new run.
- A screen reader hears the title once for each change of state, and nothing for each line of output.
- The reason stays in the form when nothing ran. The typed name of a protected environment is asked for again each time.
- What's new: the line about the Run window now speaks of this; that a waiting workflow says which steps need care is no longer in it, because three short lines are the most.
- Known limits: no time for each host, because the API has none. The page of a run keeps its own window for the retry.
- Affected: `web/src/run/`, `web/src/styles.css`, `web/src/news.ts`, `docs/user/web-ui.md`, `docs/developer/design-parity.md`, `docs/design/README.md`.

Checks: all 632 web tests (21 new), type check, `make fmt`, the docs tests. In a browser with a server built from this branch and three throwaway SSH containers: done, failed, timed out, nothing started, unknown after a host went away, waiting, approved and rejected by an owner in the CLI, not answered in time, cancelled while waiting and while running, and the retry. Dark at 1280 px: running, cancelled, failed, retry. Light at 1280 px: running, unknown. Light at 390 px: waiting, running, done, timed out, rejected, not answered in time. Dark at 390 px: failed, nothing started, retry. Not seen in a browser, only in tests: cancelled by somebody else while waiting, and the only owner who asks. Not run: the end-to-end tests, `make lint`.

## 2026-12-31 — The keys that work, and a jump over the menu

- `?` opens a window with the keys that work: in the whole web UI, in lists, and in the output of a run (137.2). In a field it is typed as before, and in an open window it opens nothing on top.
- The first stop of Tab is **Skip to the page**. It is seen only while it has the focus, leads over the top bar and the menu, and does not change the address.
- `[` and `?` now also work while a checkbox has the focus, for example after a host was ticked: nothing is typed there. Before, `[` did nothing then.
- Affected: `web/src/components/Frame.tsx`, `web/src/components/Keys.tsx` (new), `web/src/styles.css`, `web/src/news.ts`, `docs/developer/design-parity.md`.

Checks: the new tests failed before the change. All 629 web tests (with longer waits, because the computer was busy), type check, build, docs tests, `make fmt`, lint. In a browser with the made-up servers of the demo: the jump, also from a page that was scrolled down, and the window with the keys in both themes at 1280 and 390 px. Not run: a screen reader, a real server, race and end-to-end tests.

## 2026-12-31 — Hosts and Runs can be sorted by a column

- A click on the head of a column sorts by it, a second click turns it round, a third goes back to the start (137.1). The start is as before: who needs you first on Hosts, the newest first on Runs. Hosts, times and durations begin with the largest or newest; what has no value is last both ways, and equal rows keep the order of the start.
- On a phone, where the heads are not all shown, one **Sort** field above the list has every order (chosen by the owner).
- The order is in the address (`?sort=host`, `?sort=-took`), so a copied link opens the same list. It stays when the filters are cleared. The selected hosts follow it too. `aria-sort` names the one column that is sorted; on Runs this is **Started** from the start.
- Runs are loaded 50 at a time and the server cannot sort them. While older ones are not loaded, the page says that only the loaded ones are sorted. Hosts says the same when it reaches the 2000 that it reads at most, which it did not say before.
- Affected: `web/src/components/Table.tsx` (`useOrder`, `SortHead`, `SortField`), `web/src/pages/Hosts.tsx`, `web/src/pages/Runs.tsx`, `web/src/status.ts`, `web/src/api.ts`, `web/src/styles.css`, `web/src/news.ts`, `docs/developer/design-parity.md`.

Checks: the new tests failed before the change. All 623 web tests (with longer waits, because the computer was busy), type check, build, docs tests, `make fmt`, lint. Looked at in a browser with the made-up servers of the demo, in both themes at 1280 and 390 px: both lists sorted, the widths of the columns do not change, no page is wider than the screen. The line about 2000 hosts is only tested. Not run: a real server, race and end-to-end tests.

## 2026-12-31 — The role of a member can be read on a phone

- **Members** on a phone (156.10): the whole role is shown. The buttons beside it took the room, so it was cut after three letters, and at 360 px nothing was left of it. Where both do not fit, the buttons now take a second line.
- The line under the field for a fresh code has 8 px of room, so the blue ring of the field no longer touches it: in the dialogs of Members, and where the only owner confirms a change.
- Affected: `web/src/styles.css`, `web/src/components/FreshCode.tsx`, `docs/developer/design-parity.md`, `docs/design/README.md`.

Checks: measured in a browser before and after, with made-up members: the field of the role was 35 px wide at 360 px and is 112 px now, also beside "Lost their phone"; no page is wider than the screen. Looked at in both themes at 1280 and 390 px. No new web test, because the web tests do not read styles. All 611 web tests passed with longer waits (the computer was busy; with the normal waits 13 and 15 of them ran out of time), type check, build, docs tests, `make fmt`, lint. Not run: a real server, race and end-to-end tests.

## 2026-12-31 — The design shows the pages as they are built

- `docs/design/` is exported again: 248 screens instead of 213. New are importing a file, one import, files, who may do what, your own rights, the two settings pages, your account on a phone, two-factor sign-in before and after it is on, the line about the last sign-in, two more answers of the Run window, and hosts that wait to be prepared.
- Drawn again from the app: the Run window as far as it is built, signing in with a code, the account, the members, the page of a host and a run that waits. What waits for a decision or a later step stays as it was drawn, and is no longer mixed with what exists.
- The menu in the screens has **Files** and **Imports**; `built` shows it as the app has it today.
- `docs/developer/design-parity.md` says for each of them that it matches, or what does not. Two faults of the app were found on the way and are drawn right (156.10): on a phone the role in the list of members is cut after three letters, and the line under the field of a fresh code touches it.
- Affected: `docs/design/`, `docs/developer/design-parity.md`.

Checks: every new and changed picture was looked at; no two screens overlap in the design file; the docs tests pass. The screens come from the made-up servers of the demo, built from this branch. Not compared again: the lists of runs, configurations, assignments, workflows and schedules, whose rows say what differs.

## 2026-12-31 — Imports, rights and files in the web UI

- **Imports** (157.10): choose a file with the files it names, see the list or every mistake, then **Save**. The page of an import has its numbers, what belongs to it, going back, the file as it is now, and removing. Each step is the request of the CLI: first a list, then the same with the hash of that list, and the typed names of protected environments. When something changed meanwhile, the new list is shown and nothing was saved.
- Hosts, templates, configurations and assignments say which import they belong to.
- **Members** (159.5) shows an owner who may do what in each environment, with API tokens. Everybody else sees their own rights there instead of "No permission". The page only shows; the server says what each role may do.
- **Files** (159.5): every file that a configuration names, one file with its text, what changed and who changed it, and the files on the page of a host. A reader sees no text.
- Known limits: the web UI finds the names of the files in an import by reading its text, as a hint; the server decides. The long example with comments is only in the CLI.
- Affected: `web/src/`, `docs/user/`, `docs/developer/design-parity.md`.

Checks: all 611 web tests, type check, `make fmt`. In a browser with a server built from this branch: an import with a missing file, the list, **Save** with a protected environment, going back, the file, removing; every new page in light or dark at 1280 px and in light at 390 px, where no page is wider than the screen. With the made-up servers of the demo: the same pages in dark. "Your rights" was seen with changed answers for the role, not with a second account. Not run: a plan from the page after an import, a file with drift from a real host, the end-to-end tests, the lint.

## 2026-12-31 — The API says which import a thing belongs to

- `GET /api/v1/managed/imports` takes `kind` and up to 100 `thing` (IDs), and answers with the imports that hold them; `holds` names which. The web UI needs it to say on a host, template, configuration or assignment where it comes from.
- No new route, and nobody sees an import that they did not see before: a token that is limited to environments gets only the imports that hold nothing outside of them. An older server ignores the filter, so a client must read `holds`.
- Affected: `internal/domain/resource/import.go`, `internal/store/resources/operations/imports.go`, `internal/service/managed_import_read.go`, `internal/transport/http/v1/managedresource/`, `docs/api/`.

Checks: `go vet ./internal/...`; the tests of service, store, transport, bootstrap, domain and docs; `make api-docs`, `make api-compat` (clients of v0.65.0 keep working), `make fmt`. Not run: the race detector, the lint, the end-to-end tests.

## 2026-12-31 — The Careful note for workflows

- A workflow run that waits for approval names the steps whose command can cut the connection or cannot be undone: on its card in the web UI, and in `workflows status` and `start`. `workflows create` and `publish` say it when the document is stored. Steps that undo others count too.
- It is the same list and text as for a run, and a hint: it blocks nothing. The hosts are "the hosts" where they are not known yet (a new workflow, a step with `when`). Who may not see the arguments gets no hint, and neither does a version that cannot be read.
- `schedules create` showed the note already, because it shares the preview of `run`; it has a test now. Schedules and workflows cannot be created in the web UI. `workflows start` shows it after the start, and only when the run waits.
- Affected: `internal/cli/commands/workflows/` (new `careful.go`), `internal/cli/commands/shared/caution.go`, `web/src/run/WorkflowApproval.tsx`, `web/src/news.ts`, `docs/user/`.

- Checks: 588 web tests and `tsc` passed (longer waits, because the computer was busy). `go vet` of `internal/cli` passed. `go test ./internal/cli/... ./docs/...` passed except `TestPortTaken` in `commands/server`, which this change does not touch; that package passed when run again, and the test 5 times alone. The new tests fail without the change. Looked at a waiting workflow run in the browser in both themes at 1280 and 390 px, with made-up answers for it in the demo. Not run: a real server, `make lint`, race and end-to-end tests.

## 2026-12-31 — Commands for the terminal are folded away in one style

- Where a button does the same, the command is now under **In the terminal**, closed: the page of an assignment (three lines of its own: plan, pause and resume), the windows for an assignment, a pause, a configuration, an apply, a retry and a new key, the lists of configurations and assignments, Compliance, and the key check in the setup guide.
- Where the page has no button for it (a new schedule, workflow, template, group or policy), the command stays open in its dashed line, as the design draws it.
- Affected: `web/src/pages/`, `web/src/run/RetryFailed.tsx`, `web/src/components/CopyCommand.tsx` (its comment only), `web/src/styles.css`.

Checks: four changed tests failed before the change; 181 web tests of 12 files around these pages, type check. Looked at in a browser with the made-up servers of the demo, in both themes at 1280 and 390 px. Not run for this change alone: the other web tests.

## 2026-12-31 — Monospace text has one size

- Names of hosts, commands, output, plans and files are 13 px with lines of 20 px, as `.code` in `docs/brand/tokens.css` says. They were 12, 14 or 15 px, depending on the page.
- As before: the title of a page, what is typed into a field, the first line of a row on a phone (15 px), and small marks such as SSH.
- Affected: `web/src/styles.css`.

Checks: a script read the size of all monospace text on 19 pages, two hosts, four runs, an assignment and a plan in a browser, with the made-up servers of the demo, at 1280 and 390 px; no page became wider than the screen. Looked at in both themes. `make fmt`. Not run: the web tests, which do not read styles.

## 2026-12-31 — Rows of the Hosts table are 48 px high

- They were 65 px, so a screen of 900 px showed 7 hosts and now shows 10. The two lines of a row stay; the air around them is less. A phone keeps its rows, because a finger needs them.
- Affected: `web/src/styles.css`.

Checks: measured in a browser with the made-up servers of the demo, 47.5 px at 1280 px and as before at 390 px; looked at in both themes. `make fmt`. Not run: the web tests, which do not read styles.

## 2026-12-31 — The Run window offers the commands you used lately

- The list under the box begins with **You used lately**: the last three programs this person started by hand, found among the 50 newest runs. Left out: runs of schedules, of API tokens and of templates, and a command that the list of runs does not hold as it was sent (cut at 200 characters, or with control characters spelled out).
- Nothing is stored in the browser and no route is new. If the runs cannot be read, there is no such list.
- The lines of **What's new** were in 0.65.0 and make way for the ones of this branch. Their `id` is the next day, because today's is taken by 0.65.0.
- Affected: `web/src/run/` (`WhatToRun.tsx`, `command.ts`), `web/src/news.ts`, `docs/user/web-ui.md`.

Checks: the new test failed before the change; all 587 web tests (with longer waits, because the computer was busy), type check and docs tests pass. Looked at with the made-up servers of the demo in a browser, both themes at 1280 and 390 px. Not tried on a real server or a real phone.

## 2026-12-31 — The CLI is installed from a private folder too

- The same gap as finding S3: the commands for macOS and Linux saved the program in the current folder, where another local account that may write there could exchange it between the checksum and `sudo install`. They now use the private folder, which is removed at the end, after an error and after Ctrl-C.
- This is the way with curl in **Get the CLI** and the block in `docs/user/install-and-start.md` and on the website. That block now also stops at the first line that fails.
- A new test runs the block of the page with stand-ins for `curl` and `sudo`, and compares it with the one of the website.
- Not changed: the way with a click, which takes the file from the person's own Downloads folder; Windows, where nothing runs as administrator; the CI example, which works in the runner's own folder.
- Affected: `web/src/cli.ts`, `AddHostSteps.tsx`, `HostDetail.tsx`, `docs/user/install-and-start.md`, `site/index.html`, `internal/cli/commands/install_unix_test.go`.

Checks: the new tests failed first; the full web run (594), tsc, the demo build, race tests of `internal/cli/commands` and `docs`, golangci-lint of `internal/cli/...`. By hand on Ubuntu 24.04 without network, with a stand-in for the download, pasted in bash, zsh and dash while another account writes to every file of that name it can reach: the right program was installed, nothing after a wrong checksum or Ctrl-C, and no folder was left. Looked at in a browser: the dialog in light and dark at 1280 px (at 390 px it shows no command), the website at 1280 px light and 390 px dark. Not run: a download from GitHub, the macOS command of the dialog in a terminal.

## 2026-12-31 — The installer from GitHub runs from a private folder too

- Follow-up to finding S3. The commands that fetch `install.sh` from GitHub saved it in the current folder before `sudo` ran it, so where another local account may write, that account could exchange it. They now use the same private folder, which is removed at the end, after an error and after Ctrl-C.
- This is the command with an install blob (`--token-out`, `--agent-url`, a server that hands out no installer), the update hint of `hosts`, `hosts show` and the page of the host, and the uninstall steps in the user docs. With a blob file the command names `"$OLDPWD/agent.blob"`, the file in the folder where the person is.
- Affected: `internal/cli/commands/hosts/`, `web/src/pages/AddHostSteps.tsx`, `HostDetail.tsx`, `docs/operator/agents.md`, `docs/user/remove-from-host.md`.

Checks: the changed tests failed first (CLI and web); race tests of `internal/cli/...` and `docs`, golangci-lint of `internal/cli/...`, tsc. Web: 588 of 592 passed in the full run beside other checks, the other four pass alone. By hand on Ubuntu 24.04 without network, pasted in bash, zsh and dash, with another account that writes to every `install.sh` it can reach: that script never ran, the blob was read from the file and from the terminal, nothing was left, also after Ctrl-C. The real installer of 0.16.0 from a local copy: update, blob file up to the wait for a server, uninstall. Not run: a download from GitHub, a join with a blob, Debian and Alma, a look at the page in a browser.

## 2026-12-31 — Small findings of the security review, and two older hints

- 162.7b, N1: the event `executor.lines_issued` names what the owner added with `--allow` under `by_owner` (`by_owner_lines`), apart from what the assignments need (`added`). With many lines those of the owner come first.
- N2: `docs/operator/agents.md` says that `validateOnly` shows an owner the lines without an event. N3 (the wrong Mbit/s) went with the limits of the downloads.
- N4: a line for `/root/` or something in it is marked as "amounts to root", such as `config.apply file /root/.ssh/authorized_keys`. The mark is shown by `hosts prepare` for hosts over SSH and with the agent, in approvals and at `--for`; it refuses nothing.
- The hint to update an agent (`hosts`, `hosts show`, the page of the host) is now the installer of the server without a token, and the one from GitHub only when the server hands out none. Two hints in `web/src/reasons.ts` name `hosts prepare` for hosts with the agent.
- Not here: N5 (`/tmp` mounted `noexec`) belongs to the agent's repository.
- Affected: `internal/service/managed_host_permissions.go`, `internal/domain/resource/allow_file.go`, `internal/cli/commands/hosts/`, `web/src/pages/HostDetail.tsx`, `AddHostSteps.tsx`, `web/src/reasons.ts`.

Checks for the four entries of 162.7b together: the new tests failed first; race tests of `internal/transport/http/...`, `internal/service`, `internal/cli/...`, `internal/domain/...`, `internal/bootstrap`, `internal` and `docs` (`TestManagedFilesWithManyAssignments` went over its 5 s beside other tests and passes alone in 2.8 s), the rest of the suite without race, golangci-lint, `make api-compat`, the agent end-to-end tests with agent 0.16.0, the service tests of these lines on PostgreSQL. Web: 590 of 592 passed in the full run; the other two pass alone. The attacks of the report again on the finished code, and 200 machines at one address. By hand: lines for the root service pasted in zsh on Ubuntu 24.04, twice, the second time without a change; the audit event with `by_owner`; the page for a new host at 1280 and 390 px, light and dark. Not run: a real server, SELinux, arm64, the root service end-to-end test, the store tests on PostgreSQL (no store change), a second independent look at the fixes.

## 2026-12-31 — The script that is compared cannot be exchanged

- 162.7b, finding S3 of the security review. For a server with its own certificate the printed command saved `agent.sh` in the current folder. Where another local account may write, that account could own the file and exchange it after the checksum, before `sudo` ran it.
- The command now starts with `(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&`: a folder that only this account can write to, removed at the end, after an error and after Ctrl-C. The person's shell stays in its folder. The same in the CLI, the web UI, `docs/operator/agents.md` and ADR-137 §2. When no such folder can be made, nothing runs.
- Affected: `internal/cli/commands/hosts/installline.go`, `web/src/pages/AddHostSteps.tsx`.

Checks: the changed tests failed first (CLI and web); the command is read the same by sh, bash, zsh and dash. By hand with agent 0.16.0 in containers with systemd (Debian 13, Ubuntu 24.04, Alma 9), pasted into a terminal with `sudo` asking: joined in bash, zsh and sh; the attack of the report, with another account that owns `agent.sh` in a shared folder and writes to every `agent.sh` it can reach, never ran its script; after success, a wrong checksum and Ctrl-C nothing was left in bash, zsh and dash. The first version left the folder after Ctrl-C in zsh and dash. Not run: SELinux, arm64.

## 2026-12-31 — The install command never names another site

- 162.7b, finding S2 of the security review. Without `MACHINARCHY_PUBLIC_URL` the server took the first allowed CORS origin when a request came to none of them. That can be another site which may only call the API, and the machine would have run its script as root.
- An origin now counts only for a request that came to it. Otherwise the server uses `MACHINARCHY_PUBLIC_URL`, or hands out nothing and names the setting in its log; the CLI then prints the way with the installer from GitHub.
- Affected: `internal/transport/http/agentinstall/agentinstall.go`, `agent_install.go`, `docs/operator/agents.md`, `threat-model.md`.

Checks: the new test with the settings of the report failed first (it named `https://portal.partner.example`); tests of `internal/transport/http/...`, `internal/bootstrap` and `docs`, golangci-lint.

## 2026-12-31 — A few addresses cannot stop new installations

- 162.7b, finding S1 of the security review of 162.3 to 162.6. Four addresses with 600 connections each filled the common queue of downloads, and every other machine got 503. Now a network has at most 192 of the 2048 places in the queue, a free place goes to the network with the fewest downloads, and in a full queue a network with less waiting takes a place of the one with the most.
- IPv6 counts by /48 for `/install/`, not /64. A download ends after 20 seconds without progress (before: 30), and one below 32 KiB a second is cut off while all places are taken and others wait; the installer goes on where it stopped.
- The script has requests of its own, so asking for it no longer uses up those for the packed agent. The packed agent is limited to 600 requests and then one in two seconds, about 21 Mbit/s for each network (the comment said 20 but allowed 42: N3).
- What remains stands in the threat model with measured numbers: refusals start above 2560 networks, and machines that share one address can still be held up by one of them.
- Affected: `internal/transport/http/` (`agentinstall/limits.go`, `agent_install.go`, `server.go`, `middleware/ratelimit.go`), `docs/operator/agents.md`, `threat-model.md`.

Checks: the new tests failed first (503 and 429). Race tests of `internal/transport/http/...`; golangci-lint. The attacks of the report against the real limits in a Linux container (`TestInstallUnderAttack`): 4 addresses with 600 connections, 40 and 20 IPv6 /64 with 64 each: every machine served at its first try in under a second. 40 addresses stalled, at 8 and at 40 KiB/s, 600 and 1500 addresses: served at the first try, after 20 seconds at most. 3000 addresses: two of four machines refused. 200 machines at one address with 5.3 MB each: 6 s, none broken off.

## 2026-12-31 — What the root service may do stands readable in the line

- 162.6 (ADR-137 §4, ADR-135 §5, amends ADR-133 §8). `hosts add NAME --agent --for ASSIGNMENT` adds `--allow 'LINE'` for each line the assignment needs. `hosts prepare NAME --for ASSIGNMENT` prints, for a host with the agent, the command with only the lines and no token, instead of refusing it; it needs no `--access` and no second owner, because root on the host pastes it.
- New `POST /api/v1/managed/host-permissions`, for an owner in a login session. It works the lines out with the code of `hosts prepare` (no folder, no `exec.run`, no `executor.upgrade`, every host matched, a protected environment confirmed) and records `executor.lines_issued` for each host before it answers; without the record there is no answer.
- The CLI refuses lines of a kind it does not know or with characters nobody sees, and marks lines that amount to root. Hosts over SSH and with the agent may stand in one `hosts prepare --for`; then the command goes to standard error.
- A server that hands out no installer still gives the lines to add by hand. Import, `assignments plan` and the explanations name the new way.
- Known limits: the assignment has to match the new host, else the host is added without a command and the answer says how to go on. An event holds up to 14 texts of 256 characters; of more lines it has the number, the SHA-256 and the assignment with its revision. The web UI does not offer the lines, and two hints in `web/src/reasons.ts` still name only the older ways (a separate step, because phase 156 works there).
- Affected: `internal/service/managed_host_permissions.go`, `internal/cli/commands/hosts/` (`hostslines.go`, `hostsprepare.go`, `hostsagent.go`), store, API documentation, docs.

Checks: the full suite (its only failure, the 600-line limit of `internal/domain/audit.go`, is fixed and that package passes); race tests of the changed packages; golangci-lint; `make api-compat`; govulncheck; `make smoke`; the agent end-to-end tests with agent 0.16.0, also the one with the root service; PostgreSQL store tests (the first run hit the total limit of ten minutes on a busy computer, with 30 minutes they pass) and the service tests of these lines. gosec names five constants, all from before. By hand with agent 0.16.0: the line pasted in bash (Debian 13) and zsh (Ubuntu 24.04), and on Alma 9 the join first and the lines after; a file name with a quote, a space and a dollar sign; lines and comments by hand stayed the same bytes; a second run did not touch the file; a bad line installed nothing on a new machine and changed nothing on a joined one; a configuration was planned and applied through the lines. The short HA test (`make test-ha-short`, agent 0.16.0) passed on the commit of this entry, after it was written. Not run: a real server, SELinux, arm64, the full HA test, an independent security review.

## 2026-12-31 — One short line adds a host with the agent

- 162.5 (ADR-137 §1 to §3). `hosts add NAME --agent` and `hosts enroll NAME` print `curl -fsS https://SERVER/install/agent.sh | sudo bash -s -- TOKEN`. For an IP address, an inner name, no HTTPS or a server trusted through a file or fingerprint they print three lines that save the script, compare its checksum and run it. `curl -k … | sudo bash` is never made; tests in the CLI and the web UI say so.
- Before it prints, the CLI asks for the script as the machine will (no credential, no redirect) and warns when the address redirects, does not answer or gives something else; a certificate it does not know gives the three lines.
- What the server names goes into a command for root, so the address, checksum and token must have an exact shape; else nothing is added.
- The page **With an agent** now adds the host and shows the same command; "curl reports a certificate problem" shows the three lines. The token is kept in the open page only. An older server gets the CLI command as before.
- `--token-out`, `--agent-url` and an older server still give the base64 block, and `-o json` has both.
- Affected: `internal/cli/api/installer.go`, `internal/cli/commands/hosts/` (`installline.go`, `hostsagent.go`), `web/src/pages/AddHostSteps.tsx`, `web/src/api.ts`, `docs/operator/agents.md`, `docs/user/`, `docs/product/next.md`, upgrade notes.

Checks: race tests of `internal/cli/...` and `docs`, golangci-lint on them, `tsc`, web build. The web tests passed once in full (591); other full runs lost one to six different tests to their time limit while the computer was busy, and those pass alone. The commands are read the same by sh, bash, zsh and dash. By hand against a server behind Caddy with its own authority, agent 0.16.0, containers with systemd: the one line pasted into a terminal in bash (Debian 13), zsh (Ubuntu 24.04) and sh (Alma 9) with `sudo` asking for its password; the three lines, also with a wrong checksum (nothing installed) and without the token (it asked, joined, and updated the second time); the short line with an unknown certificate (nothing installed). In a browser at 1280 and 390 px, light and dark, a host added on the page joined and turned healthy there. Not run: SELinux, a real server, an independent security review.

## 2026-12-31 — The server hands out the installer and the agent

- 162.4 (ADR-135 §3, ADR-137 §7). `GET /install/agent.sh` is the installer of the release in the image with this server's address, its address for agents, its public keys and the checksums filled in; `GET /install/machinarchy-agent_vX.Y.Z_linux_….tar.gz` is the packed file as released. No sign-in, 404 when agents are off or the name is another one, no redirect, no `Content-Encoding`, `Range` answered.
- Each value is checked before it goes into the script. In production the address comes from the settings, never from the request. `GET /api/v1/agents/controller-key` says `installUrl` and `installSha256` of exactly the script that is handed out.
- Downloads have limits of their own: 512 at once, 64 for one address, a turn within 45 seconds, 30 seconds without progress, 15 minutes in all; requests are counted apart from the API's.
- Affected: `internal/transport/http/` (new package `agentinstall`, `agent_install.go`), `internal/bootstrap`, `internal/platform/bootconfig`, API docs, `docs/operator/agents.md`, `threat-model.md`, `settings.md`, `deploy.md`, upgrade notes.

Checks: race tests of `internal/transport/http/...`, `internal/bootstrap`, `internal/platform/bootconfig`, `docs` and `internal`; the authorization matrix with both routes; golangci-lint on the changed packages; `make api-docs`, `make api-compat`. Measured: 200 machines at once with 5.3 MB each took 0.7 to 1.8 s on one computer, none broken off, and a page took 0.02 to 0.1 s meanwhile (median). By hand with the released agent 0.16.0 in containers with systemd: Debian 13, Ubuntu 24.04 and Alma 9 joined; Alma first needed `diffutils`, which the installer names. Not run: a real server, a slow line, arm64, an independent security review.

## 2026-12-31 — The image carries one agent release, packed as it was published

- 162.3 (ADR-135 §3). `internal/hostaccess/executor/checksums.txt` is now the `checksums.txt` of machinarchy-agent v0.16.0 as published (before: the two bare programs of v0.12.0). The image holds the two `.tar.gz` files and `install.sh`; `make executors` fetches the same.
- At the start the server checks each file and the program inside each packed file against the list, and stops on any difference. It no longer packs the programs itself.
- An SSH host gets the released file and takes the program out of it with `gzip`, `tail` and `head`; it needs no `tar`. `hosts prepare` does the same as root. The checksum of the program is still checked on the host.
- Image (amd64): 70.7 MB before, 55.5 MB after; the folder of the agent went from 25.3 MB to 10.1 MB.
- Upgrade notes: every SSH host gets the program once, and a folder of one's own needs the new files.

Checks: race tests of `internal/hostaccess`, `internal/dispatch`, `docs` and `internal`; `go vet`; golangci-lint on the changed packages; `scripts/dev/test-download-executors.sh`; the files of a real `make executors` equal the release; `test/systemd/run.sh` with the released program; the root-executor e2e with agent 0.16.0. Six tests ran out of time while the computer was very busy (load above 100) and pass alone. `make test-ssh-reliability` reached 95.4 %, 98.8 % and, with less load, 99.3 % (wants 99 %); the code that connects did not change. Not run: zizmor of `make lint-workflows` (not installed; actionlint passes), `TestSystemFactsAreTheSameOverSSHAndAgent` (needs Linux), HA, an independent security review.

## 2026-12-31 — A page: remove Machinarchy from a host

- New `docs/user/remove-from-host.md`: what Machinarchy puts on a host over SSH and with the agent, how to take it away, and what stays. Linked from `README.md`, `docs/README.md`, `docs/user/README.md` and the message of `hosts remove`, which named only the agent's uninstall script.
- Tried by hand on two Debian 13 containers with systemd: over SSH with a password, and with the released agent 0.15.0. Files, units, users, groups and sudo rules were compared before and after. Not tried: a key in `authorized_keys`, the start script of a join token, a server that is not a container.

Checks: `go test ./docs/...`, `./internal/cli/msg/...` and `./internal/cli/commands/...` pass (the message test failed before the change), `go vet ./internal/cli/...`, `make fmt`. Not run: the rest of the suite, race, e2e.
## 2026-12-31 — Five branches combined and tested together

- One branch with the review fixes of #260, server setup (162.7, 166.7, 166.8), your account (135.2 to 135.4), failures (107.4b, the proposal ADR-138) and the Run window (125.1, 125.2, 107.3c). Conflicts were in the changelog, the install page, the upgrade notes and the news; both sides are kept.
- The news holds three lines: the Run window, the list of sign-ins and the sign-in before. Left out: agents at port 9443 and signing in by fingerprint (both only for whoever sets up a new server), finding hosts in the Run window, and `--ask-approval`.
- The two entries below are the faults found in the combination. Migration 68 is the only new one, and `make api-docs` makes no difference.

Checks, with agent 0.15.0: `make fmt`, `make lint`, `go vet ./...`, race tests of all packages, `make test-postgres`, `make test-ha` (database, NATS, RabbitMQ), end-to-end tests with race on SQLite and PostgreSQL, the Caddy and root-executor ones on SQLite, web tests and build, docs tests, `make smoke`. In a browser on a local server with an SSH host in a container: `uptime` without approval, `id` asked for by an operator and approved by the owner with the CLI. Not run: `TestSystemFactsAreTheSameOverSSHAndAgent` (needs Linux), the root-executor test on PostgreSQL, a real phone, an independent review.

## 2026-12-31 — The preview route has a file of its own

- 125.1 let `managedresource/handler.go` grow over the size limit that `TestNoFileExceedsSizeLimit` holds it to. The route `POST /api/v1/managed/operations/preview` is now in `preview.go`, unchanged, and the limit of `handler.go` is lowered. The API docs do not change.

Checks: `TestNoFileExceedsSizeLimit` failed on the merged branch and passes; tests of `managedresource`; `make api-docs` makes no difference.

## 2026-12-31 — `server init` shows every wrong setting

- The CLI kept only the last 800 characters of what Docker said. Since a server names all its mistakes at once (107.4b), many of them cut off the first ones and the words that mark them, and `init` said that the settings could not be checked. It now says how many settings are wrong and shows each on its own line; a single one reads as before. What Docker printed before them is not shown.
- Texts of the first sign-in, the certificate error, `--ca-fingerprint` and the configuration page name `server init` again as a place to see the fingerprint (166.7). The look-up command stays, because servers set up earlier never showed one. ADR-120 says that it is built.
- Affected: `internal/cli/commands/server/` (`docker.go`, `start.go`), `internal/cli/msg`, `internal/cli/api/auth.go`, `internal/cli/commands/account`.

Checks: the new test failed first; tests of `internal/cli/...` and `docs` pass.

## 2026-12-31 — The Run window says why a host is locked

- Each host under **Can't run now** has an (i): what its status means, why it cannot run and the next step, with hover, focus, Enter, Space or a tap; Escape closes only the message. The text is the catalogue's and comes from the same component as on the Host page. Only a key that waits for its check reads differently there: that page has its own sentence and a button.
- Fixed on the way: with one message open on a phone, a tap on the (i) of a host below it did nothing, because the rows moved under the finger.
- A host whose agent runs no programs says so in the server's words. Runs from the CLI are not affected.
- Affected: `web/src/run/WhereToRun.tsx`, `web/src/components/` (`Explained.tsx`, `Info.tsx`), `web/src/pages/HostDetail.tsx`, `docs/user/web-ui.md`.

Checks: all 573 web tests, type check, build and docs tests pass; the new tests failed before the change. Looked at in a browser on a local server, both themes at 1280 and 390 px, with pointer, keyboard and touch events. Not tried with a real screen reader or phone.

## 2026-12-31 — The new Run window

- One box takes a command or finds a template (no tabs any more), one line names the hosts and opens a list with search by name, tag and group, one sentence says how it runs. The foot always says what will happen and the button reads **Run on N hosts** or **Ask for approval**, from the preview of the entry below. Without a rule the switch **Ask for approval first** holds the run by choice; when nobody could approve it, or the program is not allowed, the button is off and the panel says why.
- An older server refuses the new question: the window then says that it cannot tell and blocks nothing. The answer is a forecast only; the server decides at the submission.
- Hosts that wait for a key check or cannot be reached are listed as locked and cannot be picked; one picked before is left out by name. The **Careful** note, the hosts left out behind an agent, the protected environment to type and the optional reason stay.
- Not part of it: what follows the button, and the window that retries failed hosts (125.3).
- Affected: `web/src/run/`, `web/src/components/Info.tsx`, `web/src/api.ts`, styles, the demo, `docs/user/web-ui.md` and its pictures, `site/pictures.py`, the parity rows.

Checks: all 565 web tests, type check, production and demo builds and the docs tests pass. Used in a browser against two local servers, one with a rule for `systemctl` and one without: both themes at 1280 and 390 px, 210 hosts picked, and one held run on each server with the keyboard only. No program was run on a real host, and no phone or screen reader was used. `site/pictures.py` itself was not run (no Playwright here): the two pictures were taken the same way with another script.

## 2026-12-31 — A preview says whether a run needs approval, and a run can ask for it

- `POST /managed/operations/preview` takes an optional `run` (a task or a template) and then also says whether the run needs approval, why, who could give it (another owner, only you with a code, nobody) and whether the program is allowed. The preview and the submission use the same functions, and the submission decides. Who may not run on all of these hosts gets no such answer. Without `run` the preview answers as before.
- `askApproval` in a submission, and `machinarchy run --ask-approval`, hold a run though no rule asks. It is refused (409) when nobody else could approve it. Schedules cannot set it; the fingerprint of an idempotency key without it is unchanged.
- A held run keeps why it waits (`spec.approvalReasons`, in the encrypted spec, so no migration); a reader sees only that somebody asked. The audit event says `approval_asked: by_choice`. `run ID` and `run ID --approve` print the reasons.
- Affected: `internal/domain/`, `internal/service/` (`operation_forecast.go`, `approver_rule.go`), `internal/store/`, the managed API and its docs, `internal/cli/`, `docs/user/commands.md`, `docs/operator/execution.md`.

Checks: `go test -race` on `internal/domain`, `service`, `transport` and `cli`; two tests with a time budget failed there while the computer was overloaded and pass alone, with race. PostgreSQL: all of `internal/store` (the package itself ran into the 10 minute limit under load and passes alone) and `internal/service`. `golangci-lint`, `make api-docs`, docs and authorization tests pass. The change was reviewed for security by its author; nothing found. No migration.

## 2026-12-31 — ADR-138 proposed: `machinarchy doctor` checks the server's own settings (107.5)

- A proposal for the owner, not accepted; nothing is built. An owner would ask one new route which settings stand in the way before the first run: sign-in, database, Control Manager, execution and allowed programs, executor builds, SSH ports and networks, agent gateway. Each finding names the setting to change; no secret values, no change, no contact with hosts. It would reverse decision 11 of the CLI specification for `doctor`; the specification itself changes only on acceptance.
- Affected: `docs/adr/` (ADR-138 and its row). Two questions for the owner are at its end.

Checks: `GOWORK=off go test ./docs/...` passes (ADR index, links). No security review of the design.

## 2026-12-31 — A server that cannot start names every wrong setting at once (107.4b)

- The start stopped at the first wrong setting, so three mistakes took three starts. Now every topic is read, and the log, `check-config` and `server init` get all of them: one line each, with the name and what is allowed. A mistake is not repeated by settings that depend on it. The API and the monolith name missing origins (`MACHINARCHY_CORS_ALLOWED_ORIGINS`) with the rest.
- Texts nobody could understand are rewritten ("above threshold parameters", "configuration blueprint" and others in the same package). Refused values of the environment, the database and broker engines, the key provider and the origins are no longer shown: an address with a password can end up there.
- `loadWithGetter` is split by topic (off the list of complex functions). `internal/platform` no longer imports `dispatch/slots`; the two shared bounds are in `internal/domain`, and a new architecture test keeps platform packages to the domain and each other. Defaults and accepted values are unchanged.
- Known limit: `server init` shows the last 800 characters of what Docker printed, so with very many mistakes the first ones are cut off there; `check-config` shows all.

Checks: new tests for the list, for one line per mistake and for secrets (written first; the start and architecture tests failed on the old code); old and new loader compared over 128,784 random settings, with the same answers and values; race tests of `bootstrap`, `platform`, `dispatch` and `server init`; `cmd`, `transport/http`, `mailer` and docs tests; `go vet ./...`; `golangci-lint` on the changed packages; the real binary by hand. Not run: e2e, PostgreSQL, HA, the container image.

## 2026-12-31 — `machinarchy tokens` marks tokens to look at (135.4)

- After the state, an active token shows "never used", "not used for N days" (90 or more) or "ends in N days" (14 or less). `-o json`, `-o yaml` and `-q` are unchanged, and nothing is revoked by itself. A token made a moment ago is also "never used".
- Affected: `internal/cli/commands/tokens/tokens.go`, its docs.

Checks: a new test failed first; `go test ./internal/cli/...` and `golangci-lint` on the commands pass; tried against a local server.

## 2026-12-31 — After signing in: the sign-in before, and failed tries since (135.3)

- The answer to a sign-in gains `previousSignIn`: time, program, address, and how many tries failed since for a wrong password or code. The web UI shows it above the page, `machinarchy login` on stderr. Nothing at the first sign-in; a refused one tells nothing.
- Kept in a new table with one row per account (`last_sign_ins`, migration 68), because ended sessions go after 7 days. Removing the member deletes the row. The first sign-in after the upgrade has nothing to tell.
- Limits: a try refused because it had to wait is not counted, and a right password without the code is not either. Nothing is backfilled.
- Affected: `internal/store/accounts/last_sign_in.go`, `internal/service`, `internal/cli/commands/account/last_sign_in.go`, `web/src/components/LastSignIn.tsx`, API docs, docs, news.

Checks: `go vet`; `go test ./...` passes, `TestManagedHostAndOperationEndToEnd` only alone, because it timed out under load. The PostgreSQL store suite passes in parts; as one `make test-postgres` it hit Go's 10-minute limit on the busy machine. Web tests, `tsc`, `golangci-lint` on the touched packages and `make api-docs` pass. Tried on a local server with the CLI and a browser (1280 px and 390 px). Own security review of the diff; no independent one.

## 2026-12-31 — See where you are signed in, and end it (135.2)

- **Change password** is now **Your account** (`/account`; the old address leads there) and lists your sign-ins: browser or CLI, address, since when. One can be ended, or all; ending this one signs you out. New `machinarchy sessions` and `sessions end ID`. `GET /api/v1/sessions` gains `client`, the User-Agent in fixed words.
- Not shown, because the server does not know it: the place and the last activity. API tokens are not in the list, and the page says so.
- Affected: `internal/domain/session_client.go`, `internal/cli/commands/account/sessions.go`, `web/src/pages/Account.tsx`, docs, design parity, news.

Checks: new tests in `internal/domain`, `internal/bootstrap`, the CLI and the web UI. `go vet` and `go test ./...` ran under heavy load: only `TestManagedHostAndOperationEndToEnd` and `TestSSHSystemFacts` timed out, and both passed alone. Web tests and `tsc` pass; `golangci-lint` is clean on the touched packages (the whole-repo run hit its time limit); `make api-docs` ran. Tried by hand on a local server with the CLI and a browser. Not run: PostgreSQL (no query changed).

## 2026-12-31 — The pages say how to trust a server without a file (166.8)

- Install page: step 4 is now "Compare the fingerprint", step 5 signs in with the question or `--ca-fingerprint`, "Restore" says that every CLI stops until it gets the new fingerprint, and two rows more in the table of faults. The browser still warns, and `ca.crt` for browsers stays.
- Threat model: a row for the first contact. Upgrade notes: the compose file of 0.64.0, and what a new `server init` does. Also the CLI overview, the news, what comes next, and the ADR index.

Checks: tests of `docs` and the news, `make smoke`. By hand in a clean container machine, as the page has them: install, fingerprint, question, `--ca-fingerprint`, `ca.crt` with `curl`, the update from 0.63.1, backup, restore and the alarm after it; `openssl` and the CLI show the same fingerprint. Not run: a real Linux server, a browser.

## 2026-12-31 — `server init` prints the fingerprint of the server's authority (166.7)

- With an IP address or an inner name, `init` shows the SHA-256 fingerprint of Caddy's authority and a login command with `--ca-fingerprint`, which works on another computer without a file (ADR-136 §6). `-o json` has `caFingerprint` beside `caFile`; `ca.crt` is still written, for browsers.
- The fingerprint comes from the file copied out of the container. A copy that is not one whole certificate is tried again, then `init` stops.
- As before: `--ca-file` with a certificate of your own, and when `init` goes on with files of an older command, whose compose file does not hand out the authority. Public names and `localhost` show nothing new.
- Affected: `internal/cli/commands/server/`, the command reference.

Checks: new tests failed first and pass; tests of `docs` and the architecture, lint. By hand with a real Docker (clean container machine, server 0.64.0): the printed command signed in from a second machine without a question about trust; `openssl` gave the same fingerprint; `-o json` and `https: certificate` as described. Not run: macOS, a real Linux server.

## 2026-12-31 — `server init` turns agents on (162.7)

- A new server that other computers open has the agent gateway on, at port 9443, with no question about certificates (ADR-135 §2). `docker-compose.override.yml` publishes the port and names the address for agents, `https://ADDRESS:9443`; without it the CLI would give them the port of the web page. With `localhost` agents stay off.
- `MACHINARCHY_AGENT_GATEWAY_ENABLED: "false"` in `server.yaml`, or one answer in `--advanced`, turns them off. `init` names the port beside 80 and 443, and refuses to start when another program has it.
- Unchanged: servers that are there, `docker-compose.yml`, and an unfinished folder of an older command, whose server version may not start without certificate files.
- Affected: `internal/cli/commands/server/`, install and agents pages, the news.

Checks: new tests failed first and pass; tests of `internal/cli/...`, `docs` and the news, lint of `internal/cli`. By hand on a throwaway Linux machine (Docker in a container, server 0.64.0): `init` with an IP address, with agents off and with `localhost`, and the lines of the install page on a server set up by hand. An agent 0.15.0 on a second machine joined with the address that the server named. Not run: a real Linux server, a proxy on another machine.

## 2026-12-30 — Fixes after the review of 0.64.0 (#260)

- **Tests:** the rotation test without certificate files (162.1) skipped itself also with agent 0.15.0, which has the feature under another name in its source, and waited for a sentence the agent does not say. It runs now, and where the end-to-end tests are required (CI) an agent without the feature fails instead of skipping. The fallback agent of CI is 0.15.0. Servers that tests start get ports outside the kernel's own range (`internal/testutil/porttest`), after "address already in use" on `main`. Two architecture tests no longer read hidden folders such as `.claude/worktrees`.
- **Runs that leave hosts out:** a token limited to environments pays one query for all left-out hosts, not one each. A run leaves out at most 1,000 hosts; more is refused with the number, already in the preview. The CLI counts its limit of 200 hosts after leaving hosts out.
- **CLI:** `run ID --quiet -o json` keeps `command`, `createdBy` and `approval`. The first sign-in, the certificate error and `--ca-fingerprint` no longer refer to a fingerprint that `server init` does not print yet (166.7); they show the command that prints it.
- **Docs:** agents from 0.15.0 on need no certificate files; the upgrade notes name 0.64.0; ADR-120 and ADR-136 §8 say what is built. 0.64.0 was released without a "breaking changes" section; its breaking changes are in `docs/operator/upgrade-notes.md`.
- Checks: `go test` for `internal`, `pkg`, `docs` and `cmd` (SQLite), race tests of the service, CLI and port packages, `golangci-lint`, `make test-ha-short`, and the rotation, copied-agent, trust and clock end-to-end tests with agent 0.15.0 pass; the new tests failed on the old code. Not run: PostgreSQL, the full HA run, the root-executor and Caddy end-to-end tests.

## 2026-12-30 — ADR-137 accepted: one short line adds a host

- Accepted by the owner and then cut down; nothing is built. Where the certificate is known, a host would join with `curl … | sudo bash -s -- TOKEN`; with an own certificate the checksum stays. Without a token the script would ask, or update. The server would hand out script and agent. Other packing, an installer in Go and `--docker` were looked at and wait (owner, the same day).
- Affected: `docs/adr/` (ADR-137, its row, the "Amended by" line in ADR-135).
- Checks: `GOWORK=off go test ./docs/...` passes (ADR index, back links, links). Piping the installer, a cut-off script, who can see the token, the sizes, and `curl` that unpacks (Rocky Linux 9) were tried on scratch copies; a whole join was not. No security review of the design.

## 2026-12-30 — Five files split to get under the size limit

- No behaviour change. Moved: process logging (`internal/bootstrap/logging.go`), the server choice of `login` (`login_server.go`), the run preview (`runpreview.go`), runs on a target rule (`managed_rule_runs.go`) and the handler's input error (`input.go`). The five files had grown past their limit with phases 163 and 166.

Checks: `make verify` and `make test-race`.

## 2026-12-30 — The wrapper option reader split for lint

- No behaviour change: the function that reads a wrapper's options was over the complexity limit and is now four.

Checks: domain tests and `golangci-lint` pass.

## 2026-12-30 — Five more ways around the approval list closed (security review)

- While a program list is set, these now wait too: `env -- - PROGRAM`, `xargs --max-lines PROGRAM`, any `sudo -i` or `-s` (the shell expands `$`), `systemd-run` with `$` in the command or with an `Exec…` property, and `csh`, `tcsh`, `fish`, `hush` and `rbash` running a string. Listed program behind a wrapper otherwise as before. ADR-066 updated.

Checks: the domain tests with the new cases (14 of them failed before the fix).

## 2026-12-30 — A new join token no longer "ends soon" at once

- The warning came seven days before the end, but a token lives 24 hours by default. It now comes in the last quarter of the token's own life, at most seven days before its end. The list, the web UI and `machinarchy_join_tokens_needing_attention` use the same rule; `docs/user/join.md` and the observability page say so.

Checks: a new domain test (failed before, passes after); the older bootstrap test now expects no warning for a new token.

## 2026-12-30 — A wrong apiVersion names the right one; an example configuration

- A refusal of `apiVersion` now ends with `apiVersion must be machinarchy.io/config/v1`. New tested example `docs/user/examples/configuration.yaml`, linked from `configs create --help` and the command reference.

Checks: two new domain tests (failed before, pass after).

## 2026-12-30 — `machinarchy run ID` says who asked and who decided

- It now prints the command, who asked, and who approved, rejected or confirmed the run and when; `-o json` and `-o yaml` gain `command`, `createdBy`, `createdByName` and `approval` (keys added only). Arguments and names stay hidden from who may not see them; `-q` is unchanged.

Checks: a new CLI test (failed before, passes after); all CLI tests, including the output schema test.

## 2026-12-30 — Approving your own run says who has to decide

- The CLI answered with the general advice about runtime configuration and secrets. It now says that another owner has to approve, and how to cancel.

Checks: a new CLI test (failed before, passes after).

## 2026-12-30 — A join token error names a command that exists

- For an access entry without a known public key the server suggested `machinarchy access create …`, which does not exist. It now says `machinarchy access add NAME --how ssh-key --user USER --generate-key`. A new test checks every command the server names against the CLI; no other was wrong.

Checks: the new test (failed before, passes after).

## 2026-12-30 — `hosts add` can trust a key in a protected environment

- It never sent the confirmation of the environment, so the server refused the key, and the CLI reported that as "the host changed while you were working on it". `hosts add` now takes `--confirm-env`, asks for the name at a terminal, and names the flag when it is missing, as `hosts trust` does. No command reports a missing confirmation as a changed host any more.

Checks: a new CLI test (failed before, passes after); the `hosts add` and `hosts trust` tests.

## 2026-12-30 — An operator of one environment can write configurations

- `configs create`, `publish` and `validate` answered 403 to a member who is operator in one environment, against ADR-131: the step that puts named files into a document asked for the workspace role. It now asks for the same right as the steps after it. A plain reader and a token limited to environments are still refused; a secret reference still needs an owner.
- The bootstrap check of managed routes only called routes that have a written reason, so it missed this. It now also calls every changing route with rows as such a member.

Checks: the new HTTP test and the route check (both failed before, pass after, on SQLite).

## 2026-12-30 — Run approval looks behind sudo and other wrappers

- With `MACHINARCHY_RUN_APPROVAL_PROGRAMS=systemctl`, `sudo -n systemctl restart …` started at once. The list is now matched against what stands behind `sudo`, `doas`, `env`, `nice`, `ionice`, `timeout`, `nohup`, `setsid`, `time`, `xargs`, `systemd-run` and `busybox`; a run whose program cannot be told (`sh -c`, `su`/`runuser` with arguments, an unknown option) waits while a list is set. ADR-066 amended.

Checks: domain and service tests of this change (failed before, pass after); docs tests.

## 2026-12-30 — The public plan says what 0.63.0 has (161.16)

- `docs/product/next.md` lists the copied server, the role in one environment, joining over SSH and preparing with one owner as released in 0.63.0; the one paste and joining through the agent are under **Now**, the web pages for rights and files under **Then**. Row M6 of the product vision matches.

Checks: docs tests pass.

## 2026-12-30 — The load of the status checks with 2,000 agents (161.15)

- New `TestAgentFleetStatusLoad` (the real server on PostgreSQL, simulated agents) and its figures in the observability page. Against 0.62.1: about 16% more statements while all are connected, none instead of 281 to 302 hosts wrongly called gone after a restart, the server ready 3 to 6 seconds later (68 to 69 s).
- Not measured: with runs under way, with real agents, or on separate machines.

Checks: the measurement as above; the three restarts per version ran with the final harness, the other figures with the version before its reconnect wait was matched to the agent. Lint and docs tests pass.

## 2026-12-30 — A trusted agent and a wrong clock, with a real agent (161.14)

- Two end-to-end tests: after `hosts trust` the host takes a run again within 30 seconds (the ten quiet minutes are moved back in the test database), and a host 5 minutes off says so on both sides and comes back when set (the agent is built from its source with only the times it signs shifted). Tests only; the copied-agent test shares their server setup.

Checks: the three tests pass on SQLite with agent v0.14.0; not run on PostgreSQL.

## 2026-12-30 — The texts about ending an identity say what is true (161.13)

- `hosts revoke-agent --unused` also lists development agents that joined before 0.63.0; removing a host revokes its agent for good, also with an API token or by an import; the refusal `agent_on_two_machines` and its explanation name the old state file. Operator pages, one service message and one catalogue text.

Checks: `go test` of the domain, service, CLI and docs packages passes.

## 2026-12-30 — Two machines are recorded with their state (161.12)

- The mark, its audit event and the check of the host are one transaction: when the audit write fails the identity is not marked, and the next renewal does it again.

Checks: the new test failed before the fix; store and gateway tests with `-race`, `make lint`, `make test-postgres` and `make test-ha` pass.

## 2026-12-30 — The path of a wrong clock is limited (161.11)

- A renewal outside the clock window starts no write while the lease is live or the clock was noted less than a minute ago, is held to one write a minute by a limit of its own that leaves the agent's rate limit alone, and a distance too large for the column is written as the largest that fits (PostgreSQL refused it).

## 2026-12-30 — A renewal that is sent again changes nothing (161.10)

- The server remembers the last 128 renewals and stream opens of each agent (migration 65) and takes each once, at every replica: a repeat extends no lease, marks no second machine and opens no stream. A registration sent again no longer replaces the lease.
- Checks: lint, `test-race` (with e2e, agent v0.14.0), `test-postgres`, `test-ha` (database, NATS, RabbitMQ), `govulncheck`, shellcheck, hooks and alerts pass. `gosec` alone reports six findings in files that were not touched.

## 2026-12-30 — A run can leave out hosts that cannot run programs (164.1)

- A run of a program on a target with hosts that cannot run programs (agent hosts) no longer only refuses (164.1). The preview with `task: exec.run` names them in `leftOut` and its hash covers both lists; `skipUnsupported` with that hash runs on the others and records `spec.leftOut`. The CLI asks, or refuses in a script without `--skip-unsupported`; the web run panel needs a tick. Schedules and workflows never leave a host out. Hosts with no, a removed or a disabled access profile still refuse the run.
- A security review by a separate agent found two gaps, fixed here: the web panel could pass over a picked host that was deleted meanwhile, and after a typed environment name the CLI did not ask about leaving hosts out.
- Checks: `go test` for `internal/cli`, `internal/service`, `internal/domain`, `internal/transport` and `docs`; `golangci-lint` on those; `make api-docs`; `npm test` (546); `npm run build`; browser check of a demo build with a made-up agent host (run panel and run page, light 1280 px, dark 390 px). `make test-postgres`: `internal/store` hit the 10-minute limit on a loaded machine and was run again alone with 30 minutes and passed (621 s); the other packages passed. Not run: race, e2e.

## 2026-12-30 — Hosts say which agent they run (163.1)

- **Added:** `hosts`, `hosts show` (also `-o json`) and the page of a host name the version of its agent. `GET /api/v1/agents` has a new `availableVersion` when the server carries a newer agent release (the pinned one it installs on SSH hosts); the CLI and the web UI then say so and give the command that updates it. Nobody outside is asked; a server without `MACHINARCHY_EXECUTOR_DIR` says nothing.
- **Docs:** `operator/agents.md` says where the version is shown and how to update; it no longer says that no agent release publishes `install.sh`.
- Known limits: the pinned release is 0.12.0, so only agents older than that are told. The update command was checked against the published installer's text, not run on a machine.
- Checks: `go test` for `internal/cli/...`, `internal/transport/http/...`, `internal/bootstrap`, the executor package and `docs`; `golangci-lint` for the CLI; `make api-docs`; `npm test` (one Run-window test failed once under load and passed alone) and `npm run build`; the host page in a browser (demo build with a made-up agent host), both themes, 1280 and 390 px.

## 2026-12-30 — A changed authority stops every command (ADR-136 §5)

- A saved server whose certificate now has an unknown signer ends every command with exit code 4 and an alarm: the trusted fingerprint, how to get the new one, never the new one, no question. The same for a server saved with a public certificate.
- `login NAME --ca-fingerprint` replaces the saved authority after the sign-in worked, and then removes the credentials saved for the old one: a kept device token would have been preferred to the new session.
- `config show` shows the fingerprint of a saved authority (`caFingerprint` with `-o json`).
- Affected: `internal/cli` (`api`, `account`, `settings`), `docs/user/`, cli-spec 04 and 09.
- Checks: `go test -race ./internal/cli/...` and `golangci-lint` pass on macOS, `GOOS=windows go vet` passes; tried by hand against a server whose Caddy was made anew. Windows tests not run. A security review found that `login --ca-file` could keep the old token and send it to the new authority, and that `logout`, `password` and `version --remote` did not raise the alarm; all are fixed, with tests.
- Known limits: the home screen shows only the alarm's first line. An address given with `--server` that is not a saved name is not treated as saved, and nothing is sent either way.

## 2026-12-30 — The first sign-in asks about a server's own authority (ADR-136 §3)

- On a terminal, `login` to an IP address or an inner name that is not saved yet shows the fingerprint of the authority the server hands out; only `yes` or the whole fingerprint goes on. No question for other names, saved servers, `--no-input` or with `--ca-file`.
- The list of inner names moved from `server` to `internal/cli/profile` (`IsInner`), used by both.
- Affected: `internal/cli` (`account`, `msg`, `profile`, `commands/server`), `docs/user/configuration.md`, `troubleshooting.md`.
- Checks: `go test -race ./internal/cli/...` passes on macOS; tried on a real terminal against a server behind the pinned Caddy. Windows not tried. A security review found three small gaps, now closed: a name written with other dots counted as inner, another spelling of a saved server (such as `[::ffff:…]`) counted as new, and no test held that only an unknown signer leads to the question.

## 2026-12-30 — `login --ca-fingerprint` (ADR-136 §4)

- A script signs in to a server with its own certificate without a file: the CLI fetches the authority, compares the SHA-256 fingerprint, trusts only it for the sign-in, and saves `ca/NAME.pem` after the sign-in worked. A trusted certificate with no matching authority ends with "not needed".
- **Fixed:** a server name such as `../x` given to `login` wrote the CA file outside `ca/` before it was refused (also with `--ca-file`). The name is now checked first.
- The message for an unknown authority now names the flag; exit code 4 as before, also with `--yes`.
- Affected: `internal/cli` (`account`, `api`, `profile.Target`), `docs/user/commands.md`, cli-spec 02, 04 (T6) and 09.
- Checks: `go test -race ./internal/cli/...` and `golangci-lint` pass on macOS, `GOOS=windows go vet` passes. Tried by hand against a server behind the pinned Caddy. A security review found the file name fault and a missing test for "only that authority"; both are fixed. Windows tests not run.

## 2026-12-30 — The CLI can fetch a server's authority and check it (ADR-136 §2)

- `internal/cli/api/authority.go`: one connection without a certificate check asks for `/install/ca.crt` (no credential, no redirect, 64 KiB); the answer must be one certificate of an authority, and a second connection with the full check and that authority alone must work. No command uses it yet.
- **Fixed:** on macOS a certificate of an unknown authority, such as the production Caddy's, was reported as "cannot reach"; it is now named as not trusted, with the `--ca-file` advice.
- Difference from ADR-136 §8: through an `https://` proxy the authority is not fetched, because Go would not check the proxy either and would send it its password. `--ca-file` works there.
- A security review found the proxy fault and that a password in the address reached the second connection; both are fixed, with tests.
- Checks: `go test -race ./internal/cli/api/ ./internal/cli/` and `golangci-lint` on `internal/cli/...` pass on macOS; `GOOS=windows go vet` passes. Windows tests were not run.

## 2026-12-30 — The production Caddy hands out its authority's certificate (ADR-136 §1)

- `deployments/production/docker-compose.yml` answers `/install/ca.crt` with Caddy's root certificate, by a fixed answer that names this one file. Caddy drops the file's last newline; the certificate is the same. No command uses it yet.
- `skip_install_trust` is gone from the Caddyfile: with it, the real Caddy made an authority even with a certificate from elsewhere and would have handed it out. Caddy now adds its root to its own container's trust list when it uses its own authority.
- Known limit: a volume that once held an own authority (every server set up before this change) keeps its file, so such a server hands it out with a public certificate too. Nothing uses it.
- New `test/e2e/caddy_authority_test.go` tries the pinned Caddy (`MACHINARCHY_E2E_CADDY=1`), and CI runs it in the SQLite leg of the real-hosts job.
- Checks: `go test ./docs/` and the new container test pass on Docker Desktop for macOS; both failed first. The CI step has not run.

## 2026-12-30 — ADR-136 accepted: the CLI trusts a server's own authority by its fingerprint

- Accepted by the owner as proposed; nothing is built. With an IP address or an inner name, `login` would show the fingerprint of the certificate authority and ask, `--ca-fingerprint` would be for scripts, and `server init` would print it, so nobody copies `ca.crt` for the CLI. Caddy stays, the browser still warns, and the server gets no HTTPS of its own for now.
- Affected: `docs/adr/` (ADR-136, its row, the "Amended by" line in ADR-120).
- Checks: `go test ./docs/...` passes (ADR index and links, with the new file). That a connection does not bring Caddy's root certificate was read in the source of Caddy 2.11.9, not tried with a running one. No security review of the design.

## 2026-12-30 — The server knows the address for agents (162.2, ADR-135 §2)

- New `MACHINARCHY_AGENT_GATEWAY_URL`; else the host of `MACHINARCHY_PUBLIC_URL` (now read without mail too) with the port for agents. The answers for a new enrolment token and for the controller key carry it as `agentUrl`; `hosts add --agent` and `hosts enroll` use it, `--agent-url` still wins, and an older server changes nothing.
- The CLI and the web UI's agent steps warn about an address only the same machine reaches (upgrade notes).

## 2026-12-30 — The server makes the certificate of the agent port itself (162.1, ADR-135 §1)

- With agents on, the port always has TLS: a certificate signed by the controller signing key, valid 7 days, new every day and with a new signing key, private key in memory only. Production starts without certificate files, also with `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required`. Files, where set, stay for agents that do not offer `machinarchy-pinned` in ALPN.
- Plain text needs the new `MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT=true`, in development only (upgrade notes). New metric `machinarchy_agent_gateway_certificate_not_after_seconds`.
- No released agent accepts the certificate yet (agent 6.2 is not built). The e2e rotation without files skips with such an agent, CI's included.

## 2026-12-30 — Fixes after the review of 159.7 to 159.9

- A rule that cannot be resolved (a deleted group) counted as matching nothing, so the last saver paused and resumed it without any role there. It takes the role in the workspace now. The ADR rows 096 and 112 and the upgrade notes say what 159 narrowed.
- Checks: the new test failed first; `./internal/service` passes on SQLite, `golangci-lint` passes. PostgreSQL, race and containers were not run for this change.

## 2026-12-30 — The checks of the environment stay cheap (159.9)

- A member with a role in one environment paid one query for each host of a run on every output read and every second of a run stream (200 for the largest run). It is one query now (`HostEnvironments`), also for stopping runs, stored work and limited tokens.
- `files show` read and opened every version of a configuration for any reader. It reads the newest 100 and the answer says when older ones were left out (`olderVersionsLeftOut`, API and CLI).
- Checks, as recorded for the step: L2 pass, with 200 hosts, the most a run holds. The race detector was not run.

## 2026-12-30 — The only owner always types the name before a preparation (159.8)

- When `run ID --approve` could not list the members (rate limit, timeout), it took the workspace for one with two owners, and `--yes` answered for root. It now asks for the name whenever the list cannot be read; a script gives `--confirm NAME`.
- The script that prepares a host names other members of the group with `printf`, so a name with a backslash (`CORP\name`) stays whole.
- Checks, as recorded for the step: L2 pass; the container test passed on its third run, the first two timed out on a busy machine. The race detector was not run.

## 2026-12-30 — Pausing and resuming an assignment need the role, also from its last saver (159.7)

- Whoever saved an assignment last could pause and resume it after its host moved to production, or after they lost the role there, and so remove a freeze that an owner set. They now need the role on every host the rule matches; a rule that matches nothing stays theirs (`requirePauser`). Changing and deleting keep ADR-112 §2.
- ADR-131, ADR-132 and the threat model say this, and that readers see the user names of publishers.
- Checks, as recorded for the step: L2 pass. The race detector was not run.

## 2026-12-30 — Fixes after the review of 158.7 and 158.8

- With a full token, a host removed while the join looked at it answered 404, which stops the start script; it is 409 now. `join.md` says what a full token answers, and the upgrade notes name the 409 that became 403.
- Checks: the new test failed first; `./internal/service` and the join tests of `./internal/bootstrap` pass on SQLite, `golangci-lint` passes. PostgreSQL, race, HA and containers were not run for this change.

## 2026-12-30 — Checks of 158.7 and 158.8

- The index row of ADR-129 says what 158.7 and 158.8 changed.
- At cd803f28: `./internal/bootstrap` and `./internal/domain/...` pass with the race detector, the join tests also on PostgreSQL; `golangci-lint` and `make api-compat` pass. The whole repository's race run was made during the last fixes (from 46d9f7cd on): two tests failed on a busy machine (opening a database and a parse time limit) and passed in the second run. The PostgreSQL store tests pass. HA, a real cloud server, cloud-init and SELinux enforcing were not run.

## 2026-12-30 — A refused join says why in its own words (158.8)

- The 403 and 409 answers of `POST /api/v1/join` began with "resource revision conflict:", which the start script printed to the person running it. They now say only the reason.
- Checks: the start script ran in containers against a real server (Debian 13, Ubuntu 24.04, Rocky 9 joined; a rejoin with a new ed25519 key listed it as untrusted; an address held by a hand-added host was refused with 403 at once; a rebuilt Ubuntu server replaced its old host after 318 s on the 11th try, with the token full). The join tests pass on SQLite.

## 2026-12-30 — Joins racing for one address are asked to try again (158.8, security review)

- A host removed while a join was checking it (another join, an owner, `--forget-after`) gave 500 or 404, and 404 stops the start script. It is now 409. The 429 text no longer says "wrong tokens", since attempts at once are bounded for good tokens too.
- Security review of 158.7 and 158.8 (fresh context): no High or Medium. Left open, Low: silence is sampled only by join checks, so a host that answers between them can still be replaced after 5 minutes of join retries; a revoked, ended or full token is no longer slowed down (only unknown ones are, as planned); a silent host with a run waiting for approval answers 409, not 403.

## 2026-12-30 — The join script stops at an answer that will not change (158.8)

- `POST /api/v1/join` answers 403 with the reason where only an owner can change the outcome (another host has the address, the host there was edited or has relationships, the access entry is unusable); 409 now means "try again". The script already stops at anything but 409, 429 and 5xx, so scripts made with 0.63.0 gain this too.
- Checks: see the next entry.

## 2026-12-30 — A server that joins again is told which of its keys are not trusted (158.8)

- A join that matched a host by one shared key answered 200 and left a new key untrusted without saying so; the script reported success while the host could stay `HostKeyChanged`. The answer now has `untrustedHostKeys` and a `note` naming `machinarchy hosts trust NAME`. Nothing is trusted by it: anyone can read a public host key.
- Checks: the test failed first; the join tests pass on SQLite.

## 2026-12-30 — A join no longer replaces a host that relationships name (158.8)

- Replacing a host drops the relationships that name it, and an owner declared them. Such a host now stays, like an edited one, and the join is refused.
- Checks: the test failed first; the join tests pass on SQLite.

## 2026-12-30 — A join no longer replaces a host after one unanswered check (158.8)

- A host gives way to a new server at its address only when the checks made for joins got no answer from it for 5 minutes (an answer, or 2 minutes without a join asking, starts again), or its address presents the new server's key. One check could meet a server that was restarting. Schema migration 67 adds `join_hosts.silent_since` and `silent_seen_at`.
- Checks: the test failed first; the join tests pass on SQLite. The runs for all of 158.8 are recorded in its last entry.

## 2026-12-30 — Wrong join tokens no longer hold back a good one (158.7)

- `POST /api/v1/join` looks the token up by its hash before the wait. Only unknown tokens count against the client's network; a token that lets a server in never waits, so wrong tokens from a shared address (NAT, proxy) no longer stop it. Attempts at once stay bounded per network. A token that refuses still waits with the others, so it cannot be told from an unknown one.
- A full token answers like an unknown one whatever stands at the address (another host, the network rules), unless the join would add no host: the same server, or a host of its own that may give up its place.
- Checks: the new tests failed first; the join tests pass with the race detector on SQLite and PostgreSQL, `golangci-lint` and `make api-compat` pass. In a race run of `./internal/service` on a busy machine two timing tests failed (login timing, many assignments) and passed alone without race. The security review comes with 158.8.

## 2026-12-30 — Images and releases carry their license files

- **Added:** every image has `/licenses` with `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES.txt`; from the next release on, the same three files are attached to a GitHub release. Before, no download or image held a license, neither ours (Apache 2.0, section 4) nor those of the Go modules, npm packages and fonts in it.
- `scripts/release/third-party-notices.sh` makes the third file during the build, so it is not committed and cannot go stale. It fails for a module or package without a license file and for a platform that Go does not know. The licenses of the two vendored files (Scalar, the SecLists passwords) are now beside them.
- **Docs:** `upgrade-notes.md` names the change from MIT to Apache 2.0 in 0.63.0, and so do the release notes of 0.63.0 on GitHub (added by hand after the release).
- The release attests the three files with the binaries; they are not in `checksums.txt`. CI looks for them in all four images. The four upgrade notes of 0.63.0 no longer say "next after 0.62.0".
- Known limits: Scalar's bundle has packages of others inside, and only Scalar's own license is listed. A file of others copied into the repository without its license is not noticed.
- Checks: `go test ./...`, `make vet` and `make tidy-check` passed before the last small fixes. After them: the script's tests (now in `make test-hooks`), `make shellcheck`, `make fmt-check`, actionlint, `go test ./docs/...` and the password tests pass, and the four images were built and passed the new CI step. Not run: zizmor, `make lint`, `make smoke`, PostgreSQL, HA, race, and the release workflow itself (its license and checksum commands were tried by hand, the attestation was not).

## 2026-12-30 — Smoke test follows the new list of what is left after an import

- `scripts/smoke.sh` still expected `assignments allow-list web-nginx` after an import. For a host without the agent, `import` now prints `hosts prepare --for web-nginx --access ENTRY`, so the check expects that line. This failed CI on #255. `make smoke` passes locally.

## 2026-12-30 — One branch: phases 151, 158, 159, 161, the Apache license and main at 0.62.1

- The security fixes of 158 and 161 are in; no session has reviewed the latest of them yet.

## 2026-12-30 — Licensed under Apache 2.0

- The license changed from MIT to Apache 2.0 (`LICENSE`, `NOTICE`, the README, the website), for its patent grant and because it gives no right to the name or logo. Releases made before this stay under MIT.

## 2026-12-30 — Phase 158 put together with 151, 159 and 161

- The merge of the fourth branch. The join token routes are in the rights list (159). The three "what is new" lines in the web UI now name the join script, the copied server and "Can't connect".
- Checks: `go test ./...`, `golangci-lint` and the web type check and tests pass, and `make api-docs` changes nothing. The race detector, PostgreSQL, HA and containers have not run on the combined code; 161 and the fixes of the 158 review have had no security review.

## 2026-12-30 — Phases 151, 159 and 161 put together

- The merge of the three branches. `POST /api/v1/managed/hosts/{id}/trust-agent` (161) is in the rights list (159), and the code for it moved to `internal/service/managed_hosts_agent_trust.go`, because the two phases together passed the file size limit.
- Checks: `go test ./...` and the web type check and tests pass on the combined code. PostgreSQL, HA, containers and the race detector were not run on it; phase 161 has had no security review.

## 2026-12-29 — The checks that waited for Docker (151.3b to 151.3d)

- **Checks, on the code of `f22c7faa`:** `make test-postgres` (with `-timeout 40m`; the default 10 minutes ran out on a loaded machine), the `service` and `dispatch` packages on PostgreSQL, and the root executor container test (`RootExecutorService` in `test/e2e`, SQLite, agent v0.13.5) pass.
- **Not run:** the container test on PostgreSQL, a browser in both themes, a real server, the security review.

## 2026-12-29 — The public plan says what is built (151.3e)

- **Changed:** `docs/product/next.md` no longer lists the code at sign-in and prepared hosts as planned, says which parts of them are in 0.62.0, and has lines for a role in one environment (159) and servers that join by themselves (158). Rows M5 and M6 of `docs/product/product-vision.md` say the same. Planned work is described as planned.
- **Affects:** `docs/product/`.
- **Checks:** `go test ./docs/...`.

## 2026-12-29 — The last allow list of each host, and the finished `hosts prepare` command (151.3d)

- **Added:** after a look and after a prepare the server keeps the lines of the host's allow list and the time (migration 62, both engines). An import names only hosts that lack a line or of which nothing is known, with `machinarchy hosts prepare --for NAME --access ENTRY`; hosts with the agent get `assignments allow-list NAME`, and `plan`, `apply` and `hosts prepare --for` print their lines. The explanations of a missing root service or line name the command.
- **Limit:** the list only shows what is left; nothing is allowed or skipped because of it, and no API returns it. `ENTRY` stays a placeholder.
- **API:** `leftToDo` of an import gains `assignments`, `agent`, `agentAssignments`, `seen`; hosts of `allow-list` gain `agent`.
- **Affects:** `internal/domain/resource/`, `internal/store/`, `internal/dispatch/`, `internal/service/`, `internal/cli/`, `web/src/reasons.ts`, `docs/`, ADR-133.
- **Checks:** all Go tests with the race detector (the one failure, `TestLoginTimingDoesNotRevealAccounts`, is a timing test on a loaded machine and passes alone), golangci-lint, `make api-docs`, `make api-compat`, the web tests of configuration, app and results, and the type check.
- **Not run:** `make test-postgres` (Docker on this machine did not answer), a real server.

## 2026-12-29 — The only owner confirms a preparation with a fresh code (151.3b)

- **Changed:** a workspace with one owner can use `hosts prepare` (ADR-133 §5): the owner types the name of the host (or of the assignment, or the number of hosts) and a fresh code, for at most 10 hosts, not within 7 days after an owner was lost. It is recorded as `confirmed`, never as approved, and mailed when mail is set up. The audit event before the change now says `decision`, and `confirmed_by` instead of `approved_by` for a confirmation.
- **Checked three times:** the store, the credential authorizer and the dispatcher each ask `MayPrepareHosts`; `ApprovedBySecondPerson` stays false for a confirmation. An older replica refuses such a run.
- **Affects:** `internal/domain/`, `internal/service/`, `internal/store/resources/operations/`, `internal/secrets/`, `internal/dispatch/ssh/`, `internal/mailer/`, `internal/cli/`, `web/src/`, `docs/operator/`, `docs/user/commands.md`, ADR-133.
- **Checks:** all Go tests with the race detector (the one failure, a file over 600 lines, fixed and that test rerun), golangci-lint, `make api-docs` and `make api-compat`, web tests (531; 2 of `shortid.test.tsx` timed out in the full run on a loaded machine and pass alone) and type check.
- **Not run:** `make test-postgres` and the container test (`test/e2e`, extended with the only owner's preparation; it only compiles): Docker on this machine did not answer. A browser in both themes, a real server, a security review.

## 2026-12-29 — `hosts prepare` names the other accounts that may use the root service (151.3c, finding 12)

- **Fixed:** when a host's access entry got another user name, the old login stayed in `machinarchy-exec` and nothing said so. After a preparation or a removal the host's result now lists every other member as `otherLogins`. They are not taken out.
- **Affects:** `internal/hostaccess/executor/`, `internal/dispatch/ssh/prepare.go`, `docs/operator/`, ADR-133 notes.
- **Checks:** Go tests with the race detector of `internal/hostaccess/executor` and `internal/dispatch`. Not run: the container test on a host with systemd, a security review.

## 2026-12-29 — `machinarchy files` (159.4)

- **Added (ADR-132 §2):** `GET /api/v1/managed/files` and `/files/entry?path=`, and `machinarchy files [--host NAME]` and `files show PATH`. One line for each path and configuration with the version in each environment, the hosts and the last check; `show` adds the versions in which the file changed, with who and the commit, and the newest text. Readers get no text. Everything is read from configurations, assignments and checks; no migration.
- **Not in it:** the pages of the web UI.
- **Affects:** `internal/service/managed_files.go`, `managed_file_history.go`, `managed_services.go` (one field), `internal/transport/http/v1/managedresource/`, `internal/cli/`, `docs/api/`, `docs/user/commands.md`.
- **Checks:** `go test ./...` passes; `make lint` 0 issues; `make api-docs`. With 200 checked assignments the list answered in 0.55 s on SQLite. Negative tests: readers get no text, unknown host, path and cursor, no principal. `make test-postgres` not run (Docker did not answer); security review not run.

## 2026-12-29 — `machinarchy rights` (159.3)

- **Added (ADR-131 §4):** `GET /api/v1/rights` and `machinarchy rights [WHO] [--env NAME]`. A signed-in owner sees every member and working API token with the role that counts in each environment and where it comes from; everybody else, and any token, sees only their own line. The list of what each role may do now names every route that needs a sign-in, and both authorization matrices are checked against it.
- **Not in it:** the page Members in the web UI. Tokens limited to environments or to imports cannot call the route.
- **Affects:** `internal/domain/`, `internal/service/rights_service.go`, `internal/transport/http/v1/rights/`, `internal/cli/`, `docs/api/`, `docs/user/commands.md`. No migration.
- **Checks:** `go test ./...` passes after the two CLI command lists were given `rights`; `make lint` 0 issues; `make api-docs`. Negative tests: others’ lines, scoped and unknown values, no sign-in. `make test-postgres` not run (Docker did not answer); security review not run.

## 2026-12-29 — People see their own rights (159.2)

- **Added (ADR-131 §3):** `GET /api/v1/me` has `environmentRoles`; `whoami` says "reader, and operator in staging"; a request refused because of a signed-in person's role says what is missing and who can help. One list in `internal/domain/rights.go` names what each role may do and on which routes; a test holds it against both authorization matrices.
- **Changed:** the web UI asks one helper (`web/src/may.ts`) instead of `me.role`: run, configuration and assignment buttons are on with the operator role in one environment; output is announced by the run's own hosts. The server still decides every request.
- **Unchanged:** refusals to API tokens, and results that list refused items of a batch, keep their old text.
- **Checks:** `go test ./...`: all pass, except that `internal/service` failed once on a loaded machine and passed when run again; `make lint` 0 issues; web `tsc` and 532 tests pass; `make api-docs`; checked in the browser as reader, operator in staging, operator and owner. No PostgreSQL run.

## 2026-12-29 — A role in one environment covers the work there (159.1, takes in 147.9)

- **Changed (ADR-131 §2):** a member who is operator in an environment can now plan, see what would change, apply, roll out, pause, promote and go back there, and read the arguments, output and export of runs there. Each needs the role in the environment of every host concerned, as it is now; a host that is gone leaves it to the workspace role. With the role somewhere they can make, check and publish configurations and read run templates and workflows in full. **People with such a role can do more after the upgrade** (upgrade notes).
- **Added:** approving a held config apply is refused when whoever asked for it may no longer run on its hosts.
- **Unchanged:** deleting configurations and writing templates, workflows, groups and relationships need the workspace role; secrets, approvals and members stay with owners; tokens limited to environments get nothing new. `hosts explain` and an assignment's item explanation still show plan changes only to the workspace role.
- **Affects:** `internal/service/` (new `environment_work.go`), both environment matrix tests, `docs/user/commands.md`, `docs/operator/`. No migration, no new route.
- **Checks:** `go test ./...` and `make lint` pass. `-race` on `internal/...` passes; five packages hit time limits on a machine with a load average near 370 and passed when run again (four with `-timeout 40m`). Not run: `make test-postgres` (Docker did not answer) and a security review in a fresh session.

## 2026-12-30: Every passed-over lease is logged; the stolen-key case is documented (roadmap 161, security review finding 3)

- **Added:** a warning with `agent_id`, `address` and `other_address` for each renewal that names a passed-over lease (migration 63 gains `orphan_marked_at`).
- **Documented:** the threat model says that a deliberate holder of an agent key who renews rarely, naming a made-up lease, is not noticed, leaves no such log line and can receive queued work and secrets. No rule was made stricter.

## 2026-12-30: `hosts trust` settles only the machine that was shown (roadmap 161, security review finding 2)

- **Fixed:** the request carried only the host's revision, so whoever renewed at that moment was trusted. It now names `agentId` and `expectedAddress` and is refused (409) with the current address when they differ. The agent list has `canSettle`; until it is true the CLI and the host page show both addresses and offer neither, and the page reads them again every 5 s. Machines behind one NAT address still look alike.
- **Checks:** contract, service, CLI and web tests; `make api-compat`.

## 2026-12-30: Three or more copies of an agent are noticed (roadmap 161, security review finding 1)

- **Fixed:** the server kept one passed-over lease, so three machines renewing in turn were never noticed, and `hosts trust` could end a detected state while three still renewed. It now remembers the last 32 (up to 33 machines; more only by chance), and each counts once. The unreleased migration 63 changed: `orphan_lease_id` is `orphan_lease_ids`.
- **Checks:** contract tests on SQLite for 2, 3, 4, 33 and 34 machines and `trust` with three renewing.

## 2026-12-29: A wrong clock is called a wrong clock (roadmap 161.7)

- **Added:** a renewal refused for the agent's clock, signed by a known agent that is not revoked, is kept (only while the agent holds no live lease, at most once a minute) and the host says `AgentClockWrong` with how far it is off and how to set it. The refusal is unchanged; the server's time is in the gRPC trailer `machinarchy-server-time`, not a protocol field, because agents refuse unknown fields. Migration 63 (unreleased) gains two columns.

## 2026-12-29: The status of a host follows its agent (roadmap 161.6)

- **Changed:** a host is checked as soon as its agent comes back after its lease ran out, and within 15 seconds after a lease ends (one server looks). `AgentDisconnected` counts as `unreachable` in the metric, the CLI ("cannot connect") and the web UI. For one lease time after a start, a ready agent host is not called gone.

## 2026-12-29: An owner settles a shared agent identity (ADR-134 §3, roadmap 161.5)

- **Added:** `POST /api/v1/managed/hosts/{id}/trust-agent`, `hosts trust NAME` on a host with the agent and a form on the host's page. Only an owner in a login session; only when one machine alone has renewed for ten minutes (a gap longer than its lease starts the ten minutes again); the refusal names both addresses; audit `agent.identity_trusted`. A copy that comes back is noticed again.
- **Changed:** `GET /api/v1/agents` shows `sharedSince`, `address` and `otherAddress` while an identity is shared. SSH hosts are trusted as before.

## 2026-12-29 — An agent identity ends with its host (161.4, ADR-134 §5)

- **Changed:** `hosts remove`, and another machine taking a host's place, revoke the agent in the same transaction (audit `agent.revoked` with host and reason). The same machine joining again keeps its identity. No `catalog.remove` is queued for a revoked agent; its catalog shows `removed`.
- **Added:** `hosts revoke-agent --agent-id ID` without a NAME, and `--unused`; `unused` in `GET /api/v1/agents`. The texts of `hosts remove` and `revoke-agent` say what happens and what to do next.
- **Upgrade:** removing and adding a host now means joining it again. Nothing is revoked by the update. Development agents of the shared token that joined before this update cannot be told apart and are listed by `--unused`.
- **Affects:** `internal/store/`, `internal/cli/`, `internal/transport/http/v1/agents/`, `docs/`.
- **Checks:** Go tests of store, services, gateway, CLI and HTTP on SQLite; the end-to-end copied agent (the copy stops after the rejoin, the agent of a removed host stops). Not run: PostgreSQL (Docker did not answer), the security review.

## 2026-12-29 — Two machines with one agent identity are noticed and get no work (161.3, ADR-134 §1 and §2)

- **Added:** each lease renewal is compared with the lease it names (one `UPDATE`, so also with several servers). A passed-over lease named twice within eight heartbeats means two machines. Then no stream, command, secret or signed catalog goes out; results of work under way are still taken; renewals go on.
- **Added:** new runs, templates, schedules, plans, applies and rollouts for such a host are refused at once (409 `agent_on_two_machines`). The host says `AgentOnTwoMachines`, since when and from which addresses (CLI, web UI, API); audit `agent.shared_identity`. Migration 63.
- **Upgrade:** where two machines share an identity today, both stop getting work after the update. An owner settles it by installing the agent anew; the one-command ways come with 161.4 and 161.5.
- **Known limits:** addresses are the ones the server sees (a load balancer's own behind one). A copy that runs only while the original is off is not noticed.
- **Affects:** `internal/store/`, `internal/agentgateway/`, `internal/transport/`, `internal/service/`, `internal/hostaccess/`, `web/`, `docs/`.
- **Checks:** Go tests of the touched packages on SQLite; the end-to-end copied agent (agent v0.13.5, noticed after 10 s); 531 web tests (under machine load only with longer timeouts) and the type check; golangci-lint; `make api-compat`. Not run: PostgreSQL, the two-server scenario (`test/ha`) and the race detector (Docker did not answer, or later), a browser, the security review.

## 2026-12-30 — ADR-129 states what the address check misses (security review F5)

- **Docs only:** hosts registered by name are not compared with a joining server's address, and two tokens joining from one address at once can both make a host. The record said any other host is refused. No code change.

## 2026-12-30 — A join rechecks the token's maker and environment (security review F6)

- **Fixed:** a token of up to 90 days kept admitting servers after its maker lost ownership, or after its environment was protected. Such a join is now refused like a wrong token. New column `join_tokens.protection_confirmed`, added to the unreleased migration 64.
- **Upgrade note:** a development database that already ran migration 64 of this branch has to be recreated.
- **Checks:** new tests failed first, then pass (SQLite).

## 2026-12-30 — A join takes one forwarded address only (second review, F4)

- **Fixed:** a caller inside a trusted range could put an address of its choice before its own in `X-Forwarded-For`, through the proxy. A join with more than one forwarded address is now refused; the outer of two proxies has to overwrite the header.
- **Known limit:** a caller inside a listed range that connects itself still cannot be told from a proxy.
- **Checks:** tests failed first, then pass (SQLite).

## 2026-12-30 — `--forget-after` holds when most watched hosts are silent (second review, F2)

- **Fixed:** one host that answered was enough to remove every silent host, so a broken route to a site deleted it. Now nothing is counted while three or more watched hosts, and more than half of them, are silent.
- **Known limits:** after a large scale-down the gone hosts stay until removed by hand or others join; an outage of a smaller part is not noticed.
- **Checks:** a new test failed first, then passes (SQLite).

## 2026-12-30 — Hosts are checked at the moment of a removal (second security review, N1)

- **Fixed:** a join and `--forget-after` trusted a stored probe at most 15 minutes old, while check intervals may be days: a rebuilt server could not join, and forgetting stalled. Both now check the host themselves, with nothing stored. The job moved to the Control Manager's setup, which builds the checks.
- **Checks:** new tests failed first, then pass (SQLite).

## 2026-12-30 — Container and HA checks for server join

- **Checks:** the start script on Debian 13, Ubuntu 24.04 and Rocky Linux 9 containers passes (first and second run, owner and mode, SSH login with the key, planted links in `.ssh` leave their targets unchanged). Not covered: starting the SSH server through systemd, SELinux enforcing, a cloud-init run. `make test-ha` passes through NATS and RabbitMQ; through database delivery all scenarios passed, but the load profile once got 503 (PostgreSQL connection refused, cause unknown) and passed when rerun alone.

## 2026-12-29 — The join tests run on PostgreSQL

- **Fixed (tests only):** their probe results were written without the host lease, which PostgreSQL requires.
- **Checks:** `internal/bootstrap` and `internal/store/...` pass on PostgreSQL 16.

## 2026-12-29 — A join no longer believes a forwarded address it cannot trust (security review F4, ADR-129)

- **Fixed:** with a trusted range that also held servers, a token holder could name any host address with `X-Forwarded-For`. `POST /api/v1/join` now answers 400, naming `MACHINARCHY_TRUSTED_PROXIES`, when the header comes from an unlisted peer or the address found is inside the list.
- **Known limit:** a caller connecting from inside a listed client range can still name an address outside the list. The list has to name proxies only (documented).
- **Checks:** tests failed first, then pass (SQLite). PostgreSQL not run for this entry.

## 2026-12-29 — The start script no longer writes as root into the login's home (security review F3)

- **Fixed:** for an account that was there already, `authorized_keys` was written and `chown`ed as root, so its holder could plant a symbolic link and take over any file. All of it now runs as that account through `su`; the key goes on standard input.
- **Checks:** a test that runs the script with stand-in system commands failed first, then passes; `sh -n`, `dash -n`, shellcheck. Not run on Debian, Ubuntu or Rocky, including a planted link: the images are not on this machine.

## 2026-12-29 — `--forget-after` holds when the network is down (security review F2, ADR-129)

- **Fixed:** a network failure of the server itself removed every watched host, and a live server with a failing SSH handshake, or a credential that could not be used, counted as silent. Now nothing is counted while no SSH host answered in the last 15 minutes (`machinarchy_join_forget_held_total`), and the `Reachable` condition says `HandshakeFailed` or `NotDialed` (new reasons), neither of which is silence.
- **Known limit:** an outage of only part of the server's network is not noticed. With `sshHostCheckSeconds` far above 15 minutes, answers may be too old and forgetting waits.
- **Checks:** new tests failed first, then pass (SQLite). PostgreSQL and HA not run.

## 2026-12-29 — A join no longer removes a live host (security review F1, ADR-129)

- **Fixed:** a join from the address of a host of the same token deleted that host whenever the host keys differed, so two servers behind one address removed each other. Now a shared key means the same server, and replacement needs an unchanged host that a probe of the last 15 minutes shows gone, or whose address presents the joining key; else 409. The start script tries 30 times instead of 6.
- **Checks:** new tests failed first, then pass (SQLite). PostgreSQL not run.

## 2026-12-29 — Silent servers are forgotten (158.4, ADR-129)

- **Added:** `--forget-after` (API `forgetAfterSeconds`, 1h to 90d) on a join token. A job (`join-forget`, every 15 minutes) removes a host that came in with the token and has not answered for so long, audited as `resource_host.forgotten`; metrics `machinarchy_join_hosts_forgotten_total` and `_join_forget_failures_total`.
- **Rules:** only no answer counts (timeout, refused connection, unknown name, connection failed): a refused login or changed key is an answer, and a probe that could not be made says nothing. Only a probe at most 30 minutes old counts, and a pause between passes longer than that adds nothing, so downtime forgets nobody. A host that changed since it was read, or has unfinished runs, stays.
- **Known limit:** when Machinarchy loses its own network for longer than the limit, the silent hosts of such tokens are removed.
- **Checks:** forgetting, downtime and API-limit tests and the CLI flag test failed first, then pass (SQLite).

## 2026-12-29 — `hosts join-tokens` and the start script (158.3, ADR-129)

- **Added:** `machinarchy hosts join-tokens` (list), `create` (prints a POSIX start script for Debian, Ubuntu, Rocky; standard error lists the assignments and schedules the servers will get and warns about their target limits) and `revoke`. New page `docs/user/join.md`; What's new line.
- **Added:** join tokens answer `warnings` (`ends-soon` within 7 days, `full`, `refused`), creation answers `reaches`; metric `machinarchy_join_tokens_needing_attention{reason}`.
- **Known limits:** rules that pick by name or facts are not listed. The script has not been run on Debian, Ubuntu or Rocky (Docker did not answer); only `sh -n`, `dash -n` and shellcheck on a rendered copy.
- **Checks:** new CLI, domain, metric and API tests failed first, then pass (SQLite); `go test` of `./internal/{bootstrap,service,cli,controlmanager,domain,transport}/...`, golangci-lint on changed areas, `make api-docs`, web `news` test and Prettier. PostgreSQL, race, e2e not run.

## 2026-12-29 — A new server can join over SSH (158.2, ADR-129)

- **Added:** `POST /api/v1/join`, without sign-in. With a join token and its public SSH host keys a server becomes a host of the token's environment, tags and access entry, at the address the request comes from, port 22, with those keys trusted. Host, keys, place in the token and audit events are one transaction.
- **Rules:** the same server again adds nothing; new keys at the same address replace the host of the same token; any other host there refuses; a taken name gets an ending. Unknown, full, over and revoked tokens get the same 401; wrong ones are slowed down per client network.
- **Limitations:** no CLI yet (158.3). A host added by hand with a DNS name is not matched by address.

## 2026-12-29 — Join tokens can be made, listed and revoked (158.1, ADR-129)

- **Added:** `POST`, `GET` and `DELETE /api/v1/agents/join-tokens`, for an owner in a login session. A token has a name, environment, tags, SSH access entry, a limit of 1 to 200 hosts and an end (24 hours, at most 90 days). Only the hash of its secret is kept. A protected environment has to be named. Migration 64 adds `join_tokens` and `join_hosts`.
- **Limitation:** nothing can join with a token yet (158.2). An entry for the agent is refused.

## 2026-12-29 — CI reads the agent version from a repository variable

- **Changed:** `AGENT_REF` in `ci.yml` is the repository variable `MACHINARCHY_AGENT_REF`, with `v0.13.5` when a run has none. A new agent release no longer needs a change to `ci.yml`. The `test` job prints the ref and commit it checked out.
- **Reverses part of step 118.2:** the agent is no longer pinned to a commit in the file, by the maintainer's decision. A new release, or a moved tag, can change what a run builds.
- **Affects:** `.github/workflows/ci.yml`, `.github/WORKFLOWS.md`.
- **Checks:** actionlint 1.7.12 on all workflows. Not run: zizmor (not installed, so `make lint-workflows` stops at once) and CI itself.

## 2026-12-29 — Ten findings of the review of #251 are fixed (151.3, 157.9c, 104.3b)

- **Fixed, `hosts prepare` (ADR-133):**
  - `--remove` kept the allow list only when it had lines written by hand; comments alone were deleted. Now they keep it too.
  - Two runs on one host could overwrite each other's list. The script now holds a lock, `/run/machinarchy-prepare.lock`, and needs `flock`.
  - The approver did not see which login uses `sudo`. The run now holds the access entry's name, login and revision (`access` in the API), the CLI and the web UI show them, and nothing is sent when the entry changed since.
  - `run ID --approve --quiet` asked without showing the lists. It shows them now.
  - `hosts prepare` did not notice when something other than the shown lists was stored. It now says so, shows what was stored and names the command that cancels it.
  - More groups, files and folders are marked as leading to root. More characters that cannot be seen are refused in lines and spelled out in the CLI and the web UI.
- **Fixed, imports with a token limited to environments (ADR-128 §7):**
  - It could not import again once an assignment of its import named a host outside its environments.
  - It could tell an import that somebody else saved and that holds nothing from a free name. Both answers are now "taken" where it may not see the import.
  - The list of imports read each import on its own; it now takes a few queries, however many there are.
- **Fixed, the only owner's confirmation (ADR-123 §6):** the owners were counted before the code was checked, so one added or removed in between was not noticed. The store counts them again in the transaction of the confirmation, for runs, rollouts, workflow runs and enforcement, and refuses with a conflict.
- **Known limits:** a limited token can still test whether a configuration name is in use and which versions it has ([threat model](../../operator/threat-model.md#import-files)). A former login of a host stays in the group `machinarchy-exec`. The only owner still cannot confirm a prepare.
- **Upgrade:** a run of `hosts prepare` that waits for approval, and whose lists this version works out differently, does not start; ask for it again.
- **Affects:** `internal/domain/resource/`, `internal/hostaccess/executor/`, `internal/dispatch/ssh/`, `internal/service/`, `internal/store/`, `internal/cli/`, `web/src/run/`, `docs/`.
- **Checks:** all Go tests without `test/` on SQLite; `store` and `service` on PostgreSQL 16, with the database in memory; the race detector on the tests of these areas; 530 web tests and the type check; golangci-lint, `make fmt-check`, shellcheck, the API compatibility check, docs tests. The script tests also ran in a container with a real `flock`. The tests for the lock on a host, the only owner and the lock on the members failed without their fixes. Not run: the end-to-end tests on real systemd hosts, HA, the new texts in a browser, and CI.

## 2026-12-29 — Two corrections after the review of #251

- **Fixed (docs):** `docs/operator/maintenance.md` said that the server never runs `VACUUM` by itself. It does so once, after migration 58 encrypted the configurations. The page now says so and links the upgrade notes.
- **Fixed (tests):** `TestResetSecondFactorCommand` failed in a shell that sets `MACHINARCHY_OPERATOR_TOKEN`. It now sets that variable and the database engine itself, so the shell cannot lead the command to another key or database.
- **Affects:** `docs/operator/maintenance.md`, `internal/bootstrap/second_factor_test.go`.
- **Checks:** `internal/bootstrap` on SQLite in the shell where the test had failed, and the test alone with the engine set to `postgres` there; the docs tests; golangci-lint on the package. Not run: the race detector, PostgreSQL and CI.

## 2026-12-29 — A write on SQLite waits for another process instead of failing at once

- **Fixed:** a transaction that read before it wrote failed at once with `database is locked` when another process was writing to the same SQLite file; the busy timeout does not hold there. Transactions now take the write lock when they begin (`_txlock=immediate`), where SQLite does wait. Read-only ones do not take it.
- **Who saw it:** `Real systemd Hosts (containers, sqlite)`, whose test writes to the database of the running server. A command that opens the database beside the server, such as the reset of a second factor, could fail in the same way.
- **Affects:** `internal/store/sqlite/`.
- **Checks:** a new test with two connections, which failed with the same error before the fix; the package under the race detector; `store`, `service` and `bootstrap` on SQLite; the root executor end-to-end test on SQLite on a Mac; golangci-lint on the package. Not run: PostgreSQL, which this does not touch, and CI.

## 2026-12-29 — The store race tests no longer run into the 10-minute limit

- **Fixed (tests):** `Race tests (store)` timed out in `internal/store`, for the same reason as `internal/bootstrap` before. The package now uses cheap password hashes too. It was already slow on `main` (317 to 517 s), so this adds room, not a guarantee.
- **Affects:** `internal/store/main_test.go`.
- **Checks:** `go test -race` on the package with SQLite and PostgreSQL 16 on a Mac: 724 s before, 479 s after. `TestRestoreExercise` was left out of the second run: its PostgreSQL half needs a `pg_dump` 16, and this machine has 15. Not run: the time in CI.

## 2026-12-29 — The root executor end-to-end test makes its second owner with a fresh code

- **Fixed (tests):** both `Real systemd Hosts` jobs failed with `make owner: 403`. Making an owner takes a fresh code (ADR-123), and the test sent none. It now gives the first owner a second factor and sends a code with the role change.
- **Not changed:** the server still refuses without a code.
- **Fixed (tests, not new in this PR):** a test could ask for a config plan while the drift checker's own plan of that assignment was running, and failed on the 409. The tests now wait and ask again.
- **Affects:** `test/e2e/`.

## 2026-12-29 — The race tests no longer run into the 10-minute limit

- **Fixed (tests):** `Race tests (rest)` timed out after 10 minutes in `internal/bootstrap`. #244 raised the bcrypt cost from 10 to 12, and these tests sign in many times, which is slow under the race detector. They now use the lowest cost, through `service.UseCheapPasswordHashesInTests` in a `TestMain`.
- **Not changed:** a server still hashes with cost 12, which a new test in `internal/service` holds. The function panics outside a test binary.
- **Affects:** `internal/service/password_hash.go`, `internal/bootstrap/main_test.go`.

## 2026-12-28 — Phases 104, 151 (first part), 156 and 157 are brought together

- **Changed:** the four branches are merged on top of `main`. The key rotation covers the keys of second factors and the sealed texts of configurations and imports; reading a standing approval joins the transaction of an import; `web/src/news.ts` has one line each for two-factor sign-in, the import and inviting people.
- **Fixed (tests):** the upgrade test of the encryption expects schema 57 after a refused start, because migration 57 (second factors) comes before it. The tests of the only owner's confirmation ask for a preparation through `PrepareHosts`, since `executor.prepare` is no task to submit any more. `scripts/smoke.sh` passes shellcheck.
- **Affects:** `internal/store/`, `internal/service/`, `internal/dispatch/`, `web/src/run/Approval.tsx`, `scripts/smoke.sh`, `docs/`.
- **Checks:** on the merged code: all Go tests without `test/` (SQLite); `store`, `service` and `bootstrap` on PostgreSQL 16; 529 web tests, the type check and the demo build; lint, shellcheck, `make api-compat`, `make smoke`, docs tests. Not run on the merged code: the race detector, end-to-end, HA and container tests (CI runs them), and the merged pages in a browser.

## 2026-12-28 — An import looks for similar names only for its first mistakes (157.9c; ADR-128 §9)

- **Fixed:** "Did you mean" after an unknown name under `requires`, and after an unknown environment, access entry or configuration, is looked for at most 50 times for one file, as many as an answer lists. Further mistakes come without the suggestion. The comparison itself stops where two words are too different, with the same answers as before.
- **Affects:** `internal/domain/importfile/`, `internal/service/managed_import*.go`.
- **Checks:** failing tests first (a file of 28 configurations in `TestParseIsQuick`; 200 lines against 5,000 names); the comparison against the old one on 3 million random pairs; tests of the changed packages; golangci-lint. The race detector and PostgreSQL for imports run on this commit.

## 2026-12-28 — The reader of import files counts `requires` before it reads them (157.9c; ADR-128 §2)

- **Fixed:** a configuration with more than 256 `requires` in all is refused before each of them is compared with the items. The time limit of `TestParseIsQuick` leaves room for the race detector, under which it had failed.
- **Checks:** tests of the package with and without the race detector; golangci-lint. PostgreSQL (store, service, bootstrap) passed on the commit before; e2e and HA run next.

## 2026-12-28 — The API description does not name an internal field (157.9c)

- **Changed:** one comment in `internal/domain/authorization.go`, so that `make api-docs` changes nothing. No change in behavior.
- **Checks:** `make api-docs`, without a difference; tests and golangci-lint of the package.

## 2026-12-28 — The reader of import files checks its limits before the work (157.9c; ADR-128 §2)

- **Fixed:** too many hosts, other things or items, a list of items over 256 KiB, a text over 32 KiB, content over 48 KiB in one configuration, more than 16 `requires` and more than 50 names in `targets` are refused before they are read any further. A named file is read once, however many configurations or items name it. `configs create`, `publish` and `validate` use the same reader.
- **Changed answers:** with too many entries only that is said, and not each mistake inside them. A mistake in a file of items that several configurations name is said once.
- **Affects:** `internal/domain/importfile/`.
- **Checks:** failing tests first (`TestParseIsQuick`, twelve files of the allowed size, each answered in under half a second here); 30 seconds of `FuzzParse`; tests of the changed packages and of the import service on SQLite; golangci-lint. PostgreSQL, the race detector, HA and e2e run next, on this code.

## 2026-12-28 — Stored work of an API token keeps the token's limits (157.9c; ADR-111 §5 and §6)

- **Fixed:** what acts later in the name of an API token (enforcement, catalogs, rollouts, workflow runs, schedules) now has the environments and the purpose of that token, each role capped by what its creator holds now, as its requests have. A token whose environments were all deleted reaches nothing.
- **One rule:** requests and stored work take the environments of a token from the same function, `domain.TokenScope`. The stored token says whether it was made with a list (`EnvironmentScoped`), so an empty list is not read as "everywhere". No migration.
- **Unchanged:** a drift check still judges the person and not the token (ADR-112 §4); it changes no server.
- **Affects:** `internal/service/managed_schedule_fire.go`, `internal/domain/authorization.go`, `internal/store/accounts/`, `docs/operator/threat-model.md`.
- **Checks:** failing tests first, with a member and a token side by side; tests of the changed packages on SQLite; golangci-lint. PostgreSQL and the race detector run after the next fix, on both together.

## 2026-12-28 — `hosts prepare`: findings of the security review (ADR-133, 151.3)

- **Fixed:** the audit event of `executor.prepare` always holds the SHA-256 of the added lines, the dropped lines and the assignments (`added_sha256`, `dropped_sha256`, `assignments_sha256`). It holds the text too when that fits whole; it is no longer cut.
- **Fixed:** the login that gets or loses the root service is part of what is approved. The run stores it with the revision of the host's access entry, and the CLI and the web UI show it. A host whose access entry changed since is refused with the new error class `login_user_changed`, before anything is sent. A preparation made by an earlier build of 151.3 cannot run any more.
- **Fixed:** when a host's list changes while the host is being prepared, the run ends with the new error class `allow_list_changed_late`. It says that the list was left alone and that the program, the key or the service may already be changed. Before, it said that nothing was written.
- **Fixed:** a new line with invisible characters is refused, such as zero-width or right-to-left marks. In lines that a host has already, the CLI shows them as `\u{200b}` instead of leaving them out, as the web UI does.
- **Checks:** each fix has a test that failed before it. Passed: the container test on systemd hosts on SQLite and PostgreSQL, now also with a list that changes during a preparation; `service`, `bootstrap` and `dispatch` on PostgreSQL; the race detector on the changed packages (of `service` only the tests of preparing and approving); 502 web tests; lint, `api-compat`, govulncheck. Not run: a real server, the whole Go suite with the race detector, gosec on its own.

## 2026-12-27 — Decided: one agent identity for one machine (ADR-134), and joining with one paste (ADR-135)

The owner asked how the server and the agent work together, what is missing for good practice, and whether files that the server sends should be packed.

- **Decided (owner):** ADR-134. When a machine is copied with its agent, both machines use one identity and nobody notices. The server will notice it within seconds and give neither of them work until an owner has settled it. When the other machine is gone, an owner lets the host go on by typing its name. Removing or replacing a host ends the identity of its agent, and whoever joins gets a new key.
- **Decided (owner):** ADR-135. The server makes the certificate of the agent port itself, signed with the key that agents know already, knows the address for agents, and hands out the installer and the agent. One paste brings a machine in, says how it ended, and can bring the lines for the root service, without a second owner. New installations have agents on, at port 9443.
- **Found on 0.60.0 with agents 0.13.5:** a copy of a server got 10 of 12 jobs and an approved change, and the record named the original. An agent goes on after `hosts remove`, and the CLI cannot revoke it then. After `revoke-agent` a new token does not bring a machine back.
- **Measured:** the agent has 13.2 MB, 5.3 MB as released with gzip and 4.4 MB with zstd; from 0.13.4 to 0.13.5 only 0.3 MB differ. Hosts over SSH get it packed already. Of eight fresh Linux systems six can unpack gzip and one zstd. The files of the web UI are not packed: 645 KB, 180 KB with gzip.
- **Added (docs):** `docs/product/next.md` has a line for each.
- **Tried in throwaway copies of `main`:** both parts together, with agents in containers, an agent 0.13.5 and a server 0.60.0. The rule for copied machines also with 500 agents on a very bad network: no false alarm.
- **Not changed:** the code. Nothing of this is built.
- **Affects:** `docs/adr/`, `docs/product/next.md`.
- **Checks:** docs tests. What the ADRs say about today was read in the code or tried. Not tried: a real cloud, arm64, SELinux, several servers at once.

## 2026-12-27 — The only owner confirms a held change with a fresh code (ADR-123 §6, 104.3b)

- **Added (server):** in a workspace with one owner, that owner can release a held run, rollout stage, workflow run or step, or enforcement with a code in `Machinarchy-Code`: their own change, or one of an account they set up in the last 7 days. It uses the existing approve routes. A second owner, an API token, a recovery code or no second factor: refused as before.
- **Security:** for 7 days after an owner was removed or lost the role the only one left cannot confirm. The server knows only the losses since this version. The code is used up after every other check has passed.
- **Never called an approval:** the decision is `confirmed`, with a note that says why it was theirs to make, in the run, the API, the CLI and the web UI, and the audit events are `operation.confirmed`, `workflow.run_confirmed`, `config_assignment.rollout_confirmed` and `config_assignment.enforcement_confirmed`. A rule that asks for a second person does not accept it.
- **`hosts prepare` stays with a second person:** the service refuses to confirm it, and the dispatcher and the credential check refuse a confirmed one (ADR-133).
- **Changed (CLI, web UI):** both ask for the code where the only owner has a change to confirm. The web UI also lets them cancel their own waiting run there.
- **Schema:** migration 57 also gets the decision `confirmed` and its note, for both databases.
- **Affects:** `internal/domain/`, `internal/service/`, `internal/store/`, `internal/transport/http/`, `internal/cli/`, `web/`, `docs/`.
- **Checks:** build, vet, lint, `make api-docs`, `make api-compat`, all 521 web tests, the race suite, the store and HTTP tests on PostgreSQL, and `make test-ha` with all three engines passed. In the race run seven tests stopped at time limits or measured times on a busy machine; each passed when run again. Confirming a run was looked at in a browser, also on a phone-sized screen; the forms for rollouts, workflow runs and enforcement only by their tests. A security review of the diff found nothing to change. Not run: end-to-end tests.

## 2026-12-27 — Dangerous changes need a fresh code from the authenticator app (ADR-123 §5, 104.7)

- **Security (server):** turning execution on, allowing a new program or argument template, wider SSH network rules, going back to a revision with either, giving the owner role and removing another member's second factor need a code in the header `Machinarchy-Code`. Without it the answer is 403 `fresh_code_required` and nothing has changed. A code covers one request; a recovery code is refused and not used up; wrong codes count as at sign-in.
- **How it is decided:** `runtimeconfig.Widens` compares the lists as written. Only an entry less in an allow list that does not become empty, an entry more in the deny list, or a switch turned off is narrower. A test fails when a new setting under `ssh` or `operations` is not listed there. A server part that is started without the check refuses to widen.
- **Not covered, on purpose:** the settings and the owner of a first start, and `reset-second-factor` on the server.
- **Changed (CLI):** the commands ask for the code on a terminal, up to three times, and send the request again. Without a terminal they stop with a clear message; there is no flag for a code.
- **Changed (web UI):** the dialogs for a new owner and for a lost phone ask for the code, or say where to set up a second factor.
- **Affected owners:** an owner without a second factor cannot make these changes until they set one up; see the upgrade notes.
- **Affects:** `internal/domain/`, `internal/platform/runtimeconfig/`, `internal/service/`, `internal/transport/http/`, `internal/cli/`, `web/`, `docs/`.
- **Checks:** build, vet, lint of the touched packages, `make api-compat`, all 513 web tests, the race suite, and the store and HTTP tests on PostgreSQL passed. In the race run 19 HTTP tests stopped at their time limits while the machine was very busy; each passed when run again. The shared test server no longer limits requests per second: on a fast machine the new test met that limit. The dialog for a new owner was looked at in a browser. A security review of the diff found nothing to change. Not run: `make test-ha`, end-to-end tests.

## 2026-12-27 — The web UI sets up a second factor and asks for its code (ADR-123, 104.6)

- **Added (web):** "Two-factor sign-in" in the account menu: a picture to scan, the first code, then 10 recovery codes to copy, save or print. The picture is drawn in the browser. The same page replaces the second factor or turns it off, with the password and a code.
- **Added (web):** sign-in asks an owner for the code, or for a recovery code, and says what to do when codes are stopped. On a server's first day an owner without a second factor is asked once to set one up; where the server requires it, the page is all that the session can open.
- **Added (web):** Members shows owners without a second factor, and an owner can remove the one of somebody who lost the phone.
- **Affects:** `web/src/` (`qr.ts`, `components/QrCode.tsx`, `pages/TwoFactor.tsx`, `pages/SignIn.tsx`, `pages/Members.tsx`, the demo), `docs/`.
- **Checks:** type check, the architecture and docs tests, and a look at each new page in a browser at desktop width on a local server; the print view was not looked at. On a very busy machine a few web tests, different ones each run, stopped at the test library's one-second wait; with a longer wait all 510 passed. A security review of the diff found nothing to change.

## 2026-12-27 — A ready GitHub Actions file for imports (157.9e; ADR-128 §8)

- **Added:** `docs/user/import.md` has a workflow that shows the list for a pull request, imports after the merge and looks every night whether something was changed by hand, with a token that can only import. It says that the changed lines of the files stand in the log of the job, and who can use the token.
- **Checks:** actionlint 1.7.12 on the workflow; its three commands, `imports remove` and the refusals of the token against a local server built from this code. Not run: the workflow on GitHub, which this step asks for; zizmor.

## 2026-12-27 — `imports remove` takes a whole import back (157.9d; ADR-128 §6)

- **Added:** `machinarchy imports remove NAME` and `POST /api/v1/managed/imports/{id}/remove`. It lists what goes, what stays and why, and asks for the name of the import (`--confirm NAME` in a script; `--yes` is not enough). Then everything goes in one transaction, or nothing. The import goes too, with its numbers and files.
- **What stays:** what was there before the import, and what something else uses: a host that an assignment, schedule or workflow names or that another host depends on, a configuration of another assignment, an assignment of a workflow, an environment with hosts, roles, tokens or a rule that names it.
- **Limits:** each thing needs the right to delete it, a protected environment its name, and a run that has not ended on a host stops the removal. A token that can only import, or that is limited to environments, is refused. No server is reached. Audit: `import.removed`.
- **Affects:** `internal/service/managed_import_remove.go`, `internal/store/resources/operations/imports.go`, `EnvironmentUse` in `internal/store/accounts/environments.go`, `internal/cli/commands/imports/`, API description, `docs/user/`, `docs/operator/threat-model.md`.
- **Checks:** tests of the service on SQLite and PostgreSQL, of the rights, the routes and the CLI, negative ones included; `make api-docs`; golangci-lint; a security review of the diff by its author. Not run for this step: race detector, e2e.
- **Tests of 157.9c:** one more, for an assignment that belongs to no import and that a limited token may not see.

## 2026-12-27 — A token that can only import, and imports with a token of one environment (157.9c; ADR-128 §7, ADR-111, ADR-112)

- **Added:** `machinarchy tokens create NAME --only import`, and `only` in `POST` and `GET /api/v1/tokens`. The token makes the list of an import, saves it and reads imports, with the rights of an operator for each line. Every other route answers 403, a new one too. It cannot go back to an earlier number, nor export.
- **Changed:** a token limited to environments, with or without `--only import`, can now import. It saves hosts and assignments there, but no environments, templates and configurations. It sees only imports that hold nothing outside of its environments, and an old file only when all of it stands in them. What it may not see is not named: no "Did you mean", no schedule, no other import or assignment.
- **Fixed:** a new host whose name a host of another environment has is a mistake with its line, no longer a bare "already exists".
- **Database:** migration 61 adds a column to `api_tokens`.
- **Affects:** `internal/transport/http/middleware/auth.go`, `internal/service/api_token_service.go`, `internal/service/managed_import*.go`, `internal/store/accounts/access.go`, `internal/cli/commands/tokens/`, API description, `docs/user/`, `docs/operator/`.
- **Checks:** the authorization test calls every route with three limited tokens; the environment test has rows for reading, the file and going back; tests of the store on SQLite and PostgreSQL, of the service on SQLite and of the CLI, negative ones included; `make api-docs`; golangci-lint; a first security review of the diff by its author. Still open: the security review in a fresh session that this step asks for, race detector, e2e.
- **Correction to the entry of 157.9b:** its new service tests ran on SQLite only; the store tests ran on both.

## 2026-12-27 — An environment can give its new hosts an access entry (157.9b; ADR-128 §7, ADR-054)

- **Added:** `machinarchy envs update NAME --access ENTRY` and `--no-access`, `envs add --access ENTRY`, and `accessProfileId` in `POST` and `PUT /api/v1/environments`. A new host of an import whose line names no access entry gets this one, also when an API token imports. `access: none` leaves it out. The list of the import and `machinarchy envs` show it. Hosts that exist stay as they are.
- **Security:** only an owner in a login session chooses it; a token of an owner is refused. An entry with a password is refused, and an entry that is chosen somewhere can neither get a password nor be removed. The import looks at the entry again, and a list made before a change of it is refused. The choice has its audit event, `environment.default_access_changed`.
- **Database:** migration 60 adds a column to `environments`.
- **Affects:** `internal/store/accounts/environments.go`, `internal/store/resources/hosts/access_profiles.go`, `internal/service/`, `internal/transport/http/v1/environments/`, `internal/cli/commands/envs/`, API description, `docs/user/`, `docs/operator/observability.md`.
- **Checks:** tests of the store and the service on SQLite and PostgreSQL, of the API and the CLI, negative ones included; `make api-docs`; golangci-lint; a security review of the diff by its author. Not run for this step: race detector, e2e, the web tests (nothing in `web/` changed).

## 2026-12-27 — An import can go back to an earlier number, and can come from a Git commit (157.9; ADR-128 §6, ADR-090)

- **Added:** `machinarchy imports rollback NAME --to N` and `POST /api/v1/managed/imports/{id}/rollback`. The file of that number is brought in again as a new number, with the list, the question and the rules of an import. What was added since then stays and is named.
- **Added:** `machinarchy import FILE --git`, with `--git-rev` and `--git-repository`, reads the file and those that it names from a commit. The number and the versions of configurations that it stores record repository, commit and path; a rollback keeps those of the old number. The audit event names the commit and the number that was gone back to.
- **Security:** a rollback needs the right to read the old file, so nobody learns its text from the list, and every right that an import of it needs now. The address of the repository is sent without user, token and query, and the server refuses one that has them. The code for this moved from `internal/cli/commands/configs` to `internal/cli/beside`.
- **Limits:** the server keeps the last 10 files; an older number is refused with that reason. What the old file does not say, such as a mode that a later file set, stays as it is.
- **Affects:** `internal/service/managed_import*.go`, `internal/store/resources/operations/imports.go`, `internal/transport/http/`, `internal/cli/commands/imports/`, `internal/cli/beside/`, API description, `docs/user/import.md`, `docs/user/commands.md`.
- **Checks:** tests of the service (SQLite and PostgreSQL), the store, the API with the rights of every role, and the CLI with a real Git repository, negative ones included; `make api-docs`; golangci-lint; a security review of the diff by its author. Not run for this step: race detector, e2e.

## 2026-12-27 — `machinarchy export` writes an import file from what the server has now (157.8; ADR-128 §6, ADR-132 §1)

- **Added:** `machinarchy export [NAME]` and `GET /api/v1/managed/export`. The file says what the server has now, and bringing it in again says "same" for every line in it. Without a name it holds everything. With `--dir` the texts of configurations are normal files in a folder; files that are there and differ stay without `--force`.
- **How it is right:** each entry is read back with the reader of `import` before it is taken, and compared; what does not read back as the same is left out and named.
- **Security:** no secret value and no SSH key is in it, and a text with a private key is left out; the answer says so. It needs `runs:execute`, as the texts of configurations do, and tokens limited to environments are refused as for the other import routes. The CLI writes only inside the folder, through no link that leads out, and refuses a name of which a part starts with a dot, such as `.git/config`.
- **Limits:** an assignment whose configuration needs a secret, or whose targets are not in one environment, cannot stand in a file (ADR-079 §2, ADR-128 §2). A server that was not reached by an address is left out. More than 8 MiB of configurations are refused with the advice to export one import.
- **Affects:** `internal/domain/importfile/write.go`, `internal/service/managed_export.go`, `internal/transport/http/v1/managedresource/`, `internal/cli/commands/imports/`, API description, `docs/user/import.md`, `docs/user/commands.md`.
- **Checks:** tests of the writer, the service (SQLite and PostgreSQL), the API, the rights of every role and the CLI, with negative ones for file names and rights; `make smoke` with export and import in turn; `make api-docs`; golangci-lint; a security review of the diff by its author. Not run: the race detector and the e2e suite for this step. Not tried on Windows.
- **Fixed:** `TestImportNumbers` failed about once in some hundred runs: it looked for a text of 7 characters, whose base64 form is 4 characters that encrypted data holds by chance. It looks for a longer one now, and the helper leaves such short forms out. Nothing was stored unencrypted.

## 2026-12-27 — `contentFile` works in `configs create`, `publish` and `validate` too (157.7c; ADR-132 §1)

- **Added:** a configuration document can name a normal file beside it, `contentFile: nginx.conf`, by the same rules and with the same answers as in an import. With `--git` the file comes from the same commit. The revision has the digest that it has with the text in place. The API takes the files as `files` in the three requests. An older server is named as the reason when it does not know them.
- **Security:** only named files in the folder of the document or below it are read; a link that leads out, a link in a commit, a name with `..` and standard input are refused before anything is sent. A named file with a private key is refused by the server. The right to publish is checked before the files are read.
- **Changed:** the code that runs `git` moved from `internal/cli/commands/configs` to `internal/cli/beside` (ADR-120 names the packages that may start a program). `access show` was split: golangci-lint found it too complex after the entry below was committed.
- **Affects:** `internal/cli/beside/`, `internal/cli/commands/configs/`, `internal/service/managed_configurations.go`, `internal/transport/http/v1/managedresource/`, API description, `docs/user/commands.md`.
- **Checks:** tests of the CLI, the service and the API on SQLite, negative ones for each rule; golangci-lint; a security review of the diff by its author. Not run: PostgreSQL, since no statement changed.

## 2026-12-27 — `access show` prints the public key (157.7b; ADR-108 §2)

- **Fixed:** for a key that the server made, `access show NAME` prints the public half, its fingerprint and the command that installs it, as `access add --generate-key` does once. `-o json` has `publicKey` and `fingerprint`. The API always sent them. The private key is never shown.
- **Affects:** `internal/cli/commands/access/accessentries.go`, `internal/cli/api/inventory.go`, `docs/user/commands.md`.
- **Checks:** CLI tests, the new one failing first; golangci-lint.

## 2026-12-27 — A plan says in words why a host gave no result (157.7b)

- **Fixed:** `assignments plan` printed a bare code such as `privileged_executor_missing`. It now prints what happened, why and the next step, from the same words that `run` uses, with the code behind them. The API sends them as `explanation` beside `errorClass`; the hash of a plan does not cover them.
- **Affects:** `internal/domain/resource/explanation.go`, `internal/service/managed_config_plans.go`, `internal/cli/commands/assignments/assignmentsplan.go`, API description.
- **Checks:** service and CLI tests on SQLite, the new tests failing first; golangci-lint; the API description was made again. Not run: PostgreSQL, since no statement changed.

## 2026-12-27 — A plan names the host that has no access entry (157.7b)

- **Fixed:** `assignments plan`, `run` and everything else that reaches a host answered "invalid resource request" when a host had no access entry. It now names the hosts, says what is missing and what to write into an import file. Hosts that were removed are named too. Only hosts that the caller may see are named.
- **Affects:** `internal/service/managed_operation_targets.go`.
- **Checks:** service tests on SQLite, the new test failing first; golangci-lint. Not run: PostgreSQL, since no statement changed.

## 2026-12-27 — `machinarchy import FILE` (157.7; ADR-128 §1, §4, §5 and §9, ADR-132 §1)

- **Added (CLI):** `import FILE` shows what a file adds and changes, asks, saves all of it or nothing, and says what is left to do, with the commands. `--dry-run`, `--fail-on-changes` (exit code 8), `--diff`, `--yes`, `--confirm-env`, `--plan`, and `--example` for a first file. `imports` lists the imports; `imports show NAME` shows the numbers and what belongs to it. Whoever types `apply`, `install` or `upgrade` is told about `import`.
- **Security:** the CLI reads only the files that the import names, and only in its folder or below it. A link that leads out, a pipe, a file over 32 KiB and a file that is no text are refused before anything is sent. From standard input no file can be named. The login session is used for a file with lines that only an owner may write, unless `MACHINARCHY_TOKEN` is set.
- **Changed (server):** a normal file under `file:` is answered with "Did you mean contentFile in an item?"; a misspelled field is no longer called missing as well.
- **Affects:** new `internal/cli/commands/imports/`, `internal/cli/beside/`, `internal/cli/api/imports.go`; `internal/cli/suggest.go`, `internal/domain/importfile/`, `scripts/smoke.sh`, new `docs/user/import.md`, `docs/user/commands.md`, `web/src/news.ts`.
- **Checks:** tests of the CLI, the import files and the documentation links; `make smoke` with a new import step; golangci-lint; by hand on a server with default settings, with the printed example: the question answered with no and with yes, a second run, `--dry-run --fail-on-changes`, `--plan` and `imports show`; a security review of the diff by its author. Not run: on Windows.

## 2026-12-27 — An import is saved, all of it or nothing, and has a number (157.6; ADR-128 §4 and §6)

- **Added (API):** `POST /api/v1/managed/imports` saves a file. It needs the hash of the list that was looked at: when anything changed since, nothing is saved and the answer (409) has the new list. `GET /api/v1/managed/imports`, `/{id}`, `/{id}/numbers` and `/{id}/numbers/{number}` show the imports, what belongs to them, and who saved which number.
- **Added (schema):** migration `000059` with imports, their numbers and their things. A thing belongs to one import; a file with a thing of another import is refused. What is no longer in the file stays and is listed. Number 57 is left for roadmap phase 104, which has to be merged first.
- **Security:** the files of the last 10 numbers are kept, encrypted, also under `kms rewrap`; only people who may run commands read them. Each event in the audit trail names the import and its number, and the import has an event of its own (`import.saved`).
- **Affects:** `internal/service/managed_import*.go`, `internal/store/resources/operations/imports.go`, `internal/store/txn/txn.go`, `internal/transport/http/v1/managedresource/`, API description, `docs/operator/maintenance.md`, `docs/operator/threat-model.md`.
- **Checks:** unit, service, store and authorization tests on SQLite; the import, sealing and store contract tests with the race detector; golangci-lint; a security review of the diff by its author. With the race detector the largest file took 13 seconds instead of 0.8 and once missed the limit of its test on a busy machine, so that limit counts only without the detector. The store and bootstrap tests on PostgreSQL 16 were still running at the time of the commit.

## 2026-12-27 — The server reads an import file and lists what it changes (157.5; ADR-128 §2, §4 and §9, ADR-132 §1)

- **Added (API):** `POST /api/v1/managed/imports` with `validateOnly` takes a file with environments, hosts, templates, configurations and assignments, and the files that it names (`file:`, `contentFile:`). It answers with what is new, changed and the same, what acts by itself afterwards, and what is left to do. Nothing is saved: the list is made by doing the work in a transaction that is undone.
- **Mistakes** come all at once, each with its file, line, thing and the right word. A right that is missing is one of them.
- **Security:** the server opens no file; names must stay in the folder of the import. A text with a private key is refused. Only an owner names an access entry or an SSH key, and nobody else learns which entries exist. The changed lines of texts are only for people who may run commands. A token limited to environments gets no answer here yet.
- **Known limits:** at most 1 MiB for the whole request, 100 hosts and 100 other things.
- **Affects:** new `internal/domain/importfile/` and `internal/service/managed_import*.go`, `internal/transport/http/v1/managedresource/imports.go`, API description, `docs/operator/threat-model.md`.
- **Checks:** unit, service and authorization tests on SQLite; the service and bootstrap tests on PostgreSQL 16; golangci-lint; `FuzzParse` for 30 seconds; a security review of the diff by its author. The largest file took 0.8 seconds on SQLite.

## 2026-12-26 — What a review of the web UI found (156.3)

- **Fixed (web):** "New link" on Members made a link without the person's name, so the page behind it asked for a username and the link did not work with any other than the one the owner had given. The link and the window carry the name now, as a first link does.
- **Fixed (web):** a second invitation link opened in the same browser tab takes the place of the first. Before, the page kept the old one and the new one stayed in the address bar.
- **Fixed (web):** the window that removes somebody who has not joined says that the link stops working, not that the person can still sign in.
- **Fixed (web):** a host without an environment is no longer left out of what a run says about its hosts ("3 hosts in production and no environment"), in the Run window and where it is approved. Only a database made by an earlier version can hold such a host.
- **Fixed (CLI, web):** `poweroff --reboot` and `halt --reboot` get the hint for a restart; they had none.
- **Fixed (mail):** the name of the person who invites cannot change the reading order of the invitation email.
- **Affects:** `web/src/pages/Members.tsx`, `web/src/pages/Join.tsx`, `web/src/components/Where.tsx`, `web/src/run/shared.tsx`, `internal/cli/commands/shared/caution.json`, `internal/mailer/smtp.go`.
- **Checks:** all web tests and the type check; the tests of `internal/cli`, `internal/mailer` and `docs`; golangci-lint on both Go packages. On a busy machine one web test (`trust.test.tsx`) ran out of time and passed when run again. Members, the page of an invitation link and the Run window were tried in a browser on a real server (SQLite), in both themes at 1280 and 390 px; the email was not sent.

## 2026-12-26 — A page that says which tool when (156.6, 138.1)

- **Added (docs):** `docs/user/which-tool.md` compares Machinarchy with Ansible, Rundeck and plain SSH: when to take which, what each does better, and when Machinarchy is the wrong choice. Every statement about another product leads to its own documentation, read on 2026-12-26.
- **Changed:** the README, the list of documents and the website lead to it; `docs/product/next.md` no longer lists it as planned.
- **Affects:** `docs/`, `README.md`, `site/index.html`.
- **Checks:** the docs tests; every source address answered. The website was looked at in a browser in both themes at 1280 and 390 px.

## 2026-12-26 — A rejected run says so in the CLI (156.8)

- **Fixed (CLI):** `machinarchy run` and the home screen showed a run that an owner rejected as `FAILED 3 cancelled`. They say `rejected`, or `not decided in time` when the time for a decision ran out. `machinarchy run ID` says "Rejected: nothing ran." and no longer suggests to look at a host. The exit code stays 9.
- **Added (API):** `approvalDecision` (`approved`, `rejected` or `expired`) in each run of `GET /api/v1/managed/operations`. With an older server the CLI shows what it showed before.
- **Affects:** `internal/cli/commands/shared/`, `internal/store/resources/operations/`, `internal/domain/resource/`, `docs/api/`, `docs/user/commands.md`.
- **Checks:** tests of `internal/cli`, `domain`, `store` (SQLite), `service`, `transport`, `bootstrap` and `docs`; golangci-lint on the changed packages; `make api-compat`. The store tests also on PostgreSQL 16, in two runs because the database container was stopped during the first; the restore exercise on PostgreSQL 15, because `pg_dump` here is version 15.

## 2026-12-26 — Owners with a second factor are asked for a code at sign-in (ADR-123 §3 and §4, 104.5)

- **Added (server):** `POST /api/auth/login` takes `code`. An owner with a second factor who sends only a right password gets 401 `second_factor_required`; a wrong or used code 401 `second_factor_invalid`. A wrong password gets the same answer as before, whatever the account has. Operators, readers, API tokens and owners without one sign in as before.
- **Security:** a wrong code counts as a failed sign-in, and a right password without a code does not clear the count. After 10 wrong codes in 24 hours, over all networks and replicas, codes answer 429 `second_factor_locked` with `Retry-After`; a recovery code still signs in. The person is mailed.
- **Added (setting):** `MACHINARCHY_OWNER_SECOND_FACTOR=required` (default `optional`): the session of an owner without one can only set one up, also a session from before the setting. Everything else answers 403 `second_factor_setup_required`, and `GET /api/v1/me` has `secondFactorSetupRequired`.
- **Added (CLI):** `machinarchy login` asks for the code on a terminal, up to three times, and fails with a clear message without one. It has no flag for a code.
- **Affected scripts:** a script that signs in with an owner's password stops once that owner sets up a second factor; see the upgrade notes.
- **Affects:** `internal/service/`, `internal/transport/http/`, `internal/platform/bootconfig/`, `internal/cli/`, `.env.example`, `docs/`. In the CLI, the invitation part of `login.go` is a file of its own.
- **Checks:** build, vet, lint, `make api-compat` and the full race suite passed, and so did the store and HTTP tests on PostgreSQL. In the race run four HTTP tests stopped at their time limits on a busy machine and passed when run alone (`TestPasswordChangeEndToEnd` stops the same way on `main`); the sign-in contract test failed once because more than 30 seconds had passed since its code, was corrected, and passed again with race and on PostgreSQL. A security review of the diff found nothing to change. Not run: `make test-ha`, end-to-end tests.

## 2026-12-26 — The server keeps second factors and recovery codes (ADR-123 §1 and §2, 104.3)

A stolen owner password is enough to control every host. This is the first part of the answer: the server can keep a second factor. Signing in does not ask for it yet (104.5).

- **Added (server):** `GET` and `POST /api/v1/me/second-factor`, `POST …/confirm` and `POST …/remove`: a person sets up, replaces or removes a code from an authenticator app (RFC 6238). Setting it up needs the password and the first code, ends the other sessions and shows 10 recovery codes once. Replacing or removing it needs the password and a code or a recovery code. API tokens are refused.
- **Added (server):** `DELETE /api/v1/members/{id}/second-factor`: an owner removes that of another member, whose sessions end. It refuses the caller's own account. `GET /api/v1/members` says who has one (`secondFactor`).
- **Added (server programs):** `reset-second-factor USERNAME` for the only owner who lost device and codes. It has no route and works while the server runs.
- **Security:** a code works once, also when it is sent to two replicas at the same time; 10 wrong codes in 24 hours stop codes for the account, not recovery codes; keys are sealed like run output and move with a key rotation; recovery codes are stored as hashes. Each change is audited in the same transaction and mailed when mail is set up.
- **Added (database):** migration 57 with three tables, and the column `workspaces.owner_lost_at`, which nothing uses yet (for 104.3b).
- **Changed (docs):** the runbook (an owner lost their second factor), settings, threat model, ADR-123 and its index row. The upgrade notes that said "next after 0.58.0" name 0.60.0; the product vision says that M1 is released and that M5 is built before the trial.
- **Affects:** `internal/domain/`, `internal/service/`, `internal/store/`, `internal/transport/http/`, `internal/mailer/`, `internal/bootstrap/`, `cmd/api`, `cmd/monolith`, `docs/`.
- **Checks:** `go test -race ./...`: 87 packages pass; in `internal/bootstrap` four tests ran into the 15-second limit for making the first owner while the machine was overloaded, and pass when run alone, as on `origin/main`. PostgreSQL store and bootstrap tests pass (six store tests after a restart of Docker that ended their database). `make api-docs`, `go vet`, `golangci-lint` pass. Negative tests and a security review of the diff: done, no open finding. Not run: `make test-ha`.

## 2026-12-26 — Readers no longer see the text of configurations (157.4b; ADR-132 §4)

- **Breaking (API):** the text of a configuration version, also in `explain`, needs `runs:execute` in at least one environment. Without it the answer has `textHidden: true` and `itemNames` (name, type and target of each item) in place of `document`. A token of a reader that read texts needs the role operator.
- **Changed (CLI, web UI):** `configs show`, `configs diff`, `explain` and the page of a configuration say that the text is hidden, and show the names.
- **Affects:** `internal/service/managed_configurations.go`, `internal/service/managed_config_explain.go`, `internal/cli/commands/configs/`, `web/src/pages/Configurations.tsx`, API description, `docs/user/`, `docs/operator/upgrade-notes.md`.
- **Checks:** negative tests for readers, tokens and members of one environment; service tests on PostgreSQL 16; the race suite; `tsc` and the web tests of the page. A security review of the diff by its author. Not run: a browser.

## 2026-12-26 — The text of configurations is stored encrypted (157.4b; ADR-132 §3)

A copy of the database held every configuration file in plain text.

- **Added (schema):** migration `000058` seals the text of every configuration version, signed catalogs, and catalogs that wait for their agent. It runs once, in one transaction: all of them or none. A plain text that is found later is refused.
- **Added (keys):** `kms rewrap` covers them.
- **Changed (SQLite):** the first start after the upgrade rewrites the file (`VACUUM`), so that the old texts do not stay in free pages.
- **Operators:** 1 GB of texts took 11 minutes on a busy machine at the first start, and the file grew by a third. Old backups still hold plain texts. See the upgrade notes.
- **Affects:** `internal/store/resources/configs/`, `internal/store/resources/operations/agent_delivery.go`, `internal/store/store.go`, `docs/operator/`.
- **Checks:** upgrade tests on SQLite and PostgreSQL 16 with 450 versions, a key service that stops in the middle, a change of the key, and a search of every column and of the database file for the text; the race suite. The PostgreSQL run found that the upgrade skipped versions there when a configuration had more than 200; fixed before this commit. Not run: e2e with an agent and the root executor.

## 2026-12-26 — An assignment may wait for its first server (157.4; ADR-128 §3)

A file with an assignment can come before its servers. Until now an assignment was refused while its rule matched no host.

- **Added (API):** `waitForHosts` when an assignment is created or changed. The rule must name one environment; the rights and the name of a protected environment are checked for it, so rights in staging alone are not enough for production. `waitingForHosts` in the answer says that no host matches yet.
- **Added (CLI):** `assignments create` and `update` with `--wait-for-hosts`; `assignments show` says that no server matches yet.
- **Changed (drift):** the periodic check leaves a waiting assignment out instead of recording a refusal.
- **Not changed:** without asking for it, a rule that matches nothing is refused as before.
- **Known limits:** changing a waiting assignment needs `--wait-for-hosts` again; more than about 200 waiting assignments in one workspace could delay the periodic check of later ones.
- **Moved:** the assignment part of `managed_configurations.go` and of `assignments.go` into files of their own, without a change.
- **Affects:** `internal/service/managed_config_assignments.go`, `internal/service/managed_config_drift.go`, `internal/domain/selector.go`, `internal/cli/commands/assignments/`, API description, `docs/user/commands.md`.
- **Checks:** service, store and CLI tests on SQLite, service and store tests on PostgreSQL 16; negative tests for rights; a security review of the diff by its author.

## 2026-12-26 — Several kinds of things can be saved in one step, or nothing (157.3; ADR-128)

An import saves an environment, hosts, templates, configurations and assignments together. Each of them had a transaction of its own, so a failure in the middle would have left half of the file behind.

- **Changed (store):** `txn.Run` inside another `txn.Run` on the same database is part of it. Everything commits together, or nothing does, and the audit events of all of them come last in the one transaction. An error inside must be returned by the outer one.
- **Changed (store):** creating, changing and deleting an environment goes through `txn` as well, and the reads that an import needs between its writes see what it wrote (`txn.Reader`, `Core.Reader`). On SQLite, with its one connection, such a read used to wait forever.
- **Not changed:** what one save by itself does, the API, the schema.
- **Affects:** `internal/store/txn/`, `internal/store/accounts/environments.go`, reads in `internal/store/resources/`, `internal/store/import_one_step_contract_test.go`.
- **Checks:** the contract test on SQLite and PostgreSQL 16. With the next three entries: the race suite, golangci-lint, and `make test-ha` on all three delivery engines (its load profile failed once while other suites ran, and passed when it was run again alone).

## 2026-12-26 — `hosts prepare` adds the exact lines and keeps yours (ADR-133, 151.3, first part)

A configuration can now reach a fresh SSH host without anybody editing a file on it, when the workspace has two owners.

- **Added:** `hosts prepare --for ASSIGNMENT`, `--drop`, `--drop-unused` and `--dry-run`. It first looks at each host's allow list (new read-only task `executor.look`, owner only) and shows every line that stays, is added or is taken out; `run ID --approve` and the web UI show the same.
- **Added (API):** `POST /api/v1/managed/host-preparations`, for an owner's login session. New error classes `allow_list_changed` and `allow_list_unreadable`, and an audit event `executor.prepared` with the outcome.
- **Changed (breaking for scripts):** `--allow` adds a line and no longer replaces the list. `exec.run`, `executor.upgrade`, folders and an empty `--allow` are refused. `executor.prepare` cannot be submitted as a task any more; an older CLI is told to update.
- **Changed:** the host writes the list last, and only when it is still the one that was shown. `--remove` keeps the file when it has lines written by hand.
- **Fixed while testing:** the script on the host reads the upload to its end before it answers. Before, a host that refused could be shown as `outcome_unknown` instead of `allow_list_changed`.
- **Not built yet:** the only owner's confirmation with a fresh code (needs phase 104), the last list seen per host, and the hint after an import (needs phase 157).
- **Checks:** passed: the container test on systemd hosts (SSH, agent, prepared; agent v0.13.4) on SQLite and PostgreSQL, from an assignment to a compliant host with two owners; the store, `service` and `bootstrap` on PostgreSQL; 502 web tests; lint, `api-compat`, govulncheck, docs tests. The race detector found no race, but no full run of it was clean: on a busy machine `bootstrap` tests, and once `store`, ran into time limits; each passed in another run. gosec reports 3 findings in files this change does not touch. Not run: a real server, and the security review by another session, which must come before the merge.

## 2026-12-26 — Decided: prepare hosts for a configuration from Machinarchy (ADR-133, 151.1, 151.2)

A configuration does not reach a fresh server today without editing a file there as root, and an owner alone cannot use `hosts prepare` at all.

- **Added (docs):** ADR-133, accepted by the owner the same day as proposed. `hosts prepare --for ASSIGNMENT` would add the exact lines, keep those written by hand, and show each host's list before and after; the only owner would confirm it with the fresh code of ADR-123. It says what this widens, what is audited, what a failure leaves behind and how to take it back.
- **Changed (docs):** ADR-075, ADR-078 and ADR-123 name it under "Amended by"; the index has its row.
- **Not changed:** no code. `hosts prepare` still replaces the list and needs a second owner.
- **Checks:** the docs tests. Not run: anything else, because only documents changed. The design was not tried; it rests on reading the code, the root service of agent v0.12.0 included.

## 2026-12-26 — CI: a change to the website runs only what it needs, and must build (owner)

- **Changed (CI):** a pull request that changes only `docs/design/` or `docs/brand/` (except `tokens.css`, which is built into the web UI) skips the Go jobs, as one that changes only `site/` does.
- **Changed (CI):** the job `site` of `ci.yml` builds the website and the demo on a pull request, and `ci-gate` needs it. Before, `site.yml` did, which the gate did not wait for, so a website that did not build could be merged. `site.yml` now runs only on `main` and by hand.
- **Fixed (CI):** `make shellcheck` reads `site/` too; it had left out `site/build.sh`. A change to a script there runs `checks`.
- **Not changed:** a push to `main` runs every check, because a release relies on them.
- **Affects:** `.github/workflows/ci.yml`, `.github/workflows/site.yml`, `.github/WORKFLOWS.md`, `mk/checks.mk`.
- **Checks:** the detection script against 12 sets of changed files, `make shellcheck`, actionlint, the docs tests and `site/build.sh`. Not run: zizmor (not installed here; CI runs it) and the workflows on GitHub.

## 2026-12-26 — The demo has a second story: a server stops answering (owner)

The demo showed how a change waits for a yes. What Machinarchy does when a server is away, visitors could only read about.

- **Added (demo):** two stories to choose from. **Fix a server** (`demo/#fix`) begins with a host that refuses the connection: its page says why, the visitor starts SSH on the machine itself, which stands beside the browser, checks again, and retries the run that missed the server. Each check shows its steps, as in the real app.
- **Changed (website, docs):** the website and "The page of a Host" in `docs/user/web-ui.md` lead to it.
- **Not changed:** the app itself, the server, the CLI.
- **Affects:** `web/demo/`, `web/src/demo/`, `site/`, `docs/user/web-ui.md`.
- **Checks:** 500 web tests, the type check, the docs tests. The new story was clicked through to the end at 1920, 1440, 1366, 1180, 820 and 390 px, the first one again at 1440, 820 and 390 px, in dark and in light. Not run: a real phone, Safari and Firefox.

## 2026-12-26 — Invite people in the browser, get the CLI from it, and a better page for each host (owner; ADR-130, 130.2, 112.1 to 112.3)

Two people have to agree on a change, but the second one could only be added, and could only join, in a terminal. The page of a host said that it is there, not what happened on it. And whoever wanted the CLI had to find the right file on GitHub.

- **Added (web, ADR-130):** the page **Members** for owners (Settings): who can sign in, their roles, and who has not joined yet. An owner gives a name and a role and gets a link to send, shown once. A new role is asked back first and says from which day a new owner may approve (ADR-122); removing somebody needs the name typed; an invitation sent by email can be taken back. `/join` opens the link: the person chooses a password and is in. The token stands behind `#`, which no server or proxy sees. The setup guide and a run that nobody can approve lead there.
- **Added (web, 130.2):** **Get the CLI** in the account menu, on the sign-in page, beside commands and at `/cli`: a download with a click and one command that checks the file and puts it in place, or `curl` or PowerShell as a switch. It is the version of the server; a version that is not a release gets no command.
- **Changed (web, 112.1 to 112.3):** the page of a host says first how it is, with what differs from its configurations; then its last five runs, its configurations, and its details with every disk and address. **Collect details** starts a `system.facts` run after a question, and the page fills in when it ends. The conditions are folded away.
- **Added (server):** a member in `GET /api/v1/members` has `pending: true` until the person has chosen a password. The invitation email has the link on its button; the token and the command stay in it.
- **Fixed (web):** the system of a host was written with its version twice ("Ubuntu 24.04.5 LTS 24.04"); from 1024 GiB on a size is in TiB.
- **Changed (demo):** it shows all of this, also collecting the details of a host, and the version of the newest release, so that its CLI is one that exists.
- **Added (docs, design):** ADR-130; the parts "Invite people", "The page of a Host" and "Get the CLI" of `docs/user/web-ui.md`, with pictures; the screens of Members, of the link and of a host are drawn from the app (213 screens).
- **Not changed:** the CLI, the database, and every rule about who may do what: the web UI sends what the CLI sends.
- **Affects:** `web/`, `internal/domain/`, `internal/store/accounts/`, `internal/mailer/`, `docs/`, `site/pictures.py`, `.github/workflows/site.yml`.
- **Checks:** 500 web tests with a test per form, the type check; the Go tests of `internal/domain`, `store` (SQLite and PostgreSQL 16), `service`, `transport`, `bootstrap`, `mailer`, `cli` and `docs`; golangci-lint on the changed packages; actionlint and zizmor. On a real server in a browser: an invitation from the form to the new person's first page, the same link a second time, a new role, and **Collect details** on a real SSH host. Both themes, 1280 and 390 px. Not run: end-to-end tests, a real mail server, the commands of **Get the CLI** on macOS and Windows, a real phone.

## 2026-12-26 — A website, the web UI to click through in a browser, and pictures in the guide (owner; design of 109)

Somebody who hears about Machinarchy had only a README: no page to send to a colleague, nothing to try without a server, and a guide of 5,000 words without one picture.

- **Added (`site/`):** a website of plain HTML: what it is, a film of a run with its four steps, real pictures, how to install it, and what it can't do yet. It sets no cookies and loads nothing from other sites. `site/build.sh` puts it together, `site/pictures.py` takes the pictures again.
- **Added (web):** a demo, `npm --prefix web run build:demo`. It is the web UI itself with a pretend server in the visitor's browser (`web/src/demo`): olena at her desk asks for a restart, maria says yes on her phone, both see it run. Runs, approvals, retries, host keys and adding a host work; any other change is refused with a sentence. It is not part of the server's files. `main.tsx` starts the UI through `start.tsx`, which the demo uses too.
- **Added (web):** a run that waits has **Copy the link**, in the Run window and on its page, for the owner who decides: the server sends no messages. Without a clipboard the link is there to select.
- **Added (CI):** `site.yml` builds both on a pull request and puts them on GitHub Pages from `main`, once an owner has turned Pages on; until then it ends green with a notice. A pull request that changes only `site/` skips the Go jobs.
- **Added (docs):** nine pictures in `docs/user/web-ui.md`, each for a dark and a light screen, and a table at the top that leads to the right part. The README leads to the demo.
- **Added (design):** `Messages` and nine screens around it: a message in the team's chat when a change waits or a schedule does not work (109). A proposal; nothing of it is built.
- **Fixed (web):** the four cards of the setup guide stood three and one on a medium window; they are four, or two and two. "Needs you" on Hosts no longer breaks in two lines on a phone.
- **Changed (web):** "What's new" has three new lines.
- **Not changed:** the API, the server, the CLI.
- **Affects:** `site/`, `web/`, `docs/user/`, `docs/design/`, `docs/developer/design-parity.md`, `.github/`, `README.md`, `.gitignore`, `.dockerignore`.
- **Checks:** 500 web tests, the type check, the docs tests, actionlint and zizmor. The demo was clicked through from the question to the result at 1920, 1440, 1366, 820 and 390 px, and every page of it was opened; the website was looked at in both themes, and at 1920, 1440, 1000, 820 and 390 px. Not run: the deployment to GitHub Pages, a real phone, Safari and Firefox, end-to-end tests.

## 2026-12-26 — The demo shows today's app, a page says what comes next, and "Get the CLI" starts with a click (design; 156.1, 130.2, owner)

The demo in the README was older than the new page of a run and the phone pages, nobody outside could see what is planned, and the drawing of the CLI window had only a command to paste.

- **Changed (README):** `demo-dark.gif` and `demo-light.gif` are recorded again from the running app. olena says why, maria approves on a phone, and the page of the run keeps who asked, who agreed and why. 26 seconds, 1.6 MB each. The pictures of Hosts and Approvals still match the app, so they stay.
- **Added (docs):** `docs/product/next.md`, "What comes next": what is planned, in order and without dates, and what is not planned. The README and `docs/README.md` lead to it.
- **Changed (design):** in `GetCli` and the screens beside it **Download** comes first, and a switch gives `curl`, or PowerShell on Windows. After a download one command finds the newest file, compares it with the checksums of the release and puts it in place. New is `GetCliCurl`; version `1798240704-aa24`, 196 screens.
- **Fixed (web):** on a phone the rows of Hosts ended before the edge of their card, and a long name made the list scroll sideways. The rows fill the card now, and the name wraps.
- **Not changed:** the API, the server, the CLI. The window "Get the CLI" is not built yet (130.2).
- **Affects:** `README.md`, `docs/README.md`, `docs/product/next.md`, `docs/brand/`, `docs/design/`, `web/src/styles.css`.
- **Checks:** 410 web tests and the type check; docs tests. Hosts was looked at on a running server at 360, 390 and 430 px, with healthy hosts, with hosts that cannot connect and with a name of 63 characters. The commands of the drawing were run on Linux with the files of 0.57.0: a finished download, half a file, a second download, none, and `sudo` refused; the ones for PowerShell with PowerShell 7 on Linux. Not run: the commands on macOS and Windows (130.2), end-to-end tests.

## 2026-12-26 — Decided: who may do what (ADR-131), and where configuration files live (ADR-132)

The owner asked two things: whether the roles are enough or have to become free ones as in Kubernetes, and how config files should be stored.

- **Decided (owner):** ADR-131. The three roles stay. Whoever is operator in one environment may do all the work there: also plan, apply, go back and read what a command printed, and publish configurations, which changes no server. `machinarchy rights` and the page Members say who may do what, from a list that the authorization test checks. Teams come later, from the sign-in of the company.
- **Decided (owner):** ADR-132. A config file stays a normal file beside the import (`contentFile: nginx.conf`). The server encrypts the texts, readers see names, paths and versions but not the text, and `machinarchy files` answers where a file comes from. Whoever may run commands in one environment may read all texts, also of files that only production uses: the same rule as for templates.
- **Found on 0.60.0, with two real servers:** a person with the operator role in staging only cannot plan or apply there, but can switch an assignment to `enforce`, and a minute later the server had changed the file. They do not see what their own command printed, `whoami` calls them a reader, and the web UI switches the buttons off. Every reader can read the text of every configuration, also through `explain`, and it stands readable in the database.
- **Tried in throwaway copies of `main`:** the rights of ADR-131 §2 on the same two servers, and the encryption with an upgrade from 0.60.0 on SQLite and PostgreSQL 16. SQLite kept a third of the old texts in its file until that was written new.
- **Not changed:** the code. Nothing of this is built.
- **Affects:** `docs/adr/`.
- **Checks:** docs tests. What the ADRs say about today was read in the code or tried.

## 2026-12-26 — Decided: one file brings everything in (ADR-128), and new servers join by themselves (ADR-129)

Today each kind of thing has its own commands, most files work only once, and somebody has to add every new server.

- **Decided (owner):** ADR-128. `machinarchy import shop.yaml` adds what is new and updates what changed: environments, hosts, templates, configurations and assignments. It shows the list first, saves all of it or nothing, changes no server and deletes nothing. Each import has a number and a way back, `export` writes the file again, `--plan` shows what would change on the servers, and ready-made files will have the same form.
- **Decided (owner):** ADR-129. A join token lets a limited number of new servers in, for a limited time. The token gives them their environment and tags, so runs, schedules and assignments find them. Over SSH first, because free commands and templates do not run over the agent.
- **Checked from the side of its users:** an admin, a CI job, a developer with few rights and an owner, as a role play with a throwaway version on a real server, not with real people. Because of it the ADRs have a starter file, mistakes answered in plain words and all at once, changed lines in the list, rights checked before saving, an exit code for CI, the fingerprint of a host's SSH key in the file, what is left to do after saving, and a warning before a join token ends. Also decided because of it: a default access entry for an environment and an API token that can only import, so that a CI job can do all of it safely, and `imports remove`, which takes a whole import back.
- **Found:** a CI token of today cannot add a server with an access entry, and one that is limited to some environments can save nothing of a file. One owner alone cannot get a configuration onto a fresh server before stage M6, so the owner moved M6 up, right behind the import. `access show` leaves out the public key that the API returns. A plan names `privileged_executor_missing` without its explanation.
- **Found on the way:** an import in one transaction needs two small changes first. Environments open a transaction of their own, and changing a host reads it over a second connection, which waits forever on SQLite.
- **Not changed:** the code. Nothing of this is built.
- **Affects:** `docs/adr/`.
- **Checks:** docs tests. What the ADRs say about today was read in the code or tried. One transaction and both ways to join were tried in a throwaway copy of `main` that is not part of this change.

## 2026-12-26 — A test of `configs validate` passes on Windows too

- **Fixed (test):** it looked for the words Unix uses for a missing file, so the CI job "CLI on Windows" failed. It now looks for the file the CLI could not open. The CLI itself is unchanged.
- **Checks:** `TestConfigsCommands` and the docs tests pass on macOS; Windows is left to CI.

## 2026-12-26 — The open phases and the careful note work together

- **Fixed (tests):** the new test of the careful note names its environment, as the rule of 114.1 asks when all matches are outside `default`.
- **Changed (code only moved):** `NewOperationsServer` has its own file, `internal/transport/http/operations_server.go`: `server.go` was over the 600-line limit once 145.19 and 145.25 were together.
- **Checks:** passed: `go build`, `go vet`, tests of `internal`, `internal/cli`, `internal/transport`, `internal/bootstrap` (SQLite) and `docs`, 444 web tests, type check. Left to CI: the race detector, PostgreSQL, e2e, HA.

## 2026-12-25 — Proposed: one switch that stops new runs (ADR-127, 134.5 in part; the owner decides)

When something goes wrong, nothing stops everything at once. `operations.enabled` covers commands only, and only an owner can change or read it.

- **Proposed:** ADR-127. "Stop new runs" stops every new command, apply, batch of a rollout, scheduled run and correction by enforcement. What has started finishes. Owners and operators may stop, only an owner may allow again. Everybody sees who stopped it, when and why.
- **Differs from the plan:** 134.5 wanted a button for `operations.enabled`. A rollout would then go on changing hosts under the words "new runs are stopped", so the ADR proposes a switch of its own.
- **Added (design):** `StopRuns`, `StopRunsOn`, `StopRunsApprovals`, `StopRunsAllow`, `PhoneStopRuns`, `PhoneStopRunsOn`, and `stopped` on `TopBar`, `PhoneBar` and `SidebarNew`.
- **Not changed:** the code. Nothing of this is built.
- **Open:** the owner accepts the ADR or changes it. The two other things of 134.5, switching a schedule on and off and reading the audit trail in the web UI, still need their ADR.
- **Affects:** `docs/adr/`, `docs/design/`, `docs/developer/design-parity.md`.
- **Checks:** docs tests. What the ADR says about today was read in the code.

## 2026-12-25 — Every list fits a phone, and a plan on 50 hosts is three rows (119.9 in part, owner)

On a phone the tables scrolled sideways, the title of a run was cut, and its output was far below the host. On every screen a plan had one row for each host and item, so a plan on 50 hosts had 99.

- **Changed (web):** on a phone each row of a table is a card, with the name of the column beside each value (`web/src/components/Table.tsx`). Every list uses it but Hosts, which has its own form. Runs and plans are shorter cards, and a tap anywhere on one opens it. Host and days on Runs are folded.
- **Changed (web):** on a phone the output of a run opens under its host, a second tap closes it, and the tapped host stays under the finger. A run that waits for approval shows no list of hosts without answers.
- **Changed (web):** on a phone **Approve** and **Reject** take the full width, and on the page of one run they stay at the bottom of the screen. Not in the list of approvals, where they could cover what they are about, and not when the command has a **Careful** note, which has to come first.
- **Changed (web):** on a phone everything can be tapped on 44 px, fields have letters of 16 px, because an iPhone zooms into smaller ones, and **In the terminal** and **Copy CLI** are left out.
- **Changed (web):** a plan has one row for each change with the hosts it is for, in the order of the configuration. It also says why an item could not be checked and which other assignment manages the same thing, as the CLI does. An approval of an apply names hosts with the same finding together: first what would change, last what is already right.
- **Fixed (web):** for the text of a file the server says only that it differs, because it can be a secret. The plan showed an arrow with nothing on both sides, and the approval "(none) → (none)". Both say "content: different" now, and the plan says why.
- **Changed (design):** new `PhoneRuns`, `PhonePlan`, `PhoneList` and `PlanMany`; `PhoneRunPage` and `PhoneApprove` are drawn from the app.
- **Not changed:** the API, the server, the CLI, permissions.
- **Affects:** `web/src/components/Table.tsx`, `web/src/phone.ts`, `web/src/config/`, `web/src/run/`, `web/src/pages/`, `web/src/styles.css`, `docs/user/web-ui.md`, `docs/design/`, `docs/developer/design-parity.md`.
- **Checks:** 410 web tests, 7 of them new, and the type check; docs tests. Looked at in a browser: every list at 390 px, runs, plans and approvals in both themes, and what changed at 1280 px. The answers for the plans were made up, because the practice hosts have no root executor. Not tried on a real phone; not run: end-to-end tests.

## 2026-12-25 — What's new, Report a problem, and a page that stops working (138.2, 138.5, owner)

After an update nobody was told what changed, the web UI had no way to the bug form, and a mistake in a page left a white screen.

- **Added (web):** **What's new** says in up to three lines what people notice after an update, above the page, once for each person and browser, with a link to all changes. A new server has none, somebody who is new to the server gets none, and Quiet mode hides it; the account menu opens it at any time. The lines are written by hand in `web/src/news.ts`, because the changelog is made from commits; `CONTRIBUTING.md` says when to change them.
- **Added (web):** **Report a problem** in the account menu, beside a mistake of the server (500 and above, but not 503, which is about its database) and on a page that stopped working. A small window says what will leave the server, then opens the bug form on GitHub in a new tab with the server's version in the field `control-plane-version`. Nothing else is in the address. A security problem is sent to the private form.
- **Added (web):** a page that breaks says "This page stopped working" and offers **Reload the page** and **Report a problem**. The menu and the other pages go on. Before, the whole window was white.
- **Changed (web):** on a phone the buttons at the foot of a window, its close button and the buttons beside an error are 44 px high, like the ones in the top bar.
- **Added (design):** `WhatsNew`, `PhoneWhatsNew`, `ReportProblem`, `PageBroken`, and the two new rows in `AccountMenu`.
- **Not changed:** the API and the server. The web UI asks GitHub for nothing; its pages open only when somebody clicks.
- **Affects:** `web/src/news.ts`, `web/src/components/`, `web/src/main.tsx`, `web/src/styles.css`, `CONTRIBUTING.md`, `docs/user/web-ui.md`, `docs/design/`, `docs/developer/design-parity.md`.
- **Checks:** 403 web tests, 12 of them new, and the type check; docs tests. Looked at on a running server in both themes at 1280 px and at 390 px, and the browser asked no other address; the broken page had a made-up answer of the server. Not run: end-to-end tests; the form on GitHub was not opened.

## 2026-12-25 — A hint before a command that cannot be undone (136.1, owner)

A wrong `reboot` or `rm -r` goes to every chosen host at once, and nothing said so before it started.

- **Added (web, CLI):** the Run window and `machinarchy run` say it when a command can cut the connection or cannot be undone: `reboot`, `shutdown`, `rm -r`, `mkfs`, stopping `ssh` or the network, and others of that kind; also behind `sudo`, `env` or `timeout`, and in `sh -c`. The text says what happens and on how many hosts. The person who approves the run sees it too, in the web UI and with `--approve`.
- **Added (web):** the number of hosts and their environment above the buttons of the Run window.
- **One list:** `internal/cli/commands/shared/caution.json` has the commands and the texts. The CLI embeds it and the web UI imports it, as it does with `docs/brand/tokens.css`: `web/vite.config.ts` and the web stage of the `Dockerfile` name the file. `testdata/caution-cases.json` tests both, and every rule needs a command there.
- **It is a hint, not a guard:** it blocks nothing and asks nothing more, `rm` of one file has none, and no text says that another command is safe. The allow list and approval still decide what runs.
- **Added (design):** `RunPanelCareful` for the new Run window (125).
- **Not changed:** the API, the server, permissions. Workflows and schedules do not show the hint yet.
- **Affects:** `internal/cli/commands/shared/`, `internal/cli/commands/runs/runapproval.go`, `web/src/run/`, `web/src/styles.css`, `web/vite.config.ts`, `Dockerfile`, `docs/user/`, `docs/reference/cli-spec/03-ux.md`, `docs/design/`, `docs/developer/design-parity.md`.
- **Checks:** `go test ./internal/cli/...` passed; 391 web tests, 7 of them new, and the type check; `golangci-lint` on the two CLI packages: 0 issues; docs tests. The web UI was built from only the files that the web stage of the `Dockerfile` copies; no image was built. Looked at on a running server in both themes at 1280 px and at 390 px; the held run had made-up data. Not run: end-to-end tests.

## 2026-12-25 — Design: the page for the approval rules (149.6, owner)

Today two settings of the server decide what waits for a second person, and nobody sees them in the web UI.

- **Added (design):** twelve screens, version `1798232914-bf45`, 195 screens in all: the rules as a list with one sentence each, "What would happen?" for a command before anybody runs it, three ready sets for the first rules, adding and changing a rule, a check before publishing, older revisions, rules that cannot be read (then every change waits), an operator who can only look, a phone and the Day shift. The menu of the settings has **Approval rules**.
- **A proposal, not a decision:** it follows the input for the ADR of 149.1. What the ADR still has to decide is listed in `docs/design/README.md`.
- **Not changed:** the app.
- **Checks:** every screen looked at in the design file's own viewer; docs tests.

## 2026-12-25 — `hosts check` shows each step (107.4)

- **Added:** the answer of `POST /managed/hosts/{id}/check` has `steps`: `address`, `port`, `hostKey`, `login` and `executor`, each `ok`, `failed` or `notChecked`. The first failure stops the check and has the explanation with the next step. `hosts check NAME` prints them; the connection test of **Add host** and **Check now** on a Host's page show them. Agent hosts have none.
- **Promise kept:** the check still sends no command and trusts nothing. The executor cannot be tested without a command, so its step shows what the last run found (`lastKnownAt`), or `notChecked`; it does not change `ready`.
- **Reveals nothing new:** a step has no address, fingerprint or error text. A target that policy forbids fails at `port` with `address` left `notChecked`, so the answer does not tell whether the name exists.
- **Changed:** the check's explanation is about the step: a name that DNS does not know, a port that is open but silent, and a sign-in that timed out now read differently. Reason names are the same.
- **Known limits:** before a key is trusted, a key scan up to 10 minutes old is used again; its steps show that time. The conditions stored on a Host keep the general explanation. `hosts check` of several hosts still prints one line per host.
- **Affects:** `internal/hostaccess/`, `pkg/sshclient/`, `internal/service/managed_hosts_check.go`, `internal/domain/resource/`, the API document, the CLI, `web/src/components/CheckSteps.tsx`, the runbook and user guides.
- **Checks:** `pkg/sshclient`, `internal/hostaccess/...`, `internal/service`, `internal/domain/resource`, `internal/controlmanager/...` and `internal/dispatch/...` passed with the race detector, with each step's failure made on a local test SSH server and tests that no step names an address, a fingerprint or a server's error text. `internal/cli/...`, `internal/transport/http/...`, `internal/bootstrap/...`, `docs`, `make api-compat` and golangci-lint on the changed packages passed. All 349 web tests passed; an earlier run on an overloaded machine had 28 failures, none of which came back. The Host page and the Add host dialog were seen in a browser with a mock API, at 1280 and 390 px in both themes. The whole Go suite and PostgreSQL were not run; no query changed.

## 2026-12-25 — A cancel no longer hides a result (107.3b)

- **Fixed:** in an attached run, a command that ended before the cancel reached it keeps its state, exit code and output; before, the host was `Cancelled` with nothing. The run itself still ends `Cancelled`. This also holds when the cancel comes between the exit status and the end of the SSH call.
- **Changed:** when a run with `--retry` is cancelled while it waits for its next try, a host whose last try ended is `Failed` with that exit code, not `Cancelled`. So `--retry-failed` picks it without `--include-cancelled`.
- **Changed:** the explanation of `cancelled` says that the command may have run in part.
- **Known limit:** output that is still on its way when the cancel arrives is lost. The executor's reply is then cut and does not parse, so such a host is `Cancelled`, never shown with half of its output.
- **Affects:** `internal/dispatch/ssh/attached.go`, `pkg/sshclient/client.go`, the explanation catalogue, `docs/operator/execution.md`, the runbook.
- **Checks:** `internal/dispatch/...`, `internal/hostaccess/...`, `internal/controlmanager/...` and `pkg/sshclient` passed with the race detector; the new tests fail on the code before the fix. `internal/domain/...`, `internal/service`, `internal/transport/http/...`, `internal/cli/...` and `docs` passed, and golangci-lint on the changed packages. The whole suite and PostgreSQL were not run; no query changed.

## 2026-12-25 — A run names a host name that DNS does not know (107.1b)

- **Added:** the error class `host_name_not_resolved`, for command runs (attached and detached), facts, privileged tasks and `hosts prepare`. It was `connection_failed`, or `launch_connection_failed` on a detached run. The text is the one of the Host reason `HostNameNotResolved`; `connection_failed` no longer mentions DNS.
- **Fixed:** `--retry` tries such a host again. When the name disappears after the first connection of a run, a detached launch and a privileged task now say that nothing was sent; before, the outcome was unknown.
- **Decision:** a detached run uses the same name, without a `launch_` twin, so scripts match one name.
- **Known limit:** only "no such name" counts. A DNS server that fails or does not answer is still `connection_failed` or `connection_timed_out`.
- **Test:** one table holds every error of reaching a host with the answer of all five switches (class, not sent, not launched, retried, recheck). It fails when `host_access.go` gets an error that the table does not have.
- **Affects:** `internal/dispatch/ssh/`, `internal/domain/resource/`, `internal/cli/group/render.go`, `docs/api/swagger.*`, the runbook, the upgrade notes.
- **Checks:** `internal/dispatch/...` and `internal/hostaccess/...` passed with the race detector; `internal/domain/...`, `internal/cli/...`, `internal/transport/...` and `docs` passed; `make api-docs`, `make api-compat` (no change that breaks clients of 0.56.0) and golangci-lint on the changed packages passed. The whole suite and PostgreSQL were not run; no query changed.

## 2026-12-25 — A plan starts with one line that sums it up (139.4)

- **Added:** the plan page and `machinarchy assignments plan` start with the same line, for example "3 to change · 12 already right · 1 failed · 2 not checked, on 5 hosts. No result from 1 host." It counts items. Only an item that was observed as compliant counts as right; a conflict, a skipped item and an unknown outcome are "not checked". A host without a result has no items to count, so it is named at the end.
- **Changed (CLI):** this line replaces the "Hosts: N. Items: ..." line at the end of a plan, also in what `assignments apply` shows before it asks. `-o json|yaml`, `-q` and the exit codes are unchanged.
- **Tests:** `internal/cli/commands/shared/testdata/plan-summaries.json` holds the cases; the Go and the web tests both read it.
- **Affects:** `internal/cli/commands/`, `web/src/components/PlanSummary.tsx`, `web/src/pages/PlanPage.tsx`, `docs/user/commands.md`, `docs/developer/design-parity.md`.
- **Checks:** all Go tests of `internal/cli` and `docs`, all web tests, the web build and golangci-lint on `internal/cli` passed. Tried with the CLI on a scratch server, and in the browser in both themes at 1280 and 390 px; the browser plan with mixed results was a changed response, not real hosts.

## 2026-12-25 — A file can be checked without storing it (139.3)

- **Added (API):** `POST /api/v1/managed/configurations/validate` and `POST /api/v1/managed/run-templates/validate`. They run the code that create runs and give the same refusals to the same callers (`inventory:write` and `runs:execute`; an owner session for secret references). They store nothing, write no audit event and contact no host. A configuration or template named `validate` can still be read and deleted.
- **Added (CLI):** `machinarchy configs validate FILE` and `templates validate FILE`. A refusal names the lines of the file where they can be found. Exit code 0 is valid, 2 is not; any other code means that the file was not checked, also with a server that predates this.
- **Affects:** `internal/service/`, `internal/transport/http/v1/managedresource/`, `internal/bootstrap/authz_matrix_test.go`, `internal/cli/`, API description, `docs/user/`.
- **Checks:** the Go tests of `internal/service` and `internal/bootstrap` (SQLite and PostgreSQL), `internal/transport/http`, `internal/domain`, `internal/cli` and `docs`, golangci-lint on the changed packages and `make api-compat` passed. Tried with the CLI on a scratch server. Security review of the change: no finding. The whole Go suite (SQLite), run after 139.4, found the handler file over the size limit of 600 lines; the new handler now has its own file, `configurations_validate.go`. The race detector was not run.

## 2026-12-25 — Two revisions can be compared (139.2)

- **Added (CLI):** `machinarchy configs diff NAME [FROM [TO]]` and `templates diff NAME [FROM [TO]]` show which lines changed, as a unified diff of YAML; by default the last two revisions. `-o json` has `same` and `changes`.
- **Added (web UI):** "What changed" under a configuration's Revisions, and "Compare revisions" on Templates for those who may run. Each line has a sign and a word for screen readers, not only a colour. Both say "No difference" when there is none.
- **Unchanged:** the API and who may read what. The comparison is made from what the server returns for each revision, so a secret stays a reference, and a person who may not read a revision gets the server's refusal.
- **Known limit:** when the parts that differ are very long (about 2,000 lines on each side), they are shown as removed and added as a whole.
- **Affects:** `internal/cli/commands/`, `web/src/`, `docs/user/`, `docs/developer/design-parity.md`.
- **Checks:** all Go tests of `internal/cli` and `docs`, all web tests, the web build and golangci-lint on `internal/cli` passed. Tried with the CLI and the browser on a scratch server, both themes at 1280 and 390 px. The rest of the Go suite was not run: no server code changed.

## 2026-12-25 — A template can name the values a parameter takes (139.1)

- **Added:** a run template parameter takes `allowed`, a list of up to 100 values. The server refuses any other value when a run starts, with a message that names the parameter and not the value. It refuses a list that is empty, repeats a value, or holds a value that does not fit the type, and a default outside the list. The web UI shows a list to pick from; the CLI names the values when one is missing or wrong.
- **Unchanged:** revisions without a list. A list is no permission: whoever may run programs can run the same command without the template, and the docs say so.
- **Compatibility:** an older server refuses a template with `allowed` and stores nothing; the CLI then says to upgrade. An older **replica** that serves beside a new one ignores a stored list, so upgrade every replica first (upgrade note).
- **Affects:** `internal/domain/resource/run_template.go`, `internal/cli/`, `web/src/run/ParamField.tsx`, API description, `docs/user/`, upgrade notes, ADR-106's row.
- **Checks:** failing tests first, then the Go tests of the changed packages and `docs`, all web tests, the web build, golangci-lint on the changed packages and `make api-compat` passed. Tried with the CLI and the browser on a scratch server, both themes at 1280 and 390 px. Security review of the change: no finding. The whole Go suite, the race detector and the PostgreSQL tests were not run for this step; what is stored goes through the same sealed JSON as before. The first commit imported `net/http` in a CLI command, which `TestCLIStaysAnAPIClient` forbids; the next commit takes it out.

## 2026-12-25 — Password hashes are harder to guess (145.18)

- **Changed (server):** new passwords are hashed with bcrypt cost 12, not 10. An account with an older hash gets a new one at its next sign-in; its sessions stay, and a password changed at the same moment is not undone. If the new hash cannot be stored, the sign-in still works and a warning is logged.
- **Fixed (server):** a refused password always costs the work of one comparison at cost 12: for an unknown name, an older hash, and a locked account, which was refused at once before and could be told apart by the time.
- **Measured** on one CPU of a container (Intel i7-9750H, 2.6 GHz), median of 15 comparisons: cost 10 61 ms, cost 11 114 ms, cost 12 221 ms; on half a CPU 110, 220 and 528 ms. Other work ran on the machine at the time.
- **Affects:** `internal/service/` (sign-up, sign-in, password change, first owner, invitations), `internal/store/accounts/`, settings, upgrade notes, ADR-115.
- **Checks:** counted work and time of a refusal are equal for an unknown name, a locked account and hashes of cost 4 to 12; without the extra work both tests fail. `make test-postgres` for `./internal/store/...` with race on both engines, pass; `./internal/service` and `./internal/bootstrap` with race, pass; golangci-lint, 0 issues; documentation tests, pass. Security review by reading: no finding. Not run: a real small server, e2e, HA.

## 2026-12-25 — Agents and tokens are listed in pages, and ended tokens go away (147.8)

- **Added (API, CLI):** `GET /api/v1/agents`, `/api/v1/agents/enrollment-tokens` and `/api/v1/tokens` answer 100 at a time and take `?cursor=` and `?limit=`; before, they had no limit. The CLI reads every page. An agent in the list names its host (`hostId`).
- **Added (jobs):** the hourly clean-up deletes API tokens 90 days after they expired or were revoked, and enrolment tokens 90 days after they expired, used ones too. A token that still works is never deleted, and the audit trail keeps its events.
- **Added (CLI):** `hosts agent-tokens revoke ID` ends an enrolment token whose secret was lost. The API could do it, the CLI could not.
- **Changed (CLI):** `hosts revoke-agent NAME` asks the server which agent serves the host, because the used token it looked at before may be deleted now. With an older server it still looks at the tokens.
- **Changed (server):** a schedule and `GET /api/v1/me` read the one API token they need, not all of the user's.
- **Affects:** `internal/store/agents/`, `internal/store/accounts/`, `internal/jobs/sessionprune/`, the agent and token routes, `internal/cli/`, API description, ADR-119, user, operator and upgrade documentation.
- **Checks:** `make test-postgres` for `./internal/store/...` with race on both engines, pass, with negative tests for wrong cursors, limits and cutoffs, and for the tokens of others; a changed delete condition makes the new test fail. Tests of the service, jobs, transport, agent gateway, bootstrap, domain and CLI, pass; race on the token and agent routes, `sessionprune`, `service` and `cli/api`, pass; golangci-lint, 0 issues; documentation tests, pass. Security review by reading: no finding. Not run: `make api-compat`, e2e, HA.

## 2026-12-25 — Rows are locked before they are checked (145.35)

- **Fixed (server, PostgreSQL):** two enforcement pauses created at once could pass the limit of 20 per assignment, and one ended twice at once was recorded twice. Two changes of one member's environment role at once named the wrong earlier role in the audit trail. A local-enforcement catalog could be stored just after its assignment had changed. Each now locks the assignment or the membership before it reads. SQLite was not affected: it has one writer.
- **Affects:** `internal/store/resources/configs/`, `internal/store/accounts/member_environment_roles.go`.
- **Checks:** the three new tests failed on PostgreSQL before the change; after it they and the tests of pauses, catalogs and environment roles pass 5 times with race on both engines. `make test-postgres` for `./internal/store/...` with race, pass; golangci-lint, 0 issues. Security review by reading: the lock is taken before the check and in the documented order, nothing new is read or answered; no finding. Not run: e2e, HA.

## 2026-12-25 — Database connections and waits have limits (145.30)

- **Added (server, PostgreSQL):** a wait for a lock ends after half the statement limit (10 s by default), and a transaction in which nothing happens for a minute loses its connection, and with it its locks. `lock_timeout` and `idle_in_transaction_session_timeout` in the database URL come first. A request that hits either answers 504 `timeout`, not 500.
- **Added (setting):** `MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME`, 5 minutes by default on PostgreSQL, closes connections that nobody uses.
- **Changed (jobs):** the clean-ups of sessions, failed logins, pruned audit events, run output, fact history, outbox and finished work have 90 s per statement instead of the 20 s of a request, which a large database could exceed at the same place each time. The limit holds for their transaction only (`txn.CleanUp`).
- **Unchanged:** the limits of migrations, and the wait for another server's migrations; SQLite.
- **Known limit:** a pooler such as PgBouncer that refuses unknown parameters must be told about the two new ones; see the upgrade notes.
- **Affects:** `internal/store/`, `internal/platform/bootconfig/`, `internal/transport/http/httperr/`, `internal/bootstrap/`, `machinarchy server` settings, settings, upgrade notes, `.env.example`.
- **Checks:** the new tests failed before the change. `make test-postgres` for `./internal/store/...` with race, pass; `./internal/bootstrap` (`TestEveryProcessLimitsItsDatabaseWaits`, `TestDatabaseOutageAnswers`) with race on SQLite and PostgreSQL, pass; race on `bootconfig`, `httperr`, `txn`, `store/postgres` and `cli/commands/server`, pass; golangci-lint, 0 issues; documentation tests, pass. Not run: the rest of `./internal/bootstrap`, e2e, HA, a server behind PgBouncer.

## 2026-12-25 — The Control Manager follows the metrics settings (145.19)

- **Fixed (server, breaking for some):** the Control Manager accepted `MACHINARCHY_METRICS_LISTEN_ADDR` and `MACHINARCHY_PPROF_ENABLED` and ignored both. With an address it now serves `/metrics` only there, and profiles only there and only when they are on. Without an address, or with `api`, `/metrics` stays on its own port, in production too: that port serves only health checks besides.
- **Affects:** `internal/transport/http/server.go`, `internal/bootstrap/`, settings, observability, deploy, threat model, getting started, upgrade notes, `.env.example`.
- **Checks:** the new test runs the whole Control Manager and failed before the fix, also on what must not be served. `internal/bootstrap`, `internal/transport/http` and `internal/platform/bootconfig` passed with the race detector, as did golangci-lint and `go test ./docs/...`. PostgreSQL, e2e and HA tests were not run for this change.

## 2026-12-25 — The database is not closed under a hanging worker (145.13)

- **Fixed (server):** when a Control Manager worker ignored its cancellation at a stop, the engine logged it but reported a clean stop, so the process closed the database under that worker. The engine now returns `ErrWorkersRunning`, also when another component failed first, and the process skips closing the database and exits with code 1. A normal stop is unchanged.
- **Fixed (server):** after a failed startup scan the engine waited for such a worker without a limit, so the process hung instead of ending. It now waits 2 seconds.
- **Affects:** `internal/controlmanager/engine.go`, `internal/bootstrap/`, runbook.
- **Checks:** the new tests failed before the fix. `internal/controlmanager` and `internal/bootstrap` passed with the race detector, as did golangci-lint on both and `go test ./docs/...`. The whole suite and PostgreSQL were not run for this change.

## 2026-12-25 — The upgrade notes of the open work name the right release

- Releases 0.57.0 and 0.58.0 went out without it, so its entries in `docs/operator/upgrade-notes.md` now say "next after 0.58.0" instead of "next after 0.56.0". Texts only.

## 2026-12-25 — The page of a run: hosts beside their output, what failed first (owner)

A run on 50 hosts was 50 cards below each other. Now the page answers "what went wrong, and where?" without scrolling.

- **Changed (web):** the hosts of a run are on the left and one output is on the right. The page opens on the first host that failed, with its cause and next step (119.2), and stays on it when more of them fail. The address keeps the chosen host, and the arrow keys go through the list. With one host there is no list.
- **Added (web):** hosts with the same state, exit code, reason and output are one row ("47 hosts, Done"), what failed first; the row opens to its hosts (134.1). On from 9 hosts; **Group same results** turns it on and off.
- **Added (web):** the details of a host (`system.facts`) are a table, with the JSON folded away. **The exact command** shows each argument and the limits of the run. While a host prints, the newest lines stay in view until somebody scrolls up, also in the Run window.
- **Changed (web):** **Retry failed hosts** is beside **Run again**. The "What failed" banner with **Jump to error** is gone, because the page opens there. Errors are wrapped. A host without output says why. A run that waits for approval says "asked", not "started". "Retry of" and "Retried by" show short IDs.
- **Changed (design):** a new export, version `1798216923-5d4b`, 168 screens: the six screens of a run's page are drawn from the app, and four are new.
- **Not changed:** the API, permissions, and the Run window's list of hosts. A reader still sees no output; for a reader equal results are compared without it.
- **Affects:** `web/src/run/RunResults.tsx`, `web/src/run/FactsTable.tsx`, `web/src/pages/RunPage.tsx`, `web/src/run/`, `web/src/styles.css`, `docs/user/web-ui.md`, `docs/design/`, `docs/developer/design-parity.md`.
- **Checks:** 384 web tests passed, 19 of them new (395 together with 114), and the type check. Looked at on a running server in both themes at 1280 px and at 390 px: failed, live, waiting, cancelled, a reader, one host, 50 hosts, long output. The live run and the 50 hosts had made-up answers. Not run: end-to-end tests; no Go code changed.

## 2026-12-25 — The web UI is easier for somebody new (owner)

Every page was opened as a new person sees it, on a practice server with 13 hosts and on an empty one, in both themes and on a phone.

- **Added (web):** when a host is added, **Key** picks one that is there or makes a new one in the same place, in the dialog and on the page for the first host: the server makes it, or the page shows the CLI command for a key of your own and picks it when it is there (ADR-108 §5, owner). What was typed stays. The page for the first host has a summary: what is still missing and what happens then.
- **Added (web):** the setup guide says in four lines how a change goes, marks the next step and has a fourth one: invite someone who can say yes, on the first day, because people added then can approve at once (ADR-122 §4). **The words used here** (`/words`) says each page name in one sentence; it is in the account menu, the guide and the search window.
- **Added (web):** a box in the table head selects every host the filter matches (119.9). **Run** on each template. The environment under each host's name when all environments are shown. A Rivet that fits the page on empty pages, with a command to start with.
- **Changed (web):** a plan shows first what would change and folds away what is right; after an apply it says for each host whether it worked and which item failed. Compliance shows first what fails. Rollouts, plans and runs are named by what they are for, with a short ID. People are named; the server itself is "Machinarchy", not "Another member". Codes, cron lines and policy rules are sentences. Commands for the terminal are folded away where a button does the same.
- **Fixed (web):** in the dark theme one of the two tabs of the Run window was white on white, check boxes were white and the calendar icon was black. Runs, Workflows, Plans and Assignments were wider than a phone. The Rollouts page showed two flags that do not exist, and "Server not reachable" a command that does not. A plan did not say which hosts could not be checked. A run's page did not say who asked and who said yes, and an approval did not name the environment.
- **Not changed:** no route, no answer of the API, no permission. A private key never goes through the browser.
- **Seen, not fixed (CLI):** the list of `machinarchy run` calls a run that waits for approval "running" and a rejected one "failed".
- **Affects:** `web/src/`, `README.md`, `docs/user/web-ui.md`, ADR-108, `docs/developer/design-parity.md`.
- **Checks:** 365 web tests passed, 34 of them new (376 together with 114), and the type check. Every command that a page shows exists in today's CLI with its flags. Walked through on a running server: from sign-in to the first run, with a key made by the server and a real SSH host. Looked at in both themes at 1280 px and at 390 px. Plans, rollouts and compliance were seen with made-up answers, because the practice hosts have no systemd. Not run: end-to-end tests; no Go code changed.

## 2026-12-25 — Design, Rivet, pictures and demo follow the app (owner)

- **Changed (design):** a new export with 164 screens (version `1798212443-175b`). New: the first visit, adding a host with its keys, seven empty pages, the words, and nine screens for two-factor sign-in, a fresh code and the only owner who confirms (ADR-123: 104.3b, 104.6, 104.7), so that those steps start with a design. Ten screens showed commands that do not exist.
- **Changed (brand):** Rivet has one face in every drawing and five more poses (server, key, list, clock, magnifier): [`rivet-poses.svg`](../../brand/assets/rivet-poses.svg). The picture of the README header is drawn again with it. The name in the two lockups is drawn as shapes: without the font it was cut off. The link picture says what the README says, "Change control for your Linux servers"; upload `github-social-preview.png` again in the repository's Settings.
- **Changed (docs):** the demo and the four pictures of the README are new.
- **Affects:** `docs/design/`, `docs/brand/`.
- **Checks:** all 164 screens looked at in the design file's own viewer after the last change; `go test ./docs/...` passed; the demo was recorded on a running server with real SSH hosts.

## 2026-12-25 — The upgrade test starts from the last release too (145.23)

- **Changed (test):** `TestUpgradeFromAnEarlierRelease` (was `TestUpgradeFromThePreviousRelease`) upgrades a database of v0.38.2 (migration 45) and one of the last release, v0.56.0 (migration 56).
- **Added (test):** `TestUpgradeBaselineIsTheLastRelease` compares the numbers with the migrations in the tree and the version in `.github/release-please/manifest.stable.json`, without the network. It fails on a migration that is not counted, and names the values to write; if a release came out since, that is the baseline too. Whoever adds the migration raises them in the same change. A release adds no migration, so it does not turn `main` red.
- **Known limit:** a release without a later migration does not fail the test, and a change that raises only `newestMigration` after a release passes; the message names both values.
- **Affects:** `internal/store/upgrade_release_test.go`, `CONTRIBUTING.md`.
- **Checks:** `make test-postgres` passed (SQLite and PostgreSQL), as did the docs tests and golangci-lint on `internal/store`. The failure text was seen with a real extra migration file, with and without a newer version in the manifest; a newer version alone passed. The whole suite and the race detector were not run for this change.

## 2026-12-25 — Two tests no longer fail by chance (148.15)

- **Fixed (product):** when the caller's time limit ended an SSH retry, the answer was "deadline exceeded" and the reason of the tries before it was lost, so a server that drops connections or does not speak SSH could be shown as a timeout. The last reason the server gave is now kept. A cancel stays a cancel, and a login that takes too long stays a timeout. This made `TestSSHUnreachableAndMisbehavingHosts/host_that_does_not_speak_SSH` fail: its random pauses could end just before its 5 seconds. The limit is unchanged.
- **Fixed (test):** `TestConfigApplyResults` looked for `0644` anywhere in the answer, and a time or an id can hold it. It now looks for whole values, on a clock whose times all hold `0644`, and checks first that the operator does see each value.
- **Added (test):** `TestADeadlineDuringARepeatKeepsTheReason`; two of its cases failed on every run before the fix.
- **Affects:** `pkg/sshclient/`, `internal/service/managed_config_apply_test.go`, `docs/operator/execution.md`.
- **Checks:** both tests and the new one passed 200 runs each with the race detector, four at a time. `TestConfigApplyResults` passed on PostgreSQL too. The tests of `pkg/sshclient`, `internal/hostaccess` (both with race), `internal/service` and `docs` passed, and golangci-lint on the changed packages. The whole suite was not run.

## 2026-12-25 — Three texts are right again (148.12)

- **Added (docs):** an upgrade note that the first start builds indexes (migration 000056) and may need a longer `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT`.
- **Fixed (docs):** a sentence of ADR-122 §1 that had lost a comma, and two entries below that were out of date: migration 000055 is merged with 000056, and a new activation link does write a grant.
- **Affects:** `docs/operator/upgrade-notes.md`, ADR-122, this file.
- **Checks:** `go test ./docs/...` passed. No code changed.

## 2026-12-25 — CI tests the Prometheus rules (148.11, finishes 145.24)

- **Changed (CI):** the job `checks` runs `make test-alerts`, so a rule that Prometheus cannot read, or that no longer raises its alert, fails `ci-gate`. A pull request that changes only `deployments/prometheus/` runs it too. `make verify-full` includes it.
- **Affects:** `.github/workflows/ci.yml`, `.github/WORKFLOWS.md`, `mk/checks.mk`.
- **Checks:** passed: `make test-alerts`, and it fails on a copy of the rules with one limit changed; actionlint; `go test ./docs/...`. Not run: `zizmor` (not installed, so `make lint-workflows` stops), the job on GitHub.

## 2026-12-25 — In production the API port no longer serves `/metrics` (145.25)

- **Changed (server, breaking for some):** `/metrics` needs no sign-in, and without `MACHINARCHY_METRICS_LISTEN_ADDR` everybody who reached the API could read it. The API and the monolith now do not serve it in production without that setting, and the start logs a warning that names it.
- **Added:** the value `api` keeps `/metrics` on the API port. Profiling still needs an address of its own.
- **Unchanged:** development without the setting; servers set up with `machinarchy server init`, which have a metrics port already.
- **Known limit:** the Control Manager still ignores the setting and serves `/metrics` on its own `MACHINARCHY_LISTEN_ADDR` (145.19, done since: see above).
- **Affects:** `internal/platform/bootconfig/`, `internal/transport/http/server.go`, settings, observability, deploy, threat model, runbook, upgrade notes, README and `.env.example`.
- **Checks:** new tests ask for `/metrics` in six setups with several paths and methods, and failed first. Passed: `go test -race` of bootstrap, bootconfig and transport; `./internal`, `./docs`; a security review; `make lint`. Not run: e2e.

## 2026-12-25 — A panic in a background loop no longer stops the server, and no log quotes its value (145.40)

- **Fixed (server):** a panic in the agent gateway's watch loop, or in the engine's loops for events, for old events and for the regular scan of all objects, ended the whole process. It is now logged with its stack, counted, and the loop goes on at its next interval. One bad event is given back with a growing delay and those behind it are handled. A panic in the first scan still stops the start with an error.
- **Fixed (server):** a scan that panics gives its lease back. A controller step that panics while it waits for its turn or takes its lease no longer ends the process.
- **Fixed (log):** the value of a panic can quote a row or a secret. The engine, the agent command relay, the dispatchers and the Host probe logged it in full. All now log only its type, except for errors of the Go runtime itself. The handlers of HTTP and gRPC did so already.
- **Added:** `machinarchy_job_panics_total` has the jobs `agent-gateway`, `host-probe`, `outbox-dispatch`, `outbox-prune`, `reconcile` and `resync`.
- **Known limits:** these goroutines still have no guard: the list of detached targets in the poller, the renewal of leases, the watch for cancelled runs, the agent signing keys, the watch of the runtime configuration.
- **Affects:** `internal/controlmanager/`, `internal/agentgateway/`, `internal/delivery/brokered/`, `internal/dispatch/`, `internal/platform/telemetry/panics.go`, `docs/operator/observability.md`. `Engine.dispatchBatch` is split and leaves the list of functions that are too complex.
- **Checks:** the engine's new tests failed first; those of the gateway, the relay and the dispatchers were written with the fix and not run against the old code. Passed: `go test -race` of controlmanager, agentgateway, delivery, dispatch and telemetry; `make test-ha HA_ENGINES=database`; a security review of what is logged; `make lint`. Not run: `make test-ha` with NATS and RabbitMQ, e2e.

## 2026-12-25 — An unreachable database is 503 and a time limit 504, not 500 (147.6)

- **Changed (API):** a database that cannot be reached answers 503 with code `database_unavailable` and `Retry-After: 5`; a request that reaches the time limit of the server or of the database answers 504 with code `timeout`. Both were 500 `internal`. The answer never quotes the database.
- **Unchanged on purpose:** when the connection breaks while a request changes something, the answer stays 500, because the change may have been stored and the CLI and the web UI take 503 as "nothing happened".
- **Changed (log):** a client that left is counted as 499 and is no longer logged as an error.
- **Changed (CLI, web UI):** both explain the new codes, and say after them that a run may exist.
- **Alerts:** the rules we ship count `5..` and need no change. An alert on exactly 500 does; the upgrade notes say so.
- **Known limit:** the CLI commands that start runs do not yet look up the run after a `database_unavailable`.
- **Affects:** `internal/transport/http/httperr/`, the sign-in middleware, the connector in `internal/store/postgres/postgres.go`, `internal/domain/errors.go`, `internal/cli/api/errors.go`, `web/src/run/shared.tsx`, ADR-034, `docs/api/README.md`, runbook, upgrade notes.
- **Checks:** new tests stop the database of a running server on both engines and failed first. Passed: `go test -race` of bootstrap, transport, domain, platform, cli/api and store/postgres; all store tests on PostgreSQL 16 in two halves, after `make test-postgres` as one run reached Go's limit of 10 minutes on a busy computer; the web tests and `tsc`; `make test-alerts`; `make api-docs` changed nothing; `make lint`. Not run: e2e.

## 2026-12-25 — A lease that was released and taken again no longer lets the first owner write (145.9)

- **Fixed (server, PostgreSQL):** giving a lease back deletes its row, so its token starts again at 1. If replica A lost its lease, B took and released it and C then took it, C had the token of A, and A could still store its late result over the newer one. The fence now compares the owner as well as the token, and refuses a fence without an owner.
- **No migration:** the owner was stored already. SQLite has no such leases and is unchanged.
- **Known limit:** an owner that lost its lease and later took the same one again counts as its owner, also for a late write of its first time.
- **Affects:** `VerifyLeaseFence` in `internal/store/resources/core/lease.go`, `LeaseFence` and `Lease.Fence` in `internal/domain/resource/coordination.go`, the engine and the Host probe, ADR-048 in the index.
- **Checks:** a new store test takes the lease with A, B and C and failed first. Passed: `go test -race` of controlmanager, dispatch, domain, the store on SQLite and `./internal`; `make test-postgres` on PostgreSQL 16, whose first run reached Go's limit of 10 minutes on a busy computer; `make test-ha` with the database, NATS and RabbitMQ; `make lint`. Not run: e2e.

## 2026-12-25 — A short run ID opens the run in the web UI (114.6)

- **Fixed (web):** `/runs/r-1a2b3c4d`, the ID as the CLI prints it, opens the run. It is looked up among the 500 newest runs the person may see, as in the CLI. When it fits several, the page lists them; when it fits none, or a run out of sight, it says that there is no run with this ID.
- **Fixed (web):** the tab that is not chosen in the Run window can be read in the dark theme.
- **Affects:** `web/src/pages/RunPage.tsx`, `web/src/run/states.ts`, `web/src/api.ts`, `web/src/styles.css`, `docs/developer/design-parity.md`.
- **Checks:** the new tests failed before the fix. Passed: `tsc --noEmit`, all web tests, `go test ./docs/...`. Seen in a browser against a local server: dark at 1280 px, light at 390 px. Not looked at: dark at 390 px, light at 1280 px, and the list of several runs (tests only).

## 2026-12-25 — Tab offers real choices (114.4)

- **Added (CLI):** Tab offers the fixed values of `-o`, `hosts --status`, `run --state`, `--how`, `--mode`, `--role`, `--host-key-policy` and similar; tags for `--tagged`; saved servers for `switch`, `login` and `--server`; recent plans with assignment and time; recent runs for `trace run`; the status beside a host and the result in words beside a run.
- **Changed (CLI):** `hosts trust` offers only hosts with a key to check, and `run --on` only what the run can reach and is not in the list yet (one request more when an environment is chosen). Nothing falls back to the names of files any more, except where a file is wanted.
- **Security:** a name or description from a server is offered only when it holds letters, digits and `. _ - : / = @ , + ~ %` (rule 4 of the specification, not enforced before; T16).
- **Known limits:** policies, templates, workflows, members, secrets, `tokens revoke`, `hosts packages|drift|prepare` and `--on` outside `run` offer nothing, because each would cost a request that this step does not allow. After a comma in `--on` there is no description: with one, Cobra's script for bash finds no candidate.
- **Affects:** `internal/cli/completion.go`, `internal/cli/commands/shared/completion.go`, `runs/runcomplete.go`, one line in many commands, `docs/user/commands.md`, `docs/reference/cli-spec/02-commands.md`.
- **Checks:** a test walks every command and flag; others count the requests and offer hostile text. Passed: `go test ./internal/cli/... ./docs/... ./internal`, `golangci-lint` on `internal/cli`. Tried by hand in zsh and bash 5 (with git's completion library, not the package `bash-completion`) against a local server. Not run: fish, PowerShell.

## 2026-12-25 — `machinarchy completion install` (114.3)

- **Added (CLI):** turns Tab on for bash, zsh and fish, as specified (D18): it finds the shell, shows the one file it will write and asks. It never changes a startup file; for zsh it prints the lines that are missing. Before, `completion install` printed help and ended with exit code 0. `login` and `--help` now name it.
- **Changed (CLI):** an unknown word after `completion` is an error (exit code 2).
- **Differs from the specification, which is updated:** for zsh only a folder inside the home folder is used, because a person can own Homebrew's shared folder as well. The `fpath` is read from the exported `FPATH` only: ADR-120 allows the CLI to start `git` and `docker` and nothing else. Without it the file goes to `~/.zsh/completions` and the lines are printed.
- **Affects:** `internal/cli/completioninstall*.go` (new), `internal/cli/root.go`, `help.go`, `msg/msg.go`, `docs/user/`, `docs/reference/cli-spec/02-commands.md`.
- **Checks:** C-08 and C-09 are tests now; passed with `go test ./internal/cli/... ./docs/... ./internal`, `golangci-lint` on `internal/cli`, `go vet` for Windows. Tried by hand in a temporary home folder: install and Tab in zsh; the file only for bash. Not run: fish, and bash with its package.

## 2026-12-25 — Home shows the real role and a held run (114.2)

- **Fixed (CLI):** `machinarchy` alone called everyone who signed in with a password "(owner)". It now shows the role the server reports, also in `-o json`, whose fields are unchanged; an older server that reports none gets no role instead of a guess.
- **Fixed (CLI):** a run that waits for approval was "1 running" on the home screen and in `machinarchy run`. Both now say "waits for approval".
- **Affects:** `internal/cli/commands/home/home.go`, `internal/cli/commands/shared/runshow.go`.
- **Checks:** a new test failed first; passed with `go test ./internal/cli/... ./docs/... ./internal`, `golangci-lint` on `internal/cli`.

## 2026-12-25 — An unknown host or word gets a next step (114.2)

- **Changed (CLI):** a command that does not find a host points at `machinarchy hosts`, or at `machinarchy hosts --env any` when an environment is chosen, and then names it. `hosts list` names `machinarchy hosts`, and `hosts web-01` names `machinarchy hosts show web-01`; the same holds for every command that lists and has `show`. The exit codes are unchanged.
- **Affects:** `internal/cli/suggest.go`, `internal/cli/commands/shared/get.go`.
- **Checks:** new tests; passed with `go test ./internal/cli/... ./docs/... ./internal`, `golangci-lint` on `internal/cli`.

## 2026-12-25 — `machinarchy --version` works (114.2)

- **Added (CLI):** the flag the specification documents. It prints the first line of `machinarchy version`, needs no configuration, and stays off the other commands. `README.md` said there is no such flag.
- **Affects:** `internal/cli/root.go`, `README.md`, `docs/user/commands.md`.
- **Checks:** new tests, also with a damaged configuration file; passed with `go test ./internal/cli/... ./docs/... ./internal`, `golangci-lint` on `internal/cli`.

## 2026-12-25 — `login` shows the role that `whoami` shows (114.2)

- **Fixed (CLI):** a password sign-in always said "Role: not reported by this server". It now asks the server, as `whoami` does; only a server that does not say keeps that text. With a saved device token, the line about the token names the role, because later commands use the token.
- **Affects:** `internal/cli/commands/account/login.go`.
- **Checks:** a new test compares both commands; passed with `go test ./internal/cli/commands`, `golangci-lint` on `internal/cli`.

## 2026-12-25 — Home and `hosts show` print short run IDs (114.2)

- **Changed (CLI):** a run is `r-1a2b3c4d` there, as in `machinarchy run`, and can be pasted into `machinarchy run ID`. `-o json` and `-o yaml` keep the whole ID.
- **Affects:** `internal/cli/commands/home/home.go`, `internal/cli/commands/hosts/hostsshow.go`.
- **Checks:** the tests used short IDs as the server's answer, which hid it; they now use whole IDs. Passed: `go test ./internal/cli/commands`.

## 2026-12-25 — The CLI names people instead of `user 1` (114.2)

- **Changed (CLI):** schedules, assignments, rollouts, `trace`, `explain`, configurations, policies, templates and workflows show the username. The names come from the member list, which needs an owner's login session; anyone else sees `user N`, and their own name. It costs one request, two for who may not list members, and only when a person is shown. `-o json` and `-o yaml` keep the number and ask nothing more.
- **Affects:** `internal/cli/commands/shared/people.go` (new), `internal/cli/factory.go` (`OwnerClient`) and the commands above.
- **Checks:** new tests for an owner, for who may not list members, and for JSON; passed with `go test ./internal/cli/commands ./docs/... ./internal`, `golangci-lint` on `internal/cli`.

## 2026-12-25 — The CLI shows every time in local time (114.2)

- **Changed (CLI):** schedules, assignments, plans, applies, rollouts, workflows, policies, configurations, templates, `trace`, `explain`, reports and the end of an approval showed UTC, hosts and tokens local time, and agent tokens the server's format. All are now local, as `2026-12-25 14:05`. `-o json` and `-o yaml` are unchanged. The timetable of a schedule keeps its own time zone.
- **Affects:** `LocalTime` in `internal/cli/commands/shared/schedules.go` (was `ScheduleTime`) and its callers.
- **Checks:** a new test in a time zone two hours from UTC failed first; it also refuses a new UTC time in the commands. Passed: `go test ./internal/cli/commands`, `golangci-lint` on `internal/cli`.

## 2026-12-25 — `hosts remove` says what it removes before it asks (114.2)

- **Changed (CLI):** the first line names the server, the environment, the host and its address, and says that the machine is not touched. Before, a host in a protected environment was asked for the environment's name first, with nothing said about the host.
- **Affects:** `internal/cli/commands/hosts/hostsgroup.go`, `shared/runexec.go`.
- **Checks:** a new test failed first, then passed with `go test ./internal/cli/commands`.

## 2026-12-25 — One rule for environments in `hosts`, `run` and home (114.1)

- **Changed (CLI):** with no environment chosen, `run` finds host names in any environment. Tags, patterns, groups and `all` run in `default` when every match is there; on a terminal they use the one other environment that has the matches, or ask which one; a script is refused with exit code 2 and the command with `--env`. `--yes` never picks an environment. This is the owner's decision of 2026-12-22 and replaces F9. Protected environments and the hash that binds a run to the hosts shown work as before.
- **Changed (CLI):** home suggests a run that works as printed, with `--env` where it is needed, and reads the names of the environments for it when none is chosen (one request more, at the same time as the others). Home and the preview say `all environments`, not `none`.
- **Changed (CLI):** "no hosts match" names the environment that was searched and where the matches are, from what the server shows this caller.
- **Fixed (CLI):** `hosts`, `hosts show` and `hosts check --all` accept `--env any`, which was "not found".
- **Not changed:** schedules, assignments and workflow runs keep `default` when no environment is chosen; a stored rule names it.
- **Affects:** `internal/cli/commands/shared/runtargets.go` (new), `runexec.go`, `schedules.go`, `get.go`, `runs/`, `home/home.go`, `internal/cli/target`, `internal/cli/ui/prompt.go` (a choice without a default), the CLI specification, user docs and upgrade notes.
- **Checks:** new tests cover every cell of the table, protected environments, groups, a token that sees one environment, a stored rule, and feed home's suggestion back to the CLI. Passed: `go test ./internal/cli/... ./internal ./docs/...`, `golangci-lint` on `internal/cli`. Tried by hand with a local server (SQLite) and hosts in three environments, one protected, in a script and on a terminal. Not run: a real run on a host.

## 2026-12-25 — The upgrade notes name the changed event of a run

- **Added (docs):** a row for scripts that follow a run through its event stream: since 145.1 the `operation` event has no output text, and the text comes in the `output` events. The change itself is not new here.
- **Affects:** `docs/operator/upgrade-notes.md`.
- **Checks:** `go test ./docs/...` passed.

## 2026-12-25 — Lists of plans, rollouts, workflow runs and audit events walk an index (145.29)

- **Changed (server):** these lists, the search for rollouts and workflow runs still at work, and the audit events of one target or one plan no longer read the whole history. A page starts at its cursor. The same rows come back in the same order.
- **Changed (audit):** the search by plan compares an indexed value and no longer looks through the JSON details of the events. The events and their hash chain are untouched.
- **Migration 000056 (both engines):** ten new indexes, and `config_plans_assignment` now also holds the time and the ID. Building them reads the tables once at the first start; a large audit table takes longest. Each audit event now writes to one or two more indexes.
- **Measured:** query plans with 20,000 plans, 10,000 rollouts and workflow runs with 50,000 host rows each, and 100,000 audit events, in two workspaces. SQLite steps before and now: rollouts 215,000 and about 1,000; active rollouts 411,000 and under 1,000; active workflow runs 409,000 and under 1,000; plans 97,000 and under 1,000; events of a target or a plan 350,000 and under 1,000. PostgreSQL 16 pages read: rollouts 417 and 107; active rollouts 835 and 43; active workflow runs 736 and 43; workflow runs 316 and 6; plans of an assignment 214 and 32; events of a target 1,822 and 27, of a plan 1,822 and 12.
- **Known limits:** a search by plan without a target, which nothing in the server makes, may still read the details on SQLite.
- **Affects:** `internal/store/migrations/`, `config_plan_list.go`, `config_rollout_list.go`, `config_rollouts.go`, `workflow_runs.go` in `internal/store/resources/configs/`, `ListAuditEvents` in `internal/store/accounts/access.go`.
- **Checks:** a new test runs the old queries beside the new ones over every page and looks at each query plan; without the migration all its plan checks fail. Passed: `make test-postgres`, which includes the upgrade tests; the tests of service, controlmanager, domain and bootstrap on SQLite, `./internal`, `./docs`; the service tests of rollouts, workflows, provenance and audit on PostgreSQL 16; `golangci-lint` on store and domain. Not run: e2e, `make test-ha`, the race detector, the migration on a large real database.

## 2026-12-25 — A plan reads the documents of other assignments once (145.2)

- **Changed (server):** to find conflicts, a plan, an apply, a rollout step, a workflow plan and each sync of catalogs read and parsed the document of every other assignment. The server now remembers which items a revision manages, because a stored revision never changes. The conflicts found are the same.
- **Measured:** one search among 50, 200 and 500 assignments with 10 items each, before: about 40, 170 and 350 ms on SQLite, 110, 500 to 3600 and 1000 ms on PostgreSQL 16 (busy computer); with 500 of 100 items about 3 s on both. Now, after the first search: 0.6, 2 and 5 ms on SQLite, 4, 4 and 10 ms on PostgreSQL, and about 10 ms with 100 items.
- **Why not dropped:** 500 plans with 10 items did fit into the interval of 15 minutes, but not with 100 items (about 26 minutes). The sync of catalogs makes the same search every minute for each assignment with local convergence: 500 of them needed 165 to 500 s, and a step ends after 120 s.
- **Known limits:** after a start, each server process reads every document once more. The list of assignments itself, without documents, is still read for each search. It remembers at most 100,000 items and then starts over. Apart from this, one step makes at most 20 checks a minute, so 500 assignments are checked every 25 minutes, not every 15.
- **Affects:** `internal/service/managed_config_item_keys.go` and its test, `managed_config_plans.go`, `managed_services.go`.
- **Checks:** a new test compares the conflicts with those of the old way, also after a new revision, and failed first (7 documents read again). Passed: `make test-postgres`, `golangci-lint` on service, `go test -race` of controlmanager and `./internal`. `go test -race` of the whole service package, SQLite and PostgreSQL 16, had one failure not caused by this change: `TestConfigApplyResults` looks for `0644` in JSON whose time was `11.064436Z`; it then passed 8 times of 8. Not run: e2e, `make test-ha`.

## 2026-12-25 — Looking at local runs reads only what it shows (145.34)

- **Changed (server):** the drift view of an assignment, which the web UI and the CLI show, reads the newest local run of each host and the number of dropped results. It read all runs of all hosts (up to 20 each) with all their items. The list of catalogs no longer reads the signed catalogs; one is read only when it is sent again. The view is the same.
- **Measured:** 500 hosts with 20 runs each, on a busy computer, one look, before and after. With 10 items: 43 MB and 0.22 to 0.42 s, now 2 MB and 0.15 to 0.38 s on SQLite; 44 MB and 0.6 to 1.0 s, now 2 MB and about 0.1 s on PostgreSQL 16. With 100 items: 311 MB and 1.5 to 5.3 s, now 13 MB and about 0.28 s on SQLite; 312 MB and 4.5 to 7.2 s, now 13 MB and 0.13 to 0.31 s on PostgreSQL.
- **Known limit:** the database still visits every kept run to find the newest, and the drift view of one host still reads the runs of all hosts of its assignments.
- **Affects:** `internal/store/resources/configs/config_catalogs.go`, `internal/service/managed_config_drift_view.go`, `managed_config_catalogs.go`, `internal/domain/resource/config_catalog.go`.
- **Checks:** a new test counts the signed catalogs read and failed first (3 read, none sent). Another compares the newest runs with all runs read in order, with runs that ended at the same moment. Passed: the tests of service, domain, agent gateway and dispatch on SQLite and PostgreSQL 16, `./internal`, `./docs`, `make test-postgres`, `golangci-lint` on store, service and domain. Not run: e2e, `make test-ha`, the race detector.

## 2026-12-25 — Looking after the audit trail does not stop the work (145.28)

- **Changed (audit prune):** the server checks the range before it takes the lock of the chain, writes the checkpoint and `audit.pruned` under it, and then deletes the events 1,000 at a time without it. Before, every audited change waited until all of it was done. When the deletion stops, the prune still counts, the chain verifies, and the hourly clean-up of the Control Manager deletes the rest, only below a checkpoint. If another prune ends in between, the prune is refused and nothing is removed.
- **Differs from ADR-061, item 4** (checkpoint and deletion in one transaction): written down there under "Implementation notes".
- **Changed (audit anchor):** a pass counts on from the last anchor instead of counting the whole trail: about 190 ms before and 20 ms after with 600,000 events on PostgreSQL, and also about 20 ms with 6,000. The first pass still counts everything. `events` in a record is now what the trail should hold; the docs say what that means.
- **Fixed:** `audit verify` beside a prune could report a broken chain. It starts again from the new checkpoint.
- **Known limit:** until a stopped deletion is finished, lists and exports still show the pruned events, and an archive made from such an export is refused for a next prune.
- **Affects:** `internal/store/accounts/` (`audit_walk.go` is new), `internal/jobs/sessionprune/`, `internal/domain/audit.go`, `internal/bootstrap/session_prune.go`, ADR-061, three operator pages. `PruneAudit` needs no complexity exception any more. No migration.
- **Checks:** the four new tests failed first on both engines. Passed: the whole store suite on SQLite and PostgreSQL 16, run in parts, each on its own database; the audit store tests, `internal/jobs/...` and `internal/domain` with race; the audit, session and background job tests of `internal/bootstrap` and `internal/service` with race; `./internal/cli/...`, `./internal`, `./docs/...`; `golangci-lint` on the changed packages; security review of the diff. Not run: `make test-ha`, e2e, the time of a large prune.

## 2026-12-25 — A request with an API token does not send a write each time (145.37)

- **Changed (server):** every request with an API token sent an `UPDATE` that changed the row once a minute. The lookup of the token now also says whether its stored time of use is a minute old; only then a write is sent, one for each token and server also when many requests come at once. A write that failed is tried again by the next request.
- **Unchanged:** the time shown is at most a minute behind, also with several servers. Every request still asks the database whether the token is good, so a revoked token is refused at once.
- **Affects:** `internal/store/accounts/token_use.go` (new), `ResolveAPIToken` in `access.go`. No migration.
- **Checks:** the new test counts the statements and failed first (10 requests, 10 writes). Passed: the whole store suite on SQLite and PostgreSQL 16, run in parts, each on its own database; the token store tests with race; the HTTP middleware tests; `./internal`, `./docs/...`; `golangci-lint` on `internal/store/...`; security review of the diff. Not run: `make test-ha`, e2e.
- **Test (145.26):** the deadlock test looks only at its own database, so suites that run beside it do not disturb it.

## 2026-12-25 — Every failed sign-in is counted, also when two come at once (145.26)

- **Fixed (server):** each failed sign-in also deleted the old entries of all accounts. On PostgreSQL two failures from one network could so end in a deadlock, and the one that lost was logged but not counted. A failed sign-in now writes only its own rows, always in the same order.
- **Changed:** the hourly job that deletes ended sessions deletes old failed sign-ins too, 500 at a time, and passes over rows that a sign-in holds. An entry goes when it is 24 hours old, the longest window that can be set, and blocks nobody, so a Control Manager with other `MACHINARCHY_LOGIN_*` settings than the API cannot shorten a limit. Before, an entry went after two windows (30 minutes with the defaults). `machinarchy_session_prune_failures_total` counts a failure of either part.
- **Limits (128.7, 128.8):** unchanged.
- **Affects:** `internal/store/accounts/`, `internal/jobs/sessionprune/`, `internal/domain/login_throttle.go`, `internal/bootstrap/session_prune.go`, `docs/operator/settings.md`. No migration.
- **Checks:** both new tests failed first (the deadlock on PostgreSQL, SQLSTATE 40P01). Passed: the whole store suite on SQLite and PostgreSQL 16, run in parts; the login and session store tests with race; `go test -race` on `internal/jobs/...`, `internal/bootstrap` and `internal/service`; `./internal`, `./internal/domain`, `./docs/...`; `golangci-lint` on the changed packages; security review of the diff. Not run: `make test-ha`, e2e.

## 2026-12-25 — Point-in-time recovery is tried and measured (145.22)

- **Added:** `scripts/db/pitr-exercise.sh` tries it in throwaway containers: PostgreSQL with WAL archiving, a server that writes during the base backup, a mistake, then the loss of the database. It recovers to the moment before the mistake and to the end of the archive, and starts a server on both.
- **Measured (one run, 1,089 MiB base backup, 139 WAL segments, `archive_timeout` 60 s):** 47 s until the server was ready; at the end of the archive the last 11 s of changes were lost. Both are in the RPO and RTO table.
- **Added (docs):** how to set up the archive and recover. Without `archive_timeout` a quiet server can lose hours.
- **Limits:** the archive was on the same disk, the WAL was mostly bulk data, and other tests ran on the machine. The script does not try a stored secret. It is run by hand, not in CI.
- **Affects:** `scripts/db/pitr-exercise.sh` (new), `docs/operator/maintenance.md`.
- **Checks:** the exercise passed three times (50, 20 and 1,000 MiB of filler), and left no container or volume. Passed: `shellcheck` on the script, `go test ./docs/... ./internal`. Not run: other PostgreSQL versions than 16, `make test-postgres`, HA, e2e (no product code changed).

## 2026-12-25 — Alert rules and service goals for Prometheus (145.24)

- **Added:** `deployments/prometheus/machinarchy.rules.yml`, 25 alerts and 6 recorded numbers for the service goals. Before, the alerts were partly described and partly YAML in `observability.md`. Each alert links to what to do, and the runbook has a table with a line for each, plus the new parts "The API is slow" and "Audit anchors fail". The docs have examples for the size of the database and the age of the backup, which other tools measure.
- **Added (checks):** `make test-alerts` runs `promtool` in a pinned container; the tests raise every alert. A Go test fails when a rule reads a metric that the code does not build, an alert has no `promtool` test or no line in the runbook, or a link has no heading.
- **Changed (docs):** the table of service objectives says how each goal is measured. "Host drift repaired" has no metric. A heading in `maintenance.md` that was glued to the line before it is a heading again.
- **Not done here:** CI did not run `make test-alerts` with this change; it does since the entry "CI tests the Prometheus rules".
- **Limits:** the Control Manager does not count readiness answers, so its readiness needs `up` or a probe. The Go test reads the source, not a running server.
- **Affects:** `deployments/prometheus/` (new), `docs/alert_rules_test.go` (new), `mk/checks.mk`, `docs/operator/` (observability, maintenance, runbook).
- **Checks:** passed: `make test-alerts`, `go test ./docs/... ./internal`, `golangci-lint` on `./docs/`. A wrong metric name and a wrong link each made the Go test fail. By hand: Prometheus 3.8.1 scraped a throwaway monolith (SQLite, agent gateway, anchor file) with the windows cut to 1 minute; all 31 rules evaluated without an error, the goals had values, and the alert for a host that does not answer went pending. No agent was connected, so the metrics of agent messages, commands given up and detached polls were checked in the source only. Not run: `make lint-workflows` (no workflow changed), PostgreSQL, HA, e2e.

## 2026-12-25 — A test keeps new API routes in one form (147.22)

- **Added (test only, no route changes):** a test reads the API description and fails for a route that differs from ADR-126 §1: lists and paging, the expected revision, deletions, 422, and the answers 201 and 202. The 62 routes that differ today are in a list in the test, each with what differs. It fails too when an entry is no longer needed.
- **Limit:** the description does not show everything. The test cannot see a 201 for work that goes on, what a too large `limit` does, or the error code of a 409.
- **Affects:** `internal/transport/http/v1/spec_form_test.go` (new).
- **Checks:** 18 wrong routes, added one at a time to the real description in memory, are each found, and three right ones pass. By hand: a wrong route written into `swagger.json` made the test fail; taken out again. Passed: `go test -race` on the package, `go test ./docs/... ./internal`, `golangci-lint` on the package.

## 2026-12-25 — A release is public only when its images are scanned and signed (145.21)

- **Changed (release):** `release.yml` now builds, scans and signs the three images before Release Please makes the tag and the GitHub Release; before, they came minutes after it. Their version comes from the release pull request that `prepare` finds, not from the finished release. When all three are signed, the new job `tag-images` adds `X.Y.Z`, `X.Y`, `latest` and `main`. An image that cannot be built, scanned or signed leaves no release and moves no tag; "Re-run failed jobs" repeats the step.
- **Changed:** a commit message with `[docker skip]` no longer leaves the images out of a release. In the title of a pull request it still skips the build in `template-docker.yml`, which no pull request job calls today.
- **Changed:** `template-docker.yml` adds only the tag `sha-<commit>`, after the signature; `tag-images` finds the signed images by it. The label `org.opencontainers.image.version` holds the full version (`0.56.0`, it was `0.56`).
- **Permissions:** the call of `release.yml` in `ci.yml` may now also write packages and security events; each job still asks only for what it needs. The job `docker-production-delivery` is gone.
- **Known limits:** if only the Release Please job fails after the images are tagged, `latest` already points to the new version until it is run again. The notes and binaries are still uploaded about half a minute after the release is public.
- **Affects:** `.github/workflows/ci.yml`, `release.yml`, `template-docker.yml`, `.github/WORKFLOWS.md`.
- **Checks:** passed: actionlint; the tagging script taken from the workflow with a stand-in for `docker` (all images there, run twice, one missing, a bad digest, a pre-release); `prepare` with a stand-in for `gh`; the conditions of the release jobs for a failure in each of them; `go test ./docs/...`. **Not run:** `zizmor` (not installed, so `make lint-workflows` stops), tagging against a registry, a real release, a real failed scan.

## 2026-12-25 — A pull request is stopped by a broken takeover and by falling test coverage (145.7)

- **CI:** `ha` now runs on pull requests too, as one job with delivery from the database: a Control Manager is killed during a detached SSH run and during a burst of agent commands (`make test-ha-short`). All scenarios on all three engines still run after the merge. `coverage` runs on pull requests and fails below `COVERAGE_FLOOR` (46; CI measured 46.8 % on 0c7fcc8a). Both gate `ci-gate`; a pull request of documents or web UI files only skips both.
- **CI:** the PostgreSQL and RabbitMQ service images are pinned by the digests the last run on `main` pulled. Dependabot does not read them; they are raised by hand.
- **Fixed (test):** the scenario killed the Control Manager as soon as every target was `Running`, which is before the launch is recorded. On a busy computer four of six targets then ended `Interrupted/dispatch_lost`, as designed for a launch whose outcome is unknown. The test now waits until every host confirmed the launch.
- **Time:** 3 to 5 minutes beside the race tests and `real-hosts`, which take longer, so a pull request should not end later.
- **Known limit:** the HA harness still starts `postgres:16-alpine` and the RabbitMQ image by tag.
- **Affects:** `.github/workflows/ci.yml`, `.github/WORKFLOWS.md`, `mk/checks.mk`, `test/ha/`, `CONTRIBUTING.md`.
- **Checks:** passed: `make test-ha-short` with the pinned agent (failed once before the test was fixed), the coverage step taken from the workflow with a total above and below the floor and with an empty profile, actionlint, `go vet` and `golangci-lint` on `test/ha`, `go test ./docs/...`. **Not run:** `zizmor` (not installed, so `make lint-workflows` stops), the NATS and RabbitMQ scenarios, the jobs on GitHub, a pull request that fails on purpose.

## 2026-12-25 — A refused approval says why, next to the button (148.8)

- **Web UI:** a refused decision is shown on the card it belongs to, above the buttons, for runs and applies, rollouts, workflow runs and enforcement, and on a run's page. It was one line at the top of the page. The text is the server's own, so an owner who must wait (ADR-122) reads who set up which account and from when it works; **Reject** stays usable. When the item has left the list, the page says it as before.
- **CLI:** for this refusal, "Why" and "Next" name the 7 days and another owner; they sent the reader to API tokens and runtime configuration. A server message is now cut after 1000 characters, not 500, so the day at its end is kept. `run --approve` said "approv run" in its error.
- **No change to the server.** An older server's answer is shown as it is.
- **Docs:** web UI guide; the product vision says M1 is done and M2 was released in 0.54.0.
- **Affects:** `web/src/run/`, `web/src/pages/Approvals.tsx`, `web/src/pages/RunPage.tsx`, `internal/cli/api/errors.go`, `internal/cli/commands/runs/runapproval.go`.
- **Checks:** the new web and CLI tests failed first. Passed: all 330 web tests with two workers (a run with the default number, while an HA suite used the computer, had 9 time-outs in other files), `tsc`, `go test -race` on `internal/cli`, `go test ./internal`, docs tests, `go vet` and `golangci-lint` on `internal/cli`. In a browser against a real server, an owner who must wait tried a run, a workflow run and enforcement: dark at 1280 px, light at 390 px, no sideways scroll; rejecting the refused run worked. The CLI was tried the same way for a run and a workflow run. A rollout was checked by tests only. Not run: e2e, HA, PostgreSQL (no server change), an older server.

## 2026-12-25 — A new activation link starts the 7-day wait too

- **Fixed (ADR-122 §1, owner's decision):** an owner who gives out a new activation link for a member who has not activated yet is recorded as having set up the account. Without this they could activate an account that somebody else added over a week ago, ask with it and approve as themselves at once. This closes the known gap of the entry below.
- **Affects:** `internal/store/accounts/member_add.go`, ADR-122, `docs/operator/` (execution, threat model). No new migration.
- **Checks:** the new store and service tests failed first on SQLite and PostgreSQL. Passed: `go test -race` on store, service and domain (SQLite); the member and grant store tests and the approval wait tests on PostgreSQL 16; docs tests, `./internal`, `golangci-lint` on the changed packages; the diff was read for security. Not run again: the other tests on PostgreSQL, e2e.

## 2026-12-25 — One person cannot approve their own change with a second account (148.7)

- **Added (ADR-122):** accounts that one person added, invited or raised in the last 7 days count as one person for an approval. The server follows this back from the requester and from the approver; if both trails share an account, the approval is refused with 403 `permission_denied`. The message says who set up which account, and from when this owner may approve.
- **One check in all four places:** runs and applies, both stages of a rollout, workflow runs (before the first step and in a step), enforcement. For rollouts and workflow runs, whoever started and whoever last resumed both count. When the grants cannot be read, the approval fails.
- **Not affected:** rejecting, approvals already given, owners outside the trail, accounts from before the upgrade, and accounts set up within 24 hours after the first account of the server. The 7 days and 24 hours are constants.
- **Known cost:** with one owner, nobody can approve the changes of an operator added this week.
- **Known gap, closed since:** a new activation link wrote no grant; see the entry "A new activation link starts the 7-day wait too".
- **Not built yet:** the web UI and the CLI do not show the reason in every place (roadmap 148.8).
- **Affects:** `internal/domain/one_person.go`, `internal/service/approver_rule.go` and the four approving services, `internal/transport/http/httperr/`, `internal/bootstrap/runtime.go`, `docs/operator/` (execution, threat model, upgrade notes), `docs/user/commands.md`, ADR-122, ADR-066.
- **Checks:** the new tests failed first: all four ways around the approval were let through in all four places, on SQLite and PostgreSQL. Passed: `go test -race` on every package but `test/e2e` and `test/ha`; all store and service tests on PostgreSQL 16; `test/e2e` with the agent source and the root executor, where a second owner approves over HTTP on a server in its first day; `go vet ./...`; `golangci-lint` on the changed packages; the diff was read for security. A search for every write of an approval found no fifth place. Not run: `make test-ha`, `make vuln`, RabbitMQ and SSH facts in e2e, a look in a browser.

## 2026-12-25 — The server remembers who set up each account (148.6)

- **Added (ADR-122 §1, §5):** migration 000055, table `member_grants`: who added, invited or raised an account, and when last. A row is written in the transaction of the change: when an owner adds an account, when an invitation is accepted (by whoever sent it), and when a workspace role goes up. No row for a lower or equal role, the first owner, an account that registered itself, or an invitation that names nobody.
- **Kept on purpose:** the rows stay when a member is removed. Accounts from before the upgrade have none.
- **Nothing is refused yet:** the store can list the grants of a workspace and say when its oldest account was created; approvals use both from roadmap 148.7 on.
- **Internal:** `UpdateWorkspaceMemberRole` takes the ID of the account that makes the change; 0 is the server itself.
- **Affects:** `internal/store/accounts/`, `internal/store/migrations/`, `internal/domain/`, `internal/service/member_service.go`, `bootstrap_owner.go`, ADR-122.
- **Checks:** the new store test failed first on both engines. Passed: `go test` on store, service, domain, bootstrap, docs and `./internal`; all store tests on PostgreSQL 16, with the upgrade from an older schema; `go vet`, `golangci-lint` on the changed packages; the diff was read for security. Not run: `-race`, e2e.

## 2026-12-25 — A short database outage does not fail a starting run (145.39)

- **Fixed:** when the database was away for a moment while a run started, such as during a PostgreSQL restart, its hosts failed for good. A target that has not started now waits up to one minute for the database and then starts. This covers commands (attached and detached, also the next attempt of a run marked with retry), facts over SSH and privileged tasks.
- **Cause of each error class:** `host_snapshot_stale` and `access_profile_unavailable`: any error of the reads of the host and its access entry. `launch_access_unavailable`, and `access_profile_unavailable` at the connection: the credential lookup reported "connection refused" as "access denied". `connection_failed` and `launch_connection_failed`: neither SSH nor a host key; the executor on the host was fine, but its record could not be saved.
- **Never twice:** only errors of the database itself are tried again, and only while the command has not been sent. A connection that broke during or after sending is never tried again. The check of the executor on the host can run again; it starts no command.
- **Still at once:** a deleted or disabled access entry, a changed host and a refused credential. A cancel, the run's deadline, a lost lease and a stopping worker end the wait, and nothing is sent.
- **Security:** a credential that cannot be checked is refused as before; the refusal only says that asking again may work. Every new try checks everything again. A host whose executor file was changed is still reported as `executor_checksum_mismatch` when the record cannot be saved (before: `connection_failed`).
- **Known limits:** an outage longer than a minute ends with the same error classes as before. A configuration task that carries secret values does not wait: when their lookup, or the credential lookup after it, meets the outage, the target fails as before. Database errors that are not an outage, such as an unreadable row, also take the minute.
- **Affects:** `internal/domain/resource/no_answer.go` (new), `internal/dispatch/core/answer.go` (new), `internal/dispatch/ssh/`, `internal/dispatch/dispatcher.go`, `internal/secrets/`, `internal/hostaccess/`, `docs/operator/runbook.md`.
- **Checks:** the new tests failed first on the old code, with every one of these classes. The HA scenario "restart PostgreSQL" run alone: before, 5 of 10 targets failed in one run on this branch (29 of 40 in four runs on `main`); after, five runs passed with no failed target. Passed: `make test-ha HA_ENGINES=database`, `go test -race` on dispatch, Control Manager, `internal/secrets`, `internal/hostaccess` and `internal/domain/resource`, `go test ./internal ./docs/... ./internal/bootstrap/...`, `golangci-lint`. The diff was read for security. Not run: the HA suite with NATS, store tests on PostgreSQL (no store code changed), e2e.

## 2026-12-25 — Following a run costs little (145.1)

- **Changed:** all who follow one run on a server share one read a second, and that read opens only the output that changed. Before, every open page read the whole run each second, opened the output of every host and got all of it again after each reconnect.
- **Measured** (SQLite, 100 hosts with full output, one of them running, 5 viewers, 25 seconds with one reconnect; server and clients together): 215 MB sent before, 33 MB now; 23.1 s of CPU before, 2.4 s now; 20.4 GB allocated before, 0.6 GB now. Repeat it with `MACHINARCHY_MEASURE_EVENTS=1 go test ./internal/transport/http/v1/managedresource -run TestMeasureFollowing -v`. Not measured on PostgreSQL.
- **API (changed):** in `GET /api/v1/managed/operations/{id}/events` the `operation` event has no output text any more, only its sizes; the text comes in the `output` events, as before. An `output` event has an id, and a reconnect with `Last-Event-ID` gets only what changed since. An id that does not fit the run counts for nothing. `GET /operations/{id}` is as it was.
- **Rights:** each viewer's rights are checked at every read, as before. When a viewer may no longer read the output, the stream now ends, and the reconnect shows what is left; before, it went on with empty output. A token limited to environments gets `output` events when it may read the output there, as the output endpoint allows.
- **Known limits:** the last read of a run, with its output, stays in memory for 10 seconds after the last viewer left, for at most 50 runs. A change can show up to a second later than before. A stream that was refused (429, or a proxy's 502) is opened anew by the page and gets all output once more.
- **Affects:** `internal/store/resources/operations/operation_read.go` (new, `GetOperation` moved there), `internal/service/operation_follow.go` (new), `internal/transport/http/v1/managedresource/events.go`, `events_output.go` (new), `docs/api/`, comments in `web/src/live.ts`.
- **Checks:** the new stream tests failed first on the old code. Passed: `go test -race` on service, domain and the HTTP package, the tests of dispatch and Control Manager, all store tests on SQLite and PostgreSQL 16 (in parts), all 325 web tests, `golangci-lint`, `go test ./docs/... ./internal ./cmd/...`. In a browser: a run on 30 hosts over two reconnects got 40, 11 and 7 output events, and nothing was missing at the end. The diff was read for security. Not run: e2e, `make test-ha`.

## 2026-12-25 — The store never renames a host (145.38)

- **Fixed (inside the server):** an update of a host's labels or environment also wrote its name, so a name that is taken would have ended in a server error. Nothing could trigger it: both callers pass the name the host has, and no request holds a name. Host names stay fixed, so the name is out of the update, and a caller who passes another name gets `ErrInvalidResource` (422).
- **Left:** `UpdateHostMetadataCommand` still has the `Name`, now only checked. Removing it changes `internal/service/managed_resources.go`, which other work is changing at the moment.
- **Affects:** `internal/domain/resource/host.go`, `commands.go`, `internal/store/resources/hosts/hosts.go` and tests that renamed a host.
- **Checks:** the new contract test failed first with the unique constraint. Passed: the store tests on SQLite and PostgreSQL 16 (`scripts/db/test-postgres.sh`, all store packages), domain tests, the host tests of service, HTTP and CLI, `golangci-lint` on domain and store, `go test ./docs/... ./internal`. Not run: e2e.

## 2026-12-25 — One detached run that cannot be read does not stop the others (145.10)

- **Fixed:** when the stored progress or launch handle of one detached run could not be decrypted or decoded, no detached run on the server was polled any more. Now only that run waits. It ends as Lost with `outcome_unknown` at its deadline plus 5 minutes, like a run whose host cannot be reached, and its Operation can finish. The unreadable value is replaced at that moment, not before, and only if a new one can be stored. The time limit is stored in the handle, so a run whose handle is unreadable ends 24 hours after its Operation started, the longest a run may take.
- **Changed:** the kept output of a detached run is opened only when the run is due. It was opened for every running target each second.
- **Shown:** the log names the run and the host, never the content; `polls_total{outcome="unreadable"}` counts each try.
- **Known, not changed:** until such a run ends, reading its Operation still fails, so it cannot be cancelled.
- **Affects:** `internal/store/resources/operations/operation_detached.go`, `internal/dispatch/ssh/poller.go`, `poller_progress.go` (new), `internal/domain/resource/`, `internal/dispatch/core/metrics.go`, `docs/operator/observability.md`, `docs/operator/runbook.md`.
- **Checks:** the new end-to-end test failed first for both values. Passed: `go test -race` on `internal/dispatch/...` and `internal/domain/resource`, a test with 500 running targets of which 3 are due, `make test-postgres`, `golangci-lint` on the changed packages, `go test ./docs/... ./internal`. Not run: e2e, `make test-ha`.

## 2026-12-25 — The code size checks pass again

- **Changed (no behaviour):** the calls for secrets moved from `client.go` to `secrets.go` in the API client, because the pages of 147.7 took the file over 600 lines. The rate limiter needs no complexity exception since 147.11, so its entry is gone.
- **Affects:** `internal/cli/api/`, `internal/architecture_test.go`.
- **Checks:** the two tests of `./internal` failed before and pass now. Passed: `go test -race` on `./internal`, the API client and the CLI commands; `golangci-lint` on them; `go test ./docs/...`.

## 2026-12-25 — The upgrade note on long lists of secrets names the right release

- **Fixed (docs):** the note of 147.7 said "next after 0.54.0", but 0.55.0 was released without that change. It now says "next after 0.55.0".
- **Affects:** `docs/operator/upgrade-notes.md`.
- **Checks:** `go test ./docs/...` passed.

## 2026-12-25 — ADR-123 to ADR-126 are accepted

- **Decided (owner; 104.2, 145.4, 147.14, 147.18):** all four are accepted as proposed, with every open question answered as recommended. ADR-123: a second factor for owners, a fresh code for the listed dangerous actions, and a server's only owner may confirm a held change, recorded as "confirmed". ADR-124: only the Control Manager can open stored SSH credentials. ADR-125: server and agent each speak a range of protocol versions. ADR-126: one form for new API routes, and 90 days of notice before one goes away.
- **Not built yet:** nothing in the product changes.
- **Affects:** the four ADRs, the "Amended by" lines of the ten they amend, the ADR index.
- **Checks:** `go test ./docs/...` passed.

## 2026-12-25 — ADR-126 is proposed: one form for all API routes

- **Proposed (147.17), not decided and not built:** one form for lists, cursors, expected revisions, deletions and refusals, for new routes from now on and kept by a test. Old routes change together in one release shortly before 1.0. A route that goes away is announced at least 90 days before, also with the headers `Deprecation` and `Sunset`.
- **Counted today** in the API description: of 34 lists 17 have a cursor in the answer and 11 are bare arrays; the expected revision has five names.
- **For the owner:** four questions at the end of the ADR, each with a recommendation.
- **Affects:** ADR-126 (new), "Amended by" lines in ADR-032, ADR-034 and ADR-101, the ADR index.
- **Checks:** `go test ./docs/...` passed. No code changed.

## 2026-12-25 — ADR-125 is proposed: how the agent protocol gets a second version

- **Proposed (147.13), not decided and not built:** the server names the protocol versions it speaks in a signed answer, and the agent picks one. Both speak the newest version and the one before it, the older one for at least 6 months. An agent that is too old gets a signed refusal that agents released today can already read, instead of "invalid request".
- **For the owner:** four questions at the end of the ADR, each with a recommendation.
- **Affects:** ADR-125 (new), an "Amended by" line in ADR-068, the ADR index. Nothing changed in the agent repository.
- **Checks:** `go test ./docs/...` passed. No code changed.

## 2026-12-25 — ADR-124 is proposed: which process may open SSH credentials

- **Proposed (145.3), not decided and not built:** where the API and the Control Manager run apart, host checks move to the Control Manager, and credentials are sealed with a public key whose private half only the Control Manager has. The ADR compares this with moving only the checks and with leaving it, and says for each what somebody who controls the API process can still read. The monolith gains nothing.
- **Fixed (docs):** `docs/developer/architecture.md` said that the API does no SSH work. It does for an on-demand host check, as the threat model already said.
- **For the owner:** four questions at the end of the ADR, each with a recommendation.
- **Affects:** ADR-124 (new), "Amended by" lines in ADR-026, ADR-038 and ADR-039, the ADR index, the architecture page.
- **Checks:** `go test ./docs/...` passed. No code changed.

## 2026-12-25 — ADR-123 is proposed: a second factor for owners and fresh codes

- **Proposed (104.1), not decided and not built:** time-based codes for owners with recovery codes; a fresh code in the request before execution or the SSH network rules are widened, somebody becomes an owner, or another owner's second factor is removed; the only owner of a server may confirm their own held change, and that of an operator they just added, recorded as "confirmed" and not as "approved".
- **For the owner:** seven questions at the end of the ADR, each with a recommendation.
- **Affects:** ADR-123 (new), "Amended by" lines in ADR-041, ADR-066 and ADR-122, the ADR index.
- **Checks:** `go test ./docs/...` passed. No code changed.

## 2026-12-25 — An audit anchor that is refused waits longer before the next try (147.19)

- **Changed (server):** when the anchor endpoint answers 4xx (a wrong address, token or format), the next try is 5 minutes later, the longest pause, instead of after 30 seconds and slowly less often. 408, 429, 5xx and an endpoint that does not answer are tried again as before. The pause is for all workspaces, as the backoff always was. The log says when the next try is.
- **Metric (added):** `machinarchy_audit_anchor_refused_total`; these attempts still count in `_audit_anchor_failures_total` too.
- **Decided, not changed:** a repeated anchor keeps getting a new key. ADR-063 calls copies harmless, and a new test shows it: when an answer is lost, the sink holds two records for one head, and `audit verify --anchors` accepts both and what follows. The docs said to drop copies by `anchorHash`, which does not find these; corrected.
- **Affects:** `internal/auditanchor/sink.go`, `internal/jobs/auditanchor/job.go`, `docs/operator/observability.md`.
- **Checks:** the pause and metric tests failed first; the test of copies passed before too. Passed: `go test -race` on both anchor packages (3 times), the anchor check of the CLI, the architecture and docs tests, `golangci-lint` on both anchor packages, `make test-postgres`. Not run: `make test-ha`, e2e.

## 2026-12-25 — A panic in a background job does not end the server (145.14)

- **Fixed (server):** a panic in the audit anchor, the clean-up of run output, finished work, fact history or sessions, or in the delivery of agent commands from the database ended the whole process. Now it is logged with its stack and counted, and the job runs again at its next interval, as after any other failure. The listener for new agent commands starts again after one poll interval; the delivery is not ready until a poll works.
- **Nothing stays held:** each pass has a context of its own that ends with it, so a transaction or a result set left open by a panic gives its locks and connection back (SQLite has only one). The lease of the clean-up of finished work is released.
- **One bad row stops less:** a workspace whose anchor panics leaves the other workspaces theirs, and a kind of finished work the other kinds. The anchor lag keeps growing.
- **Metric (added):** `machinarchy_job_panics_total{job}`. The log has the type of a panic, never its value, which can quote a row or a secret; the runtime's own errors are shown in full.
- **Known, not changed:** some loops can still end the process with a panic: the registration and queue gauges of the agent gateway (`watch` in `internal/agentgateway/delivery.go`), and the event dispatch, clean-up and repeated scan of the Control Manager.
- **Affects:** `internal/platform/telemetry/panics.go`, `internal/jobs/`, `internal/delivery/database/`, `internal/bootstrap/agents.go`, `internal/testutil/jobtest/`, `docs/operator/observability.md`.
- **Checks:** the new tests ended the test process first. Passed: `go test -race` on the jobs, delivery, telemetry, bootstrap, agent gateway, gRPC and architecture tests, the new tests 15 times with race, `go test ./docs/...`, `golangci-lint` on `internal/`. Not run: `make test-postgres`, `make test-ha`, e2e.

## 2026-12-25 — The unused password-reset methods are gone

- **Removed (145.17):** `SaveUserResetToken` and `UpdateUserPassword` of the user store. Nothing called them, and the first would have stored a token as given. Changing a password works as before: it has its own code. The columns `reset_token` and `reset_token_expires` stay (no migration).
- **Affects:** `internal/domain/user.go`, `internal/store/accounts/accounts.go`.
- **Checks:** a search of all Go code found no caller. Passed: `go build` and `go vet` on everything, the store tests on SQLite and PostgreSQL 16, `go test -race` on `internal/domain`, `internal/service`, `internal/transport/http` and `docs`, `golangci-lint` on the changed packages. No new test: only unused code was removed.

## 2026-12-25 — A test of cancelling does not depend on the speed of the machine

- **Fixed (tests, 145.16):** `TestCancelDuringDispatch` failed when the machine needed longer than the dispatcher's lease of 200 ms for its first steps. The controller's clock now stands still and is moved past the lease by the test, without waiting. It still proves that a cancelled Operation ends when its dispatcher never answers. No product code changed.
- **Affects:** `internal/controlmanager/operation_controller_test.go`.
- **Checks:** a pause of 400 ms made the old test fail each time and the new one pass. Passed: 200 runs with the race detector, four at a time, beside 12 processes that kept the CPU busy; `go test -race` on the package; `golangci-lint`.

## 2026-12-25 — A database that never answers does not hold a new connection

- **Fixed (145.20):** the connect timeout covered only the first ping. A PostgreSQL server that accepted a later connection and never answered held its caller for as long as the caller's context allowed, and the listener for agent commands for ever. `MACHINARCHY_DATABASE_CONNECT_TIMEOUT` (5 s) now ends every attempt to connect, for each address, also of the listener, which then tries again. A `connect_timeout` in the URL is used instead when it is set.
- **Known limit:** a connection that is already open and goes silent is not covered here.
- **Affects:** `internal/store/postgres/`, `internal/bootstrap/runtime.go`, `docs/operator/settings.md`.
- **Checks:** the new tests failed first, against a listener that accepts and never answers. Passed: `go test -race` on `internal/store/postgres`, `internal/bootstrap`, `internal/agentgateway` and `internal/delivery` with PostgreSQL 16; `make test-postgres`; `make test-ha` with all three engines; `golangci-lint` on the store and bootstrap.

## 2026-12-25 — PostgreSQL with one connection is refused at the start

- **Fixed (145.11):** with `MACHINARCHY_DATABASE_MAX_OPEN_CONNS=1` on PostgreSQL the server waited for itself until the migration time limit (10 minutes), because the migration lock held the only connection. The configuration is now refused at once, and the message names the setting. PostgreSQL needs at least 2; SQLite still needs exactly 1.
- **Affects:** `internal/platform/bootconfig/database.go`, `docs/operator/settings.md`.
- **Checks:** the new test failed first. Passed: `go test -race` on `bootconfig`, `internal/bootstrap`, `cmd` and `docs`, `make test-postgres`, `golangci-lint` on `bootconfig`. Not run: `make test-ha`.

## 2026-12-25 — A PostgreSQL migration gives up on a locked table

- **Fixed (145.6):** a migration waited for a table lock until the migration time limit (10 minutes), and every request for that table queued behind it. Each lock wait of a migration now ends after 10 seconds. The start stops with the number of the migration and what to do; that migration is rolled back whole, and the next start goes on with it. The wait for another server's migrations is as long as before, and SQLite is unchanged. No setting, no migration.
- **Affects:** `internal/store/migrator.go`, `docs/operator/maintenance.md`.
- **Checks:** the new test failed first on PostgreSQL 16. Passed: `make test-postgres`, `golangci-lint` on `internal/store`, `go test ./docs/`. Not run: the race detector, `make test-ha`, a large database.

## 2026-12-25 — The list of secrets is complete, with pages (147.7)

- **Fixed (API):** `GET /secrets` returned the first 100 secrets and did not say that there were more. It now takes `limit` (default 100, maximum 200) and `cursor`; when there are more secrets, the header `X-Next-Cursor` holds the cursor of the next page. The body is the same list as before. A wrong cursor or limit gets 400.
- **Fixed (CLI):** the CLI reads all pages, so it lists every secret.
- **Known limit:** an older CLI still shows only the first 100. The upgrade notes say so.
- **Affects:** `internal/secrets/`, `internal/store/secrets/`, `internal/transport/http/v1/secret/`, `internal/transport/http/middleware/cors.go` (the new header is readable from an allowed other origin), `internal/cli/api/`, `docs/operator/upgrade-notes.md`, `docs/api/`. No migration.
- **Checks:** the handler test with 101 secrets failed first. Passed: the store contract on SQLite and with `make test-postgres`; `go test -race` on the secret handlers, `internal/secrets` and the API client; `go test` on `internal/cli` and `internal/transport/http`; `golangci-lint`; `make api-docs` and `make api-compat`; `go test ./docs/`.

## 2026-12-25 — Signed-in requests are limited per user or token (147.11)

- **Fixed (rate limit):** the limit on `/api` counted per client network only, so people behind one address used up each other's requests. Each signed-in user and each API token now has its own limit, wherever the requests come from. All other requests, also those with a wrong, ended or revoked credential, still count per client network, before any database query.
- **Fixed (CORS):** a web page on an allowed other origin can now read `Retry-After` and `X-Request-Id`.
- **Known limits:** each API token has its own limit, so a user with several tokens has several. The first request with a credential counts for the network, and again after 10 minutes without one. The counters are still per replica. Settings and defaults are unchanged.
- **Affects:** `internal/transport/http/middleware/`, `internal/transport/http/server.go`, `docs/operator/settings.md`, `docs/operator/threat-model.md`; the route authorization test in `internal/bootstrap/` runs with a high limit, because it sends hundreds of requests as one user.
- **Checks:** the tests for the limit per user and for CORS failed first. Passed: `go test -race` on the middleware and the HTTP server, with negative tests for wrong and revoked credentials; `go test ./internal/bootstrap`; `golangci-lint`; `go test ./docs/`. Security review by reading the diff: no finding.

## 2026-12-25 — An invitation whose email arrived still works (147.10)

- **Fixed:** when the mail server took an invitation but its answer got lost, the server reported a failure and deleted the invitation, so the link in the email did not work. The invitation now stays, and the answer is 502 with the new code `mail_unconfirmed`: the mail may have been sent. A mail that was clearly refused still removes the invitation, as before.
- **Fixed:** sending has at most 30 seconds and at most four fifths of the time left for the request, so there is time to answer and to clean up.
- **Affects:** `internal/mailer/`, `internal/service/invitation_service.go`, `internal/domain/invitation.go`, `internal/transport/http/v1/members/`, `docs/user/commands.md`, `docs/api/`.
- **Checks:** the new tests failed first. Passed: `go test -race` on the mailer, the services and the members handlers; `golangci-lint`; `make api-docs` and `make api-compat`. Security review by reading the diff: no finding. Not tried with a real mail server.

## 2026-12-25 — An agent hears "try again" when the database is down (147.16)

- **Fixed (agent gateway):** when the database did not answer, an agent was told that it is not authorized. Renewals, results, secret requests and command streams now answer `Unavailable`, also a stream that is already open. No detail of the database is in the answer; the server logs it.
- **Fixed:** the check of a lease on an open stream had no time limit, so a database that hangs kept the stream waiting. It now has the limit of the other lookups.
- **Unchanged:** an unknown, revoked and expired agent get the same refusal as before. During an outage every caller gets the same answer, known or not.
- **Metrics:** `lease_renewals_total{outcome="error"}` and the new `results_total{status="error"}` count these messages, not `invalid`. A caller that leaves during the lookup counts there too.
- **Affects:** `internal/agentgateway/`, `internal/transport/grpc/server.go`, `docs/operator/observability.md`.
- **Checks:** the new test failed first for every kind of call, for a known agent, an unknown one and one with a wrong key. Passed: `go test -race` on the agent gateway and the gRPC service, with negative tests for the refusals; `golangci-lint` on both. Security review by reading the diff: no finding. Not tried with a real agent.

## 2026-12-25 — A command that NATS gave up on is counted (147.20)

- **Added (NATS engine):** `machinarchy_agent_delivery_broker_given_up_total{engine="nats"}` counts commands that NATS stops offering after 20 deliveries that failed on the server, for example because the command could not be signed. The log names the agent and the command; the metric does not.
- **Found by reading the code:** the relay does not publish such a command again. Its row stays in the database and ends as expired, and the agent's next command follows. That is unchanged.
- **Known limit:** the server that fails the last delivery counts it. One that stops during that delivery does not. The notices of NATS itself would cover this, but need one more permission for the NATS user of existing installations.
- **Affects:** `internal/broker/nats/`, `internal/bootstrap/broker.go`, `internal/bootstrap/agents.go`, `docs/operator/observability.md`.
- **Checks:** the new test fails when the count is taken out. Passed: `go test -race` on the NATS adapter with its contract tests, and on the broker and delivery tests of bootstrap; `golangci-lint` on both; `go test ./docs/`.

## 2026-12-25 — A RabbitMQ that does not answer does not stop delivery (147.5)

- **Fixed (RabbitMQ engine):** the relay waited for the broker's confirmation without a time limit and held a lock. A RabbitMQ short of memory or disk therefore stopped every publish, and also new agents and commands already in the queues, because all shared one connection. One row now has 5 seconds, with both brokers; then the agent's rows wait for the next try and other agents go on. Publishing has a connection of its own, so queued commands and acknowledgements go on while RabbitMQ blocks publishers.
- **Fixed:** each message has its own confirmation. Before, one that came late counted for the next message. A message that is tried again waits for the first answer instead of being stored twice, and at most 128 wait at once.
- **Fixed:** a message to a deleted queue was confirmed and lost. The broker now returns it, the queue is made again and the message is sent again.
- **Fixed:** the pause before the next try counts from the failure, not from the start of the pass.
- **Operators:** each server opens two connections to RabbitMQ; the new one is named `machinarchy-agent-gateway-publish`. No setting and no migration.
- **Affects:** `internal/broker/rabbitmq/`, `internal/broker/broker.go`, `internal/delivery/brokered/`.
- **Checks:** the four new tests failed first (three against RabbitMQ 4.1 through a proxy that holds traffic back, one for the relay). Passed: `go test -race` on the broker packages with the RabbitMQ and NATS contract tests, and on delivery; `golangci-lint` on both; `make test-ha` with RabbitMQ. By hand with a real memory alarm: publishing ended in time, a queued command was still delivered, and the message was stored once after the alarm.

## 2026-12-25 — ADR-122 is accepted: accounts one person set up count as one for a week

- **Decided (owner, 148.5):** ADR-122 is accepted as proposed. For an approval, accounts that one person added or raised in the last 7 days count as one person, in all four places that decide an approval. The known cost: on a server with one owner, nobody can approve the changes of an operator added this week.
- **Not built yet:** nothing in the product changes; the code is roadmap 148.6 to 148.8.
- **Affects:** ADR-122, ADR-066, the ADR index, D30 in the product vision.
- **Checks:** `go test ./docs/...` passed.

## 2026-12-25 — An import does not read two hosts with one name (109.9)

- **Fixed (CLI):** `hosts import` from an SSH configuration or an Ansible inventory leaves out a host whose quoted name begins or ends with a space, and says so. The spaces were dropped only after the check for repeated names, so `Host " web" web` gave two hosts called `web`. Our own YAML and CSV files are read as before: there the check comes after the spaces are dropped.
- **Found by:** the fuzz step of CI, which failed now and then for this reason. The input is now a seed of both fuzz targets.
- **Affects:** `internal/cli/commands/hosts/importsource.go`, `importforeign_test.go`.
- **Checks:** the new test failed first in all five cases. Passed: all CLI command tests, `go test -race` on the package, 30 seconds of fuzzing for each of the two formats, `golangci-lint`, `go vet` for Windows, `go test ./docs/...`. Not run: e2e.

## 2026-12-25 — What the first run of the CLI on Windows found (130.13)

- **Fixed (CLI, every system):** a UTF-8 byte order mark at the start of standard input is no part of a password, token, secret or document. Windows PowerShell 5.1 puts one there when the console is set to UTF-8, and the sign-in then said that the password is wrong.
- **Fixed (CLI on Windows):** a printed command never lets part of a value become arguments of its own. PowerShell 5.1 splits a value such as `"a b"`, whose spaces all follow an odd number of double quotes, whatever the spelling. Such a value is now shown as `<VALUE>`, which PowerShell refuses to run until it is filled in.
- **Fixed (CLI on Windows):** a completion request writes nothing to standard error. The note that cobra writes there can make PowerShell 5.1 offer file names instead of hosts, and PowerShell 7 showed it.
- **How it was found:** the causes of the completion and password failures were read from the output of CI run 51683520337 and the code, not reproduced by hand. With the fixes the CI job `cli-windows` passes. The Windows tests now also cover a console set to UTF-8, and a failed completion test prints its trace.
- **Affects:** `internal/cli/shell/`, `internal/cli/run.go`, `internal/cli/commands/shared/stdin.go` and the commands that read standard input, `internal/cli/commands/powershell_windows_test.go`, `docs/user/configuration.md`.
- **Checks:** the new tests cover the byte order mark for a password, a token, an invitation and a password change, the quoting and the quiet completion. Passed on macOS: all CLI tests, `go test -race` on the changed packages, `go test ./docs/... ./internal`, `golangci-lint` for macOS and Windows, `go vet` for Windows, the arm64 build; the diff was read for security. The Windows tests passed in CI on c1baba28. **Not run:** e2e.

## 2026-12-25 — A workflow run you resumed does not wait for you

- **Fixed (web UI, 141.3):** the server refuses an approval by whoever last resumed a workflow run, but Approvals and the bell looked only at who started it. A run you resumed that waits for approval again is now under "Your requests" too.
- **API (added):** a run in `GET /api/v1/managed/workflows/{id}/runs` has `actor`, who started or last resumed it, as a rollout has. The CLI does not show it.
- **Docs:** the PowerShell steps in the README install nothing when `gh attestation verify` fails. The execution page says that an apply that never started does not count as the latest one.
- **Known, not changed:** a rollout you started and somebody else resumed still stands under "Waiting for you"; the API does not say who created a rollout.
- **Affects:** `internal/domain/resource/workflow_run.go`, `internal/store/resources/configs/workflow_runs.go`, `docs/api/`, `web/src/run/waiting.ts`, `web/src/pages/Approvals.tsx`, `web/src/api.ts`, `README.md`, `docs/operator/execution.md`, `docs/user/web-ui.md`. Found by the review of the branch.
- **Checks:** passed: all 324 web tests and the type check; `go test -race` on the workflow tests of the service, on domain, HTTP, docs and `./internal`; the workflow store tests and the new history test on PostgreSQL 16; `golangci-lint` on domain, store and service; `make api-compat`. Not run: the PowerShell steps (no Windows here), e2e, `make test-ha`, `make vuln`, a look in a browser.

## 2026-12-24 — Production without an audit anchor warns at every start

- **Added (148.9, ADR-063):** in production with `MACHINARCHY_AUDIT_ANCHOR_SINK` off, which is the default, every server process logs a warning at start that names the setting: somebody who can write to the database can rewrite the audit trail unseen. The start is never refused. Development and a server with a `file` or `http` sink stay silent.
- **Known limit:** each process looks at its own settings only, so an API replica without them warns although the Control Manager writes anchors. A sink that fails is not part of this; its metrics show that.
- **Affects:** `internal/platform/bootconfig/sshpolicy.go`, `internal/bootstrap/runtime.go`, `docs/operator/settings.md`, `docs/operator/deploy.md`.
- **Checks:** the new tests failed first; one opens the API and the Control Manager in production without a sink. Passed: `go test -race` on bootconfig, bootstrap, `cmd`, `server init` and docs; `golangci-lint` and `go vet` on the changed packages; `go build ./...`. The store tests on PostgreSQL and e2e were not run again for this change.

## 2026-12-24 — Your own workflow runs and enforcement no longer wait for you

- **Fixed (web UI, 141.3):** a workflow run you started, and enforcement of an assignment you changed last, stood under "Waiting for you" in Approvals and were counted by the bell, though the same card said that another owner must decide. They are now under "Your requests", without buttons, and the bell leaves them out, as it does for runs and rollouts. The server already sent who asked. No API change.
- **Looked at in a browser (left open by 119.1):** the bell, "Your requests" and every page of a reader, against a development server with made-up data and an owner, an operator and a reader. The reader's pages and API answers held no command argument, no reason and no name of another member. Tokens limited to an environment listed only its runs (`filter.Environments`) and showed commands only where they may run them (`filter.HostEnvironments`).
- **Known, not changed:** the bell and Approvals say "waiting for you" to operators and readers too, although only an owner can decide.
- **Affects:** `web/src/run/waiting.ts`, `web/src/pages/Approvals.tsx`, `web/src/components/Bell.tsx`, `web/src/api.ts`, `docs/user/web-ui.md`, `docs/developer/design-parity.md`.
- **Checks:** the two new web tests failed first; one replaces a test that expected the disabled button on such an enforcement card. Passed: all 322 web tests, type check and build; `go vet` and `go test -race ./...`; `make test-postgres` (PostgreSQL 16); `test/e2e` with the agent source (RabbitMQ, root executor and SSH facts skipped); `make lint`, `make vuln`, `make audit-web`. The fix was seen in the browser as the operator. Not run: `make test-ha`, the light theme, and a comparison with the design.

## 2026-12-24 — Releases will carry the CLI for Windows (130.4)

- **Added (release):** the next release publishes `machinarchy-windows-amd64.exe` and `machinarchy-windows-arm64.exe`, with a line in `checksums.txt` and a build attestation like the other files. The release notes list them, and `make build-cli-cross` builds them on every pull request.
- **Docs:** PowerShell steps in "Install and start", the README and the release notes compare the checksum before they install the file for the current user, without an administrator. The pages say that the file is not signed and what Windows can show then. Tab completion for PowerShell is described.
- **Decision recorded:** Q6 of the CLI spec, a Windows build of the CLI only (owner, 2026-12-23).
- **Before a release:** the CI job `cli-windows` must pass; the release job needs it. It also runs the PowerShell block of "Install and start" against a local server with a right, a wrong and a missing checksum.
- **Affects:** `.github/workflows/release.yml`, `.github/WORKFLOWS.md`, `mk/checks.mk`, `scripts/release/checksums_test.sh`, `README.md`, `docs/user/install-and-start.md`, `docs/reference/cli-spec/`, `internal/cli/commands/install_windows_test.go`.
- **Checks:** passed: `make build-cli-cross` for all six platforms, `scripts/release/checksums_test.sh`, shellcheck, actionlint, `go vet` and `golangci-lint` for Windows, `go test ./docs/ ./internal`; both files were built with the flags of the release, and the notes were rendered from the workflow. **Not run:** the PowerShell steps and the files themselves (no Windows here), `zizmor` (not installed, so `make lint-workflows` stops), the release workflow.

## 2026-12-24 — The CLI is made ready for Windows (130.3)

- **Changed (CLI on Windows only):**
  - Every file with a secret, and every export, gets its own access list for the user and the system. The credentials file is refused when its list, or its owner, lets in anybody but the user, the system and the administrators; before, this check was skipped there. The error prints the `icacls` commands that repair it.
  - Replacing a file waits about two seconds for a program that holds it, then stops with a clear error; the old file stays.
  - Commands for the person's own computer are written for PowerShell (quotes, `Move-Item`, secrets from `$env:`); commands for a managed host stay POSIX. A `~` in a path of `--key-file`, `--file` and `--ca-file` works.
  - Symbols are shown in Windows Terminal, VS Code and a UTF-8 console, words elsewhere. Colours and the redrawn progress line are used only where the console accepts escape codes, which the CLI turns on.
- **Unchanged:** what macOS and Linux print. All 305 help pages and seven errors with hints are the same as before.
- **New CI job `cli-windows`:** vets and tests only `internal/cli` and `cmd/machinarchy` on `windows-2025`; `ci-gate` and releases need it.
- **Dependencies:** none new. On Windows cobra also links `mousetrap`, which was in `go.sum` already; `golang.org/x/sys/windows` is now used directly.
- **Known limits:** a value with a double quote is written for PowerShell 5.1 and not for 7. `server init` still refuses Windows.
- **Affects:** `internal/cli/` (new packages `shell` and `fsutil/testutil`), `cmd/machinarchy`, `.github/`, `docs/user/configuration.md`, `docs/reference/cli-spec/01-summary.md`.
- **Checks:** passed on macOS: `go test -race` on the CLI, again with the PowerShell texts switched on by hand; `go vet` and `golangci-lint` for macOS and for Windows; `go vet` for `windows/arm64`; actionlint; `go test ./docs/`; a security review of the credential handling. **Nothing has run on Windows yet:** the access lists, the console, the completion and Ctrl+Break tests wait for the first run of the new job. Not run: `zizmor` (not installed here), e2e.

## 2026-12-24 — A rejected apply no longer replaces the last one that ran

- **Fixed (retention, ADR-119 §3):** the latest finished apply of an assignment is never deleted. An apply that was rejected, expired or cancelled before it started counted as finished too, so after its age the last apply that really changed something was deleted, with its plan or workflow run. Such an apply no longer counts. One that was cancelled while it ran still does.
- **Affects:** `internal/store/resources/configs/work_retention.go`, its contract tests, ADR-119. No migration, no setting. Found by the security review of 109.4.
- **Checks:** the new contract test failed first on SQLite. Passed with the race detector: all store contract tests on SQLite, those of retention, plans, workflows and audit on PostgreSQL 16, the jobs and docs tests; `golangci-lint` on the store. Not run for this change: the full PostgreSQL suite, `make test-ha`, e2e.

## 2026-12-24 — Work on the same host at the same moment does not end in a deadlock

- **Fixed (PostgreSQL store):** a plan, apply, rollout step or workflow step beside a change of one of its Hosts, an agent that registers beside the deletion of its Host, and a relationship that is removed beside the deletion of its Host could wait for each other. PostgreSQL then ended one of them, and the caller got a 500. Hosts, Access Profiles and what hangs on a Host are now locked in one order, and the audit events of a transaction are written last, just before it commits.
- **New:** a transaction that PostgreSQL still ends for a deadlock runs again, at most 4 times in all, with a warning in the log. After that nothing is changed and the API answers 503 `unavailable` with "try again".
- **How:** `internal/store/txn` runs the write transactions of `store/resources` and `store/agents`. The other stores write one audit event after their rows and are not changed. The locks and their order are on the architecture page. No migration, no setting. SQLite has one writer and behaves as before.
- **Affects:** `internal/store/txn` (new), `internal/store/resources`, `internal/store/agents`, `internal/domain/errors.go`, `internal/transport/http/httperr`.
- **Checks:** the tests of the three cases failed first on PostgreSQL 16 with `deadlock detected`. New contract tests also cover an apply, a rollout step, a workflow step, host facts beside a deletion, and a real deadlock that is tried again and written once with a valid audit chain. Passed: `go test -race` on all Go packages, with the store on SQLite and PostgreSQL 16; `test/e2e` with the agent source (RabbitMQ, root executor and SSH facts skipped); `golangci-lint` on the changed packages; a security review of the diff by the same session. Not run: `make test-ha`, `make vuln`, a review by a second session.

## 2026-12-24 — Two tests pass in CI, and none reaches the real Docker

- **Fixed (tests):** two tests of the CI job "Race tests (rest)" failed. `TestCheckConfig` starts its own binary, and one built for coverage added "GOCOVERDIR not set" to the output that the test compares; the test now gives it a folder for coverage. `TestInitStopsBeforeItWrites/no_docker` removed only its fake `docker`, so on a computer with `/usr/bin/docker` it went on with the real one and tried to fetch the images. The tests of `server init` now have only the fake on their `PATH`. No product code changed.
- **Affects:** `cmd/monolith/main_test.go`, `internal/cli/commands/server/init_test.go`.
- **Checks:** both failures were reproduced first, the second in a Linux container with another `docker` in `/usr/bin`; there all tests of `server init` pass now. Passed: `go test` with `-race` and coverage on `cmd` and `internal/cli`, `golangci-lint` on both, `go test ./docs/`. The CI job itself has not run again yet.

## 2026-12-24 — Old drift checks without a finding are deleted too

- **Fixed (retention, ADR-119 §1):** drift checks from before the upgrade have no recorded finding. When an assignment got no newly settled check afterwards (for example because its mode no longer detects), none of its old checks, plans and runs was ever deleted. An ended check without a finding now counts as `found` here as well, so all but the last that ended go at their age.
- **Unchanged:** the last ended check, a running one, and one that an older server recorded without its plan stay. No migration, no setting.
- **Affects:** `internal/store/resources/configs/work_retention.go` and its contract tests.
- **Checks:** the new contract test failed first on SQLite. Passed: the store tests with the race detector on SQLite and PostgreSQL 16; `go test -race` on service, jobs and docs; `golangci-lint` and `go vet` on the store. Not run: `make test-ha`, e2e, and a measurement of the changed query on a large database.

## 2026-12-24 — Phases 147, 142 and the rest of 130 and 141 are merged into `ai/new-next`

- **Merged:** 147.1 to 147.4 (safe retries, API description), 128.4b to 128.4d (a cancel before commands of other operations), 112.6 (`hosts import`), and as copied commits 119.1 and 141.1 (names of runs, a template from a run), because the rest of phase 141 is in 0.53.0. Their entries are below.
- **Conflicts:** the change log, the ADR index, the upgrade notes and the CLI client; both sides are kept. The upgrade rows of 147 name 0.53.0 as the last release without these changes.
- **Fixed in the merge:** the description of `GET /managed/config-assignments/{id}/allow-list` (148.2) names its 429 answer, which the new test of 147.3 asks for.
- **Checks on the merged code:** passed: `go test -race` on all Go packages, with the store also on PostgreSQL 16; service, bootstrap, gateway and delivery on PostgreSQL 16; `test/e2e` with the agent source (RabbitMQ, root executor and SSH facts skipped); all 321 web tests, type check and build (10 tests timed out in a first run beside the Go tests); `golangci-lint`, `make vuln`, `test-hooks`, `test-api-compat`, `shellcheck`, `make api-docs` without a difference; `make test-ha` for NATS and RabbitMQ.
- **Known failure:** `make test-ha` with the database engine fails in "restart PostgreSQL": one SSH target ended as `access_profile_unavailable`. It was seen on the branch of 142 before this merge; the branch of 144 fails the same scenario at times with `connection_failed`. Not fixed here.
- **Not run:** `make lint-workflows` (zizmor is not installed on this machine), and a review by a second session.

## 2026-12-24 — A cancel is not held back by other Operations

- **Changed (agent gateway, `database` engine):** a cancel is sent before commands of other Operations to the same agent, never before its own request. Before, two commands that an agent with a full disk could not save were enough to let a later cancel expire unsent. Several cancels take turns. Implements the amendment of ADR-082. No migration, no setting, no protocol change.
- **How:** the claim no longer looks at the oldest row only, so it stops while any pending command of the agent is claimed, and on PostgreSQL it runs under a lock per agent.
- **Fixed (every engine):** a cancel stored by a server whose clock runs behind could expire before the request it cancels. Its lifetime now counts from its creation time, which is after the request's.
- **Fixed (agent gateway):** sending another command no longer resets the growing pause of one that cannot be prepared.
- **Known limits:** with NATS or RabbitMQ a cancel keeps its place and can still expire behind other commands. While cancels stay unacknowledged, the agent's other commands wait longer and may expire. A cancel that expired is not sent again.
- **Affects:** `internal/store/resources/operations/`, `internal/agentgateway/`, `docs/operator/agents.md`, runbook, `docs/developer/flows/agent-capability.md`, ADR-082 and its index row.
- **Checks:** the new store tests failed first on SQLite and PostgreSQL 16; without the lock, the test with concurrent claims fails on PostgreSQL. `go test -race` on the agent gateway, delivery, broker, dispatch and gRPC packages with PostgreSQL 16, NATS and RabbitMQ, and on the agent, gateway, catalog and delivery tests of bootstrap; `make test-postgres`; golangci-lint on the changed packages; `go test ./docs/`. Not tried: a real agent with a full disk. e2e was not run.
- **HA scenarios:** NATS and RabbitMQ pass. With `database` all pass except "restart PostgreSQL", which failed in 2 of 4 runs: SSH targets whose access profile was read during the restart ended `access_profile_unavailable`. The commit before this change fails the same check in 1 of 5 runs, there with `connection_failed`. This change does not touch SSH dispatch; the cause is not fixed here.

## 2026-12-24 — Accepted: a cancel is not held back by other Operations

- **Decided (owner, ADR-082):** the amendment proposed the same day is accepted as written. It is not built yet, so the index lists ADR-082 as partially implemented until it is. No behavior changed.
- **Affects:** `docs/adr/` (ADR-082, index).
- **Checks:** `go test ./docs/`.

## 2026-12-24 — Proposal: a cancel is not held back by other Operations

- **Proposed (ADR-082, not accepted and not built):** with the `database` engine a cancel would be sent before older commands of other Operations to the same agent, never before its own request. Today two commands that an agent with a full disk cannot save are enough to let a later cancel expire unsent. The amendment covers the pause for commands that cannot be prepared, replaced agents, two replicas, the broker engines (order unchanged there), alternatives and risks, and ends with the question for the owner. No behavior changed.
- **Fixed (docs):** the status line and index row of ADR-082 said that the `NATSUserJWT` protocol field still had to be deleted. It is gone since protocol module v0.1.3; v0.1.14 is used here.
- **Affects:** `docs/adr/` (ADR-082, index).
- **Checks:** `go test ./docs/`. The amendment was checked by reading the delivery code and the agent's code, not by a test or a measurement; the proposed rule was not tried.

## 2026-12-24 — A run can be saved as a template (141.1)

- **What:** `machinarchy templates create NAME --from-run ID` saves the program of a run as a template without a YAML file. It shows the template and asks. The time limit, hosts at once and retry are kept, and every argument becomes a fixed value. No API change.
- **Safety:** it warns that arguments are saved as they are and must hold no secret. It refuses a run whose command is hidden from the caller, one with an argument that looks masked (`***`, without repeating the argument), one that is not a program, and one that came from a template, which it names. Nothing is sent before the question is answered.
- **Choices:** the hosts are saved only with `--with-hosts`, by name. A template cannot hold `--detach`, so a detached run says to add it. A real argument that contains `***` is refused too; `--file` saves it.
- **Affects:** `internal/cli/commands/templates`, `docs/user/commands.md`.
- **Checks:** passed: `go test` for `internal/cli`, docs and the size limits, with negative tests for each refusal; `golangci-lint` on `internal/cli`; by hand against a local server (ask, save with hosts, a name in use, a run from a template, running the saved template). Security review by reading the diff: no finding. Not run: the other Go packages and the web tests, which this change does not touch, and `make test-race`.

## 2026-12-24 — Runs have names (119.1)

- **What:** the list of runs says what ran, on how many hosts, who asked and how long it took, in Runs, the bell, Approvals, ⌘K, the sidebar, `machinarchy run` and the home screen. `GET /managed/operations` gains `title`, `titleHidden`, `template` and `createdByName`; nothing is removed. `machinarchy run` makes one request for its list instead of one per run; only a server without titles is still asked run by run. No migration: the title is read from the stored spec.
- **Who sees what:** the command goes only to who may see the arguments of that run, by the rule of reading the run (`runs:execute`; a limited token needs it in the environment of every host). Others get the template's name, else "Command hidden". Names of people go only to an owner's login session, as the list of members does, and to the person who asked.
- **Choices:** the template's name comes before the command; a title is cut at 200 characters, with control and formatting characters spelled out. Masking does not apply to arguments, here as on the run itself.
- **Cost:** the same two queries per page, plus one for a limited token, and one decryption per listed command. A spec that cannot be read leaves its run listed without a title and logs a warning.
- **Affects:** `internal/domain/resource`, `internal/service/operation_names.go`, `internal/store/resources/operations`, `internal/cli`, `web/src`, `docs`.
- **Checks:** passed: `go test` for domain, store, service, transport, cli, docs and the size limits; the store tests on PostgreSQL 16; `golangci-lint` on the four changed areas; `make api-docs`; all 301 web tests (some timed out in earlier runs on an overloaded machine and passed alone). Negative tests cover a reader, an environment role, an owner's API token and limited tokens. Security review by reading the diff: no finding. Seen in a browser as an owner: the Runs list, ⌘K, a long command and phone width. Not looked at in a browser: the bell, "Your requests" in Approvals, and any page as a reader. Not run: benchmarks, `make test-race`.

## 2026-12-24 — A pull request that breaks API clients must say so

- **Added (CI):** the job `api-compat` compares `docs/api/swagger.json` with the last release (`make api-compat`, oasdiff v1.46.0, pinned). A removed route, parameter, field or status code, a new required parameter and a changed type fail; an addition passes. A break that is meant passes when the pull request title has `!` before the colon (ADR-101). What an earlier pull request broke since the release is not reported again. `ci-gate` needs the job.
- **Why the conversion:** oasdiff reads only OpenAPI 3. Given our Swagger 2.0 file it reported nothing for a removed response field, so `scripts/api/openapi3.jq` converts both files first and refuses words it does not know.
- **Known limits:** it compares descriptions, not servers. `api-compat` finds the last release by the newest `v*` tag the base branch contains.
- **Upgrade notes:** clients generated from the old description have to be generated again (previous entry); the pull request with that change therefore needs `!` in its title.
- **Affects:** `.github/workflows/ci.yml`, `mk/checks.mk`, `scripts/api/`, `CONTRIBUTING.md`, `.github/WORKFLOWS.md`, ADR-101, upgrade notes.
- **Checks:** `make test-api-compat` (15 cases). On a throwaway clone with merge commits as CI makes them: a pull request that removes a route and a field failed, the same kind with `!` passed, an addition passed. `make lint-workflows`, `shellcheck`, `fmt-check`, `tidy-check`, `vet`, `lint`, `vuln`, `test-hooks` and `smoke`; the web tests; the race tests of every Go package with SQLite and PostgreSQL 16 (`TestRestoreExercise` only through `scripts/db/test-postgres.sh`, because the local `pg_dump` is older than the server); the end-to-end tests with the real agent on database and NATS delivery. The job itself has not run on GitHub yet. RabbitMQ, the systemd containers, the SSH fact comparison (Linux only) and `make test-ha` were not run.

## 2026-12-24 — The API description says what the handlers do

- **Fixed (API description):** publishing and rolling back the runtime configuration answer 201 or 202, not 200; deleting a host reads `confirmEnvironment`; 413 and 415 stand on every route with a body, 429 with `Retry-After` on every route under `/api` except the version (finding H3 of the internal review of 2026-12-23). The bodies and answers of the runtime configuration and secret routes have their real types; four lists were described as objects.
- **Fixed (API):** `limit` outside 1 to 200 on the runtime configuration revisions is a 400, not a 500 (L1).
- **Added (API):** a 202 says in `Location` what to poll: the Operation on submit and cancel, the status route for a revision that is not applied yet (L4). An invitation sends none; ADR-033 says why.
- **Added (test):** `TestOpenAPISpecMatchesHandlers` reads the source of the handlers and compares success codes, query parameters, bodies and these headers with the description.
- **Changed (no behaviour):** the Access Profile routes moved from `managedresource/handler.go`, which the longer annotations had pushed over its line cap, to `profiles.go`. The full test run found it after the first commit; the cap is now 750 lines instead of 824.
- **Known limits:** the test does not compare error codes other than 413, 415 and 429, nor the types of bodies. `Location` has no prefix when a proxy adds one.
- **Affects:** `internal/transport/http/`, `internal/platform/runtimeconfig/`, `internal/store/runtimeconfig/`, `mk/build.mk`, `docs/api/`, ADR-033.
- **Checks:** the new comparison failed first with the three wrong descriptions above and all missing 413, 415 and 429. `go test -race` on the HTTP packages, `internal/platform/runtimeconfig` and `internal/store/runtimeconfig` (SQLite); the authorization, content type, configuration and secret tests of bootstrap; `go test` on `internal/cli/api`; golangci-lint on the changed packages; `make api-docs`, a second time and after the move without a difference; the architecture tests; `go test ./docs/`. PostgreSQL, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — The web UI and the CLI can send a run again without running it twice

- **Fixed (web UI):** a run whose answer was lost ran a second time when the button was pressed again (finding H2 of the internal review of 2026-12-23). Every run now goes with an `Idempotency-Key`. The same run keeps it until it was created; a changed run gets a new one. After a lost answer the Run window says that pressing Run again is safe. The web UI starts no workflows, so there is nothing to send there.
- **Added (CLI):** `workflows start` and `run ID --retry-failed` take `--idempotency-key`. Every run and workflow start is sent under a key; when no answer came, the CLI shows the command option that sends it again safely.
- **Fixed (CLI):** with `--idempotency-key` the HTTP library sent a run a second time by itself when the connection dropped. A server that ignores keys would have run it twice. Sending again is now always left to the person.
- **Known limits:** closing the Run window forgets the key. A `workflows start` repeated after its hosts changed is refused, not repeated. A server up to 0.52 ignores the key on a workflow start.
- **Affects:** `web/src/` (`api.ts`, `run/`), `internal/cli/`, `docs/user/`, ADR-072.
- **Checks:** the new web and CLI tests failed first; without the fix of the HTTP library the CLI test saw two sends. All web tests, `tsc` and `vite build`; `go test -race ./internal/cli/...`; golangci-lint on the CLI; `go test ./docs/`. In a browser against a local server with SQLite: the answer of the first send was dropped, the second press had the same key and the server held one run. With the built CLI against the same kind of server: a workflow start repeated with its key returned the first run, also after that run was aborted. No program ran on a real host.

## 2026-12-24 — Starting a workflow twice by mistake runs it once

- **Added (API):** `POST /managed/workflows/{id}/runs` takes an `Idempotency-Key` with the rules runs have (ADR-072 §4). Before, a start sent again after the first run had ended ran every step again (finding H2 of the internal review of 2026-12-23). The same key and request now return the first run as it is, another request is a 409 `idempotency_key_reused`, and several at once start one run. The run shows its `idempotencyKey`.
- **Changed (API):** the 409 for a host that is in an unfinished workflow run names that run, if the caller may see it.
- **Changed:** the stored request of a key carries a version, so that a later release can change its form without refusing a right retry (finding L9). Keys stored before still match.
- **Migration 000054** (SQLite and PostgreSQL): two columns and an index on `workflow_runs`. 000052 and 000053 are on another branch that is not merged; the migrator applies whichever versions a database lacks.
- **Known limits:** while old and new replicas serve together, an old one refuses the retry of a run a new one created, and ignores the key on a workflow start (upgrade notes).
- **Affects:** `internal/service/`, `internal/store/resources/configs/workflow_runs.go`, `internal/transport/http/`, `docs/api/`, ADR-072, threat model, upgrade notes.
- **Checks:** the new API test failed first (the retry after the run ended made a second run). `go test` on the service package with SQLite and PostgreSQL 16, its workflow, key, retry and environment role tests also with the race detector; the store tests on both engines (`scripts/db/test-postgres.sh`); the HTTP, gRPC and domain packages; the authorization and workflow tests of bootstrap with the race detector; golangci-lint on the changed packages; `make api-docs`; `go test ./docs/`. Negative tests: a reader, another user, another workspace, bad and double keys, six starts at once. The diff was read for security in the same session, not by a second reviewer. An upgrade with a real older replica, `make test-ha` and e2e were not run.

## 2026-12-24 — `hosts import` reads `~/.ssh/config` and Ansible inventories

- **Added:** `machinarchy hosts import --format ssh-config|ansible` (`internal/cli/commands/hosts`), with the preview, server check and 100-host limit of the YAML and CSV import. It says what it leaves out and why: patterns, `Match`, jump hosts, templates, vault values, connections other than SSH. Groups of Ansible become tags (`group-web=true`). `--access NAME` works for all formats; without it a terminal asks once for each login of an ssh or Ansible file. A second import of such a file adds nothing and says so.
- **Why:** a new user has this list already and had to type it again.
- **Security:** it only reads files: no dynamic inventory is run, private keys are refused also as an `Include`, and `Include` stays in the folder of the file. Passwords are never printed or sent, and an error names the line without repeating it. Names, groups, ranges, includes and YAML references have limits.
- **Checks:** `go test` on `internal/cli/...`, `docs`, `cmd/machinarchy` and `internal`; two new fuzz targets, 30 seconds each, and `make fuzz` with 3 seconds for each target. `golangci-lint`, `gosec`, `make vuln`, `make smoke` and builds for Linux and Windows passed. Tried with made-up files against a server in Docker: ssh, the same file again, and an INI inventory with a password. Security review of the diff in the same session. The full `go test ./...` and `-race` were not run.
- **Not checked:** a real `~/.ssh/config`, and a large real inventory.

## 2026-12-24 — Phases 144 and 130 are merged into `ai/new-next`

- **Merged:** 144.1 to 144.12, 144.14 and 144.15 (security fixes of the API and gRPC), and 108.1, 108.1b, 130.7 to 130.11, 135.1 (installing a server, `server init`). Their entries are below. Phase 141 was already there through 0.53.0.
- **Conflicts:** docs, one test table and the parts of the drift service; both sides are kept. The upgrade notes name 0.53.0 as the last release without these changes.
- **Fixed in the merge:** `server init --file` knows the three retention settings of 109.4, and `--advanced` always writes the answer about command output. Before, the answer "0 for ever" was left out, and a new server would have cleared the output after 30 days.
- **Checks on the merged code:** all Go packages, the store tests on PostgreSQL, `test/e2e` with the agent source (RabbitMQ, root executor and SSH facts skipped), web tests and type check, `golangci-lint`, `make api-docs` without a difference. The two tests of the fix failed first. Not run: `make test-ha`, race detector, `server init` against real Docker.

## 2026-12-24 — Review fixes for the deletion of old work (109.4)

- **Docs:** `.env.example` and the settings page name the four retention settings. The settings page no longer says that `.env.example` lists every setting: about 30 others are missing there. The ADR index says that finished work is deleted (ADR-022 row), and the export text says that a run is deleted after a year.
- **Upgrade note:** stop all servers before the upgrade. A check recorded by an old server beside a new one is not linked to its plan, and its row stays when the plan is deleted (known from reading the code, not reproduced).
- **Merged:** `ai/p109-old-work-deleted` into `ai/new-next`; the upgrade notes name 0.53.0 as the last release without the deletion.
- **Checks on the merged code:** all Go packages, the store tests on PostgreSQL, web tests and type check, `golangci-lint`, and `test/e2e` with the agent source (3 passed; RabbitMQ, root executor and SSH facts skipped). For these fixes: `go test ./docs/...`. Not run: the security review of 109.4 and `make test-ha`.

## 2026-12-24 — ADR-122 is proposed: accounts one person set up count as one

- **What:** ADR-122 says how the 7-day wait of D30 works, before any code of M1. It is wider than D30 as worded: read word for word, an owner could still add an operator, ask as that operator and approve as themselves.
- **Waits for the owner:** whether the wider rule is right, although it makes a server with one owner wait a week for a new operator's changes.
- **Affects:** `docs/adr/` (ADR-122, ADR-066, index), `docs/product/product-vision.md`. No code changed.
- **Checks:** `go test ./docs/...`; the four approval places and every write to a membership were read in the code.

## 2026-12-24 — `hosts prepare` refuses names that would allow nothing (M2, second part)

- **What:** `hosts prepare --allow config.apply` (or `config.observe`) is refused by the CLI before anything is sent, and by the server for every submission of `executor.prepare`. The message says that a host allows these for each item and names `assignments allow-list`.
- **Why:** the name was accepted, a second owner approved it, and the host still refused every configuration.
- **Kept:** an input stored before this rule still reads, so a run that waits for approval, or was approved, is not lost.
- **Affects:** `internal/domain/resource/{prepare,task}.go`, `internal/cli/commands/hosts/hostsprepare.go`, `docs/`. See the [upgrade notes](../../operator/upgrade-notes.md).
- **Checks:** on Linux, for both parts together: `go test ./...`; service, bootstrap and store on PostgreSQL 16; `-race` for the domain, service, dispatch, secrets, HTTP and CLI packages; all of `test/e2e` except RabbitMQ; `golangci-lint`. The new tests failed before the fix. Not run: HA, and an upgrade with a real waiting run (a unit test covers the stored input).

## 2026-12-24 — `assignments allow-list` prints what a host must allow (M2, first part)

- **What:** `machinarchy assignments allow-list NAME` prints the lines the hosts of an assignment need in `/etc/machinarchy/executor/allow`, one per task and item, and the group lines of `user` items. `GET /api/v1/managed/config-assignments/{id}/allow-list` gives the same to readers. A plan or apply that a host refuses names the command, and so does the explanation of `task_not_allowed_on_host`.
- **Why:** nothing in the product said which lines a configuration needs, so the first plan failed on every new host.
- **Limits:** the server still cannot write the list (M6). Groups that a host would take away from an account are not in the document, so the command says that they need lines and cannot name them.
- **Affects:** `internal/domain/resource`, `internal/service`, the v1 API, `internal/cli`, `docs/user/commands.md`, `docs/operator/`.
- **Checks:** on Linux: `go test` for the domain, service, bootstrap, CLI and docs packages; the end-to-end test of the root executor on systemd containers. There the hosts had only the printed lines: one item of every type went from refused to compliant, and the whole configuration path ran, over SSH and through agents. `golangci-lint`, `make api-docs`, and by hand against a local server. Not run: HA, RabbitMQ, hosts that are not containers, and the web tests (no web code changed).

## 2026-12-24 — ADR-121 and D30 are accepted

- **What:** the owner accepted change control as the product (ADR-121) and stage M, and decided D30: approving becomes a role of its own, and an account that the requester added or promoted waits 7 days before it may approve that person's changes, except on the first day of a new server. D29, D31 and D32 stay open. Nothing of D30 is built; its own ADR comes with M1.
- **Affects:** `docs/adr/` (ADR-121, ADR-067, index), `docs/product/`.
- **Checks:** `go test ./docs/...`.

## 2026-12-24 — The documents say what the product is: change control (ADR-121, proposed)

- **What:** the README, the product vision and `status.md` now describe one product: change control for Linux servers, with commands and configuration changes as two kinds of change behind the same gate. ADR-121 records it and amends ADR-067. The vision has a new stage M (M1 to M8) and open questions D29 to D32. No code changed, and nothing in stage M is built.
- **Corrected in the README:** commands run over SSH only (the picture showed one on an agent host); approval is off until it is set, does not see the environment or the arguments, and trusts owners; configuration needs a root helper and a list on each host.
- **Why:** the documents named different products, so nothing said which feature to refuse. The owner wants both parts in one product.
- **Waits for the owner:** ADR-121 and D29 to D31. The local plan is not changed.
- **Affects:** `README.md`, `docs/product/`, `docs/adr/`, `docs/brand/assets/how-it-works-{dark,light}.png` and its source.
- **Checks:** `go test` for `./docs/...`, `./internal/cli/...` and `./internal` on Linux, on `main` at 0.53.0; both pictures were made again with Chrome on Linux and looked at. The other packages and the web tests were not run, because no code changed.

## 2026-12-24 — CI passes again: two CLI files split, a test race fixed

- **Fixed (tests):** `TestKeepalive` read the time of the cut while the test server's goroutine could still be writing it, so the race detector could fail the run. The time now goes through a channel. The SSH client itself is unchanged.
- **Refactor, no behaviour change:** the explanations of 107.2 took two CLI files over the size limit. The run types and calls moved from `internal/cli/api/managed.go` to `operations.go`, and `hosts show` from `hostsgroup.go` to `hostsshow.go`; `hostsgroup.go` left the list of oversized files.
- **Checks:** `go test -race` on `./internal` (size limit), `./internal/cli/...`, `./pkg/sshclient` and `./docs`, and `TestKeepalive` 12 more times; golangci-lint on the changed packages. The other packages, `make test-postgres`, `make test-ha` and e2e were not run.

## 2026-12-24 — The web UI explains failed hosts and conditions (107.3)

- **What:** each failed host of a run, and a host's page, show the server's explanation: what happened and why, whether it ran, the next step and its command. The UI's own list of reason texts is gone; the short texts of the bell stay. Without an explanation, a key that waits for a check still never shows its fingerprint.
- **Affects:** `web/src/components/Explained.tsx`, `web/src/run/RunTargets.tsx`, `web/src/pages/{HostDetail,AddHost}.tsx`, `web/src/status.ts`, `docs/user/web-ui.md`.
- **Checks:** `tsc`, `vitest` (297 tests), and by hand against a local server with a host that refuses the connection: run page, Hosts and host page, dark at desktop width and light at 390 px.

## 2026-12-24 — The CLI explains error codes (107.2)

- **What:** `run` results, `run ID`, `run ID --host`, `hosts show` and `hosts check` show the server's explanation below a code: what happened and why, whether it ran, and the next step. `-o json` keeps the codes and adds `explanation`. Hosts that may have run the command are grouped apart from those that did not. An older server sends no explanation, and the output is then as before.
- **Affects:** `internal/cli/group`, `internal/cli/commands/{hosts,runs,shared}`, `internal/cli/api`, `docs/user/commands.md`.
- **Checks:** `go test ./internal/cli/... ./docs/`, `golangci-lint`.

## 2026-12-24 — Every error code and host reason explains itself (107.1, second part)

- **What:** every error class, every refusal and result code of the agent protocol and every reason of a host condition that is not true has an entry in `internal/domain/resource/explanation_catalogue.go`. Hosts, `hosts check` and runs carry it as `explanation`. The runbook has a generated table of all error codes.
- **Tests:** a new code without words fails, also one that comes with a new protocol version; the codes the runbook calls uncertain must say `unknown`; every CLI command named must exist with those arguments; the codes in the runbook's hand-written tables must be in the catalogue.
- **Limits:** plans, applies, drift checks and workflow runs still show the code alone.
- **Checks:** `go test` for the domain, service, host access, HTTP, CLI and docs packages, `golangci-lint`, `make api-docs`.

## 2026-12-24 — The ten most common error codes explain themselves (107.1, first part)

- **What:** a run's failed target carries `explanation` beside `errorClass`: what happened, whether the command ran (`yes`, `no`, `unknown`), why, and one next step with its command. The API adds it to an answer and to the run's event stream; it is never stored. Codes do not change.
- **Why:** people saw raw codes. The text comes from one place, so the CLI and the web UI can say the same.
- **Limits:** other codes get a general text until the second part. On a run with several tries, "did not run" becomes "unknown", because only the last try's code is kept.
- **Checks:** `go test` for `internal/domain/resource` and `internal/transport/http/...`, `make api-docs`.

## 2026-12-24 — Old finished work is deleted by default (109.4)

- **Behaviour:** the Control Manager deletes finished work after its age (ADR-119): drift checks that found nothing after 7 days, runs after a year, changes and checks that found something after a year. Settings `MACHINARCHY_QUIET_CHECK_RETENTION`, `MACHINARCHY_RUN_RETENTION`, `MACHINARCHY_CHANGE_RETENTION`; `0` keeps, minimum 24h. Kept whatever their age: unfinished work, the latest ended check and the latest finished apply of each assignment, the latest ended run of each schedule. **Upgrades delete data**; see the upgrade notes.
- **Run output:** a new database clears it after 30 days by default. A database in use keeps its setting.
- **How:** migration 53 records what each check found, adds indexes by age, and marks new databases. A batch is one transaction of at most 100 things that also ends after 200 ms, with its audit event `retention.work_deleted`; one server sweeps at a time.
- **Fixed on the way:** an apply, rollout or workflow run of a plan that no longer exists is refused as not found.
- **Messages:** an unknown run, plan, rollout or workflow run answers that finished work is deleted after its retention (API, CLI, run page). The server cannot tell a deleted ID from a wrong one, which ADR-119 now says.
- **Measured:** 500 hosts, 960 checks a day, age set to 2 days, seeded database: from day 3 on SQLite stays at 394 MB, PostgreSQL between 245 and 339 MB. On a busy machine a day of checks took 15 to 24 s to delete on SQLite and 37 to 55 s on PostgreSQL (2.6 ms per round trip); most batches ended near 200 ms, the slowest took 0.8 s and 1.5 s.
- **Checks:** retention tests failed first; each of 15 protections was removed once and a test noticed. All Go packages passed, but the agent end-to-end tests skipped themselves in that worktree (run later, see the review fixes above); with `-race` for store, service, controlmanager, domain, jobs and bootstrap; the store and service tests also on PostgreSQL; web tests and type check; `golangci-lint` on `./internal/...`; `make tidy-check fmt-check vuln`. `make gosec` reports 3 older lines that are marked as accepted for `golangci-lint`, none in this change. Not run: the security review that the step asks for, `make test-ha`, the run page in a browser.

## 2026-12-24 — ADR-119 is accepted: finished work is deleted after a set age (109.3b)

- **Docs:** the owner accepted ADR-119 as proposed: quiet drift checks go after 7 days, runs and changes after a year, all by default; run output after 30 days on new databases only. The deletion is not built yet.
- **Checks:** `go test ./docs/...`.

## 2026-12-24 — Proposal: finished work is deleted after a set age (109.1)

- **Docs:** ADR-119 is a draft for the owner: drift checks that found nothing go after 7 days, runs and changes after a year. It names the rule for each table, what is never deleted, and what audit events and schedules show afterwards. Nothing is built.
- **Measured:** 500 hosts in 10 assignments add about 115 MB a day on PostgreSQL and 135 MB on SQLite (seeded database, without audit and outbox events).
- **Checks:** `go test ./docs/...`.

## 2026-12-24 — Old events are deleted in batches, beside event delivery (145.15)

- **Fixed:** delivered events older than 7 days and quarantined ones older than 30 days were deleted in one statement inside the delivery loop. With a large backlog it hit the 20 s statement limit, so nothing was deleted and events waited meanwhile. They now go 500 at a time, each batch commits by itself, and the clean-up runs beside the delivery loop.
- **Changed:** with several Control Managers one of them cleans up at a time (a lease, renewed for each batch). A pass that fails, or finds another server at work, is tried again after an hour instead of a day.
- **Measured:** PostgreSQL 16 in Docker, 600,000 events of which about 61,000 were old: all gone in 6 s over 123 batches. No migration: the existing index covers it.
- **Checks:** the test that events are delivered during a clean-up failed first on the old code. `-race` on the Control Manager, eventing and bootstrap packages, the store tests on SQLite and PostgreSQL, and lint passed. `make test-ha` not run.

## 2026-12-24 — A long history no longer slows three frequent reads (109.7)

- **Changed:** migration 52 adds an index on running targets (the search for late agent commands, four times a second), one that leads from a run to its plan (used when an agent asks for a secret), and a mark `operations.output_swept` with an index on finished runs that are not marked yet.
- **Changed:** the output sweep (`MACHINARCHY_RUN_OUTPUT_RETENTION`) looks at each finished run once instead of reading all of them every 10 minutes. The same output is cleared as before. After the upgrade it looks at every old run one more time, 100 at a time.
- **Measured:** PostgreSQL 16 in Docker on a laptop, 600,000 finished runs with one target each and nothing to do, before and after in one run: late commands 78 ms to 0.2 ms, sweep 100 ms to 0.1 ms, plan of a run 39 ms to 0.2 ms. Before, each read a whole table. The migration took 9 s on a busy machine. SQLite: query plans only, no times.
- **Checks:** the new query-plan test failed first on both engines without the indexes. The store tests on SQLite and PostgreSQL and the tests of the domain, service, jobs and bootstrap packages passed.

## 2026-12-24 — A request that panics or is too large is logged and counted

- **Fixed (API):** a request that panicked or declared a body over the limit was in no request log and no HTTP metric, so the rate of 5xx answers missed panics (finding 6 of the internal review of 2026-12-23). One over the limit also had no request ID, no security headers and no CORS headers. Panics are now caught, and the body limit is checked, inside the middleware that logs and counts. The limit still holds before a body is read.
- **Changed (API, Control Manager health listener):** a panic is logged through the server's own logger with level `ERROR`, the request ID and the stack, not by Echo's logger without a level. Only the type of the panic's value is logged, because the value can quote the request; errors of the Go runtime are logged in full. The answer is always a 500 without detail, also when the value is an HTTP error with its own status.
- **Known limits:** a panic after the answer began is logged and counted as 500, but the client keeps the status it already got. The Control Manager's health listener has no HTTP request metrics, as before.
- **Affects:** `internal/transport/http/` (`server.go`, `middleware/recover.go`), runbook.
- **Checks:** the new test on the full server failed first. `go test -race` on the HTTP packages and on the bootstrap package with SQLite; golangci-lint on both; `go test ./docs/`. The diff was read for security in the same session, not by a second reviewer. PostgreSQL tests, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — An agent command that cannot be prepared waits before the next try

- **Fixed (agent gateway):** a command whose Operation or secrets could not be read was tried again at once until it expired, with database reads and a warning each time (finding 5 of the internal review of 2026-12-23: 325 tries in 4 s on SQLite). It now waits 1 s, then twice as long each time up to 30 s, or until it expires. The commands behind it wait too, so order is kept; other agents are not held back. The warning says when the next try is (`retry_in`). No migration, no setting.
- **Also fixed (NATS):** the tries used up the broker's 20 deliveries in under half a second. The broker then dropped the command, and the next one was sent before it.
- **Known limits:** the pause is in the memory of one server, so another server that gets the agent's stream tries at once. Once a command can be prepared again it may wait up to 30 s more. NATS still drops a command after 20 failed tries, now after about 7 minutes instead of at once.
- **Affects:** `internal/agentgateway/` (`delivery_retry.go`, `delivery.go`, `gateway.go`), ADR-082, runbook.
- **Checks:** the new test failed first on SQLite and NATS. `go test -race` on the agent gateway and delivery packages with SQLite, PostgreSQL 16, NATS and RabbitMQ, on the gRPC and dispatch packages, and on the agent, gateway, catalog, delivery, broker and secret tests of bootstrap; `make test-postgres`; golangci-lint on the agent gateway package; `go test ./docs/`. In `./internal`, `TestOnlyTheCLIImportsTheCLI` and `TestEveryFuzzFunctionIsAFuzzTarget` fail on this machine only because they also read other worktrees under `.claude/worktrees/`. Not tried with a real agent. `make test-ha` and e2e were not run.

## 2026-12-24 — A test shows that the audit trail names who revoked an agent

- **Tests (API):** finding G5 of the check of 2026-12-23 said that `agent.revoked` names no actor. That holds only for a direct call of the store, as the check made it. Through the API the event already names the user, the request and the source, as other events do. No behavior changed; a new test on the full server keeps it so.
- **Affects:** `internal/bootstrap/agent_revoke_audit_test.go`.
- **Checks:** the new test passed at once, and failed when the middleware that sets the actor was taken out for a try. It and the route authorization matrix with the race detector on SQLite and PostgreSQL 16; `make test-postgres`; golangci-lint on the bootstrap package. `make test-ha` and e2e were not run (no product code changed).

## 2026-12-24 — An old lease renewal is refused

- **Fixed (agent gateway):** a captured lease renewal could be sent again at any time later and kept the lease of an agent alive that was gone, with the version it had then (finding G4 of the check of 2026-12-23). A renewal must now be sent within 2 minutes of the server's time, the rule that opening a command stream and asking for secrets already had. It is refused before it counts against the agent's own rate limit, logged with the agent ID, and counted as `lease_renewals_total{outcome="clock"}`. No migration, no change of the protocol.
- **Changed:** an agent on a host whose clock is more than 2 minutes off now shows as not connected and its results are not stored; before, it looked connected but got no commands. It retries and goes on once the clock is right. A revoked agent with such a clock no longer learns that it is revoked. See the upgrade notes.
- **Known limit:** within the 2 minutes a captured renewal still works, as a retry after a lost answer does.
- **Affects:** `internal/agentgateway/` (`gateway.go`, `transport.go`, `secrets.go`), `docs/operator/` (upgrade notes, runbook, observability, agents, threat model), ADR-059.
- **Checks:** the new gateway and gRPC tests failed first (the old renewal got a new lease). `go test -race` on the agent gateway, gRPC and Control Manager packages and the agent, gateway, catalog, lease and delivery tests of bootstrap; golangci-lint on the agent gateway and gRPC packages; `go test ./docs/`. The diff was read for security in the same session, not by a second reviewer. Not tried with a real agent; that it retries was read in its code. `make test-postgres`, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — A replaced agent stores nothing more for its old host

- **Fixed (agent gateway, Control Manager):** after a host was enrolled with another agent, the old agent could still store local runs and catalog answers for it, and a `catalog.install` queued before was still sent to it with the host's configuration (finding G3 of the check of 2026-12-23). Local runs and answers now need the current binding of an agent that is not revoked, checked with a lock in the transaction that writes them. Such an install is not sent and leaves the queue at the next sweep. `catalog.remove` still goes to the old agent. No migration, no change of the protocol.
- **Changed:** an install whose catalog was replaced by a newer revision, or deleted with its assignment, is no longer sent either.
- **Known limit:** the old agent's answer to a removal is not stored, so the removal is repeated every 5 minutes until its catalog expires (at most 4 h) or the new agent's catalog replaces it. An agent that ignores the removal keeps applying the catalog on its own machine until then.
- **Affects:** `internal/store/resources/` (`configs/config_catalogs.go`, `operations/capability.go`, `operations/agent_delivery.go`), `internal/agentgateway/delivery.go`, threat model, ADR-095.
- **Checks:** the new store and gateway tests failed first. `go test -race` on the store, agent gateway, dispatch, service, gRPC, domain and Control Manager packages and the agent, catalog and delivery tests of bootstrap; `make test-postgres`, and the catalog tests of store, service and gateway on PostgreSQL 16 with the race detector, a replacement at the same moment included; golangci-lint on the store, gateway, service and resource packages; `go test ./docs/`. The diff was read for security in the same session, not by a second reviewer. Not tried with a real agent. `make test-ha` and e2e were not run.

## 2026-12-24 — Few config policy tests run at once

- **Fixed (API):** `POST /api/v1/managed/config-policy-tests` resolves the hosts of every assignment, and anyone who may read could start any number at once (finding H7 of the check of 2026-12-23: 0.5 s for 40 assignments and 303 hosts). A server now runs at most 2 for one user, API tokens included, and 4 in total. One more gets 429 with `Retry-After`. The limits are fixed, there is no setting. No migration.
- **Decision:** the test still needs only `inventory:read` (ADR-092 §6), so a read-only token in CI keeps working; the cost is bounded instead.
- **Known limit:** the counts are per server process, and one test costs as much as before. Two users at their limit make others wait.
- **Affects:** `internal/transport/http/v1/managedresource/` (`config_policies.go`; the counter of the event streams moved to `userlimit.go`), API description, `docs/user/commands.md`, `docs/operator/` (settings, threat model), ADR-092.
- **Checks:** the new limit tests failed first (no test was refused). `go test -race` on the managed-resource HTTP and HTTP server packages, the config policy tests of the service, and the role, matrix, denial and policy tests of bootstrap; `go test` on the API description test, the CLI packages and `./docs/`; golangci-lint on the HTTP and bootstrap packages; `make api-docs`. Not tried by hand on a running server. `make test-postgres`, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — `retryOf` no longer confirms a guess of hidden arguments

- **Fixed (API):** someone who sees a run without its arguments could submit a run with `retryOf` and learn from the answer whether a guess of them was right; on a host that failed in the old run a right guess was even accepted (finding H6 of the check of 2026-12-23). Such a `retryOf` is now refused with 400 and the same words before anything is compared. Retrying a run whose arguments the caller may see works as before. No migration.
- **Changed (API):** a member whose right to run comes only from an environment role sees no arguments, not even of their own runs, so they can no longer set `retryOf`; they start the run without it. The CLI and the web UI never could retry such a run.
- **Affects:** `internal/service/operation_retry.go`, `docs/user/commands.md`.
- **Checks:** the new test failed first (a right guess was accepted, or refused with other words). `go test -race` on the service, managed-resource HTTP and CLI command packages; golangci-lint on the service package; `go test ./docs/`. `make test-postgres`, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — A drift check needs the saver's roles on every matched host

- **Fixed (Control Manager):** a drift check read every host an assignment matched, also in environments where whoever saved it has no role (finding H5 of the check of 2026-12-23), against ADR-112 §4. It now reads no host then and is recorded as refused, naming the environments. The same holds when that person left or lost the role. It is tried again after the interval. No migration, no change of the API.
- **Decision:** the check judges the person, not the API token the assignment was saved with, so a token that ran out does not stop drift detection. Enforcing and local catalogs still stop then, as before.
- **Affects:** `internal/service/managed_config_drift.go`, `managed_config_plans.go`, `managed_services.go`, `docs/operator/` (observability, upgrade notes), the ADR index.
- **Checks:** the new test failed first (the check planned both hosts). `go test -race` on the service, Control Manager, domain and managed-resource HTTP packages and on the role, matrix, denial, drift and configuration tests of bootstrap; golangci-lint on the service package; `go test ./docs/`. The diff was read for security in the same session, not by a second reviewer. `make test-postgres`, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — A change of an environment keeps a protection made at the same moment

- **Fixed (API):** `PUT /api/v1/environments/{id}` read the protection first and wrote it back later, so an operator's change of the text could undo an owner's protection made in between (finding H4 of the check of 2026-12-23). The store now locks the environment and judges the right to unprotect inside the transaction. A request without `protected` leaves the protection alone; `"protected": false` from an operator is refused with 403 if the environment is protected by then. No migration.
- **Fixed (API):** the answer of the same request now carries the real `createdAt`; it was always `0001-01-01T00:00:00Z`.
- **Affects:** `internal/store/accounts/environments.go`, `internal/transport/http/v1/environments/handler.go`, `internal/domain/environment.go`.
- **Checks:** the handler test failed first, and the race test on PostgreSQL 16 fails without the row lock. `go test -race` on the environments, domain and store contract tests (SQLite and PostgreSQL 16), the environment and schedule tests of the service, and the role, matrix and denial tests of bootstrap; golangci-lint on the touched packages; `go test ./docs/`. The diff was read for security in the same session, not by a second reviewer. All tests of `make test-postgres` passed, run in three parts; the architecture tests passed on a copy of the tree without other worktrees. `make test-ha` and e2e were not run.

## 2026-12-24 — Open event streams are limited per user and in total

- **Fixed (API):** `GET /api/v1/managed/hosts/events` and `/operations/{id}/events` had no limit, and each open stream reads the database every 1 to 3 seconds (finding H2 of the check of 2026-12-23: 200 of 200 streams of one reader token were accepted). A server now keeps at most 20 for one user, API tokens included, and 200 in total. One more gets 429 with `Retry-After` before anything is read. The limits are fixed, there is no setting. No migration.
- **Changed (web UI):** a run whose stream is refused opens it again after 1 to 30 seconds, as the hosts list already did, and says "Live updates are paused; trying again". Before, it stopped until the page was reloaded.
- **Known limit:** the counts are per server process, and a user's scripts and browser tabs share the 20. Ten users at their limit fill a server; others then see the run and the lists without live updates.
- **Affects:** `internal/transport/http/v1/managedresource/events.go`, `web/src/live.ts`, the run page and Run window, the API spec, `docs/operator/` (settings, threat model), ADR-105.
- **Checks:** the two tests of the limits failed first. `go test -race` on the HTTP packages and on the role, matrix and denial tests of bootstrap; all web UI tests and the type check; golangci-lint on the changed package; `go test ./docs/`. In a browser on a local server with all 20 places taken, a run page said it was paused and went on by itself once places were free. `make test-postgres`, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — The run list of a limited token no longer reads the whole history

- **Fixed (API):** `GET /api/v1/managed/operations` with a token limited to some environments opened and decrypted every run of the workspace until a page was full (finding H1 of the check of 2026-12-23: 1.3 s with 1,000 runs elsewhere). The database now leaves the hidden runs out, so a page takes one list query and opens no run. The same runs are visible as before (ADR-111 §5): all their hosts exist and are in a listed environment. No migration, no change of the API.
- **Measured:** no visible run and 100,000 elsewhere: about 40 ms on SQLite, 20 ms on PostgreSQL 16 (one busy laptop, not a benchmark).
- **Known limit:** the cost now grows with the runs on the token's own hosts: about 0.5 s (SQLite) and 0.7 s (PostgreSQL) with 100,000 of them on the same laptop.
- **Affects:** `internal/service/operation_scope.go`, `internal/service/managed_queries.go`, `internal/store/resources/operations/operation_list.go`.
- **Checks:** the new service test failed first (7 list queries and 7 runs opened for one page). `go test -race` on the service, domain, store, HTTP and bootstrap packages; the store tests on PostgreSQL 16; golangci-lint on the service, domain and store packages; `go test ./docs/`. The diff was read for security in the same session, not by a second reviewer. `make test-ha` and e2e were not run.

## 2026-12-24 — A wrong invitation token is cheap to refuse and is limited per network

- **Fixed (API):** `POST /api/auth/invitations/accept` hashed the password (about 0.1 s of CPU) before it looked at the token, so anyone could make the server work with made-up tokens (finding H3 of the check of 2026-12-23). The token is now looked up first; the check inside the transaction stays. Activation links use the same path. Unknown, used and expired tokens still get the same answer.
- **New limit:** `MACHINARCHY_LOGIN_IP_MAX_FAILURES` (20) refused tries from one client network within the window make it wait: 429 with `Retry-After`, with a valid token too. A taken username counts as a refused try. The count is kept in the database apart from failed logins, so neither blocks the other. No migration.
- **Known limit:** people behind one shared address share the count, so junk tokens from there delay their invitations until the window ends (15 minutes). The refusals are not audited.
- **Affects:** `internal/service/invitation_service.go`, `internal/store/accounts/invitations.go`, the members API and its spec, `docs/operator/` (settings, runbook), ADR-060.
- **Checks:** the end-to-end test of the limit failed first. `go test -race` on the service, domain, store and HTTP packages and on the sign-in, member and invitation tests of bootstrap; the store tests on PostgreSQL 16; bootstrap, CLI and `go test ./docs/`; golangci-lint passed. The architecture tests passed on a copy of the tree without other worktrees. The diff was read for security in the same session, not by a second reviewer. `make test-ha` and e2e were not run.

## 2026-12-24 — Junk calls no longer block agents that share an address

- **Fixed (agent gateway):** every agent gRPC call counted against its address (20 a second) before the caller was known, so junk calls from a shared address refused the agents behind it, and a fleet of 500 went over the limit by itself (finding G2 and #8 of the reviews of 2026-12-23). A verified agent now has its own limit for each kind of call. Only calls without a verified agent count against the connection and the address, and a call is refused when both are spent.
- **Changed limits:** 2048 unfinished calls, 512 per address (were 256 and 64). At most 128 messages, 32 per address, are read and held at a time; further calls wait instead of being refused. The memory bound before identity is about 210 MiB (was 150). For this the unary methods are served as streams of one message, which is the same on the wire.
- **Known limit:** behind a proxy that puts several callers on one connection, junk calls still block the agents; the operator docs say what to do. Unfinished calls can still take all places of an address.
- **Affects:** `internal/transport/grpc`, `internal/agentgateway`, `docs/operator/` (agents, threat model, observability).
- **Checks:** the new tests of the shared address failed first; one has 500 agents that register and renew at the same moment over TLS. `go test -race` on the gRPC, gateway and bootstrap packages, the real agent binary (plaintext, certificate optional and required), `go test ./docs/`, golangci-lint and `go vet` for Linux passed. The diff was read for security in the same session, not by a second reviewer. `make test-postgres`, `make test-ha` and e2e were not run (no SQL changed).

## 2026-12-24 — A panic in an agent call no longer ends the server

- **Fixed (agent gateway):** a panic in a handler of the agent gRPC service, unary or stream, ended the whole process. Now only that call fails with `Internal`, and agents try again. A command that was in hand goes back to the queue at once. No panic that an agent can cause is known (finding G6 of the check of 2026-12-23).
- **New metric:** `machinarchy_agent_gateway_grpc_panics_total{method}`. The log has the method, the type of the panic and the stack, never its text, which could quote a message.
- **Affects:** `internal/transport/grpc`, `internal/agentgateway/delivery.go`, `docs/operator/observability.md`, `docs/developer/architecture.md`.
- **Checks:** the new tests failed first (three ended the test process). `go test -race` on the gRPC, gateway, delivery and bootstrap packages, `go test ./docs/`, golangci-lint and `go vet` passed. `make test-postgres`, `make test-ha` and a real agent were not run.

## 2026-12-24 — `machinarchy server init --advanced` and `--file`

- **Added:** the two other ways of ADR-120. `--advanced` asks group by group (HTTPS or port, owner, hosts, commands, approvals, database, agents, mail, logs and metrics, secrets) and can save the answers as `server.yaml`. `--file server.yaml` asks nothing and takes every setting of the server. New are a certificate or proxy of your own, an existing PostgreSQL with its own authority, and ports for agents and metrics.
- **Changed:** the CLI makes `docker-compose.override.yml` itself and only when something differs; `deployments/production/this-computer.yml` is removed. `first-start.yml` takes the owner's name and email address. In `-o json`, `password` is left out when the person chose it.
- **Security:** a secret is typed hidden or read from a file, never a flag and never in `server.yaml`; it is stored in `.env` (`0600`) and reaches the server as a Compose secret. A secret given as a value, an unknown name, a line break in a value and `MACHINARCHY_TRUSTED_PROXIES` are refused. Another encryption secret is refused once the server has run.
- **Checks:** `go test` on `internal/cli/...`, `cmd/...`, `docs`, `deployments/...`, `internal` and `internal/platform/bootconfig`; tests compare the files of the easy way with those of `--advanced` without a change, and those of `--advanced` with those of its saved `server.yaml`. `golangci-lint` and `gosec` on the changed packages, `make vuln`, `make smoke` and builds for Linux, Windows and macOS passed. Tried on macOS (Compose 5.7.1) with a locally built image: PostgreSQL 16 with `verify-full` and its own authority, agents, metrics and mail settings, a wrong value and its correction, an own certificate, a proxy mode without a real proxy in front, and a secret typed on a terminal. Security review of the diff in the same session. The full `go test ./...` and `-race` were not run.
- **Not checked:** Linux, the published image (not public yet), a proxy on another computer and a real mail server.

## 2026-12-24 — `machinarchy server init`: a server from one command and one answer

- **Added:** `machinarchy server init` (ADR-120, the easy way) in `internal/cli/commands/server`. It asks where the server will be opened, checks Docker, ports, free space and an earlier server, writes the files of `deployments/production/`, starts them, checks the sign-in and shows the owner's password once. `--address`, `--port`, `--dir`, `--no-start`, `--dry-run`, `--yes` and `-o json` for scripts. After a failure the same command goes on with the same secrets. The monolith has `check-config`, and `deployments/production/this-computer.yml` is for a server on `127.0.0.1` only.
- **Why:** a beginner had to make secrets and edit files by hand.
- **Security:** only this package and `configs` may import `os/exec` (new test). Docker gets fixed arguments, no shell and none of the shell's `INSTALL_*`, `COMPOSE_*` and `MACHINARCHY_*` variables; no secret is in an argument, in `docker inspect` or in a log; files are `0600` in a `0700` folder.
- **Checks:** `go test` on `internal/cli/...`, `cmd/...`, `docs`, `internal/platform/...` and `internal`; a fake `docker` checks the exact arguments, what is missing, a failure half way and the second try. `golangci-lint` and `gosec` on the changed packages, `make vuln`, `make smoke`, `make build-cli-cross` and the CLI image build passed. Tried on macOS (Compose 5.7.1) with a locally built image: for this computer (one Enter, "Start it?", sign-in, about 15 seconds), and with HTTPS from Caddy after a wrong setting and a second try. Security review of the diff in the same session. The full `go test ./...` and `-race` were not run.
- **Not checked:** a clean Linux machine, a public certificate and the published image: it cannot be pulled without signing in yet. **Do not release this before the image is public.** Not built: `--advanced` and `--file`.

## 2026-12-24 — Install the server: one page and a production compose file

- **Added:** `docs/operator/install.md` and `deployments/production/` (`docker-compose.yml`, `first-start.yml`, `server.env`, `.env.example`): the monolith by exact version with SQLite on a volume, HTTPS from Caddy (pinned by digest), first owner, first commands, backup, restore, update and what to do when it does not start. `docs/production_compose_test.go` keeps the files free of default secrets, unpinned images and names that a shell could replace. Dependabot watches the folder.
- **Why:** "No server yet?" led to the developer guide, and the only compose file was for development.
- **Checks:** `go test ./docs/`. The page's commands were followed on macOS with Docker (Compose 5.7.1), a locally built image, ports on `127.0.0.1` and another name for `.env`: sign-in over HTTPS with the CLI, `run -- uptime` on an SSH container, a detached run, a refused command, backup, restore into a new volume (a stored key still opens, the audit trail is intact), a change of version and of address. Security review of the diff in the same session.
- **Not checked:** a clean Linux machine, a public certificate, the web UI through Caddy, and steps 1 and "Update" with real downloads. **The published image cannot be pulled without signing in yet**, and the page needs the next release: 0.52.0 has neither these files nor `MACHINARCHY_SESSION_SIGNING_KEY_FILE`.

## 2026-12-24 — Safari can stay signed in to a server on its own computer

- **Changed:** in production the session cookie is `auth_token` without `Secure` when every origin in `MACHINARCHY_CORS_ALLOWED_ORIGINS` is `http://` to `localhost` or a loopback address and no proxy is trusted. Every other production server keeps `__Host-auth_token`. The server logs it at the start. The origin check no longer follows the cookie and stays as strict as before.
- **Why:** WebKit drops a `Secure` cookie over plain HTTP, also from `127.0.0.1`. ADR-120 §4 needs this before `server init`.
- **Affects:** `internal/platform/bootconfig/http.go`, `internal/transport/http`, API descriptions, `docs/operator/settings.md`, `upgrade-notes.md` (such servers sign browsers out once).
- **Checks:** the new tests failed first. `go test ./...`, `golangci-lint` on the changed packages and `gosec` passed. A real production server: WebKit signs in and stays signed in on `127.0.0.1` and `localhost`; requests from other origins get 403. Security review of the diff in the same session. Not run: Safari itself, Firefox, `-race`, `make test-postgres`.

## 2026-12-24 — Accepted: `machinarchy server init` (ADR-120)

- **Added:** ADR-120, accepted by the owner: the CLI may start `docker` in one package to set up a server on this computer, in an easy, an advanced and a file form. ADR-035 points to it. Nothing is built.
- **Found while checking:** the published images cannot be pulled without signing in, and WebKit (Safari's engine) does not keep the production session cookie over plain `http://127.0.0.1`. The ADR answers both: the owner makes the image public, and the server gets a cookie rule first.
- **Checks:** `go test ./docs/`. Tried by hand on macOS: sign-in to a production server over plain HTTP in Chrome, WebKit and the CLI, and secrets handed over by Compose. Not tried: Caddy, Linux, Firefox.

## 2026-12-24 — Change your own password in the web UI

- **Added:** **Change password** in the account menu and in search (`/account/password`). It asks for the current password, says the rules and what happens to other sign-ins, API tokens and schedules before anything is sent, and can end the API tokens too. After a change the sign-in page says how many tokens were ended and still work. The server's API is unchanged.
- **Why:** only the CLI could do it.
- **Affects:** `web/src/pages/ChangePassword.tsx`, `SignIn.tsx`, `App.tsx`, the account menu, `docs/user/web-ui.md`.
- **Checks:** the new tests failed first. All 308 web tests passed with two workers (with the default number, a few older tests timed out on the busy machine and passed alone), `tsc`, the web build and `go test ./docs/ ./internal`. In the browser against a real server, light, dark and at phone width: a wrong current password, a change that keeps an API token and one that ends it; the other sessions and the old password stopped working and no password was in the log. Security review of the diff in the same session. The other Go tests were not run (no Go change).

## 2026-12-24 — Every secret of the server can come from a file

- **Added:** `MACHINARCHY_DATABASE_URL_FILE`, `MACHINARCHY_SESSION_PREVIOUS_KEYS_FILE`, `MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD_FILE` and `MACHINARCHY_SESSION_SIGNING_KEY_FILE`, with flags for the paths. The rules are those of the encryption secret file (regular file, `0600`, no link). Value and file together stop the start and name both settings.
- **Changed:** the key that signs sessions is now `MACHINARCHY_SESSION_SIGNING_KEY`. The old name `MACHINARCHY_OPERATOR_TOKEN` still works and sessions stay valid; two different values are refused. The old name has no `_FILE` form.
- **Fixed:** the JSON bootstrap file refused the path of a secret file (`MACHINARCHY_ENCRYPTION_SECRET_FILE`), although its message asked for one.
- **Not changed:** `MACHINARCHY_DATABASE_URL` is still accepted as a flag and in the JSON file; `MACHINARCHY_ENCRYPTION_SECRET` and its file may still both be set when they agree.
- **Checks:** the new tests failed first. `go test ./...` passed, with `-race` on `internal/platform`, `internal/bootstrap`, `internal` and `docs`; `golangci-lint` and `gosec` on the changed packages, `make shellcheck` and `make smoke` passed. The built monolith was started with every secret in a file: sign-in worked, the refusals named the settings, and no value was in the log. Security review of the diff in the same session. `make test-postgres` was not run (no store change).

## 2026-12-24 — The guides work when followed word for word

- **Added:** `make executors` (`scripts/dev/download-executors.sh`) downloads the pinned executor builds, refuses one that differs from its checksum and prints the `MACHINARCHY_EXECUTOR_DIR` line. The README and `getting-started.md` use it instead of a copied loop.
- **Fixed (docs):** `user-full-guide.md` never turned execution on, set no secrets and no executor builds, so its first run failed. It also asked for a second `hosts trust` that is refused, ran `sleep 120` with a limit of 60 s, and retried a cancelled run without `--include-cancelled`.
- **Checks:** `make test-hooks` (now with a test of the script), `make shellcheck`, `go test ./docs/`. By hand from a clean clone: both builds downloaded, server started, and sign-in, `hosts add`, `run -- uptime` and the other run, group, schedule and token commands worked. That used one throwaway SSH container with its own key and a settings file with another name, not `make ssh-servers-up`; password access and the typed confirmations of the removal commands were not run.

## 2026-12-24 — Lint passes on the Linux build of the agent gateway

- **Fixed:** CI lint failed on `usertimeout_linux.go`, which a macOS lint run does not build. The two errors are ignored on purpose (the keepalive ping is the backstop) and now say so.
- **Checks:** `GOOS=linux golangci-lint run ./...` and `go vet` for Linux passed. The Linux test of the socket option was not run here.

## 2026-12-24 — Upgrade notes name the right release

- **Docs:** 0.51.0 shipped without the changes that `upgrade-notes.md` listed as "next after 0.50.0"; the rows now say "next after 0.51.0", and the metrics fault covers 0.38.2 to 0.51.0.
- **Checks:** `go test ./docs/`.

## 2026-12-24 — CI skips the Go tests for web-only pull requests

- **What:** a pull request that changes only the web UI skips the race tests, coverage and security jobs. The build, web tests, images and the docs tests still run, and every push still runs everything. Merged from `ai/ci-path-split` (written 2026-12-21).
- **Affects:** `.github/workflows/ci.yml`, `.github/WORKFLOWS.md`.
- **Checks:** `go test ./docs/`, a YAML parse and the detection script on sample file lists. `actionlint` not run (not installed). The workflow has not run on GitHub.

## 2026-12-24 — Review fixes for phase 128

- **Fixed (agent gateway):** a `SendResult` or `Secrets` call of a verified agent held one of the 256 places for callers without identity until it ended, so busy agents could be refused. The place is now freed once the agent is verified. The docs now say that a refused secrets request is not repeated.
- **Fixed (sign-in):** a release after the pending groups had turned was taken from the newer group, which could let one attempt over the limit through. A release now names when its attempt was admitted (`LoginThrottleStore.ReleaseLogin`).
- **Docs:** the port 22 default in the status page, the threat model and a code comment (ADR-117).
- **Checks:** both new tests failed first. `go test -race` on the gateway, store, service and bootstrap packages and `make test-postgres` passed.

## 2026-12-24 — Old merged branches are deleted weekly

- **What:** `.github/workflows/cleanup-branches.yml` and `scripts/dev/cleanup-branches.sh` delete branches older than 14 days whose work is in `main`; unmerged, protected and open pull request branches are kept.
- **Why:** dozens of merged branches had collected on GitHub.
- **Affects:** CI only; `.github/WORKFLOWS.md`.
- **Checks:** `shellcheck` and `actionlint` passed; `zizmor` not run (not installed); a dry run of the same script listed 53 branches to delete and 3 to review. The workflow has not run on GitHub.

## 2026-12-24 — Two files of phase 132 are back under the size limit

- **What:** the query-parameter helpers moved from `managedresource/handler.go` to `query.go`, and the list of waiting runs from `home/home.go` to `waiting.go`. No behaviour change.
- **Why:** 132.5 and 132.6 pushed both files over the limit of `TestNoFileExceedsSizeLimit`; their checks did not run that test. The full run at the end of the phase found it.
- **Checks:** `make fmt-check tidy-check vet lint test-race test-postgres shellcheck test-hooks build-cli-cross smoke test-ha test-web vuln`. `test-race` failed only on the size limit; after the move `-race` passed again on `internal`, `internal/cli/...` and `internal/transport/http/...`, with `lint`, `vuln` and `api-docs` (no change). `make gosec` still reports the known 2 G101 and 1 G404 (CI uses lint, which passes).

## 2026-12-23 — Settings shows a protected environment with a lock (132.15)

- **What:** the Environments table shows a lock and "Protected", or plain "Not protected", instead of a yellow or grey lamp (ADR-113 §4).
- **Why:** a lamp means a state that may need somebody; protection does not.
- **Affects:** `web/src/pages/Settings.tsx`, `styles.css`, the ADR-113 index row, design parity.
- **Checks:** failing test first, `npm --prefix web test`, `tsc --noEmit`, browser in both themes. Final run of the phase's checks: see the entry about the file-size limit.

## 2026-12-23 — Runs say how long they took (132.11)

- **What:** the Runs list has a "Took" column and the run page says "took 12 s", or "running for 40 s" while the work goes on. Counted from `startedAt`, so approval and queue time are not part of it; nothing for a run that never started.
- **Affects:** `web/src/pages/Runs.tsx`, `RunPage.tsx`, `web/src/components/Took.tsx`, `duration` in `status.ts`. No API change.
- **Checks:** `npm --prefix web test`, `tsc --noEmit`, browser with a finished run; "running for" checked in tests only.

## 2026-12-23 — "12 min ago" shows the exact time (132.10)

- **What:** every relative time in the web UI is a `<time>` that shows the exact local time with its zone on hover and on keyboard focus, and gives it to a screen reader. Inside a link it adds no tab stop.
- **How:** one component, `web/src/components/Ago.tsx`; on focus the time is added in the line, so tables cannot cut it off. A failed schedule in the bell carries its time and reason apart.
- **Affects:** `web/src/components/`, the pages that used `ago`, `web/src/schedules.ts`, `styles.css`.
- **Checks:** `npm --prefix web test`, `tsc --noEmit`, browser on the Hosts page (focus). Screen reader and the other pages not tried by hand.

## 2026-12-23 — A failure in the web UI shows the request ID (132.9)

- **What:** a part of a page that did not load shows the server's `X-Request-ID` with **Copy**: time, page, status, request ID and server version. Never a command, a host name, output or the address's query. Nothing is added when there was no answer or no ID.
- **Why:** the server logged the ID and the web UI dropped it, so a report could not be matched to a log line.
- **Affects:** `web/src/api.ts` (`ApiError`), `web/src/components/Failure.tsx`, the runbook. A refused (403) page and the inline errors of forms are unchanged.
- **Checks:** `npm --prefix web test` (287), `tsc --noEmit`, browser against a local server (the shown ID is in its log; Copy checked in tests only).

## 2026-12-23 — `/metrics` counts what waits (132.7)

- **What:** pending approvals, Hosts by state, suspended schedules, and the age of the oldest queued run and of the oldest unhandled event; `machinarchy_backlog_collection_success` says when the database could not be read. Alert rules are in the observability guide.
- **Why:** an operator could not see from monitoring that work is stuck.
- **How:** one query (`resource.BacklogReader`), at most every 10 s, in every process, so the ages grow while no Control Manager runs. Combine several processes with `max`, not `sum`. No label holds a name. Where `/metrics` is on the public API port, these totals are public too.
- **Affects:** `internal/domain/resource`, the operation store, `internal/controlmanager`, bootstrap, `docs/operator/observability.md`.
- **Checks:** failing-state tests for the collector, the store query (SQLite and `make test-postgres`) and the API without a Control Manager; `-race` on the touched packages; `make lint`. Not run: the full suite, `make test-ha`.

## 2026-12-23 — The CLI points to a run's page and to runs that wait for you (132.6)

- **What:** after `run` and `run ID` the CLI prints `Web: SERVER/runs/ID` on stderr. `machinarchy` alone lists the held runs that somebody else started, each with `machinarchy run ID`, to an owner signed in with a password (one more request, for owners only).
- **API:** `GET /api/v1/version` has `ui`: whether this build serves the web UI. No address is printed without it, so nothing for older servers. `-o json` gains only `waiting` and `moreWaiting` on the home screen and `createdBy` on listed runs.
- **Affects:** CLI `run` and home screen, the version endpoint, the CLI guide.
- **Checks:** Go tests of the CLI, HTTP and docs packages with the race detector, `make lint`, `make api-docs`, tried by hand against a local server. No PostgreSQL run: no store change.

## 2026-12-23 — Filter runs by host and day; filters are in the address (132.5)

- **API:** `GET /api/v1/managed/operations` accepts `state` several times (any of them; at most 16, more is 400). One `state` works as before.
- **Web:** Running, Waiting and Failed on Runs now ask the server, so an old failed run is found; Host, From and To narrow the list. The filters of Runs and Hosts are in the address. A count with `+` covers only the runs loaded.
- **Affects:** operation list filter (domain, store, handler), API docs, `Runs`, `Hosts`, the web UI guide, design parity.
- **Checks:** web tests (283 of 283), `tsc` and build, Go tests of the store, service, handler and docs packages with the race detector, `make test-postgres`, `make lint`, `make api-docs`, a browser on a local server. No migration.

## 2026-12-23 — Decided: the execution policy stays changeable at runtime (ADR-118)

- **Docs:** ADR-099 said the execution policy is set at deployment only; an owner can change it at runtime. ADR-118 keeps that and asks for a fresh one-time code before widening, which is not built. ADR-099's back-link and index row updated. No behavior changes.
- **Checks:** `go test ./docs/`.

## 2026-12-23 — A new server allows SSH to port 22 (128.22)

- **Changed:** with `MACHINARCHY_SSH_ALLOWED_PORTS` unset, a new database allows port 22; before, it allowed none. A list replaces the default. Existing databases keep their list. With every public network allowed, or in development with no list, port 22 is open to any public address. ADR-117; README, `.env.example` and settings docs updated.
- **Checks:** the new default test failed first. `go test ./...` passed.

## 2026-12-23 — Decided: the SSH network rules stay changeable at runtime (128.16)

- **Docs:** the owner accepted ADR-116. ADR-099's back-link and the index rows of ADR-041, ADR-099 and ADR-116 now say so. The execution policy, which ADR-099 also calls deploy-time, is not decided by it. No behavior changes.
- **Checks:** `go test ./docs/`.

## 2026-12-23 — Proposed: the SSH network rules may change at runtime (128.15)

- **Docs:** ADR-116 (proposed, waits for the owner) puts to the owner that ADR-099 says egress is set at deployment only while an owner can change it at runtime in production. It recommends keeping the code's behavior and sets out what refusing would take. Index rows and ADR-099's back-link updated. No behavior changes.
- **Checks:** `go test ./docs/`.

## 2026-12-23 — A password change audits every API token it ends (128.20)

- **Fixed:** on PostgreSQL a token made while a password change was ending the tokens could be revoked without an audit event and left out of `revokedTokens`. Events and the count now come from the rows the update changed (`UPDATE ... RETURNING`).
- **Checks:** a new PostgreSQL test failed first (2 revoked, 1 audited); SQLite has one writer at a time, so it skips there. Passed: `make test-postgres`, `go test` on `internal`, the account store, service and bootstrap, `golangci-lint` on the store. Security review by the author, of the diff.

## 2026-12-23 — A sign-in attempt that was never released stops counting (128.19)

- **Fixed:** every admitted sign-in renewed the lease of all pending ones, so after a crash or a failed release the lost attempt counted for as long as sign-ins went on, and attempts at once got 429 too early. A lost attempt now drops out within a minute. No migration: a pending row holds two generations of 30 s. Attempts at once stay bounded.
- **Checks:** the test failed on the old code. Passed: the login tests with `-race` on SQLite, `make test-postgres`, `go test` on `internal`, the account store, service and bootstrap, `golangci-lint` on the store. Security review by the author, of the diff.

## 2026-12-23 — Signup takes only an email address, or none (128.13)

- **Fixed:** signup stored any text as the email address. A given address now follows the rule of invitations (a plain address, at most 320 characters); leaving it out still works. Accounts already stored are not changed.
- **Checks:** the test failed first. `go test` on `internal/service`, `internal/bootstrap` and `internal/transport/http/...` and `golangci-lint` on the service passed.

## 2026-12-23 — The list of allowed networks really limits where Hosts may be reached (128.14)

- **Breaking:** a non-empty `ssh.allowedCIDRs` now refuses public addresses outside it; a private, loopback or link-local address is opened only by an entry wholly inside such a range (`0.0.0.0/0` no longer does). Production cannot publish or roll back to an empty list, and a stored empty one reaches no public address and is logged at start. See the upgrade notes.
- **Why:** ADR-099 and the startup error call the list the networks Hosts may be reached on, but it only opened more.
- **Affects:** `pkg/netpolicy` (new refusal rule with its advice, shown on each Host), runtime configuration validate/publish/rollback, bootstrap, operator docs, `.env.example`.
- **Checks:** the new tests; `go test -race` on `pkg/`, bootstrap, runtime configuration, hostaccess and the configuration handler; `go test ./...` (the file-size cap failed, `runtime.go` was split, then passed for `internal` and bootstrap); `golangci-lint` on the touched packages; `FuzzParsePrefixes` 30 s. Security review by the author, of the diff.
- **Not covered:** whether the list may change at runtime (128.15); port 22 by default (128.6).

## 2026-12-23 — Copy and search one Host's output (132.4)

- **What:** each Host on a run's page has **Copy** (stdout then stderr, as shown; it says when part was not kept, or why the browser refused) and **Find** (marks matches without case, counts them, Enter or Next moves on; at most 1,000 marks).
- **Affects:** web UI only (`TargetOutput`, `RunTargets`, styles), the web UI guide.
- **Checks:** web tests, `tsc` and build; Find and the refused copy seen in a browser with output fed to the page by a stub (no SSH host produced it). A successful copy was checked in tests only.

## 2026-12-23 — The browser tab says what goes on (132.3)

- **What:** the title names the page, with the bell's count first ("(2) Hosts · Machinarchy"); a run's page adds its short ID and, when ended, how it ended.
- **Privacy:** only fixed words and a run's short ID, never a command, argument, reason or name, because titles stay in the browser's history. Quiet mode changes nothing.
- **Affects:** web UI only (`title.ts`, `Frame`, `RunPage`), the web UI guide.
- **Checks:** web tests (271 of 271, with one worker and a longer timeout: the machine was loaded and tests timed out otherwise), `tsc` and build, the titles seen in a browser. No Go change.

## 2026-12-23 — The separate metrics address serves every metric again (128.21)

- **Fixed:** with `MACHINARCHY_METRICS_LISTEN_ADDR` set, agent, Control Manager and dispatcher metrics were missing since 0.38.2, so their alerts never fired: the listener kept the handler from before they were added. It now looks the handler up per request. Upgrade note added.
- **Checks:** a test on the server built by bootstrap failed first. `go test ./internal/transport/http/ ./internal/bootstrap/` and `golangci-lint` on both passed.

## 2026-12-23 — A stranger can no longer fill the memory through the agent gateway (128.18)

- **Fixed:** the gRPC listener read messages before the rate limit and the identity check, with no deadline, 1024 streams per connection and no limit on connections. Unfinished calls could exhaust the Control Manager's memory, which also runs SSH runs and schedules.
- **How:** rate limit and new limits apply before a message is read: 256 calls without identity (64 per address), 30 s per unary call, 16 streams per connection, 8 KiB headers, fixed 64 KiB windows, 20 s handshake, 5 min idle. Connections are limited to 10000, 1000 per address (`MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS`, `_PER_ADDRESS`). Refusals are counted in `machinarchy_agent_gateway_grpc_refused_total{reason}`. The unused `Handler` and `IsGRPC`, which would have skipped these limits, are removed.
- **Affects:** more than about 900 agents behind one address need the per-address setting (upgrade notes).
- **Checks:** memory, bound and connection tests failed first. Passed: `make lint`, `go test -race ./...` (`internal/dispatch` and `internal/hostaccess` timed out while the machine was loaded and passed when run again), the gateway package on Linux, `make test-ha` on database delivery only (its first run, under the same load, failed two SSH scenarios). Security review by the author, of the diff.
- **Not covered:** availability. A caller with several addresses can still take every place and keep agents out; fairness behind a shared address is 144.1.

## 2026-12-23 — An invented HTTP method no longer stays in memory (128.17)

- **Fixed:** any caller, signed in or not, could grow the server's memory: the HTTP metrics kept every invented method name for good, and the request log and traces held it in full.
- **How:** both HTTP servers rename a method that is not one of the nine standard ones to `other` before metrics, logs and tracing see it. Methods are case-sensitive, so `get` is `other` too.
- **Checks:** the test on the full server failed first. L2 passed; security review by the author, of the diff.
- **Not covered:** an `X-Request-ID` sent by the caller is still written to the log as sent (bounded by the 1 MB header limit).

## 2026-12-23 — Logout ends the session it is given, and only for its own page (128.12)

- **Fixed:** `Authorization: bearer …` in lower case signed in but logout ignored it (200, session kept). A page of another site or a sibling subdomain could clear the cookie, and the sibling could also end the session.
- **How:** logout reads the bearer token as authentication does. A logout without a bearer token must come from the API's own origin or an allowed one; otherwise 403, nothing is revoked and no cookie is cleared. Scripts that log out this way must send `Origin` (upgrade notes).
- **Checks:** both tests failed first; `go test -race` of `internal/transport/http/...`, `internal/bootstrap` and `internal/cli/...`, `go vet` and `golangci-lint` of the changed packages pass; security review: self, of the diff. Not tried in a browser.

## 2026-12-23 — CI holds SSH reliability at 99 % (111.11)

- **Now:** `make test-ssh-reliability` fails when fewer than 99 % of its 1,000 connections work. CI runs it in the `real-hosts` job (SQLite leg), so it gates `ci-gate` and releases; like that job, it is skipped on pull requests that cannot affect a Host.
- **Docs:** `docs/user/commands.md` still said a ready SSH Host is checked weekly; it is every 10 minutes (ADR-114). Also `CONTRIBUTING.md` and `.github/WORKFLOWS.md`.
- **Limit:** the margin is small: 99.0 to 99.5 % on a very busy developer machine. The failures left are `MaxStartups` drops after all 4 tries. Not yet run on a GitHub runner.
- **Checks:** with retries switched off the target fails (63.8 %); restored, 99.6 %. Format, tidy, vet, lint, race tests (`internal/bootstrap`, `internal/dispatch` and `internal/hostaccess` timed out at a load near 190 and passed on a rerun), PostgreSQL tests, govulncheck, shellcheck, hook tests and actionlint pass. `make gosec` fails on 2 G101 findings in files that 111 does not change. Not run: zizmor (not installed), `make test-ha`.

## 2026-12-23 — A short database outage does not kill or lose a run (111.7b)

- **Before:** one failed lease renewal stopped the remote command, with about three quarters of the lease still valid; a result was tried 6 times in about 1.5 s, so a command that ended during a longer outage was recorded `dispatch_lost`. A reconcile gave up its lease after one failed renewal, and a detached poll never renewed its 2-minute host lease.
- **Now:** one keeper (`internal/platform/leasekeep`) for target, reconcile and poll leases: a renewal that fails or hangs is tried again every few seconds, and the work stops one eighth of the lease before the stored lease ends. A taken-over or finished target stops at once. A result is tried until its lease ends; a stopping process tries 6 times only, each limited in time.
- **Limit:** before the first renewal the dispatch's lease is taken to be three quarters of its length, so a database that is away from the start of a run allows about 75 s with the default 120 s.
- **Tests:** refusing and hanging database with a fake clock (dispatcher), a failed renewal in a reconcile and a slow poll; the HA restart of PostgreSQL now also has an attached `sleep 60`. Docs: `docs/operator/deploy.md`.

## 2026-12-23 — Phase 111 and the last 128.10 fix joined with 132

- **Merged:** `ai/p111-ssh-reliability` up to 111.7, and the schedule warning of `machinarchy password`. Open work of 128 and 111 is not in it.
- **Conflicts:** a refused address keeps the advice of 128.2, a login that asks for more than the password keeps the message of 111.4; the older text for refused addresses is gone.
- **Checks:** `go build ./...`, `go test` without PostgreSQL and `tsc` pass. The web tests failed 7 of 267, cause not looked into. Lint, race, PostgreSQL, HA and e2e were not run on the result.

## 2026-12-23 — `machinarchy password` warns that schedules keep running (128.10)

- **Fixed:** the output did not say that schedules made with a login session keep running after a password change, which 128.10 requires. It now does, and names `machinarchy schedules disable NAME`.
- **Docs:** user commands and CLI spec 02.
- **Checks:** the new assertion failed first; `make fmt`, `go test ./internal/cli/... ./docs/`, `golangci-lint run ./internal/cli/...` and `go build ./...` pass.

## 2026-12-23 — A run can say why (132.2)

- **What:** an optional reason, one line of at most 200 characters, set at submission: `machinarchy run --reason`, a "Why" field in the Run window, `reason` in the API. The person who approves sees it above the command, in the browser and in `machinarchy run ID`.
- **Who sees it:** as the arguments; readers and limited reader tokens do not. It is part of the idempotency request. Retry and "Run again" do not copy it.
- **Decided by the owner:** it is not masked (like arguments), and the audit event says only `reason: given`. Schedules take none (they have a description).
- **Storage:** inside the sealed run spec; no migration.
- **Checks:** `go test` of `internal` and `docs`, the race detector on the touched packages, `make test-postgres`, `make lint`, `make api-docs`, the web tests (267 of 267) and `tsc` pass. Security review of the diff by its author only. Checked in a browser on a local server (2026-12-23): the Run window field, the approval page and the run page; markup stays text and a right-to-left mark is shown as `\u{202e}`.

## 2026-12-23 — Run a schedule's command now (132.14)

- **CLI:** `machinarchy schedules run NAME` runs what the schedule runs, on the hosts it reaches now, to try it without waiting for the night.
- **An ordinary run by the caller:** their permissions, the preview, protected environments (the schedule's stored confirmation is not used), approval, `--dry-run` and `maxTargets`. It refuses when a kept host is gone, when the arguments are hidden from the caller, or when a chosen env does not hold every host.
- **Not changed:** the schedule, its timetable, next time and last outcome; the server and its API. No web button (waits for 134.5).
- **Checks:** `go test` of `internal` and `docs` and `make lint` pass. Tried by hand against a throwaway local server (SQLite, a host that does not exist): preview, `--dry-run`, refusal without `--yes`, the note for a disabled schedule, a run, and an unchanged schedule. Security review of the diff by its author only. Not run: the race detector, a real host.

## 2026-12-23 — A schedule that failed is in "Needs you" (132.1)

- **Bell:** a new group, Schedules, lists those that are suspended, whose last time was refused or missed, or whose latest finished run failed, partly failed, timed out or was interrupted. The count includes them on every page; a list that did not load is said so.
- **Server:** schedules answer `status.lastRun` (run ID and state), read from the runs. A run that goes on or was cancelled does not hide an earlier failure; a later good run does. No migration.
- **Schedules page:** "Last" opens its run, and a failed earlier run has its own link.
- **Checks:** `go test` of `internal` and `docs`, `make test-postgres`, `make lint`, `make api-docs`, the web tests (264 of 264) and `tsc` pass. One earlier `go test` run reported a failure that two later runs did not repeat; the test was not identified. Seen in the browser with a mock API, not a real server: the bell (dark) and the Schedules page (light). Not run: the race detector.

## 2026-12-23 — Check many hosts at once (132.13)

- **CLI:** `machinarchy hosts check` takes several names, `--tagged TAGS` or `--all`. Four hosts are checked at once; each gets one line with its reason and next step, those not ready first, then a count. Exit code 1 when any is not ready; `-o json|yaml` prints a list. One name works as before.
- **Failures:** a host that could not be checked is `not checked` and does not stop the others. A request refused by the rate limit is sent again. A refused sign-in stops the command once.
- **Not changed:** the server and its API. A check still runs no command and trusts no key.
- **Checks:** `go test -race` of `internal/cli`, `go test` of `internal` (architecture) and `docs`, `go build ./...` and `make lint` pass. Tried against a local server with 12 unresolvable hosts and a low rate limit: every host was reported, none as `not checked`. Not tried against real SSH or agent hosts.

## 2026-12-23 — One command allows a program (132.12)

- **CLI:** `machinarchy runtime-config allow "systemctl status {unit}"` adds one entry to the allowed programs. It shows the list before and after and asks; an entry ending in `*` must be typed again (`--confirm`), `--yes` is not enough. An entry that is there changes nothing, execution is never turned on, and a revision published meanwhile is refused.
- **Same rules as publish:** it prepares the document and publishes through the owner-only endpoint. ADR-041's fresh sign-in and second person are still not built (104.1).
- **Refusals:** the CLI and the web UI's run footer name the command.
- **Docs:** the settings page showed a `curl` and `jq` line that read the wrong fields of the answer; the command replaces it.
- **Checks:** `go test` of `internal/cli`, `internal` (architecture) and `docs`, `make lint`, `go build ./...` and `tsc` pass. The web tests passed 260 of 260 in one run; another run had two timing failures in tests this change does not touch. The command and the refusals were tried against a local server with SQLite and in the browser. Security review of the diff by its author only. Not run: the full Go suite, the race detector, PostgreSQL.

## 2026-12-23 — ADR-115: sign-in through one identity provider (143.1, 143.2)

- **Decision:** accepted by the owner. One outside provider at a time (OpenID Connect first, GitHub second, no LDAP or SAML), for invited people only; roles stay in Machinarchy and local sign-in stays on for everyone by default. Amends ADR 0002, decision 7.
- **Not built:** documentation only; there is still no single sign-on. The work is planned as Phase 143.
- **Checks:** ADR index and back-link tests (`go test ./docs/`).

## 2026-12-23 — A removed member can be added or invited again (128.11)

- **Fixed:** the account of a removed member kept its username and email for good: `members add` was refused, and an invitation was mailed that failed on accept.
- **How:** when the name or email is given out again, the old account is renamed to `NAME (removed ID)`, loses its email and gets a locked password. The person gets a new account, so no session, token, role or stored work comes back. `member.added` and `member.joined` record `replaces_user_id`.
- **Removal:** also deletes the member's unused invitations and activation tokens.
- **Limit:** an invited person may take a removed member's username only with that account's email; otherwise an owner adds them with `members add`. Open signup still refuses a removed name.
- **Docs:** user commands, which also said wrongly that a removed member can still sign in.
- **Checks:** new contract test (failed first) on SQLite and PostgreSQL (`make test-postgres`); race tests of store, service, transport and CLI.

## 2026-12-23 — `machinarchy password` changes your password (128.10)

- **Command:** `machinarchy password [--revoke-tokens] [--password-stdin]`. Passwords are typed without echo or read from stdin, never a flag. It uses the saved login session; an API token is refused before anything is asked.
- **After it:** the ended session is removed from this computer, and the device token too when the server ended the tokens. The output says how to sign in again and how many API tokens ended and still work.
- **Older server:** one that counts no tokens gets a warning that they may all still work.
- **Docs:** CLI spec 02 and 04, user commands and overview.
- **Not done:** the web page (104).

## 2026-12-23 — A password change can end the API tokens too (128.9)

- **Field:** `POST /api/v1/me/password` takes `revokeTokens`, off by default. With it, the user's live API tokens end in the same transaction as the password and the sessions.
- **Answer:** now says `revokedTokens` and `liveTokens`; `message` names the tokens that still work.
- **Audit:** `user.password_changed` carries `tokens_revoked` and `tokens_live`; each ended token is also an `api_token.revoked` event with reason `password_changed`.
- **Limit:** a token being made at the same instant as the change can outlive it; look at `GET /api/v1/tokens` afterwards. No CLI or web page sent the field at this step (128.10).

## 2026-12-23 — Design: the host page and the catalog of ready commands

- **Design export:** `docs/design/` is version `1798038828-c2e7`, 139 screens (was 131). Only the changed screens were written.
- **Host page (112):** `HostDetail` and `HostProblem` answer "is it OK, what happened, what can I do" without tabs; new are `PhoneHost` and `PhoneHostProblem`. The list on a phone (`PhoneHosts`) opens them.
- **Catalog (116):** six new screens: built-in, mine, nothing yet, copy and edit, and two for a phone. All 20 commands of the plan are drawn; 116.3 still builds 5.
- **Planned, not implemented:** no code changed. That a built-in command can be run without a copy is a proposal for the ADR of 116.1.
- **Checks:** every screen in `canvas.json` has a source, a picture and a row in the README, and the links of the README open. The docs tests (`go test ./docs/...`) were not run.

## 2026-12-23 — Guesses sent at once are counted before the password is checked (128.8)

- **Fault (F2 of the sign-in read):** the throttle was read before the password check and counted after it, so guesses sent at the same moment all passed: 30 of 30 reached bcrypt with 5 free failures.
- **Fix:** an attempt is admitted and counted in one database transaction before the check, and released after it. At once, only as many are checked as could all fail within a limit (network on account, account over all networks, network); past that, one at a time. Sign-in and the current password of a password change. No migration: the attempts in progress are rows of `login_failures` with a `pending:` subject; one that is never released stops counting a minute after the last admitted one.
- **Also:** a client that hangs up during the check is still counted.
- **Change in behaviour:** many right sign-ins at the same moment on one account (more than 5 from one network with the defaults) get 429 for some and must retry. One after another, the limits are as before. `docs/operator/settings.md` says both.
- **Checks:** `go test -race` of `internal/store`, `service`, `domain`, `transport/http/...`, `bootstrap`, the sign-in store tests 15 times with race, `make lint` and `make test-postgres` passed. Security review: by the author, of the diff. `make test-ha`, e2e and security scanners not run.

## 2026-12-23 — The demo and the screenshots show the new menu

- **README:** `demo-dark.gif`, `demo-light.gif` and the four screenshots of Hosts and Approvals in `docs/brand/screenshots/` were taken again: they still had the tabs that 126 removed. The story is the same: olena asks, maria approves, three hosts report Done.
- **How:** the web UI and the server of `d2b85fb4`, with one line of CSS more (the "Template" and "Program" buttons of the Run window, broken since 126.3; see its own entry), against practice SSH servers on one machine. `systemctl` there is a stand-in, so no nginx was restarted.
- **Again when** the new Run window (125) is in the app.

## 2026-12-23 — A stranger's wrong passwords no longer delay the owner (128.7)

- **Sign-in:** the delay after 5 wrong passwords now applies to the client network that sent them, on that account. Before, it applied to the account, so anyone who knew a username could keep its owner from signing in and from changing the password.
- **Backstop:** one account takes at most 100 wrong passwords per 15 minutes over all networks, then waits until the window ends. New setting `MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES` (flag `--login-account-max-failures`). A successful login no longer clears this count.
- **Audit:** `auth.login_throttled` has a new detail `limit` (`network` or `account`). It is written once per window for each network that enters backoff, not once per account.
- **Database:** no migration; the new counts are rows of scope `account` with their own subject.
- **Fix:** a delay for a name longer than the stored key is now found again.
- **Known limits:** with 5 or more networks a stranger can still reach the account limit and keep the owner waiting. Guesses sent at the same moment can pass the limits (128.8).
- **Checks:** the new end-to-end test failed before the change. `go test ./...`, the race detector on the domain, service, store, boot configuration and bootstrap packages, `make test-postgres`, `make lint` and `make fmt-check` pass. Not run: the web tests (no web change), e2e. Security review by the author only.

## 2026-12-23 — The advice to delete a stored key names configurations

- **Server:** the refusal of a taken secret name now offers `machinarchy secret delete` only "if no configuration or anything else uses it". Retiring a secret does not check configurations, and they are not searched here either.
- **Change log:** the 128.2 entry now says which checks ran.
- **Checks:** the new assertion failed before the fix. `make fmt`, the secrets, store, CLI, HTTP transport and docs tests, `make test-postgres` and `golangci-lint` on the secrets and store packages pass. Not run: the web tests (no web change), the race detector, e2e. Security review by the author only.

## 2026-12-23 — Sign-in code read for security (128.4)

- **Read:** sign-in, sessions, cookies, CSRF, API tokens, invitations, password change and login throttling. No way past authentication or to a higher role was found. The follow-ups are planned as their own steps.
- **Unchanged:** no code. PostgreSQL was not run, and nothing was tried in a browser.

## 2026-12-23 — Getting the CLI, drawn

- **Design:** `docs/design/` has 8 new screens (version `1798032754-3f0c`, 131 screens): a window that installs the CLI and signs in, for macOS (both themes), Linux and Windows, after copying, on a development server and on a phone. The account menu, the sign-in page and Schedules lead to it.
- **Why:** many pages say that something is done in the CLI, and none says how to get it.
- **A switch for macOS, Linux and Windows,** chosen already from the browser. The command finds the processor by itself, so nobody has to know which chip a Mac has. It takes the version of the server, not the latest one, because both are released together.
- **Windows** is drawn for the first release that has a Windows CLI (130.4). It installs for one person, without an administrator, and says that the file is not signed.
- **Checked:** each new screen was looked at, and the Copy buttons were clicked through. The install commands were not run as a whole, and the PowerShell one not at all: 130.2 and 130.4 have to run them on real computers. `GOWORK=off go test ./docs/...` passes. No code in `web/` or on the server changed.

## 2026-12-23 — A removed access entry's name can be used again (128.3)

- **Server:** adding a secret or an access entry under a taken name answered HTTP 500. It now answers 409 `already_exists`. A retired secret and a removed access entry give their names up: they are renamed to "name (retired ID)" or "name (removed ID)" when a new one takes the name, stay retired or removed, and are not used again.
- **A kept key:** `access remove` does not retire the stored key or password, so the same name is refused until it is retired. The message gives the `machinarchy secret delete` command only when no access entry or unfinished run uses that secret.
- **CLI:** its own "Why" and "Next" lines for a taken secret name.
- **Known limits:** secret names stay unique across the installation, not per workspace. An access entry that names a secret that does not exist still answers 500 (seen while testing, not changed).
- **Checks:** tests of the changed packages, `make lint`, `make test-postgres`; by hand with the CLI against a local server. Security review by the author only. Not run: the web UI, the race detector, e2e.

## 2026-12-23 — A refused address or port says why and what to change (128.2)

- **Server:** a refusal by the network rules names the rule and the one setting: `ssh.allowedPorts`, `ssh.allowPrivate`, `ssh.allowLoopback`, `ssh.allowedCIDRs` (link-local) or `ssh.deniedCIDRs`; what no setting allows says so. It tells who is not an owner to ask one, and shows no value of a setting and no address. Adding, importing and editing a Host and the Host condition use the same words (before: "check the address and port", or four environment variables that do nothing once the database exists).
- **Web UI:** a Host that the rules refuse shows the server's message.
- **Unchanged:** what is allowed. Port 22 is still not allowed by default (owner's decision, 128.6).
- **Docs:** settings, runbook and threat model. The ADR-099 row now says that egress can still be changed at runtime, which its Decision 2 excludes.
- **Checks:** this entry first named none. The plan records L2 and a security review by the author only; `go test ./...`, `make test-postgres`, the web tests and `golangci-lint` on `pkg` and `internal` passed in a review the same day. Nothing was tried in a browser.

## 2026-12-23 — The deadline test no longer depends on the machine's speed (128.1)

- **Tests:** `TestDeadlineAndPolicyStopDispatch` gave an Operation 150 ms before its deadline, so on a busy machine nothing was dispatched and the test panicked (it broke the first build of 0.50.0). The deadline is now an hour away, and the test moves the controller's clock past it after the dispatch (`export_test.go`). No product behaviour changed.
- **Checked:** 200 runs with the race detector, four processes at a time, pass; the `internal/controlmanager` tests with race and `golangci-lint` on that package pass. With a 1 ns deadline the old test panics as reported; without the clock move the new test fails. The full test suite was not run.

## 2026-12-23 — Editing a host, drawn

- **Design:** `docs/design/` has 9 new screens (version `1798031165-0acf`, 123 screens): one window for the address, the access entry, the environment and the tags of a host, on the page of a host and on a phone. It lists old → new before anything is saved, and each change can be undone.
- **From the server's rules:** the name never changes; only an owner changes the address or the access entry; a new address forgets the trusted key, so the window goes on to the check and to comparing the key; a protected environment asks for its name, but not for a change of tags; a host with an agent has no address to edit; a host changed by somebody else meanwhile is not overwritten.
- **Corrected:** `HostDetail` and `HostProblem` showed `environment=production` as a tag. `environment` is a reserved name, so the environment is a mark of its own there.
- **Checked:** each new screen was looked at; changing, undoing, a wrong address, a reserved tag, the typed name, saving and the newer version were clicked through with sample data. `GOWORK=off go test ./docs/...` passes. No code in `web/` or on the server changed.

## 2026-12-23 — On a phone the menu opens from a button (126.6)

- **Web UI:** the 56 px column of icons is gone and pages get the full width. A button opens the same menu as a dialog, with rows of 44 px, the running run, the account (theme, quiet mode, setup guide, sign out), the gear and the server line. The gear swaps the list for the pages of Settings without changing the page behind.
- **Also on a phone:** the top bar has no logo, gear or account; the environments are a panel as wide as the screen with the page dimmed; the search fills the screen and has **Close**.
- **Fixed:** a press beside any dialog closes it and the focus stays where closing puts it, not on the page.
- **Checked:** `npm --prefix web test` (259 pass) and `npm --prefix web run build` pass; `GOWORK=off go test ./docs/...` passes. Looked at in a browser with a mock API at 360×640 and 390×844, both themes, and 1280 px; no page scrolled sideways at 360 px. Not tried on a real phone or against a real server.

## 2026-12-23 — "Recently opened" is in the search window (126.5)

- **Web UI:** the sidebar no longer lists hosts. ⌘K, before anything is typed, lists the three hosts opened last with their state, then the pages; Enter goes back to the last host. The first letter typed brings the search as before. The list scrolls, and the arrows keep the marked row in view.
- **Fixed:** Enter in the search window could open the window again, when it was opened with the search button: the same key press reached the button.
- **Unchanged:** only host IDs are kept in the browser, a host the person can no longer see is not listed, and signing out forgets them.
- **Checked:** `npm --prefix web test` (255 pass) and `npm --prefix web run build` pass; `GOWORK=off go test ./docs/...` passes. Looked at in the browser with a mock API, 1280 and 390 px, both themes; not with a real server.

## 2026-12-23 — The Run window when something failed, and on a phone, drawn

- **Design:** `docs/design/` has 10 new screens (version `1798030564-d806`, 114 screens): one host failed (both themes), different problems at once, nothing started, the retry, and the Run window on a phone in five states.
- **When something failed:** hosts with a problem come first, each with its state, what happened in words, and its output; equal answers are one group; hosts where it worked are one line. A retry is the same window filled in with the failed hosts, not another dialog, so it says about approval what every run says.
- **An unknown result is not a failure:** the host is named apart, and Retry leaves it out, because the command may have run there. That is what the server and `run ID --retry-failed` do already.
- **On a phone** the window is the whole screen; the full message of an (i) opens under its line instead of beside it.
- **Checked:** each new screen was looked at; showing the hosts that are done, the retry, asking for approval and the (i) were clicked through with sample data; the 13 older screens of the Run window did not change. `GOWORK=off go test ./docs/...` passes. No code in `web/` or on the server changed.

## 2026-12-23 — The environment menu says what each one holds (126.4)

- **Web UI:** the environment button has a lock when the environment is protected, in place of the yellow dot. Its menu lists "All environments" and each one with its hosts and its state in words, a check mark at the chosen one, what "protected" means, and "Manage environments". Arrows, Enter and Esc work.
- **Requests:** the hosts of all environments are read when the menu opens, not for every page. Counts that did not load are left out, so nothing is called healthy.
- **Checked:** `npm --prefix web test` (253 tests) and `npm --prefix web run build` pass; `GOWORK=off go test ./docs/...` passes; looked at in a browser with a mock API and 500 hosts, both themes, 1280 and 390 px. Not run against a real server.

## 2026-12-23 — One menu and a one-row top bar (126.3)

- **Web UI:** the tabs and the sidebar per tab are one menu (ADR-113): Hosts, Runs, Approvals, then the groups Automation and Configuration, which open, close and are remembered. Settings is a gear in the top bar; on its pages the menu lists only them, with "Back to Hosts". Collapsed, a group's icon opens its first page and shows the others in a small menu. On a phone the icon column ends with the gear and has no gear in the top bar. No address changed.
- **Not built:** a number on a closed group, as no page inside a group has a count yet.
- **Docs:** web UI guide, design parity, design notes and the ADR-113 index row.
- **Checked:** `npm --prefix web test` (249 passed; one app test failed in one earlier run and passed in the seven runs after), `npm --prefix web run build`, `GOWORK=off go test ./docs/...`; browser with a mock API at 1280 px in both themes and 390 px light. Not checked against a real server.

## 2026-12-23 — ADR-113 accepted (126.2)

- **Docs:** the owner accepted ADR-113 as drafted: one menu on the left, a one-row top bar, a lock for a protected environment. The frame itself is not built yet.
- **Checked:** `GOWORK=off go test ./docs/...`. No code changed.

## 2026-12-23 — Draft ADR for one menu (126.1)

- **Docs:** ADR-113 (proposed, the owner has not accepted it) would amend ADR-103: one menu on the left with groups instead of tabs, a one-row top bar with a gear for Settings, a menu button on a phone, and a lock for a protected environment. ADR-103 and the ADR index point to it. Nothing is built.
- **Checked:** `GOWORK=off go test ./docs/...`. No code changed.

## 2026-12-23 — The menu on a phone, drawn

- **Design:** `docs/design/` has 7 new screens, and `PhoneApprove` has the new top bar (version `1798027676-f604`, 104 screens): a menu button opens the one menu from the left, with the account and the gear for Settings at the bottom; the environments and the search have their own form on a phone.
- **Why a menu button and not a bar at the bottom:** a bar would be a second menu to keep in step, and it would lie on the buttons that belong at the bottom of a phone, such as "Approve run". The page gets back the 56 px that the column of icons takes today. What waits is still seen without the menu: the bell has the number.
- **Checked:** each new screen was looked at, the menu in both themes; the menu, Settings and the way back, the environments and the search were clicked through with sample data. `GOWORK=off go test ./docs/...` passes. No code in `web/` or on the server changed.

## 2026-12-23 — One menu and a one-row top bar in the design, and screens for environments

- **Decision:** the owner chose, from three drawn ideas, one row at the top and one menu on the left instead of tabs with a sidebar for each (2026-12-23). Workspaces and new sections then have a place, and every page gains 48 px. Settings is a gear next to the bell, and "Recently opened" moved from the menu to the search window: the owner found the menu too full. Rundeck and Vercel moved from tabs to a menu on the left as well. ADR-103 §1 still says tabs: 126.1 drafts the ADR that amends it, before anything is built.
- **Design:** `docs/design/` is exported again (version `1798025207-8dce`), 97 screens. All of them with a frame have the new one. New are the environment menu in the top bar, the Environments page and its window: add, edit, turn protection off, delete, and what a reader sees.
- **Protected** is shown by a lock. The yellow dot means "needs you" everywhere else.
- **From the server's rules:** an environment with hosts cannot be deleted, `default` keeps its name, only an owner turns protection off.
- **Checked:** each screen was looked at, the environment menu in both themes; adding, a name that is taken, deleting and switching were clicked through with sample data. `GOWORK=off go test ./docs/...` passes. No code in `web/` or on the server changed.

## 2026-12-23 — The sidebar shows what runs now and the hosts opened last (124.3)

- **Web UI:** above the foot, "Running now" (the newest running run, its time, one bar piece per host or one shared bar over 10, "and N more"; small when collapsed), "Recently opened" (the last three hosts, in Operate) and, when the host and approval lists loaded, nothing needs you and nothing runs, a resting Rivet with "Nothing needs you." In a low window they give way to the menu; a phone shows none.
- **Storage:** host IDs only, under `machinarchy.recent`, cleared by Sign out.
- **API use:** no new route. Every page now also reads `GET /managed/operations?state=Running`: every 15 s, every 3 s while something runs.
- **Limits:** the run shows its kind, not its program. A run being cancelled is no longer "running" here.
- **Checked:** `npm --prefix web test` (244 tests) and `npm --prefix web run build` pass; `GOWORK=off go test ./docs/...` run for this commit. On a heavily loaded machine some older tests time out; they passed when run again. The build now warns that the script is over 500 kB (505 kB). Browser with a mock API, not with real hosts.

## 2026-12-23 — A softer sidebar (124.2)

- **Web UI:** the current row has a soft purple highlight that slides to the next one, with no box or bar. Rows are grouped ("Automation"; "Changes", "Rules"). Under Hosts only the states that are not 0 show, in words. The foot is one line: the server's state and release (opens Server) and the collapse button. 248 px wide, 64 px collapsed, where names stay as tooltips and for screen readers. On a phone the collapse button, which did nothing there, is hidden.
- **Code:** the three sidebars in `Frame.tsx` are one component, `Sidebar.tsx`.
- **Not built:** a number on Assignments (no list the UI reads gives it); "Running now", "Recently opened" and Rivet (124.3).
- **Checked:** `npm --prefix web test` (227 tests, new ones written with the change), `npm --prefix web run build` and `GOWORK=off go test ./docs/...` pass. Looked at in a browser with a mock API: 1280 px in both themes, open and collapsed, the focus ring and the slide; 390 px in dark. A screen reader was not tried.

## 2026-12-23 — Every page has its own icon (124.1)

- **Web UI:** every tab and sidebar item has the design's own icon (`IconSet`); Settings is a gear, not a sun. Before, seven items shared four icons. Small controls are unchanged. The look of the sidebar is 124.2; the icons of Home and Agents come with their pages.
- **Docs:** the brand's "Iconography" says which icons are its own and which stay Tabler; design parity and the design notes say what is built.
- **Checked:** the new test failed before the change; `npm --prefix web test` (223 tests), `npm --prefix web run build` and `GOWORK=off go test ./docs/...` pass. Looked at in a browser with a mock API at 1280 px: the tabs and all three sidebars, both themes between them; the collapsed sidebar and ⌘K were not looked at.

## 2026-12-23 — The design file is tidied and exported again

- **Design:** `docs/design/` is exported as a whole (version `1798022083-04a9`). It now has 85 screens instead of 100, in nine pages that follow the app: Start, Hosts, Run window, Runs and approvals, Automation, Configuration, Settings and account, Home, Shared parts.
- **One look:** every screen has the new sidebar and top bar (124). About 60 screens still had the old ones.
- **Removed:** 15 screens that were replaced or shown twice: the old sidebar and the pages drawn to compare it, the old Run window, four near-copies in the new one, `ConfigsRO` and `Schedules`. The owner agreed (2026-12-23). Git history and the design file's versions keep them.
- **Corrected in the screens:** an approval waits 1 hour, not 24; a new server shows no warnings to count; labels and tables that were cut off on Templates, one assignment, Members and SSH access.
- **Design parity:** the rows for the sidebar, the top bar and the Run drawer now say `differs`, because the design is ahead of the app until 124 and 125.
- **Checked:** each of the 85 screens was looked at. `GOWORK=off go test ./docs/...` passes. No code in `web/` or on the server changed.

## 2026-12-23 — Selected hosts keep the table's order (123.1b)

- **Web UI:** the bar "N selected", the chips, "Will run on" and the "Add a host" list of the Run window follow the order of the Hosts table (needs you first, then by name). Before, they followed the API or the order of picking. A run started in the window now sends its hosts in that order.
- **Unchanged:** the run page shows the order the run was submitted with, so runs from the CLI, the API or a schedule keep the caller's order, and an old run does not reorder when a host's state changes. The Approvals page lists no host names.
- **Checked:** the new test failed before the fix; `npm --prefix web test` and `npm --prefix web run build` pass. Not looked at in a browser.

## 2026-12-23 — The new Run window in the design

- **Design:** `docs/design/` gets 17 screens (version `1798020321-a8db`): the Run window as what, where and how; choosing hosts; waiting, running and done in the same window; and every form of the approval box.
- **Decision:** the owner asked for one button that follows what a person may do: Run for who may run, with asking for approval as a choice, and Ask for approval for who may only look. The second part changes what a reader may do, so it waits for an ADR (2026-12-23).
- **Checked:** each screen was looked at, the Hosts page in both themes; the form was used by mouse and keyboard with sample data. No code in `web/` or on the server changed.

## 2026-12-23 — An icon on a phone's home screen (123.1)

- **Web UI:** `web/public/` gets four PNG icons and `manifest.json`, and `index.html` names them. A phone that adds the UI to its home screen shows the M in its ring; before, the page named only an SVG tab icon. `display` is `browser`, so the address stays in sight and sign-in is unchanged.
- **Security:** the UI's content security policy gets one directive, `manifest-src 'self'`; `default-src 'none'` blocked the manifest. ADR-105 §2 and the web UI guide say so; the drawings are in `docs/brand/assets/source/`.
- **Checks:** `make fmt`, `GOWORK=off go test ./internal/transport/http/... ./docs/...`, `go vet` of the HTTP package, `npm --prefix web run build` and `npm --prefix web test` (221) pass; the new test failed before the change. In a browser on a local development server, the sign-in page and Hosts showed no policy error and no 404 (only the expected 401 before sign-in), and the manifest and four icons loaded. Security review of the policy by the author only: one directive, this origin only, and the new files are public static pictures. Not run: a phone (123.2), a separate security review.

## 2026-12-23 — Slow servers get the time set; a dead IPv6 address costs 300 ms (111.7)

- **Before:** the SSH key exchange and login were limited to a fixed 10 s, and a name's addresses were dialed one after another, each for the whole connect timeout.
- **Now:** the login limit follows `ssh.connectTimeoutSeconds`, in checks, runs and host-key scans (a setting below 10 also shortens it). The other address family starts 300 ms after the first, or at once when it failed; the first connection wins and the other is closed. When none connects, IPv4's error is reported. Every address is still checked by the policy before dialing.
- **Docs:** `docs/operator/settings.md`, `docs/operator/execution.md`.
- **Security review:** `Resolve` still checks every address and returns them before anything is dialed; only the order and overlap of the dials changed.
- **Checks:** `go build ./...`, `make lint`, tests with the race detector of `pkg`, `internal/hostaccess`, `internal` and `docs`, and 30 s of each `pkg/netpolicy` fuzz target pass. `make test-ssh-reliability`: 98.9, 99.2, 99.1 and 99.3 % of 1,000 connections worked, on a loaded machine. Not run: a try against a dual-stack name or a server with a slow login, e2e.

## 2026-12-23 — Waiting for an SSH slot is not running (111.6)

- **Before:** with all SSH slots busy, a waiting run used up its time limit in line and could be `timed out` without having started; its signed request (5 minutes of life) could expire there.
- **Now:** attached, detached, privileged and facts targets take a slot before anything with a time limit starts and keep it for that attempt; the request is signed when the slot is held. The Operation's deadline (`operation_deadline_exceeded`) and a cancel end the wait with nothing started. When the worker stops, an attached target in line is interrupted as before; a detached launch gets one launch call's time to reach its slot.
- **Limit:** a target in line still shows `running`.
- **Checks:** `go build ./...`, `make lint`, and tests with the race detector of `internal/dispatch`, `internal/dispatch/ssh`, `internal/hostaccess`, `internal` and `docs` pass. Not run: PostgreSQL tests, `make test-ha`, e2e.

## 2026-12-23 — Password login works with keyboard-interactive only servers (111.4)

- **Before:** a password profile used only the SSH `password` method, so a server with `PasswordAuthentication no` refused it.
- **Now:** a single hidden question is answered with the password. The password is sent once, also when the server offers both methods. A visible question, several at once or a second one (such as a one-time code) is not answered; the Host's condition says why, without the server's own text.
- **Docs:** `docs/operator/execution.md`.
- **Checks:** `go build ./...`, `make lint`, tests with the race detector of `pkg/sshclient` and `internal/hostaccess`, and tests of `internal` and `docs` pass, negative cases included. Not run: a try against a real OpenSSH with `PasswordAuthentication no` (the test server stands in), e2e.

## 2026-12-23 — The CLI trusts only the host keys that were checked (111.3b)

- **Before:** `hosts trust` (also `--fingerprint` and `--replace`) and `hosts add` checked one key and then trusted every key the server had seen, so someone on the network could slip in a key.
- **Now:** `--fingerprint` and `--trust-fingerprint` trust exactly the keys given. On a terminal every key is asked about on its own (`yes`, Enter to leave it out, `no` to trust nothing); in a replacement each new key is typed by its start, and already trusted keys that the host still shows stay. The web UI already asked about each key.
- **Scripts:** a script that relied on one `--fingerprint` to trust all keys now trusts one; that is enough to connect (111.3).
- **Docs:** `docs/user/` (README, commands, install and full guide), `docs/reference/cli-spec/04-security.md` (T4).
- **Security review:** what is sent is a subset of what the server saw and holds only given or confirmed keys, plus, in a typed replacement, keys that were trusted before; `--yes` still answers nothing; end of input trusts nothing.
- **Checks:** `make lint` and tests of `internal/cli`, `internal` and `docs` pass, negative cases included. Not run: a try against a real server, e2e.

## 2026-12-23 — One trusted host key of a server is enough (111.3)

- **Before:** a server has several host keys and the client asked for ECDSA before Ed25519. A Host with only its Ed25519 fingerprint trusted (the `pinned` policy, or a fingerprint set through the API) got the ECDSA key and became `HostKeyChanged`.
- **Now:** the types of the trusted keys are asked for first. When they are unknown and the server shows a key that is not trusted, its other types are asked for before the Host is `HostKeyChanged`; these connections end before the login. A trusted type that shows another key is still a change, also when a second trusted key would match, and stays reported until the trust is replaced. The `ca` policy does not search.
- **Docs:** `docs/operator/execution.md`, including the `pinned` row and the safety rules.
- **Security review:** what is accepted did not change (only a trusted fingerprint or a certificate from a trusted CA). The scan results only change the order and what is reported. The offered algorithms are those the SSH library offers by default.
- **Checks:** `go build ./...`, `make lint`, and race tests for `pkg`, `internal/hostaccess`, `internal/dispatch`, `internal/service`, `internal` and `docs` pass. `internal/controlmanager` passes without race; with race on a loaded machine `TestDeadlineAndPolicyStopDispatch` fails (the timing flake fixed by 128.1, not yet on `main`) and passes alone. Not run: the SSH reliability measure, e2e.

## 2026-12-23 — A dropped SSH connection is tried again (111.2)

- **Before:** one dropped connection failed the target. A busy OpenSSH server drops new connections on purpose (`MaxStartups`).
- **Now:** a connection that the server closes or resets before its host key was accepted is tried up to three more times, after about 0.5, 1 and 2 s with random spread; a TCP connection that is never answered once more. After the host key was accepted nothing is repeated, because a password or a command may have been sent. Tries end at the caller's deadline or cancel, and the log names their number. Host checks use the same connection and gain it too; host-key scans keep their single retry.
- **Result:** `make test-ssh-reliability` against OpenSSH 10.0, with its source penalties on: 99.3 %, 99.3 % and 99.2 % (before: 64–66 %).
- **Cost:** a server that does not answer now holds its connection slot for up to about 21 s, not 10 s.
- **Checks:** with the race detector the tests of `pkg/sshclient` (eight runs, four at a time), `internal/hostaccess` and `internal/dispatch` pass, among them that a wrong password is sent once and a lost session is not repeated; `make lint`, the docs and architecture tests pass. Not run: the full test suite, a real network.

## 2026-12-23 — Healthy hosts are checked every 10 minutes, SSH sessions are kept alive (111.10)

- **Defaults (ADR-114):** `reconciliation.sshHostCheckSeconds` is 600 (was one week) and `ssh.keepaliveSeconds` is 30 (was off). A dead server that nothing runs on leaves Healthy after about 11 minutes; a command on a cut network ends after three to four keepalives.
- **Existing servers:** at start, a stored week is replaced by one new audited revision, only if no revision ever held another interval. It happens once; a week published or restored later stays. If the history cannot be read, the interval stays and a warning is logged. A keepalive of 0 is now stored, so "off" is a choice; a missing value means the default.
- **Docs:** settings, deployment, observability, runbook and two upgrade notes. `deploy.md` said that detached launches and polls send no keepalive; they do.
- **Checks:** with the race detector the tests of `internal/platform`, `internal/store`, `internal/controlmanager`, `internal/dispatch`, `internal/hostaccess`, `internal/bootstrap`, `internal/transport/http` and `pkg/sshclient` pass; on PostgreSQL the settings tests of `internal/store`, among them eight processes that start together; `make lint`, the docs and architecture tests pass. Not run: the full test suite, a real server that dies, an upgrade of a real installation.

## 2026-12-23 — New SSH defaults, accepted (111.9)

- **Decision:** the owner accepted ADR-114 with a check of healthy SSH Hosts every 10 minutes and an SSH keepalive every 30 s.
- **Unchanged:** no product code; the defaults change with 111.10.
- **Checks:** the docs tests pass. Not run: any other test.

## 2026-12-23 — New SSH defaults, proposed (111.8)

- **Decision drafted:** ADR-114 proposes an SSH keepalive every 30 s (off today) and a check of healthy SSH Hosts every 10 minutes (every week today). It waits for the owner, who also picks the interval; nothing changes until then.
- **Load, measured and calculated:** a check takes 0.1 s nearby and 0.9 s at 100 ms distance. 500 Hosts every 10 minutes keep about one of the 16 probe slots busy. The price is about 137 logins per server and day.
- **Existing servers:** their stored settings hold the old week. The draft replaces it once, with a new audited revision, only if no revision ever held another value.
- **Unchanged:** no product code.
- **Checks:** the docs tests pass. The measurements ran against one OpenSSH container on a Mac, the network delay added in the client; the test for them is not in the repository. Not run: any other test.

## 2026-12-23 — A run that cannot connect has the Host checked at once (111.5)

- **Before:** only a rejected host key asked for a check. A dead server kept showing Healthy until its next scheduled check, up to a week later.
- **Now:** a run that meets a refused, timed-out or failed connection, an unknown name or a rejected login asks too, at most once a minute for each Host in each server process. This covers runs, detached runs and their polls, fact collection and privileged tasks. Our own limits, a cancel and a refused target ask for nothing.
- **Limit:** a Host is checked only when something runs on it; an idle dead server still waits for the schedule (111.8).
- **Checks:** the two new run tests failed before the change. With the race detector the tests of `internal/dispatch`, `internal/controlmanager`, `internal/store/resources`, `internal` (architecture) and `docs` pass; `make lint` and `go build ./...` pass. Not run: the full test suite, PostgreSQL, a run against a real dead server.

## 2026-12-23 — The list of complicated functions can only shrink (111.1b)

- **Tests:** `internal/architecture_test.go` lists the 72 functions that are excused from the `gocognit` lint limit. It fails on a new one, on a listed one that no longer needs the excuse, and on a `//nolint` covering `gocognit` that is not on a function, such as one for a whole file. Test files are not read, as the lint does not hold them to the limit.
- **Limit:** the test does not stop someone from adding a line to the list, or an exclusion to `.golangci.yml`; a review has to.
- **Unchanged:** no product code and no function.
- **Checks:** the tests of `internal` and `docs`, and `go vet` and `golangci-lint` on `internal`'s own package, pass; a temporary new exception made the test fail. Not run: the full test suite, the race detector.

## 2026-12-23 — How often an SSH connection works, measured before any fix (111.1)

- **Tests:** `make test-ssh-reliability` makes 1,000 connections, 32 at once, with the application's own client to a stock OpenSSH server in a container (`test/sshreliability`), and prints the share that worked and why the others failed. The share does not fail it yet (111.11), and CI does not run it.
- **Result before any fix:** 64.1 %, 63.9 % and 65.9 % in three runs against OpenSSH 10.0 with the default `MaxStartups` (10:30:100). Every failure was the server closing the connection before the login; the client reports only `handshake failed: EOF`. With `MaxStartups` raised to 200 and nothing else changed, 1,000 of 1,000 worked.
- **Limits:** one server on the same computer (Docker on a Mac) and one short command per connection; no real network. All connections go to one server, which is the worst case: a run on 32 different servers does not meet this limit.
- **Unchanged:** no product code.
- **Checks:** the measurement itself, `make lint`, `go build ./...` and the tests of `test/sshreliability`, `pkg/sshclient`, `internal` (architecture) and `docs` pass. Not run: the full test suite, the race detector, PostgreSQL.

## 2026-12-23 — The new sidebar and its icons in the design

- **Design:** `docs/design/` gets nine screens (version `1798015441-47e2`): the sidebar for Operate, Configuration and Settings, collapsed and on a good day, three full Hosts pages, and a set of 17 page icons. The settings icon in the shared bars is a gear.
- **Decision:** the owner chose, from three drawn ideas, a softer sidebar that also shows what runs now and the hosts opened last; and own icons for the pages, standard ones for small controls (2026-12-23).
- **Checked:** each screen was looked at, the Hosts page in both themes. No code in `web/` changed.

## 2026-12-23 — An earlier run can no longer tag an untested release (118.1 review)

- **Release:** if a release pull request was merged after a run's `prepare` job had looked for it, that run's Release Please step tagged the new commit before its checks ran, and published a release without binaries. The step now creates a tag and release only when `prepare` found the release on its own commit (`skip-github-release`).
- **Checks:** actionlint v1.7.12 and `GOWORK=off go test ./docs/...` pass. The input exists in the pinned action. Not run: `zizmor` (not installed) and the workflow on GitHub.

## 2026-12-23 — The root-executor test is faster (118.2c)

- **Measured first:** nearly all the time was spent waiting on the server's timers, in three flows that ran one after another: the configuration path over SSH (about 5 minutes), agent-local convergence (about 5 minutes) and the configuration path over agents (about 4–5 minutes). Image builds, host start and the other checks took about 80 s.
- **Changed:** the three flows now run side by side, each on its own Hosts, after the socket-count checks. This needs one more systemd container; local convergence finds its agent by name. No assertion was removed, and no production limit or server setting changed.
- **Time, same machine:** SQLite 1036 s before, 323 s after; PostgreSQL 868 s before, 250 s after (the two databases ran side by side both times). Three more runs on each passed: SQLite 419, 464, 275 s; PostgreSQL 278, 402, 472 s (also side by side; the spread depends mostly on when the server's timers fire).
- **What remains:** the waits follow the 1-minute minimum drift check interval and the 5-minute minimum local convergence interval, which are production limits. The CI time is not measured yet, so whether the `real-hosts` job is under 8 minutes is open; 118.2b's pull requests will show it.

## 2026-12-23 — A pull request gets its answer sooner (118.2b)

- **Before:** three recent pull request runs with code changes took 913, 1058 and 1210 s. The slowest job was `real-hosts` (834–1168 s), of which the root-executor test is 715–1041 s; then `test (service)` 215–391 s and `security` 269–282 s.
- **`real-hosts`:** a pull request that changes only `web/`, `internal/cli/`, `cmd/machinarchy/`, Markdown or other files that cannot matter to a Host skips it; pushes always run it. A test fails if anything else starts to import the CLI.
- **`real-hosts` build:** it restores `test`'s Go caches as `ha` does, and `test/systemd/run.sh` builds only the Dockerfile's `executors` stage, not the whole server image.
- **Service tests:** all 239 tests of `internal/service` run in parallel; each already had its own database. Three race runs took 443 s before and 177 s after on the owner's machine (SQLite), and passed on PostgreSQL 16. `internal/store` and `internal/bootstrap` are unchanged: their jobs were not the slowest.
- **Fuzz and coverage:** a pull request fuzzes each target for 5 s instead of 15 s; `weekly.yml` now fuzzes each for 60 s. The coverage report runs on pushes only; it gates nothing and ran after the slowest test shard.
- **Fuzz targets:** `FuzzArgumentTemplates`, `FuzzEmbeddedIPv4` and `FuzzParseHostImport` existed but were not in `FUZZ_TARGETS`, so they were never fuzzed; a test now compares the list with the code.
- **Not done:** image builds and the `checks` steps were left as they are: those jobs took 100–167 s and are not what a pull request waits for. A pull request that does run `real-hosts` still takes about as long as before, because the root-executor test is unchanged.
- **Checks:** `make fuzz FUZZTIME=5s`, actionlint v1.7.12 and `sh test/systemd/run.sh` pass. Not run: `zizmor` (not installed) and the two pull requests on GitHub, so the time after the change is not measured in CI.

## 2026-12-23 — CI finds problems before a release does (118.2)

- **CLI:** every pull request builds it for Linux and macOS, amd64 and arm64 (`make build-cli-cross`); before, the macOS and ARM builds ran first after the release existed.
- **Time limits:** every job has `timeout-minutes`; a stuck job could run for 6 hours.
- **Weekly:** `weekly.yml` runs `make vuln` and Trivy on the published `latest` images; a failure opens an issue. Schedules run only from `main`, so it starts after the merge.
- **Agent:** CI builds the agent from the pinned commit of v0.13.4, not from its `main`; the variable `MACHINARCHY_AGENT_REF` is no longer read.
- **Workflow check:** `make lint-workflows` (actionlint v1.7.12, zizmor 1.33.1) runs in `checks`; `.github/zizmor.yml` keeps GitHub's 3-day Dependabot wait. A change to the release workflows now runs every check, so that it is linted.
- **Channels:** the alpha and beta release channels are gone; only `main` releases. The remote `beta` branches were not touched.
- **Docs:** `WORKFLOWS.md` no longer says the workflows never ran or that the manifests start empty, and lists `real-hosts` under `ci-gate`; the bug report asks whether the host uses SSH or the agent.
- **Checks:** `make build-cli-cross` and `make lint-workflows` pass, `GOWORK=off go test ./docs/...` passes. Not run: the workflows on GitHub (the accept points need one pull request).

## 2026-12-23 — The README opens with a demo

- **README:** a 24-second recording of the web UI replaces the Hosts screenshot at the top: pick three hosts, see the exact command, a second person approves, the result of each host. Someone who asked their system for less motion still gets the screenshot.
- **Brand:** `demo-dark.gif` and `demo-light.gif` in `docs/brand/screenshots/`; `release-picture.html` in `docs/brand/assets/source/`, a template for the picture of a bigger release, with a note on how to use it.
- **Checked:** recorded from a real server built from 30c4dca0, with practice hosts over SSH and a stand-in for `systemctl`; the pointer and the caption strip are added, and the wait while it runs is shortened. Frames looked at in both themes. `GOWORK=off go test ./docs/...` passed on a copy. How GitHub shows it is not checked. No code changed.

## 2026-12-23 — Only a tested commit is released (118.1)

- **CI:** the release commit now runs every check, `ha` included; before, neither the release pull request nor its merge tested it (about 25 minutes more per release).
- **Release:** a new `prepare` job stops the run when the merged release pull request is not the commit the run tested, and builds, checksums and attests the CLI binaries before the tag and release exist.
- **Images:** pushed by digest, scanned and signed, then tagged; one failing image no longer cancels the other two.
- **Notes:** the copied `gh attestation verify` command now names the repository. `.github/WORKFLOWS.md` says what happens, and what to do when a release fails.
- **Checks:** actionlint passes; zizmor (offline) reports only two low `self-repository` findings that were there before; guard script tried with a fake `gh`; `go test ./docs/...`. Not run: the workflows on GitHub (the owner watches the first release, 118.3), the failed-release recovery, image tagging against a registry.

## 2026-12-22 — The bell has words for every reason (122.2 review)

- **Web:** seven host reasons had no short text, so a bell row said only "Needs attention" (for example a missing access profile). `status.ts` now has one for each.
- **Tests:** the bell's rollout, workflow and enforcement rows, the "Not everything was checked" note, a failed host list with Retry, and a text for each reason.
- **Checked:** `vitest run` (221 tests) and `tsc --noEmit` in `web/`. Not looked at in a browser again.

## 2026-12-22 — A picture of how a run works, for the README

- **Picture:** the four steps of a run (you ask, you see it first, someone says yes, it runs; every action is written down), at the top of "How it works" in `README.md`. The diagram of the parts stays below it.
- **Brand:** `how-it-works-dark.png` and `how-it-works-light.png` in `docs/brand/assets/`, with their source in `source/how-it-works.html`.
- **Checked:** the wording against the code: the audit trail records who asked, who approved and that the run ended, not a count of hosts, so the picture says only that. Looked at in both themes at README width and at phone width, where the small text is hard to read. Docs tests not run. No code changed.

## 2026-12-22 — Pictures for GitHub, and the avatar is the logo

- **Brand:** three ready-made pictures in `docs/brand/assets/`: `github-avatar.png`, `github-social-preview.png` and `poster.png`. The GitHub avatar is now the small mark instead of Rivet, because it stays readable at 20 px and matches the favicon. The brand book and the assets README say so.
- **Sources:** `docs/brand/assets/source/` holds an SVG for each of them, and for the banner and icons of the organization page, with the fonts inside and a note on how to make the PNG again.
- **Checked:** the pictures were looked at, the avatar also at small sizes; each SVG was rendered and compared with its picture (two icons differ only in how round the corners are). The Chrome command was not tried on a Mac. Docs tests not run. No code changed.

## 2026-12-22 — The bell says why and what to do (122.2)

- **Web:** the bell panel has two groups, Hosts and Approvals, each with "See all N" and at most five rows: a lamp, a title, a short reason (hosts) or when it was asked, and one button. An owner gets **Check the key**; others only open the host. A list that failed to load, or was not fully checked, is said in the panel and never shown as "Nothing is waiting for you". Esc gives the focus back to the bell. New `components/Bell.tsx`; `visible` moved to `web/src/visible.ts`.
- **Limits:** approval rows name the kind and number of hosts, not the command or person (waits for 119.1). The short reasons are in `status.ts` until the server sends them (107.3).
- **Docs:** `docs/user/web-ui.md` and the design-parity row.
- **Checked:** `npm test` (195 tests) and `npm run build` in `web/`, `GOWORK=off go test ./docs/...`; in a browser against a local server with a closed port, a bad DNS name, a first key and a waiting run: dark theme at desktop width, light theme at 375 px. A screen reader was not tried.

## 2026-12-22 — The account menu looks as designed (122.1)

- **Web:** the account menu shows the initial, name and role; the theme is three parts (System, Light, Dark) and Quiet mode a switch with its hint; Setup guide and Sign out are lines with icons. Esc gives the focus back to the round button. New `Segmented` and `Switch` components, ported from the design system. Stored theme and Quiet mode values are unchanged.
- **Docs:** `docs/user/web-ui.md` and a design-parity row.
- **Checked:** `npm test` (191 tests) and `npm run build` in `web/`, `GOWORK=off go test ./docs/...`; in a browser both themes at 1280 px and the light theme at 375 px. Keyboard order and arrow keys were checked by test, not by hand; reduced motion and a screen reader were not tried.

## 2026-12-22 — ADR-095, ADR-111 and ADR-112 marked implemented

- **Docs:** the three ADR index rows are now "Implemented" (roadmap 120.10), on the owner's word that the owner step is done. Claude did not run the staging-only account and token trial, and the security reviews of phase 120 are not recorded as run.
- **Checked:** `GOWORK=off go test` for `docs`, `internal/bootstrap`, `internal/service`, `internal/transport` and `internal/domain` passed, the environment role tests among them.

## 2026-12-22 — Everyday controls, a new account menu and bell, select all in the design

- **Design system:** thirteen controls added, with notes and a copy in `docs/brand/components/`: Checkbox, Switch, Field, Select, Segmented, Table, Chip, Tabs, Dialog, Drawer, Popover, Menu, Notice. The ten older ones did not change.
- **Design:** `docs/design/` is version `1797971750-05a4`, 74 screens. The account menu is drawn for the first time, and the bell again: hosts and approvals apart, each row with its reason and one button. "Mark all seen", "Earlier" and approving from the bell are gone, because the API has nothing for the first two and the exact command is not in sight for the third. The Hosts table has a select-all box in its head.
- **Checked:** the controls were looked at in both themes; the theme choice, Quiet mode and the select-all boxes were tried. No code in `web/` changed. Docs tests not run.

## 2026-12-22 — Six planned screens added to the design export

- **Design:** `docs/design/` is exported again (version `1797971131-004f`, 72 screens). New on the page "Next": a host that needs help (112.1, 107.3), picking hosts in the Run drawer (107.3c), Hosts with a select-all box, and drafts of Home and its sidebar (119.5). The other 66 screens did not change. Its README says which step builds which screen.
- **Decision:** Home is a page of its own, "Needs you" moves there from Hosts, and one quiet line names the drift (owner, 2026-12-22; `.plan/119.3.md`). The ADR is still to be written.
- **Checked:** each new screen was looked at, and the controls of the picker and the select-all box were tried. Docs tests not run.

## 2026-12-22 — Late acknowledgements, and a test that no longer depends on timing

- **Fixed:** a late agent acknowledgement can no longer settle the next command in the moment it is sent (`internal/transport/grpc`). No test: the window cannot be hit on purpose.
- **Tests:** the outbox clean-up test waits for the loop to start instead of sleeping 30 ms.
- **Checks:** as in the entry below.

## 2026-12-22 — Findings of the phase 120 review

- **Fixed:** a person can stop, change or delete work that their own API token started or saved, also where they hold no role any more (ADR-112 §2, §3); before, only the same token counted. A token limited to environments still stands only for itself. Affects cancelling runs, schedules and assignments (`internal/service`).
- **Fixed:** when the hosts of saved work cannot be read, the answer is that error, not "permission denied".
- **Checks:** `go test ./...`, `make test-race`, `make test-postgres`, `make lint`. Not run: `make test-ha`.

## 2026-12-22 — Stale interval help and ADR-036 note

- **Fixed:** `assignments create/update --help` gave the range of `--local-interval` as 5m to 24h; it is 5m to 2h. The ADR-036 index row no longer says that environment changes are not audited. Found by the review of phase 120.
- **Checks:** `go test ./internal/cli/... ./docs/... ./internal`, `make lint`.

## 2026-12-22 — An agent that enrols again is audited

- **Fixed:** a known agent key enrolling again replaced the stored host name, version, OS, architecture and capabilities with no audit event of its own. It now writes `agent.re_enrolled` in the same transaction (new and previous host name, version, enrolment used); a retried request writes none. Found by the security review of phase 120. Affects `internal/store/agents`, `internal/domain` and `docs/operator/agents.md`.

## 2026-12-22 — The package install cut affects only agents before 0.13.4

- **Changed:** `docs/operator/agents.md` and `runbook.md` limit the 5 min 15 s cut to agents older than 0.13.4, which gives a forwarded task the time it was signed for, and say to upgrade or raise the limit.
- **Checks:** none run (two sentences of operator docs).

## 2026-12-22 — Two misleading CLI messages

- **Fixed:** A 403 for a missing environment role, or for a token limited to environments, now says what to do about that instead of pointing to owner sessions for runtime settings. A run with hosts that have not finished is headlined `N of M hosts succeeded, N did not, N not finished`, not `FAILED`, and suggests no retry. `-o json` and exit codes are unchanged. Affects `internal/cli/api`, `internal/cli/group`, `internal/cli/msg` and the CLI brand spec. Checked: `make fmt`, `go test ./internal/cli/... ./docs/...`.

## 2026-12-22 — The interval of an old assignment is limited with its window (120.9b)

- **Fixed:** a catalog for an assignment saved before the 4 h ceiling lasted 4 h but kept an interval of up to 24 h, so an offline agent could let it expire before its next run. The signed interval (and so the run timeout) is now at most 2 h; the stored assignment is unchanged. `upgrade-notes.md` and ADR-095 §3 say so.
- **Checks:** the extended `TestCatalogOfAnAssignmentStoredAboveTheCeiling` failed without the change and passes with it; `GOWORK=off go test ./...`, `golangci-lint` on new code: pass. Not run: the separate security review, `make test-ha`.

## 2026-12-22 — Upgrade notes for the limited-token and saved-work rules (120)

- **Docs:** `upgrade-notes.md` says that a limited token's target rule now runs on its own environments instead of being refused (120.2), and that some members can no longer change saved work (120.3). The phase 120 rows name 0.49.1 as the last release.
- **Checked:** `GOWORK=off go test ./docs/...`.

## 2026-12-22 — Review blockers of phase 120 fixed

- **Fixed:** the gRPC stream ignored the agent's `discarded` acknowledgement (since 120.8), so a command the agent could not authenticate was sent again up to the send limit. It settles the command in flight again.
- **Restored:** four phase 105 commits that the squash merge of that phase left out (ADR-112 and the ADR index corrections, the 105.9 log level and wrap guard), cherry-picked onto this branch. The statements they made stale (ADR-112, the 4 h ceiling and the agent version "not implemented") now match the code.
- **Checked:** the new ack test failed before the fix; see the commit for the checks run.

## 2026-12-22 — Three files split to fit their size limits (120)

- **Changed:** no behaviour. Run reads moved from `managed_resources.go` to `operation_read.go`, the periodic rescan from `engine.go` to `resync.go`, and the drift, provenance and explain handlers from `configurations.go` to `config_explain.go`, which takes `configurations.go` off the oversized list. `TestNoFileExceedsSizeLimit` failed on this branch before.
- **Checked:** build, `go test` for `internal/...` and `docs/...`, race for the three packages, lint, `make api-docs` with no change.

## 2026-12-22 — A retry no longer reveals a hidden run (120.2)

- **Fixed:** `retryOf` naming a run that a limited token cannot see is answered like a run that does not exist. Before, the error text told whether it had finished and whether a guessed command matched it. Found by the security review of this branch.
- **Checked:** `GOWORK=off go test ./internal/service/...`; the new test fails without the check.

## 2026-12-22 — Agent package install limit documented (120.9c)

- **Docs:** `agents.md` and `runbook.md` say that an agent stops waiting for a package install after 5 min 15 s while the install goes on, and to set `MACHINARCHY_AGENT_OPERATION_TIMEOUT=1h` on such hosts. No behaviour change; the agent fix is not released.
- **Checked:** `GOWORK=off go test ./docs/...`.

## 2026-12-22 — Lint findings of this branch fixed (120)

- **Changed:** no behaviour. `Anchorer.pass` returns its error last; the environment matrix test names every switch case and leaves unused parameters unnamed. These findings came with 120.5 and 120.8f.
- **Checked:** `make lint`, `go test` for `internal/service` and `internal/jobs/auditanchor`.

## 2026-12-22 — The offline window is at most 4 h (120.9b)

- **Changed (breaking):** an assignment with `localConvergence` takes a window of at most 4 h and an interval of at most 2 h (before: 24 h each) (ADR-095 §3, vision D17 (b)). A stored assignment above it is still read, its next catalogs last at most 4 h, and any change to it is refused until both values fit. A catalog already on a Host keeps its expiry. The agent's own 24 h limit is unchanged.
- **Docs:** ADR-095 and its index row, `commands.md`, `observability.md`, upgrade note, CLI help, API description.
- **Checked:** focused Go tests for domain, service, transport, store and assignments packages; `make api-docs`, docs tests, `make test-postgres` and the catalog service tests on PostgreSQL. `make lint` fails on 12 older findings in `environment_roles_matrix_test.go` and `auditanchor/job.go`, none in files changed here.

## 2026-12-22 — ADR status lines match the index (120.9)

- **Fixed:** ADR-095 to 100 said "Proposed" in their own status line while the index lists them as Implemented or Partially implemented. 095–097 now say Accepted (owner, roadmap 120.1); 098–100 say Accepted (the owner confirmed D14–D16 in roadmap 87). Docs only.
- **Added:** `TestADRIndex` fails when an ADR's own status line says "Proposed" and the index says Implemented or Partially implemented; a draft listed as Deferred passes. Checked: `GOWORK=off go test ./docs/...`; no other checks run.

## 2026-12-22 — Small faults from the review (120.8)

One commit each; this entry grows with them.

- **Fixed:** the outbox clean-up first ran 24 h after a start, so never on a server restarted daily; it now runs one minute after the start, then daily (`dispatchLoop`). Test `TestDispatchLoopPrunesSoonAfterStart`.
- **Fixed:** `EnforceConfigCheck` went on to create the apply after another replica had handled the check (the last record was a conflict, its nil result was ignored); it now returns with nothing to do. Test `TestEnforceStopsWhenAnotherReplicaHandledTheCheck`.
- **Fixed:** sign-up and the bootstrap owner accepted a username with spaces or `@` (or over 64 characters); both now use `validUsername`. The bootstrap check runs only when an owner is about to be created, so an existing owner with an old name still starts the server. Existing accounts are untouched. Tests: sign-up and bootstrap cases, `TestBootstrapOwnerChecksUsernameOnlyWhenCreating`.
- **Fixed:** a damaged stored time in the secrets store (metadata, versions) and the runtime configuration store (revisions, process status) became year 1 without an error; both now read with `sqldialect.ParseTime` / `ParseNullTime` and return the error. Tests: `TestSecretWithDamagedStoredTimeIsAnError`, `TestDamagedStoredTimeIsAnError`.
- **Fixed:** `Claim` in the outbox store checked the event's schema version before reading the row (always 0), so a value over 65535 was cut to another version; it now checks after `Scan`. Test: store contract `outbox refuses an event with an out-of-range schema version`.
- **Fixed:** the audit anchor lag gauge stayed 0 when the sink never worked (no anchor to count from) and ignored failed reads and saves. `auditanchor.Head` gets `FirstEventAt` (oldest event of the workspace); with no anchor the lag counts from it, a failed save counts too, and a pass that fails (including an unreadable store) keeps the lag growing from the first failure until a clean pass. Tests: three in `internal/jobs/auditanchor`, the store contract for `FirstEventAt`.
- **Fixed:** an acknowledgement that came late counted for the next command on the gRPC stream (any non-empty message settled whatever was in flight). `agentgateway.Delivery` now carries `CommandID`, and the stream counts only an acknowledgement that names the command sent last (the agent already sends the ID). Test `TestAcknowledgementOfAnotherCommandDoesNotSettleTheOneSent`.
- **Fixed:** `Idempotency-Key` could not be sent from an allowed other origin (the CORS preflight did not list it); it is now in `AllowHeaders`. Test `TestCORSPreflightAllowsTheIdempotencyKeyHeader`.
- **Fixed:** an agent that connected while the NATS bus was starting raced with the connection (`EnsureAgent` read `b.js` while `Serve` set it) and could create a consumer before the stream existed; it now asks `Ready()` first, as `Next` and `Publish` do. Test `TestEnsureAgentDuringStartIsUnavailableNotARace` (a data race under `-race` without the fix).
- **Changed:** `HandleResult` read (and decrypted) its Operation up to twice per result (sanitize, facts or packages, root executor); `sanitizeResult` now returns the Operation and `resultFacts`, `resultPackages` and `recordResultRootExecutor` take it. Behaviour is the same: the stored task still decides. Test `TestResultReadsItsOperationOnce`.
- **Docs:** two API texts that were no longer true: the submit-operation text named `run` and `capability` (the body takes `task` or `template`), and the config policy text said plans do not evaluate policies (they do, ADR-089). `make api-docs` regenerated `docs/api/swagger.json` and `swagger.yaml`.
- **Checks (120.8 as a whole):** each fault has a test that failed first (the NATS one as a data race under `-race`); `go test -race` for `internal/controlmanager`, `internal/service` (touched tests), `internal/store/...`, `internal/transport/grpc`, `internal/broker/nats`, `internal/dispatch/...`, `internal/jobs/auditanchor`, `internal/agentgateway`; the store contract on SQLite. `make test-postgres`: every store package passes; the schema-version contract test is skipped on PostgreSQL (its column is SMALLINT, so a value over 65535 cannot be stored there). Not run: the full `internal/service` suite, security review.

## 2026-12-22 — Environments and access profiles leave a true audit trail (120.7)

- **Fixed:** `CreateEnvironment` and `DeleteEnvironment` now write `environment.created` / `environment.deleted` in the same transaction as the change; the delete names the environment and counts the member roles and token scopes that went with it (`ON DELETE CASCADE`). A failed audit write leaves everything as it was. A Host created between the count and the delete makes the delete answer `ErrEnvironmentInUse` (409), not 500 (`sqldialect.IsForeignKeyViolation`).
- **Changed:** deleting an Access Profile is `access_profile.deleted` (was `resource_host.updated`; old events keep that name); created and revised use constants. `UpdateAccessProfile` answers "not found" only for `sql.ErrNoRows`. Binding a Host to a profile (`CreateHost`, spec changes) takes the profile row `FOR SHARE` inside its transaction, and `DeleteAccessProfile` takes it `FOR UPDATE` before counting, so the two cannot interleave on PostgreSQL.
- **Moved:** the environment methods to `internal/store/accounts/environments.go` (file-size limit); no change in behaviour.
- **Docs:** `docs/operator/observability.md` (audit events), `docs/operator/upgrade-notes.md` (filters on `resource_host.updated`).
- **Tests:** store contract `environments leave an audit trail` (events, actor, counts, failed audit write, chain verifies), `Access Profile audit trail`, and two-transaction races for the Host/environment and Host/profile cases (PostgreSQL; skipped on SQLite, which has one writer). No test for the non-`ErrNoRows` error of `UpdateAccessProfile` (no way to force a database error there).
- **Checks:** `go test ./internal/...` and `go vet` (see the report for the one failure that was already there), `make test-postgres` store contract: pass. Not run: security review, full `make test-postgres`.

## 2026-12-22 — The server knows the version of an upgraded agent (120.6)

- **Fixed:** a lease renewal now stores the `agent_version` it carries (one statement with the lease; no version keeps the stored one), so upgrading an agent clears `agent_version_unsupported` without a new enrolment. A known key enrolling again now stores request ID, host name, version, OS, architecture and capabilities, so a re-enrolment whose answer was lost can be retried with the same token. `RenewAgentLeaseCommand` gets `AgentVersion`; `handleRenew` passes it. A used token still enrols nobody else and a revoked key is still refused. The agent keeps its key and only renews when upgraded (checked in `../machinarchy-agent`).
- **Tests:** store contract `agent upgrade` (version after renewal, kept for "", facts after re-enrolment, retried re-enrolment, no token refused, revoked refused) on SQLite and PostgreSQL; gateway test for the renewal path. The protocol already refuses an invalid or empty version.
- **Docs:** `docs/operator/agents.md` upgrade steps. The runbook had no re-enrolment workaround to remove.
- **Checks:** `go test -race` for `internal/agentgateway`, `internal/store/...`, `internal/dispatch/...`, `internal/domain/...`; `make test-postgres`: pass. Not run: security review.

## 2026-12-22 — A test that fails when a route forgets the environment check (120.5)

- **Added (tests only):** `internal/service/environment_roles_matrix_test.go` runs one table of 30 rows (hosts, runs, replays, saved schedules and assignments, workflow runs) with four callers (a reader who is operator in staging only, a token limited to staging, a workspace operator, an owner) on an object in staging, one in production and one in both; each row says allowed, refused naming `production`, permission denied, or not found, and for the token no answer or error may contain `production`, the production host's ID or its address. `internal/bootstrap/environment_matrix_test.go` gives every managed route rows or a written reason: a route without either fails, a route a limited token can reach needs rows, and a change that needs the workspace role must refuse the staging-only member with 403.
- **Checked by hand:** taking out the check of 120.2 (token rule visibility), 120.3 (`requireStoredWork`) or 120.4 (`requireStopWork`) each made the matrix fail; the changes were reverted.
- **Checks:** `go test ./internal/service/ ./internal/bootstrap/` (the matrix takes about 6 s on SQLite), race run, `go vet`: pass. Not run: `make test-postgres`.

## 2026-12-22 — Whoever started a run can stop it (120.4)

- **Fixed:** a member who is operator in staging only could start a run there but not cancel it, because `CancelOperation` asked the workspace role alone; pausing and aborting a workflow run had the same rule. Now cancel, pause and abort are allowed for whoever started the run while they hold `runs:execute` somewhere, or for a caller with it in the environment of every host the run has now (ADR-112 §3). Resume needs `runs:execute` in the environment of every host with steps or compensation left; having started the run is not enough. Deleted hosts are left out; with none left the starter and the workspace role decide. Approve, reject and rollouts are unchanged. Limited tokens keep the workspace-role check (their routes stay closed). The answer to `CancelOperation` hides arguments and output from a caller without the workspace right, as `GetOperation` does; cancelling twice or a finished run answers as before.
- **Changed (upgrade note):** members with environment roles can now stop what they started; members cannot stop or resume runs that reach environments where they lack the role. Files: `internal/service/environment_roles.go` (`requireStopWork`), `managed_resources.go`, `managed_workflow_runs.go`, `docs/user/commands.md`, tests in `environment_roles_stop_test.go`.
- **Checks:** `go test ./internal/service/... ./internal/transport/... ./internal/bootstrap/...`, `go vet ./internal/service/`: pass. Not run: the separate security review, `make test-postgres`, golangci-lint.

## 2026-12-22 — Changing or stopping saved work needs rights where it acts today (120.3)

- **Fixed (security):** a member who is operator in staging only could update, enable, disable and delete a schedule that runs on production, and update or delete a Configuration assignment over production; the check looked at the new definition, never at the stored one. Now `UpdateSchedule`, `EnableSchedule`, `DisableSchedule`, `DeleteSchedule`, `UpdateConfigAssignment` and `DeleteConfigAssignment` also need the rights in every environment the stored hosts or rule reach now (ADR-112 §2), unless the caller saved it last (`RunsAs`, `UpdatedBy` and token) and still holds the rights somewhere. A rule that matches nothing or cannot be read (deleted group) counts the saver and the workspace role only; deleted hosts are left out. The new definition is checked as before. Refusals name the missing environment and write nothing.
- **Changed (upgrade note):** `DeleteConfigAssignment` no longer asks the workspace role alone: a member with environment roles can delete what they saved. Members who only hold a role in some environments can no longer change or stop work they did not save that reaches other environments. Owners and workspace operators: unchanged. Files: `internal/service/environment_roles.go` (`requireStoredWork`), `managed_schedules.go`, `managed_configurations.go`, `managed_services.go`, tests in `environment_roles_stored_work_test.go`.
- **Checks:** `go test ./internal/service/... ./internal/bootstrap/...`, `golangci-lint run ./internal/service/...`, `make test-postgres`: pass. The new tests fail without the change. Not run: the separate security review, the ADR-112 index row (the ADR is not in the index yet).

## 2026-12-22 — A limited token never learns about other environments (120.2)

- **Fixed (security):** a token limited to some environments now resolves a target rule (`all`, `include`, `groups`, selector) over its listed environments only, in the preview (`PreviewTargets`), the targets hash and the run (`ruleHosts`). Hidden hosts are missing from matched, excluded and counts; a hidden host named in `include` is an unknown one. A replay under the same `Idempotency-Key` (`SubmitIdempotent`) goes through `mayShowOutput`: a run the token cannot see answers not found (and nothing new is created), a run it may only read hides arguments and output. Members with environment roles still get the refusal naming the missing environment.
- **Changed:** `run --all` with a limited token runs on its own environments instead of being refused (upgrade note). Shared `resolveTargets` is unchanged for drift, plans and schedules. Files: `internal/service/managed_queries.go`, `managed_resources.go`, `operation_idempotency.go`, tests in `environment_roles_test.go`, `docs/user/commands.md`, `docs/operator/threat-model.md`.
- **Checks:** `go test ./internal/service/... ./internal/transport/... ./internal/bootstrap/...` and `golangci-lint run ./internal/service/...`: pass. Not run: the separate security review, the swagger text (no mention found to change), `make test-postgres`.

## 2026-12-22 — Review fixes for 105.3 and 105.9

- **Changed:** `invalidResourceMessage` (`internal/transport/http/httperr/httperr.go`) logs a reason it does not show at Debug, not Warn, since a caller can trigger it with every request; the request ID is still logged.
- **Changed:** the guard `TestInvalidResourceIsNotFormattedWithAnotherError` also flags `e`, `cause`, `inner`, fields such as `x.Err` and calls such as `x.Err()` or `errors.Unwrap(x)` formatted next to `ErrInvalidResource`. A scratch file with such a call made it fail (then removed). **Limit:** still by name, not by type.
- **Checks:** `GOWORK=off go test ./internal/transport/http/httperr/`: pass; `gofmt -l` on the package: clean. Not run: full suite, race, lint.

## 2026-12-22 — ADR index checked against the code

- **Fixed:** index rows that called shipped things missing: ADR-022 (run output retention), 025, 031 (Operations on agent Hosts), 036 (audit of refused requests and failed logins), 039 (client certificates of agents), 094, 107 and 109. ADR-025, 031, 094, 107 and 109 are now "Implemented". ADR-041 says more exactly what is not built: a fresh sign-in and a second person before the execution policy is widened. ADR-067 lists D6 and D8 as decided instead of open.
- **How:** every path, setting and code name in the 112 ADRs was looked up in the repository; the "Partially implemented", "Accepted" and "Deferred" rows were read, and the corrected ones checked in the code. The other decisions were not compared with the code line by line.
- **Checks:** `GOWORK=off go test ./docs/...`: pass. Not run: anything else (docs only).

## 2026-12-22 — ADR-112 accepted, and ADR and operator texts corrected

- **Added (accepted by the owner, not implemented yet):** `docs/adr/ADR-112-environment-roles-and-existing-work.md` settles what ADR-111 left open: who may change or stop existing work, what a limited token is told about other environments, and that hosts that join later are checked each time.
- **Changed:** ADR-111 links to it and has implementation notes; its index row says "Partially implemented". ADR-098, 099 and 100 said "Proposed" although they record the owner's decisions D14, D15 and D16; their status lines now say "Accepted 2026-12-11". The owner accepted ADR-095, 096 and 097 on 2026-12-22, ADR-095 with vision D17 (b): the controller will allow an offline window of at most 4 h (24 h today; not implemented yet). `docs/product/product-vision.md` marks D14 to D17 as decided. The ADR index explains how a draft is listed.
- **Fixed:** `docs/operator/threat-model.md` said that no API or CLI creates workflows and did not name the environment limits of tokens. `docs/operator/runbook.md` said that upgrading an agent clears `agent_version_unsupported`; the server keeps the version of the first enrollment, so the agent must also be enrolled again. **Known limit:** the server does not learn an upgraded agent's version yet.
- **Checks:** `GOWORK=off go test ./docs/...`: pass. Not run: anything else (docs only).

## 2026-12-22 — 105.9 Review leftovers

- **Changed:** `classify` in `internal/hostaccess/connector.go` logs a failed dial at Debug, not Warn; the failure is already shown on the run and the host status.
- **Added:** `internal/transport/http/httperr/invalid_resource_wrap_test.go` scans non-test Go files under `internal/` and fails when a `fmt.Errorf` that carries `ErrInvalidResource` formats an error-named value through `%v`, `%s` or `%q`, since the text after `ErrInvalidResource` is shown to callers. A deliberate violation made it fail (then undone). **Limit:** it matches names (`err`, `xxxErr`), not types.
- **Checked, no change:** ADR-081 says concurrency 1–20 and 1–200 detached, matching `MaxRunConcurrency` and `MaxDetachedRunConcurrency`; the README row states no limit.
- **Checks:** `go test ./internal/transport/http/httperr/ ./internal/hostaccess/`: pass. Not run: full suite, lint.

## 2026-12-22 — CI fix: lint on the invalid-resource check (105.3)

- **Fixed:** `errorlint` rejected `m.Target == resource.ErrInvalidResource` in `lookup` (`internal/transport/http/httperr/httperr.go`); it now uses `errors.Is`. Same result for a sentinel target.
- **Checks:** `golangci-lint run ./...` and `go test ./internal/transport/http/...`: pass.

## 2026-12-22 — CI fix: a Postgres worker test asks for all hosts at once (105.2b)

- **Fixed:** `TestTwoWorkersOnPostgresRunEachCommandOnce` (`internal/dispatch/detached_test.go`) submitted 50 detached targets with concurrency 5 and waited for 10 running at once. Since 105.2b a running detached target holds its place, so at most 5 ran and the test timed out in CI (race job). It now asks for 50 at once, like `TestRestartWith50RunningTargetsLosesNone`. The test checks two workers run each command once; the product code is unchanged.
- **Checks:** `bash scripts/db/test-postgres.sh -race -count=1 -run 'TestTwoWorkersOnPostgres|TestRestartWith50' ./internal/dispatch`: pass. Not run: the rest of the race suite.

## 2026-12-22 — Review fix: DNS failure on a run is documented

- **Docs:** `docs/operator/runbook.md` says a host name DNS cannot resolve is `connection_failed` on a run, and `HostNameNotResolved` only in `hosts check`. **Known limit:** no `host_name_not_resolved` run class yet; adding one is a public-contract change and was not made here.
- **Checks:** none run (docs only).

## 2026-12-22 — 105.6 Error hints name commands that exist

- **Fixed:** the "name already exists" hint pointed at `machinarchy get`, which does not exist; it now says `machinarchy hosts`. The "command not allowed" hint named `PUT /api/v1/runtime-config`; it now names `machinarchy runtime-config get` and `publish`.
- **Added:** `internal/cli/commands/hints_test.go` takes every command quoted in an API error hint and resolves it against the real command tree. Its first run caught `hosts list` (also not a command).
- **Checks:** `GOWORK=off go test ./internal/cli/...`: pass. Not run: full suite, race.

## 2026-12-22 — 105.5 One status per host in the CLI and the web UI

- **Fixed:** `hosts` said "needs attention" for `ConnectionRefused`, `ConnectionTimedOut` and `HostNameNotResolved`, where the web UI says "Can't connect". The CLI now uses the same list of unreachable reasons as `web/src/status.ts`.
- **Added:** `internal/cli/commands/shared/testdata/host-reasons.json`, one list of reasons with the status each side shows (`AuthenticationFailed` included). `hostsgroup_test.go` and `web/src/test/app.test.tsx` both read it.
- **Checks:** `GOWORK=off go test ./internal/cli/...`, `go vet` on `shared` and `npm --prefix web test` (189 tests): pass. Not run: web lint (no script), `make test-postgres`.

## 2026-12-22 — README rewritten for a new reader, and the UI review added

- **Changed:** `README.md` opens with what Machinarchy is for, two screenshots, why, what the browser and the CLI can each do, and what is missing (Linux only, no second factor, no jump hosts, measured at 100 hosts). It now names the web UI and configurations. The settings table, test targets and API routes are folded; no command or setting was dropped.
- **Fixed:** "Run locally" could not reach a first run: it never enabled execution, set `MACHINARCHY_EXECUTOR_DIR` or allowed an SSH port (a new server allows none, not even 22). The five-minute path is three commands instead of seven. This does the README part of 108.1 and 113.1.
- **Added:** `docs/brand/screenshots/` (four PNG files, about 510 KB together); `docs/history/ui-review-2026-12-22.md`, with what is still open and two findings (a repeated access name answers 500 after `access remove`; no SSH port is allowed by default).
- **Checks:** the "Run locally" block was run as written from a fresh clone on Linux (the clone came from a local copy), then `login`, `hosts add` and `run --on web-01 -- uptime` against that server and a real SSH server: pass. `go test ./docs/` and `TestDocsExamplesParse`: pass. Not run: the block on macOS, `docker compose up`, `make images`.

## 2026-12-22 — Web UI: review fixes, and a shorter way from sign-in to a first run

- **Fixed (from the owner's UI review):** the connection test and the Host page printed the whole host-key fingerprint, whose last 8 characters the key check asks a person to read on the machine (`conditionText`, `explain` in `web/src/status.ts`); **Run again** opened the first template instead of the same command; "Your first run succeeded" never showed and the guide stayed at 2 of 3, because the code compared with `succeeded` and the API sends `Succeeded` (the test fixtures had the wrong case too); Settings named three commands that do not exist; `--space-5` and `--muted` are not tokens, so list and detail touched on Configurations, Policies and Workflows; a protected environment was named only after the server refused the run; pages scrolled sideways at 390 px; the bell number was hard to read in the light theme.
- **Changed:** a Host that can't connect now counts as needing you in the panel, chip, sidebar and bell (`hostState`); runs and rollouts you started no longer count as waiting for you. `HostNameNotResolved` reads "Can't connect". **Run again** is shown only for a run of a program, and repeats a templated run as its command, without the template's name.
- **Added:** the Program box takes a whole command and splits it (quotes and backslashes only, nothing is expanded; `web/src/run/command.ts`), says when a character would need a shell, and offers `uptime`, `df -h`, `free -m`, `uname -a`; the guide and the key check open the panel with `uptime` filled in; the key check waits until the Host is ready; Host reasons in words with a next step; an owner sees who asked for a held run; short run IDs as in the CLI.
- **Known limits:** the reason texts live in the web UI until 107.1 sends them from the server, and the CLI does not use them; the Runs list still cannot show the command, who started it or how long it took (list API); a safe command the server does not allow is refused only when sent (108.5). A key that changed still shows its fingerprints, since it is replaced only in the CLI.
- **Checks:** the new tests (`web/src/test/firstrun.test.tsx`, corrected `trust.test.tsx`) failed before the change; `vitest run` (189) and `tsc --noEmit`: pass; `npm run build`: pass; `go test ./docs/`: pass. In Chrome against a real monolith with SSH hosts on Linux: from sign-in to the output of `uptime` in 8 clicks and 4 fields on an empty server, a run on a protected environment and Run again, all pages at 1280 px (dark, light) and at 390 px without sideways scrolling.
- **Not run:** Go suite, race detector, e2e (no Go change), a security review, a test with a new person.

## 2026-12-22 — A damaged or passphrase-protected SSH key is refused when saved (105.4)

- **Changed:** the secret store checks a value saved for an `ssh-credential` secret (create and rotate) when it holds `PRIVATE KEY`: `ssh.ParseRawPrivateKey` must read it. A key with a passphrase gives `ErrKeyPassphrase`; a damaged, cut-off or unsupported one gives `ErrKeyUnreadable`. Both wrap `ErrInvalid` and carry fixed texts (the first points to `--generate-key` and to removing the passphrase from a copy); `internal/secrets/sshkey.go`, `write.go`. The secret handler answers 400 `invalid_request` with that text (`internal/transport/http/v1/secret/handler.go`). The key and the parser's own error are never repeated. Passwords, and other purposes, are not checked.
- **Why:** nothing passes a passphrase to the SSH client, so such a key was stored and only failed later as "could not connect".
- **Tests:** `TestSSHCredentialRefusesUnusableKeys` (passphrase, damaged, truncated, rotate, password and other purposes accepted, no key material in the error); `TestSecretAPIRefusesUnusableSSHKey`. Three existing tests used fake key bodies and now use generated keys.
- **Checks:** `GOWORK=off go test` on `internal/secrets/...`, `internal/transport/...`, `internal/bootstrap/...`, `internal/service/...`, `internal/cli/...`: pass. Race detector and a separate security review not run.
- **Limitation:** the CLI does not check the key file itself; `ReadKeyFile` sends it and shows the server's message. Keys saved before this change are not re-checked.

## 2026-12-22 — The API says which value is wrong (105.3)

- **Changed:** `httperr` answers a 400 `invalid_request` with the reason the domain wrote (for example "Host trust value is invalid") instead of "invalid resource request" for every `ErrInvalidResource`. The reason is cut from the first `invalid resource: ` on; a wrap that carries a second error, an empty or over 300-byte reason, or a control character keeps the generic text and is logged with the request ID (`invalidResourceMessage`, `internal/transport/http/httperr/httperr.go`).
- **Review:** all 205 mentions of `ErrInvalidResource` outside tests were read (about 190 wraps). Reasons hold no secret, SQL or path. Some echo a caller's own enum value with `%q` (task name, presence, host key policy, executor state); they are bounded by the 300-byte cap. One exception: `Host.Spec.Validate` wrapped the error of the access profile ID check with a second `%w`; it now says "access profile ID is invalid" and does not wrap it.
- **Fixed:** `docs/api/swagger.{json,yaml}` lacked `connection_timed_out` and `host_name_not_resolved` from 105.1–105.2 (`TestOpenAPISpecListsEveryErrorClass` failed); regenerated with `make api-docs`.
- **Tests:** `TestInvalidResourceSaysWhichValueIsWrong` (shown reason, second `%w`, control character, long text, bare error; a marked secret is never repeated); `TestInvalidHostValueNamesTheValue` (`POST /managed/hosts` with an invalid trust value).
- **Checks:** `GOWORK=off go test` on `internal/transport/...`, `internal/domain/...`, `internal/service/...`, `internal/cli/...`: pass; `go vet` on the touched packages: pass. Race detector, `make test-postgres` and a separate security review not run. No client in `web/src` or `internal/cli` matches the old text.
- **Limitation:** a wrap that formats another error with `%v` into its text would not be detected; none exists today.

## 2026-12-22 — `--concurrency` limits running hosts, also for detached runs (105.2b)

- **Fixed:** `count` in `internal/controlmanager/operation_controller.go` counted a detached target only while its lease was live, so `--concurrency 1` started every host almost together. A running detached target (or stored agent command) now holds its place until it is final; a `Lost` or `Interrupted` target is not Running and frees it; a cancel still starts nothing.
- **Changed:** a detached run takes 1–200 (`resource.MaxDetachedRunConcurrency`, `TaskSpec.MaxConcurrency`); attached stays 1–20. Without a number the CLI, the web UI and run templates use all hosts for a detached run (as before in effect) and 5 for an attached one. CLI `--concurrency` takes 1–200 and clamps to 20 when watched. The web run drawer has a **Hosts at once** field under More options and says "All N hosts at once" or "N hosts at a time". Retry-failed defaults to 200 for a detached run.
- **Tests:** `TestDetachedConcurrencyCountsUntilFinal` (failed before the fix); `TestRestartWith50RunningTargetsLosesNone` now asks for 50 at once, since it relied on the old behaviour; CLI and template limit tests; web test for the field. **Docs:** execution, commands, ADR-081 table, API matrix, upgrade note.
- **Checks:** `GOWORK=off go test -race -count=1` on `internal/controlmanager`, `internal/dispatch`, `internal/domain`, `internal/service`, `internal/cli`: pass except `TestDocsExamplesParse` before the next fix (the test root lacked cobra's lazily added `completion` command, which `docs/user/install-and-start.md` uses; `docs_test.go` now calls `InitDefaultCompletionCmd`, and the test passes); `make test-postgres`: pass; `npm --prefix web test` (171) and `tsc --noEmit`: pass; `go test ./docs/`: pass. Not run: `make test-ha` (about 25 minutes; run before the merge, as the plan says), security review.

## 2026-12-22 — Install and start guide for new CLI users

- **Docs:** new `docs/user/install-and-start.md`: install and verify the CLI, turn on tab completion (zsh, bash, fish), sign in, add a first host, run a first command, common errors, update and remove. Linked from the README, `docs/README.md` and `docs/user/README.md`.
- **Fixed:** the README and `docs/user/user-full-guide.md` said that trusting a new host key needs part of the fingerprint; the CLI asks for `yes`.
- **Checks:** `go test ./docs/` on a v0.48.0 checkout with these pages, with Go 1.24 (`go.mod` lowered for the run): pass. Every command in the new page was parsed by the released v0.48.0 CLI. The install block was run on Linux with a scratch install folder, also with a damaged download, which it refused. Tab completion was tried in interactive zsh and bash. Not run: `TestDocsExamplesParse`, the full Go suite, the steps on macOS, fish, adding a host on a real server.

## 2026-12-22 — A run that could not connect keeps the cause (105.2)

- **Implemented:** an attached run that fails before the launch call (executor check, upload, masker) now gets the class of the connection error (`connection_refused`, `authentication_failed`, `host_key_rejected`, `target_not_allowed`, new `connection_timed_out`, else `connection_failed`) instead of `remote_execution_failed`. During the launch call only a refusal that cannot have carried the command is named; a timeout or lost session stays `remote_execution_failed` (it may have run). The original error is logged once at launch with `operation_id` and `host_id`. Retry choices are unchanged. Runbook and upgrade notes updated; `connection_timed_out` also applies to facts and privileged tasks, which share `connectionErrorClass`.
- **Checks:** `GOWORK=off go test -race ./internal/dispatch/... ./internal/hostaccess/... ./internal/domain/...`: pass (new `attached_errors_test.go`); `make test-postgres`: pass. Not run: e2e, full-repo suite, a separate security review.

## 2026-12-22 — Timeout, DNS failure and closed port get their own reasons (105.1)

- **Implemented:** `hosts check` now reports `ConnectionTimedOut` for a handshake or dial timeout (it was `ConnectionFailed`), the new reason `HostNameNotResolved` when DNS has no such name, and `ConnectionRefused` as before. New `domain.ErrNameNotResolved` and `resource.ErrSSHNameNotResolved`; `classifyNetworkError` and the connector's `classify` map them. The original error is logged as a warning (addresses only, no credentials). Runbook table and the reason-name contract test list the new name (added, none renamed).
- **Checks:** `GOWORK=off go test` for `pkg/sshclient`, `internal/hostaccess`, `internal/dispatch`, `internal/domain`: pass. Not run: race detector, e2e.
- **Known limits:** the CLI and web status mapping do not know `HostNameNotResolved` yet (105.5); a run that cannot connect still reports `remote_execution_failed` (105.2).

## 2026-12-22 — Fix `npm audit` failure in CI (jsdom 31)

- **Changed:** dev dependency `jsdom` ^26.1.0 → ^31.3.0 in `web/package.json` and lockfile; it pulls `parse5` 8.1.1, which fixes the high-severity advisory GHSA-wp8c-jm64-5g84 that failed `make audit-web`. Test-only dependency, not shipped. `web/src/test/frame.test.tsx` matches the "Hosts 1" link name with a regex because the newer jsdom computes the accessible name as "Hosts1".
- **Checks:** `npm audit --audit-level=high` (0 vulnerabilities), `npm --prefix web test` (170 pass), `npx tsc --noEmit`, `npm run build`: pass. Not run: Go suite, e2e (no Go changes).

## 2026-12-21 — A limited token reads the runs it may see (103.5b)

- **Implemented:** a token limited to some environments can call `GET /managed/operations`, `GET /managed/operations/:id` and `GET /managed/operations/:id/targets/:hostId/output`, so `machinarchy run` waits and prints the result. A run is visible only when every target Host is in a listed environment now; a run with an unlisted Host, a deleted Host or no targets is left out of the list and answers "not found" by ID and output, naming no environment (ADR-111 §5). The list is filled from later pages, so a page is never short while a cursor remains. Arguments and output need `runs:execute` in every environment the run touches; a reader sees states and exit codes only. Cancel, approve, export, events and other routes stay 403.
- **Changed:** `internal/service/operation_scope.go` (new), `OperationService.scope`, `ListOperations`, `GetOperation`, `TargetOutput`, `scopedTokenRoutes` in `auth.go`; `docs/user/commands.md`, `docs/operator/threat-model.md`, ADR-111 row in `docs/adr/README.md`.
- **Known limitation:** a scoped list reads each run's targets one by one (bounded by the page size); no index on target environments.
- **Tests:** `TestScopedTokenReadsRuns` (list, page of one with hidden runs first, get, output, mixed run, reader, empty scope, deleted Host), route matrix in `environment_roles_test.go`, HTTP test `TestScopedTokenEnforcedOverHTTP`.
- **Checks:** `GOWORK=off go test ./...` (pass after splitting `managed_resources.go` under its size cap), golangci-lint on `internal/service`, `internal/transport`, `internal/bootstrap`: pass; `scripts/db/test-postgres.sh ./internal/service/... ./internal/bootstrap/...`: pass. Not run: race detector, e2e, a separate security review (step 103.7).

## 2026-12-21 — Scoped tokens: hidden hosts answer not found, full pages (103.5 review fixes)

- **Fixed:** a run or host write by a scoped token on a host in an unlisted environment now answers `host not found` and no longer names the environment (ADR-111 §5); `buildTargets` and `requireHostIn` check `SeesEnvironment` first. A host list for a scoped token is filled from later inventory pages, so a page is never short while a cursor remains. Supersedes the "refused naming it" and "short page" notes of the 103.5 entry below.
- **Tests:** `TestScopedTokenHostsAndRuns` now asserts not found without the environment name, a page of one with hidden hosts first, and the write check on a hidden host.
- **Checks:** `go test ./internal/... ./test/... ./docs/...`, golangci-lint on `internal/service`: pass. Not run: `make test-postgres`, race.

## 2026-12-21 — API token environment scope (103.5)

- **Added:** `tokens create --env NAME[=ROLE]` (repeatable) and `POST /api/v1/tokens` `environments`; migration 51 (`api_token_environments`, `api_tokens.environment_scoped`, both dialects); `domain.TokenEnvironment`, `Principal.TokenEnvironments`, `Scoped`, `SeesEnvironment`; `tokens` shows an `ENVIRONMENTS` column and the `api_token.created` audit event lists them.
- **Rules (ADR-111 §5):** names resolve to IDs in the create transaction (unknown, repeated, or above the token's role: 400); each role is capped at resolve time by the token's role and the creator's current role there; scope is fixed; a scoped token whose environments were all deleted keeps its flag and sees nothing. `AllowsIn`/`RoleIn`/`AllowsSomewhere` follow the scope; the `requireHostIn` shortcut no longer skips the check for scoped tokens.
- **Hidden:** environment list and host list/get filter by scope (host list can return a short page with a cursor); a host in another environment answers not found. Runs reaching an unlisted environment are refused naming it (so the name of an environment named by the caller's selector is revealed).
- **Fail closed (deviation from "hide everywhere"):** middleware `ScopedTokenRoutes` refuses a scoped token on every route except `GET /me`, environments, host list/get, and operation submit/preview (403, denial `scoped_token_route`). Other reads (operations list/get, drift, configuration, groups, events, audit) do not filter by environment yet, so they stay closed until each gets a filter and a test. A scoped token therefore cannot read run results yet.
- **Tests added:** domain scope rules; store contract (create/resolve/list/audit/refusals/creator cap/deleted environments, upgrade test updated for migration 51); middleware allow-list; service hosts and runs; HTTP end to end through the real router; CLI `--env`.
- **Docs:** `docs/user/commands.md`, threat model, ADR index row, swagger (`make api-docs`).
- **Checks:** `go vet ./...`, `go test ./...`, `make test-postgres` (store contract on PostgreSQL 16 incl. migration 51), golangci-lint on store, service, domain, transport, cli and bootstrap: pass. Race detector only on domain, middleware and service scope tests. Not run: full-repo race, e2e, web tests, a separate security review. No web UI change (it has no token screen).

## 2026-12-21 — Pause work of members whose environment role is lost (103.4c)

- **Changed:** `storedPrincipal` now reads a stored member's environment roles (`ManagedResourceDeps.MemberRoles`, wired to the users store) and judges `permission_lost` with `AllowsSomewhere`; new `actorDirectory.storedMissing` names the environments in which the saver lacks `inventory:write`/`runs:execute`.
- **Pause:** a firing refused for a missing environment role suspends the schedule (`permission_lost: runs:execute is missing in production`); enforcement holds, catalogs serve nothing, rollouts and workflow runs pause with the same reason. Removed members were already suspended. Reasons already reach the schedules UI and CLI as text.
- **Deviation:** the web UI has no member list (Settings lists Members as an owner-only CLI page that never asks the server), so nothing was added there; `members` in the CLI already shows `env=role`.
- **Tests added:** `internal/service/environment_roles_stored_test.go` (schedule suspended naming only the lost environment, another schedule keeps firing, `storedMissing` incl. owner). Enforcement, catalog, rollout and workflow pause paths use the same helper but have no dedicated test yet.
- **Docs:** `docs/user/commands.md`, threat model, ADR index row.
- **Checks:** `go test ./internal/...`, `make test-postgres`, `go test ./test/... ./docs/...`, golangci-lint on service and bootstrap: pass. Race detector and web tests not run.

## 2026-12-21 — Enforce member environment roles (103.4b)

- **Added:** `Principal.EnvironmentRoles`, `RoleIn`, `AllowsIn`, `AllowsSomewhere`, `MissingEnvironments`; `domain.EnvironmentRoleError` (403, names every environment the caller lacks, matches `ErrPermissionDenied`); middleware `EnvironmentRoles` after `JWTAuth` (non-owner sessions only; a failed lookup answers 500); one service check `requireInEnvironments` / `inventoryScope.requireIn` / `requireHostIn`.
- **Enforced:** host create, update, move (role in both environments), labels, delete, check, batch create (per item `forbidden`); runs, run templates and target rules (every matched host's environment, whole run refused, hosts never skipped, checked before the host state); saving schedules, Configuration assignments (every environment the rule matches now) and starting workflow runs. First gates of those calls now ask "runs/inventory write somewhere"; the per-environment check decides.
- **Unchanged on purpose:** groups, relationships, config plans/apply/rollout/promotion/pauses, run output, owner-only rights (secrets, profiles, elevation, approvals) keep the workspace role; API tokens carry no environment roles (103.5). Host lists are not filtered: every member reads every environment at the workspace reader floor, so there is nothing to hide until token scopes.
- **Known limitation:** a schedule saved by a member whose run right comes only from an environment role is refused when it fires (`permission_lost`), because firing rebuilds the principal from the workspace role; stored saver and pause (103.4c) come next. `domain.Principal` now holds a map, so it can no longer be compared with `==` (one test changed to `reflect.DeepEqual`).
- **Tests added:** domain, middleware, service (hosts, batch, runs, rules, schedules, assignments, tokens, reader role) and an HTTP test on the wired server on each engine.
- **Docs:** members section of `docs/user/commands.md`, threat model, ADR index row.
- **Checked:** `go test ./...` pass; `make test-postgres` pass (includes the new HTTP test on PostgreSQL); golangci-lint on domain, service, transport, bootstrap 0 issues; race on domain, service, transport/http and bootstrap pass; `GOWORK=off go test ./docs/...` pass. A separate security review, e2e and full-repo race not run; self-review of the diff only.

## 2026-12-21 — Member environment roles: storage, API, CLI, audit (103.4a)

- **Added:** migration 50 (`member_environment_roles`, both dialects, cascades with the membership and the environment); `domain.RoleInEnvironment` (higher of workspace and environment role) and `MemberEnvironmentRoleStore`; store methods with an audit event `member.environment_role_changed`; `PUT`/`DELETE /api/v1/members/{id}/environments/{environmentId}/role` (owner, human session only); `members` list shows `environmentRoles`; CLI `members env USER ENVIRONMENT operator|reader|none`; docs, regenerated OpenAPI, authz matrix entries.
- **Rules:** only `operator` or `reader` can be set; owners take none; an environment role never lowers the workspace role; setting the same role again records nothing.
- **Not done (next sub-steps):** nothing is enforced yet: host lists, runs, rule resolution and moves still use the workspace role only. API-token `--env` scope and pausing work after a downgrade (ADR-111 §5, §6) are later steps.
- **Also:** `//nolint:gosec` on the `config-secrets:manage` permission name (lint false positive from 103.1).
- **Checked:** `go test ./...` pass (after fixing the content-type test for the new path parameter); `make test-postgres` pass; golangci-lint on touched packages 0 issues; race on service, accounts store, members handler and the member store contract pass; `GOWORK=off go test ./docs/...` pass. Full-repo race, e2e and a separate security review not run.

## 2026-12-21 — Accept ADR-111: roles per environment (103.3)

- **Changed:** ADR-111 status Proposed → Accepted (owner, 2026-12-21); index row set to Accepted. No earlier ADR is amended. Docs only; nothing implemented yet (103.4 next).
- **Checked:** `GOWORK=off go test ./docs/...` pass.

## 2026-12-21 — Draft ADR-111: roles per environment (103.2)

- **Added:** `docs/adr/ADR-111-roles-per-environment.md` and its index row (status "Deferred" because the index allows no "Proposed"): same three roles, the higher of workspace and environment role wins, runs need the role in every environment touched, API tokens get an `--env` allow-list, owner/members/secrets/approvals stay workspace-wide. Docs only; nothing implemented. Waits for the owner's acceptance (103.3).
- **Added to the draft:** §6 for work that runs without a person present (checked when saved, paused when the saver is downgraded or removed).
- **Checked:** `GOWORK=off go test ./docs/...` pass.

## 2026-12-21 — Named permissions for owner-only checks (103.1)

- **Changed:** seven hard-coded `Role != RoleOwner` checks now ask `Role.Allows` for a named permission: `secrets:manage`, `config-secrets:manage`, `config-policies:manage`, `runs:elevate`, `runtime:manage`, `environments:unprotect`, `access-profiles:manage` (`internal/domain/authorization.go`; sites in `internal/service`, `internal/secrets`, `internal/platform/runtimeconfig`, environments handler). Only owners hold them, so behavior is unchanged; API-token refusals stay. Prepares per-environment roles (phase 103).
- **Not changed:** the `RequireOwner` route middleware, invitation role checks and store counts of owners.
- **Checked:** `go build ./...`, `go vet` on touched packages, `go test` for domain, service, secrets, platform, transport, bootstrap (authz matrix unchanged) and `make test-postgres` pass; full-repo race and e2e not run.

## 2026-12-21 — Review fixes for password policy (102.2)

- **Fixed:** password change now also refuses a password containing the email local part (the policy check runs after the account is loaded). Test added. Invitation accept still checks the username only: the invitation's email is read inside the store transaction, so closing it needs a store signature change (not done).
- **Fixed:** `BootstrapOwner` checks the password policy only when it is about to create the owner, so an upgraded server with an existing owner and an old weak `MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD` still starts. Test added. Documented the rules in `.env.example` and `docs/user/troubleshooting.md`.
- **Known limitation:** invitation accept checks the username only, not the email; sign-up, password change and bootstrap check both.
- **Checked:** `go build ./...`, `go vet ./internal/service/`, `go test ./internal/service/ ./internal/transport/...` pass; postgres, e2e not run.

## 2026-12-21 — Backup timer, restore drill and company login in front (102.6)

- **Docs only:** `docs/operator/maintenance.md` gets a ready script, systemd service and timer, and cron line for the SQLite backup, plus a monthly restore drill. `docs/operator/deploy.md` gets "Company login in front of owner sign-in" (reverse proxy such as oauth2-proxy until two-factor, Phase 104); `docs/operator/threat-model.md` deployment guidance points to it. The examples and the proxy setup were not run or tried against a server.
- **Checked:** `GOWORK=off go test ./docs/...` passes.

## 2026-12-21 — Prune ended login sessions of all users periodically (102.5)

- **Implemented:** new job `internal/jobs/sessionprune` (hourly, batches of 500, idempotent across replicas) deletes sessions that expired or were revoked over 7 days ago (`domain.SessionHistory`, the same window `CreateSession` already used for one user's sessions) through the new `domain.SessionPruner` port (`accounts.Store.PruneSessions`). Wired in bootstrap with Prometheus counters `machinarchy_sessions_pruned_total` and `machinarchy_session_prune_failures_total`. No config, schema or API change; the per-login prune stays.
- **Also:** the retention/prune job construction moved from `runtime.go` (at its size cap) into `internal/bootstrap/session_prune.go`; two bootstrap tests now expect the always-on prune worker.
- **Checked:** `go build ./...`, `go vet`, `go test` for `internal`, `internal/jobs/...`, `internal/store/...`, `internal/bootstrap`, `internal/domain/...` pass; store contract suite incl. the new prune test passes on SQLite and PostgreSQL 16 (throwaway container); race on `sessionprune` and `bootstrap`; `go test ./docs/...`. Full suite and e2e not run.

## 2026-12-21 — Warn when a single owner holds a run for approval (102.4)

- **Reproduced (by reading code, no running server):** `decideApproval` refuses the person who started a run (`ErrSelfApproval`) and only owners hold `runs:approve`, so with one owner a held run can never be approved and is cancelled when `MACHINARCHY_RUN_APPROVAL_TTL` runs out. The approval rules are off by default, so this only affects servers that set them. Behavior is unchanged; no server rule was relaxed.
- **Implemented:** `machinarchy run` (held run) and `machinarchy run ID` print a warning when the caller can list members and exactly one owner exists (`shared.SoleOwnerNote`; silent if the listing is refused, e.g. API token or non-owner). The run page's approval card shows the same warning to the owner who started the run (`GET /api/v1/members`). Documented in `docs/operator/execution.md`. Workflow runs and config rollouts, which have the same self-approval rule, are not covered.
- **Checked:** `go test ./internal/cli/...` and web `vitest` (170 tests) and `tsc --noEmit` pass. `go test ./docs/...` and `go build ./...` pass. E2E and race not run.

## 2026-12-21 — API token "last used" (102.3)

- **Implemented:** migration 49 adds nullable `api_tokens.last_used_at` (both dialects). `ResolveAPIToken` now records use with one conditional `UPDATE` that writes at most once a minute per token (compared in the database, so it holds across processes); a failed write is logged and does not fail the request. `lastUsedAt` is in the token list API (`domain.APIToken`, swagger) and in `machinarchy tokens` (new `LAST USED` column, `never` when unused); docs updated. The upgrade test that rewinds to the baseline also drops the new column.
- **Checked:** `go test ./internal/store/... ./internal/cli/... ./internal/transport/... ./internal/domain/...` pass, including a contract test for the first write and the one-minute throttle; `bash scripts/db/test-postgres.sh ./internal/store/` passes. Race, gosec and e2e not run.

## 2026-12-21 — Refuse guessable passwords (102.2)

- **Implemented:** sign-up, password change, invitation accept and the bootstrap owner now refuse a password that is in an embedded list of the 10,000 most common passwords (case-insensitive), is one repeated character or a straight run (`123456789012`, `abcdefghijkl`), or contains the username or the email's local part (3+ characters). No composition rules (NIST SP 800-63B). The message "This password is too common. Try a longer phrase of a few random words." reaches the user, also on sign-up (new `domain.WeakPasswordError`, matches `ErrInvalidInput`). Deviation from the plan: the list is the 10,000 most frequent entries of 12 to 72 bytes from SecLists `xato-net-10-million-passwords-1000000.txt` (MIT licence), because only ~10 entries of the 10k top list are 12 bytes or longer and shorter ones are already refused by the length rule. A bootstrap admin password that now fails the policy stops startup. Test fixtures with passwords containing their own username were changed (`*-admin-password` became `*-owner-secret-phrase`, also in `scripts/smoke.sh`).
- **Checked:** `go test ./internal/...` and `go test ./test/e2e/...` pass. `make test-postgres`, race, gosec, `test/ha` and `scripts/smoke.sh` not run.

## 2026-12-21 — Review fixes for generated SSH keys (100.3)

- **Fixed:** a secret store `ErrInvalid` (for example a generated key asked of a secret that is not an SSH credential) is now a 400 `invalid_request`, not an unmapped error. **Tests added:** HTTP handler tests for both `generateKey` routes (owner only, 401 anonymous, credential or `secretVersion` with `generateKey` refused, stale revision, public key and fingerprint returned, no private key in any response, reader sees no public key), and `secretFailure` mapping.
- **Checked:** `go test` of `./internal/service/` and `./internal/transport/http/v1/managedresource/`. `make test-postgres`, race, gosec and e2e not run.

## 2026-12-21 — First-host steps page (100.4, rest)

- **Implemented:** `/hosts/new`, a page of numbered steps for the first host. Over SSH: 1 sign in (generate a key when no access profile exists, ADR-108 §5), 2 name and address, 3 test the connection. With an agent (`?how=agent`): name, the `hosts add NAME --agent` CLI command (the token stays in the CLI), and a lamp once the host reports in. Add host and Install an agent open it when the server has no hosts; with hosts, Add host keeps the short dialog. The Install an agent dialog is removed. Non-owners are told an owner can add hosts. `AddHost.tsx` split into `HostForm`, `useAddedHost` and exported `NewKeyProfile`/`ConnectionTest` shared by dialog and page. Tests: first-host flow (key, host, check, no private key text), agent path sends nothing, reader.
- **Checked:** `npm --prefix web test` (168), `tsc --noEmit`, `vite build`. Browser check not run.
- **Not built:** the design's demo hosts, invite step and per-step Skip; rotating a key in the UI.

## 2026-12-21 — Generate an SSH key in the Add host dialog (100.4, partial)

- **Implemented (ADR-108 §5):** when no access profile exists, the Add host dialog lets an owner enter a user name and press Generate key (`POST /managed/access-profiles` with `generateKey`, the body the CLI sends: `ssh`, `private-key`, host key policy `approve`, name `<user>-key`). It then shows the public key, fingerprint and the `authorized_keys` install command with Copy, and Continue returns to the Add host form, whose existing step tests the connection. Non-owners see that an owner can make one. The made profile is held in the dialog so a refetch cannot hide the key. Tests: body equals the CLI's, server error beside the form, space in user name blocked, no private key text in the page. `docs/user/web-ui.md`, design-parity and ADR-108 index note updated.
- **Checked:** `npm --prefix web test` (165), `tsc --noEmit`, `vite build`. Browser check not run.
- **Not implemented:** the numbered-steps Add host page (`AddHostSteps*`, agent and no-sign-in steps, entry from Start here / "No hosts yet" / "Install an agent"); rotating a key in the UI. The short dialog remains the only entry.

## 2026-12-21 — Generate an SSH key for an access profile: API and CLI (100.3)

- **Implemented (ADR-108):** `generateKey` on `POST /managed/access-profiles` (owner; ed25519, no passphrase, OS random source; the spec names no credential; refused for password and agent profiles) and on `POST .../rotate-credential` (adds a new secret version and returns its public key; the profile does not move; takes no `secretVersion`). The private key is sealed in a new `ssh-credential` secret and returned by no route; if the profile cannot be created the secret is retired. The public key (comment `machinarchy-<secret ID>`) and SHA-256 fingerprint are stored in new `secret_versions` columns (migration 48, SQLite and PostgreSQL) and appear on the create response, on the owner's profile read for the pinned version and in the secret's version list. New audit event `secret.key_generated` (version and fingerprint). CLI: `access add --generate-key` and `access rotate --generate-key` print the public key, fingerprint and the install command. `secrets.go` split (`write.go`, `sshkey.go`) to stay under the file-size guard.
- **Checked:** `go test` of `./internal`, `./internal/store/...`, `./internal/secrets/...`, `./internal/service/...`, `./internal/transport/...`, `./internal/bootstrap/...`, `./internal/cli/...` and `make api-docs` (the commit records the PostgreSQL run). Not run for 100.3: full-repo race, e2e, a separate security review.
- **Not implemented:** the web UI form (100.4). The authz matrix is unchanged because no route was added: both routes were already owner-only, and the service tests cover an operator and an API token.
- **Limits:** an API token acting for an owner is refused by the secret store; the private key passes through server memory as a Go string until garbage collected.

## 2026-12-21 — Make a plan and Apply from the web UI (99.6)

- **Implemented:** "Make a plan" on the assignment page (`POST /managed/config-assignments/:id/plans`, opens the plan) and "Apply…" on a complete plan with a drifted item (`POST /managed/config-plans/:id/apply` with `{hash}`, plus `confirmEnvironment` typed after the server asks for a protected environment). Owners and operators only; a reader sees a note. The plan page now polls while pending and shows the latest apply; when its runs are `PendingApproval` it says an owner other than the requester decides on Approvals. Batched rollouts (`--batch-size`) stay in the CLI. Tests: the K6 "no write" test is now "only these writes" (a plan, an apply with the plan hash), plus held apply, protected environment and reader cases. `docs/user/web-ui.md`, design-parity and ADR-110 index note updated.
- **Checked:** `npm test`, `tsc --noEmit`, `vite build`, docs test (see commit); browser check and race/e2e suites not run.
- **Limits:** no Go change, so the authz matrix is unchanged; an apply that is held is only detected from the pending-approval list.

## 2026-12-21 — Assignment create, change, pause and resume forms (99.5)

- **Implemented:** `web/src/pages/AssignmentForm.tsx`; "New assignment" (Assignments page), "Change" and "Pause" (assignment page) and "Resume" per pause, for owners and operators (disabled with a note for readers). Sends `POST`/`PUT /managed/config-assignments` with the CLI's body (whole definition, `expectedResourceVersion` on change, `expectTargetsHash` from a preview the form requires first) and `POST`/`DELETE .../pauses`. Hosts are entered field by field (selector, names, groups, except, every host) so the UI parses no rule; the server's refusal is shown in the form; the CLI command is shown. Fields the form does not ask about (batch size, local convergence, stored environment confirmation) are sent back as they were. The owner-only approval setting stays in the CLI. `docs/user/web-ui.md` and the ADR-110 index note updated.
- **Checked:** `npm test` (158), `tsc --noEmit`, `vite build` pass. Browser check, eslint (config not found by the local `npx eslint`), `make fmt` and Go checks not run (no Go change).
- **Limits:** a protected-environment confirmation or secret revision that the CLI handles with a prompt or an owner login is only what the server answers here; no spec file `.plan/99.5.md` existed, the body was taken from the CLI and the route.

## 2026-12-21 — Configuration create and new-revision form (99.4)

- **Implemented:** `web/src/pages/ConfigForm.tsx`; "New configuration" and "New revision" on the Configurations page for owners and operators (disabled with a note for readers). Sends `POST /managed/configurations` `{name, document}` and `POST .../revisions` `{expectedRevision, document}`, the same bodies as the CLI without `--git`; the server's refusal is shown beside the document (or the name); the CLI command is shown. Only a non-empty check in the UI. New revision is prefilled with the selected revision's document as JSON. Delete not included. `docs/user/web-ui.md`, design-parity row and ADR-110 index note updated.
- **Checked:** `npm test` (152), `tsc --noEmit`, `vite build` pass. Browser check, `make fmt` and Go checks not run (no Go change).
- **Limits:** the stored document is canonical JSON, so a revision prefilled from an earlier YAML loses its comments and layout.

## 2026-12-21 — Accept ADR-110 (99.3)

- **Decided (owner, 2026-12-21):** ADR-110 accepted. Added to its Consequences that approval limits a stolen session only where the assignment asks for approval, and that the K8 docs and UI recommend approval for production assignments. Index row set to Accepted; vision K8/D20 text updated.
- **Not implemented:** no form exists yet (99.4 onward).
- **Checked:** `GOWORK=off go test ./docs/...` passes.

## 2026-12-21 — Draft ADR-110: web UI editing forms for Configurations and assignments (99.2)

- **Decided (owner, D20, 2026-12-21):** Configurations and assignments first; then schedules, members and invitations; secrets last; access profiles through ADR-108.
- **Proposed:** ADR-110 (ADR-109 was already the logo ADR): K8 forms write only Configurations, revisions, assignments, pauses, plans and applies, through the existing routes, with no UI-only rules, no secret values, and plan, approval and audit unchanged. Amends ADR-102 §2 (back-link added). Index row and vision D20/K8 text updated. Not accepted yet (99.3); nothing implemented.
- **Checked:** `GOWORK=off go test ./docs/...` passes. Index row uses status "Deferred" with a "Not yet accepted" note because the index test allows no "Proposed".

## 2026-12-21 — Skip CI on Release Please pull requests

- **Implemented:** the `changes` job in `.github/workflows/ci.yml` now counts `.github/release-please/manifest.*.json` and `CHANGELOG*.md` as untested-only files, so a pull request that changes only those skips build, tests, images and Real systemd Hosts (about 13-15 minutes). Pushes still run everything.
- **Why:** a release PR changes only the version manifest and changelog; the same code already passed CI on `main`.
- **Checked:** `git diff` review only. The workflow was not run; the first release PR after this merges confirms it. Nothing in the repository reads the manifests or `CHANGELOG*.md` (searched Go, shell, TS, Makefile, Dockerfiles).

## 2026-12-21 — Fix file-size cap failure from the config plan list (97.3)

- **Implemented:** moved `ListConfigPlans` (service) to `internal/service/managed_config_plan_list.go` and its handler to `internal/transport/http/v1/managedresource/config_plans.go`. No behavior change; `managed_config_plans.go` is back to 586 lines and `configurations.go` to 625.
- **Why:** CI "Race tests (rest)" failed `TestNoFileExceedsSizeLimit` (610 > 600 and 645 > cap 625).
- **Checked:** `go build ./...`, `go vet` of the two packages, `go test` of `internal`, `internal/service`, `internal/transport/http/v1/managedresource`, `internal/bootstrap`. Full race run, lint and `make test-postgres` not run.

## 2026-12-21 — ⌘K finds runs and the new pages; no-permission state (98.4)

- **Implemented:** the search lists the newest 50 runs (task, short ID, state lamp; opens `/runs/:id`) and the Workflows, Templates, Schedules, Groups and Settings pages; a failed run read leaves hosts and pages searchable. A 403 on a page read now shows `NoPermission` ("Your role can't open this", no Retry) instead of the server-problem card; 404 and the server-down splash were already built. `docs/user/web-ui.md` and design-parity rows updated.
- **Why:** K7 exit check: ⌘K finds hosts, runs and pages.
- **Checked:** `vitest run` (147), `tsc --noEmit` and `vite build` via `npm run build`. Browser check not run; Go checks not run (web only).
- **Known limits:** run search covers only the newest 50 runs; no server-side search; the 403 page is not compared with the design.

## 2026-12-21 — Read Settings › Workspace and › Server in the web UI (98.2, 98.3)

- **Decided (98.2, owner, 2026-12-21):** a Reader sees the workspace facts and locked rows for Members, Invitations, Secrets and Audit ("Owner only"); Server shows the version only; no new endpoints.
- **Implemented:** Settings tab with `/settings` (you, role, Host count, environments, owner-only rows; an owner sees the CLI command per row) and `/settings/server` (release, ready lamp, rest "not available yet"). No owner-only endpoint is called and no page sends a write (tested, as Reader and as owner). `docs/user/web-ui.md` and the design-parity Sidebar row updated; `app.test.tsx` now expects the Settings tab and `/settings` is no longer Not found.
- **Why:** K7 read settings.
- **Checked:** `vitest run`, `tsc --noEmit`, `vite build`. Browser check and the L2 security review not run. Go checks not run (web only).
- **Known limits:** no access profile list, no member or audit data for owners (CLI only until K8); no design-parity row for the new pages yet.

## 2026-12-21 — Read workflows, templates, schedules and groups in the web UI (98.1)

- **Implemented:** read-only pages `/workflows` (+ `/workflows/:name`: stages and steps of the latest version as text, recent runs), `/templates`, `/schedules` (timetable, next and last firing, runs as; schedule spec fields a Reader does not get are tolerated), `/groups` (groups with includes resolved to names, host relationships resolved to host names); sidebar entries under Operate; each page shows its CLI command. No page sends a write (tested). `docs/user/web-ui.md` updated.
- **Why:** K7 read automation. Phase 97 marked DONE; phase 98 branch `ai/p98-read-automation` cut from `ai/p97-read-configuration` (not yet in `main`).
- **Checked:** `vitest run` (141 pass), `tsc --noEmit`, `vite build`. Browser check not run. Go checks not run (web only).
- **Known limits:** no template revision body (arguments are hidden), no workflow run detail page, no ⌘K entries yet (98.4).

## 2026-12-21 — Read plans, applies and rollouts in the web UI (97.4)

- **Implemented:** read-only pages `/plans` (paged list from `GET /config-plans`, filter All/Applied/Not applied, assignment names), `/plans/:id` (per host and item statuses and changes as text, impact, applies from the plan provenance, apply command as a CLI line), `/rollouts` (paged list, filters, state lamps) and `/rollouts/:id` (batches with canary and health check state, hosts, pause and abort as CLI lines); sidebar and palette entries. No page sends a write (tested).
- **Why:** K6 exit: the Configuration section is readable end to end.
- **Checked:** `vitest run` (137 pass), `tsc --noEmit`, `vite build`. Browser check not run. Go checks not run (web only).
- **Known limits:** the plan list has no "waiting" filter or state beyond applied (the list carries none); the rollouts list shows counts, not batch bars (the summary has no batches); no diff view of file content.

## 2026-12-21 — Local Docker stack: env file, SQLite, SSH test servers and agent gateway port

- **Implemented:** `docker-compose.yml` reads `${ENV_FILE:-.env}`, uses SQLite on `./data:/data` (the PostgreSQL settings are commented out), allows private SSH targets on ports 22 and 2222 by default (`MACHINARCHY_SSH_ALLOW_PRIVATE`, `MACHINARCHY_SSH_ALLOWED_PORTS`, overridable), publishes the agent gateway port `127.0.0.1:9090`, and no longer marks `machinarchy-network` external. `deployments/testing/ssh-servers.docker-compose.yml` joins the three SSH servers to `machinarchy-network`, so the monolith container reaches them as `ssh-key:2222` and so on. Both declare the same network name, so the second stack started logs a warning that it already exists.
- **Why:** hosts could not be added from a monolith running in Docker: container addresses are private and the allowed port was 22 only. This is the owner's local setup, not a production profile.
- **Checked:** `docker compose config -q` on both files. The stack was not started and no host was added.
- **Known limits:** the execution and gateway variables only seed a new database; an existing database needs a runtime-config revision. `docs/user/user-full-guide.md` still describes the monolith on the host (loopback), not in Docker.

## 2026-12-21 — List config plans through the API and CLI (97.3)

- **Implemented:** `GET /api/v1/managed/config-plans` (`assignmentId`, `cursor`, `limit`; newest first, workspace-scoped, 400 on a bad cursor or ID) returning counts of items and Hosts and whether the plan was applied, with no Host, item, change or result; service, domain repository and store (SQLite and PostgreSQL, keyset page, no migration); CLI `assignments plans [NAME]`; authz matrix entry; swagger regenerated; docs and ADR-107 updated.
- **Deviation:** no apply list route. The provenance of a plan (`GET /config-plans/{id}/provenance`) already lists every apply of it, older ones included, so ADR-107 and the plan step now say so.
- **Checked:** `go test` of `internal/service` (new `TestListConfigPlans` on SQLite and PostgreSQL engines), `internal/cli/...`, `internal/bootstrap` (authz matrix), `internal/transport/...`, `internal/store/...`. `make fmt-check lint build` pass. `make test-postgres` pass, and `TestListConfigPlans` passes on real PostgreSQL.

## 2026-12-17 — Read-only Policies, decisions and Compliance in the web UI (97.2)

- **Implemented:** pages `Policies` (rules per revision, revisions), `Compliance` (baseline picker, per-environment counts, per-host results, incomplete notice, paged), a "Policy decisions" table on `AssignmentPage`, sidebar entries and palette pages; API reads in `web/src/api.ts`. All GET; a test checks no write is sent. Docs: `docs/user/web-ui.md`, `design-parity.md` row (`differs`).
- **Limits:** looked at in a browser (mock API, light theme) but not compared with the design file; no policy test or pack document view (CLI only).
- **Checked:** `vitest run` (131 pass), `vite build` (Node 24); browser run against a mock API (Policies, Compliance, assignment decisions). Not run: Go tests (no Go change).

## 2026-12-17 — Read-only Configurations and Assignments in the web UI (97.1)

- **Implemented:** a Configuration tab and sidebar (`Frame.tsx`), pages `Configurations` (items, revisions, document, assigned), `Assignments` and `AssignmentPage` (drift per host, explain of a differing item, pauses with the resume command, stopped items), their API reads in `web/src/api.ts` (`/configurations`, revisions, `/config-assignments`, `/drift`, `/items/:item/explain`), palette entries, styles. No write is sent: a test asserts every request is a GET. File content and reasons are shown as text. No server change.
- **Limits:** differs from the design in the ways `design-parity.md` lists (no revision diff, no host counts, "Document" is JSON, not YAML); compared in a browser at 97.1 close (see `design-parity.md`).
- **Checked:** `tsc --noEmit`, `vitest run` (126 pass), `vite build`; browser run at 1280 px against a mock API (Configurations, Assignment page, Explain), light theme only, no real server. Not run: Go tests (no Go change), PostgreSQL.

## 2026-12-17 — Browser compare of the screens (101.5)

- **Changed:** `design-parity.md`: Start here is now `differs` (4 steps, demo hosts, cards missing); two findings on Hosts ("Needs you" rows repeat the state and give no reason) and the empty Approvals card. Docs only; no UI code changed.
- **Checked:** browser run at 1280 px against a local server with 5 agent hosts (sign in, Start here, Hosts, Host detail, Run drawer, empty Approvals). Not checked: light/dark pair, 390 px, Runs, a run, bell, ⌘K, SSH host states.

## 2026-12-17 — Design parity rule (101.4)

- **Changed:** `design-parity.md` states the rule (row added with the page, `no design yet` for pages without a screen); the pull request template (`.github/PULL_REQUEST_TEMPLATE.md`) has a checkbox for it. Docs only.
- **Checked:** none (docs only).

## 2026-12-17 — Decided approvals deferred (101.3c)

- **Changed:** `design-parity.md`: the Decided chip stays "differs" with the reason and the proposed design (run approvals only, `state=decided` filter on the existing route, same permission, last 24 h, no table). Docs only; no API, CLI or UI built.
- **Checked:** none (docs only; audit-log event shape not inspected).

## 2026-12-17 — Light theme checked (101.3d)

- **Changed:** `design-parity.md`: light theme row is `matches`. No code change: the theme setting (System, Light, Dark) and the light tokens already existed and `web/src/` writes no colours.
- **Checked:** Hosts list in light at 1280 px in a browser against `MainLight.png` (mock API); no screenshots saved. Runs, run page (`LiveLight.png`) and Approvals in light not compared. No tests run (docs only).

## 2026-12-17 — Approvals: Waiting for you / Your requests chips (101.3b)

- **Changed:** `Approvals.tsx` has two chips with counts; runs and rollouts you started go under "Your requests" with no Approve button; `OperationSummary.createdBy` and `RolloutSummary.actor` added to the web types (`api.ts`); two tests in `approvals.test.tsx`; `design-parity.md` row updated.
- **Not changed:** the Decided chip (needs an API, 101.3c); workflow runs and enforcement stay under "Waiting for you" (no requester in their lists). Rollout `actor` is whoever started or last resumed it.
- **Checked:** `tsc --noEmit` and `vitest run` (119 tests) pass on Node 24; no browser run, no screenshots saved.

## 2026-12-17 — Close 101.3 with written reasons

- **Changed:** `design-parity.md`: the Run drawer row records why badges (no API field) and skipped hosts (server stays fail-closed) differ; the light theme row points to its own step 101.3d.
- **Checked:** docs only; `make fmt` not run, no code changed.

## 2026-12-17 — Run drawer: More options, "Exactly what will run" (101.3)

- **Changed:** Program tab: time limit and "Show output while it runs" sit in a "More options" fold; the command preview has an "Exactly what will run" label (`RunDrawer.tsx`, `styles.css`); `design-parity.md` row updated.
- **Not changed:** skipped hosts, approval button text, allowed-program picker (no API), badges, light theme.
- **Checked:** `tsc --noEmit` and `vitest run` (117 tests) pass on Node 24; `make fmt` clean. Not compared in a browser; no screenshots saved.

## 2026-12-17 — Run drawer: template cards (101.3)

- **Changed:** the template dropdown in the Run drawer is a grid of cards under "Pick a template", the chosen one pressed (`TemplateRun.tsx`, `styles.css`); `design-parity.md` row updated.
- **Not changed:** the READ-ONLY / CHANGES HOSTS badge (the template list has no such field); skipped hosts, "More options", approval button text, Program-tab picker, light theme.
- **Checked:** `npm run build` and `vitest run` (117 tests, one test updated, one added) pass on Node 24. Not compared in a browser; no screenshots saved.

## 2026-12-17 — Approvals tabs: written reason (101.3)

- **Changed:** `docs/developer/design-parity.md` says why the Approvals row still differs on the Waiting for you / Your requests / Decided tabs: the web `OperationSummary` type has no requester, and no list of decided approvals exists. Correction: the API already returns `createdBy`; only the web type omits it (plan 101.3b); decided approvals need an API step (plan 101.3c).
- **Not changed:** no UI code. An attempt at a "Your requests" chip was dropped for that reason.
- **Checked:** docs only; no tests run.

## 2026-12-17 — New logo in the web UI (101.2c, ADR-109)

- **Changed:** `web/public/favicon.svg` is the small mark (`docs/brand/assets/machinarchy-mark-small.svg`); the top bar (28 px) and sign-in (32 px) load it. Rivet's banner emblem in `Rivet.tsx` is now the M in its gear ring (`--steel` ring, `--ember` M with a `--rust` stroke), as in `docs/brand/components/bundle.js`. Comment in `SignIn.tsx` updated.
- **Not changed:** no loading screen shows the logo at 40 px or more (it uses the spinner), so the full mark is not used in the web UI.
- **Checked:** `npm run build` and `vitest run` (116 tests) pass on Node 24; sign-in compared with the design in a browser (dark). Light theme: the favicon's ring switches by `prefers-color-scheme`; the app's own light theme was not compared.

## 2026-12-17 — New logo: Ordered anarchy (ADR-109)

- **Decided:** ADR-109, accepted by the owner: the logo is an ember M breaking out of a steel gear ring that drives two small rust gears; a small mark without the gears is used at 32 px and below.
- **Changed:** `docs/brand/assets/`: the mark (dark, one-ink dark and light), both lockups, the banner and Rivet with the banner are redrawn; `machinarchy-mark-on-light.svg` and `machinarchy-mark-small.svg` are new. `docs/brand/README.md` ("The marks") and `docs/brand/assets/README.md` describe them.
- **Changed too:** `docs/brand/components/bundle.js`: Rivet's banner carries the new sign (the same change as in the Machinarchy design system, which also has the new logo files and notes).
- **Changed too:** `docs/design/`: the web UI design file (version `1797515628-3a3c`) exported again: all 66 pictures show the new logo (the small mark in the top bar, sign-in, invite and phone views; the full mark on the loading screen; the new sign on Rivet's banner); `machinarchy-mark-small.svg` added to its assets.
- **Not changed:** the web UI (roadmap 101.2c).
- **Checked:** every new file rendered on dark and light and at 16 and 32 px.

## 2026-12-17 — Approvals cards name their kind; subtitle as in the design (101.3, fifteenth part)

- **Changed:** `Approvals.tsx`: each card's label reads "Run · waiting for you", "Rollout · …", "Workflow · …" or "Enforcement · …"; the subtitle reads "Runs, rollouts, workflow steps and enforcement that need a second person. N are waiting. Nothing runs until someone says yes." `approvals.test.tsx` updated.
- **Not done:** tabs, "Decided" list, plain-words card titles, "See the plan/workflow run/assignment" links (the web has no such pages), 390 px, light theme; not compared in a browser.
- **Tests:** `npx vitest run` (116 pass) and `tsc --noEmit` in `web` (Node 24). ESLint not run (no config for this ESLint version).

## 2026-12-17 — Run approval card says who asked and what it targets (101.3, fourteenth part)

- **Changed:** `run/Approval.tsx`: the host line reads "Targets, N hosts: …" and starts with "Asked by you · " when the viewer started the run; `approvals.test.tsx` checks both.
- **Not done:** naming another requester (the API gives only a user id), tabs, "Decided" list, plain-words card title, 390 px, light theme; not compared in a browser.
- **Tests:** `npx vitest run` (116 pass before the new assertion) and `tsc --noEmit` in `web` (Node 24).

## 2026-12-17 — Approvals empty state reads as in the design (101.3, thirteenth part)

- **Changed:** `Approvals.tsx`: the empty state is titled "Nothing waiting" with "The machines are behaving." and the design's explanation; `approvals.test.tsx` updated.
- **Not done:** the robot-and-flag picture, "See what was decided" link (no list of decided approvals), tabs, 390 px, light theme; not compared in a browser.
- **Tests:** `npx vitest run` and `tsc --noEmit` in `web` (Node 24).

## 2026-12-17 — Approve buttons say what they approve (101.3, twelfth part)

- **Changed:** the Approvals cards' main button is "Approve run" (a held run), "Approve changes" (a held apply), "Approve canary" (stage 1 of a two-stage rollout) or "Approve rollout", and "Approve step" (workflow), as in `ApprovalsAll`. `Approval.tsx`, `RolloutApproval.tsx`, `WorkflowApproval.tsx`; `approvals.test.tsx` updated to the new names.
- **Not done:** Waiting/Your requests/Decided tabs, "Asked by / Targets" line, plain-word card titles, Approvals at 390 px, light theme; not compared in a browser.
- **Tests:** `npx vitest run` in `web` (116 pass) and `tsc --noEmit` (Node 24). `make fmt` not run.

## 2026-12-17 — Run drawer lists the hosts it will run on (101.3, eleventh part)

- **Changed:** `run/shared.tsx` `HostPicker`: under the host chips, a "Will run on N hosts" table with each host's state lamp and Agent/SSH tag (shared by the Template and Program tabs). `styles.css`: `.will-run`. Test added in `live.test.tsx`.
- **Not done:** the design's "Will run on 3 of 4 hosts" count of skipped hosts, "Skipped: key not checked" with "Check the key", "checked just now", template cards, "More options" fold, "Ask for approval" button, policy notice; not compared in a browser.
- **Tests:** `npm --prefix web test` (116 pass), `tsc --noEmit` and `vite build` (Node 24); `make fmt` run.

## 2026-12-17 — Approvals run card gets "View details" (101.3, tenth part)

- **Changed:** `Approvals.tsx`: a waiting run's card ends with a "View details" link to its run page. Test added in `approvals.test.tsx`.
- **Not done:** "Asked by / Targets" line (the API gives only a user id), "Approve run" / "Approve batch" labels, plain-words titles, tabs, Decided list, 390 px, light theme; not compared in a browser.
- **Tests:** `npm --prefix web test` (116 pass), `tsc --noEmit` and `vite build` (Node 24); `make fmt` run.

## 2026-12-17 — ⌘K search matches the design in part (101.3, ninth part)

- **Changed:** `Palette.tsx`: results are grouped under "Hosts" and "Pages"; a host row shows its first labels and its state lamp; a footer gives the keys (↑ ↓ Enter Esc). The page list was Hosts, Configuration, Automation, Settings, which since 101.2b open "Not found"; it is now Hosts, Runs, Approvals (pages that exist). `styles.css`: `.palette-group`, `.palette-foot`.
- **Not done:** Groups and Actions sections ("Run a template on role=web", "See approvals waiting for you"), Tab to act, the Esc badge in the field, matching `role=web` as a host filter; not compared in a browser or in light theme; no screenshots saved.
- **Tests:** `npm --prefix web test` (115 pass), `tsc --noEmit` and `vite build` (Node 24); new test for groups, labels, lamp and hidden pages.

## 2026-12-17 — Bell opens a "Needs you" menu (101.3, eighth part)

- **Changed:** `Frame.tsx`: the bell opens a menu, as the design's Inbox does, instead of navigating. It lists waiting runs (task), a line for other waiting approvals, hosts that wait for a key check (link to the host), and "See all approvals". Count in the title; "Nothing is waiting for you." at 0. `styles.css`: `.bell-menu`, `.bell-item`.
- **Not done:** Approve/Reject buttons inside the menu, "Mark all seen" and the "Earlier" list (no API for seen state or decided runs); not compared in a browser or in light theme.
- **Tests:** `npm --prefix web test` (114 pass), `tsc --noEmit` and `vite build` (Node 24); the bell test now opens the menu and follows its links.

## 2026-12-17 — Approvals page matches the design in part (101.3, seventh part)

- **Changed:** `Approvals.tsx` has the design's subtitle (count of changes waiting), the "You can't approve your own requests." note, and a "Waiting for you" label on every card.
- **Not done:** the three tabs and "Decided today" (no API list of decided approvals), plain-words card titles, "Asked by / Targets", "Approve run/batch" labels, "View details", phone width, light theme; no browser run. Listed in `design-parity.md`. Bell, ⌘K and light theme still open in 101.3.
- **Tests:** `npm --prefix web test` (114 pass) and `tsc --noEmit` (Node 24); new test.

## 2026-12-17 — Run drawer footer matches the design (101.3, sixth part)

- **Changed:** both Run drawer tabs end in a pinned footer: **Copy CLI command** (left; the CLI line is no longer printed in the body), **Cancel** and the main "Run on N hosts" button. `SubmitBar` takes optional `cli` and `onCancel`.
- **Not done:** template cards, host table, "More options", "Ask for approval" label, allowed-program picker, policy notice, Starting state; no browser run or light theme. Approvals, bell, ⌘K and light theme still open in 101.3.
- **Tests:** `npm --prefix web test` and `tsc --noEmit` (Node 24); new footer test.

## 2026-12-17 — Run drawer shell matches the design in part (101.3, fifth screen)

- **Changed:** the Run panel is titled "Run on hosts" (its dialog name too), its tabs read Template and Program and are drawn as a segmented control. Tests and `docs/user/web-ui.md` follow the new names.
- **Not done:** template cards, host table with per-host state, "More options", footer with Copy CLI command and Cancel, "Ask for approval" button, allowed-program picker, policy notice: listed in `design-parity.md`. No browser run or light theme. Approvals, bell, ⌘K and light theme are still open in 101.3.
- **Tests:** `npm --prefix web test` (112 pass), `tsc --noEmit` (Node 24).

## 2026-12-17 — A run page matches the design in part (101.3, fourth screen)

- **Changed:** `RunPage.tsx` gets a "Runs / id" breadcrumb, a title from the command when the spec carries it (else the id), a result bar (one segment per host), a "What failed" banner with **Jump to error** (first failed host, exit code or error class), **Copy CLI** (`machinarchy run ID`) and **Run again** (opens the Run panel on the same hosts; the command is not prefilled). **Retry failed hosts** is now the page's one orange button.
- **Not done:** host list beside the output, "What ran" panel and timeline, plain-words failure text, "Approved by", Copy output, and the app's own failure message (the API has none): listed in `design-parity.md`. No browser run, screenshot or light theme. Rest of 101.3 (Run drawer, Approvals, bell, ⌘K, light) is still open.
- **Docs:** `docs/developer/design-parity.md`.
- **Tests:** `npm --prefix web test` (112 pass, two new), `tsc --noEmit` (Node 24).

## 2026-12-17 — Runs page matches the design (101.3, third screen)

- **Changed:** `Runs.tsx` gets a subtitle, All/Running/Waiting/Failed chips with counts (over the loaded runs), **Run on hosts** (opens the Run panel), a Result column and an amber edge on runs waiting for approval.
- **Not done:** "Started by me", Who, Took and plain-words titles need API fields the list lacks; listed in `design-parity.md`. No browser run, screenshot or light theme. Rest of 101.3 (a run, Run drawer, Approvals, bell, ⌘K, light) is still open.
- **Docs:** `docs/developer/design-parity.md`.
- **Tests:** `npm --prefix web test` (110 pass, one new), `tsc --noEmit` (Node 24); `go test ./docs/...` pass.

## 2026-12-17 — Host detail matches the design (101.3, second screen)

- **Changed:** `HostDetail.tsx` shows an Agent/SSH badge, label chips, a grid of tiles (System, Kernel, CPU, Memory, Disk /, Address, Reached, Last seen) instead of the "About" card, **Check now** (`POST /hosts/:id/check`) beside **Run a template** (was "Run on this host"). `via()` moved from `Hosts.tsx` to `status.ts`.
- **Not done:** tabs, "Configurations on this host", "What changed lately", a second disk tile and the agent version (no API or K6); listed in `design-parity.md`. Conditions and the CLI line stay. No browser run, screenshot or light theme. Rest of 101.3 (Runs, a run, Run drawer, Approvals, bell, ⌘K, light) is still open.
- **Docs:** `docs/user/web-ui.md`, `docs/developer/design-parity.md`.
- **Tests:** `npm --prefix web test` (109 pass, one new), `tsc --noEmit`; run with Node 24.

## 2026-12-17 — Hosts page matches the design (101.3, first screen)

- **Changed:** `Hosts.tsx` gets the "Needs you" panel (a host waiting for a key check shows **Check the key**, opening the existing key dialog, and **Not now**; an unreachable host shows **Test connection**, `POST /hosts/:id/check`), a Via column (Agent or SSH), Agent and SSH filter chips, a subtitle with the last check, and the sort hint. `frame.test.tsx` subtitle match updated; one new test in `hosts.test.tsx`.
- **Limit:** Via is inferred from the host's address, because the API has no connector field; the access profile decides it on the server.
- **Not done:** "What can cause this?", "Add to group", the row menu, "Show all" footer and the wider card are listed in `design-parity.md`. No browser run or screenshot beside the design; light theme not checked. Rest of 101.3 (Host detail, Runs, a run, …) is still open.
- **Docs:** `docs/user/web-ui.md`, `docs/developer/design-parity.md`.
- **Tests:** `npm --prefix web test` (108 pass), `tsc --noEmit`. `make fmt` ran (no changes); `go test ./docs/...` run.

## 2026-12-17 — Remove the "Coming soon" page (101.2b)

- **Changed:** `ComingSoon.tsx` is deleted. The top bar shows only Operate until Configuration, Automation and Settings have pages (K6, K7); `/configuration`, `/automation`, `/settings` and any unknown address show the new `NotFound` page (design "Page not found") inside the Operate frame; `docs/user/web-ui.md` and the parity table updated. `docs/README.md` now links the parity page (101.1 left it unlinked, so `go test ./docs/...` failed; it passes now).
- **Tests:** `npm --prefix web test` (107 pass), `npm --prefix web run build`; Not found seen in the browser at `/settings` against a mock API. Light theme and a screenshot beside the design were not done.

## 2026-12-17 — Shared top bar and sidebar match the design (101.2)

- **Changed:** the bell's count is solid yellow with dark text (was a soft yellow with an outline); the environment pill names the only environment when there is one; the sidebar's Approvals item shows its waiting count (a yellow number on the icon when collapsed). New `--on-ember` use for text on yellow; no raw colours.
- **Not changed, with reason:** the Configuration tab count needs the Configuration pages (K6). Buttons, chips, tables, dialogs and drawers were read against the shared parts but not otherwise compared: those are checked per screen in 101.3.
- **Docs:** the two shared rows in `docs/developer/design-parity.md` now say `matches`.
- **Tests:** `npm --prefix web test` (103 pass, one new for the pill), `npm --prefix web run build`. Compared by eye in the browser at 1280 px, dark, against a mock API; no screenshots were saved under `web/test-shots/`. Go tests, light theme and the collapsed sidebar were not run.

## 2026-12-17 — Design parity table (101.1)

- **Added:** `docs/developer/design-parity.md`: one row per design screen with the app route, a status and the differences found, plus the pages the app has that the design has no screen for.
- **Checked by eye:** Hosts, Host detail, Runs, a run and Page not found, dark, 1280 px, against a mock API. They differ from the design (missing Needs you panel, filters, host tabs, result bar and panels). All other rows are `not checked`: light theme, Approvals at 390 px, drawer, dialogs and empty states were not compared.
- **Tests:** `GOWORK=off go test ./docs/...`. No web code changed.

## 2026-12-17 — Component notes for the web UI

- **Added:** `docs/brand/components/`: notes for Button, StatusLamp, HostRow, Flag, Count, CommandPreview and ApprovalBanner, copied from the design system, and listed in its README. Before this only Rivet, EmptyState and Spinner had notes.
- **Why:** Phase 101 rebuilds these parts to match the design; the notes say how each one is used (one main button per page, words beside every lamp, "shell off" on every command).
- **Changed:** `README.md` shows Rivet with the banner at the top, as the brand book says, and its License section says the name, logo and mascot are not covered by the MIT license.
- **Not changed:** no code; `tokens.css` and the component bundle already match the design system.

## 2026-12-17 — ADR-108 accepted (100.2)

- **Decided:** the owner accepted ADR-108 (generated SSH keys for access profiles) as written; rotation's first step is a `generateKey` flag on `rotate-credential`. Nothing is implemented yet.
- **Checked:** `go test ./docs/`.

## 2026-12-17 — Web UI design exported into the repository

- **Added:** `docs/design/`: the web UI design file (version `1797466606-c39b`) as a picture and the source of each of its 66 screens, including Add host as a page of numbered steps (SSH, new key for 100.4, agent; the short dialog stays for more SSH hosts), the read-only Configuration (K6) and Automation (K7) pages with CLI commands in place of write buttons, and five new ones for pages built without a design (retry failed hosts, a run waiting for approval, a rejected or expired run, a retry run with output limits, and every kind of approval), the pictures it uses, and a README with the rules (never edit by hand, export again; nothing is imported into `web/`), how to check a screen and an index of screens. Linked from `docs/README.md`.
- **Why:** the UI drifted from the design because the design file is private and could not be read while building. Phase 101 in the plan uses this copy to make the built screens match.
- **Not changed:** no code.
- **Checks:** not run here (no Go in this shell); run `GOWORK=off go test ./docs/...` after `git add docs/design`.

## 2026-12-17 — ADR-108 proposed: generated SSH keys for access profiles (100.1)

- **Proposed, not accepted or implemented:** ADR-108, for the server to generate an access profile's ed25519 key, keep the private half only as a secret and show the public half with an install command; rotation in two steps. Would amend ADR-102 §2 and ADR-083 §3.
- **Checked:** `go test ./docs/`.

## 2026-12-17 — Web UI: Hosts page and frame as designed (92.6)

- **Changed:** Add host is in the Hosts header, also with no hosts; the empty card (880 px at most, centred) has Add host as its primary button, **Install an agent** (shows the CLI command) and the `hosts add` command with Copy. The sidebar hides its sub-views with no hosts, shows no count of 0, and takes the design's active row, Runs and Approvals icons and a foot with server readiness, release and Collapse `[`; collapsed, a dot on Hosts stands for the sub-views. The environment select is a pill with a lamp (lit for a protected environment).
- **Dev server:** Vite now also proxies `/healthz`.
- **Checked:** `npm --prefix web test` (72 tests), `tsc --noEmit`, `npm run build`, `go test ./...`; a browser run against a mock API at 1280 and 2560 px. Not run against a real server.

## 2026-12-17 — Web UI: sign-in page as designed (92.5)

- **Changed:** sign-in has two halves: the wordmark, Rivet with the banner and the two brand lines, and the form, with the server's host and hints for invitations and `machinarchy login`. Quiet mode hides Rivet and the two lines; under 900 px only the wordmark and the form show. A failed sign-in is plain text under the fields.
- **Added:** Rivet's `banner` pose, coloured from the brand tokens (`web/src/components/Rivet.tsx`).
- **Checked:** `npm --prefix web test` (63 tests), `tsc --noEmit`, `npm run build`, `go test ./...`; a browser run of the built UI against a mock API (dark, light, narrow, failed sign-in). Not run against a real server.

## 2026-12-17 — Web UI: approve rollouts (96.6)

- **Added:** Approvals lists rollouts waiting for a decision and approves or rejects the stage they wait for; the bell counts them. Hosts by batch, each item's desired state and what the plan observed are shown first; approval is disabled when the plan no longer covers them. No server change.
- **Limits:** a rollout read names only who started or last resumed it, so whoever created a rollout that someone else resumed sees enabled buttons and the server refuses the decision.
- **Checked:** `npm --prefix web test`, `npm --prefix web run build`, `make fmt-check lint build test`; at phone width, a second owner approved both stages of a canary rollout to two systemd containers over SSH and it completed. The audit events were not read, and PostgreSQL, RabbitMQ and the race detector were not run.

## 2026-12-17 — List rollouts through the API and CLI (96.5)

- **Added:** `GET /api/v1/managed/config-rollouts` (`state`, `cursor`, `limit`), newest first, and `assignments rollout list [--state STATE]`, so that a rollout waiting for approval can be found without its ID. Summaries count Hosts and name none; same permissions as reading one rollout. No migration. ADR-107 records it and amends ADR-102.
- **Not yet:** the plan and apply lists, and rollout approval in the web UI.
- **Checked:** `make fmt-check lint build test`; `make test-postgres`.

## 2026-12-17 — Web UI: approve workflow runs and enforcement (96.3)

- **Changed:** Approvals also lists workflow runs waiting for approval (approve or reject, before the first step or at an approval step) and enforce assignments whose approval is missing or outdated (approve only). What would run or be enforced is shown first; the bell counts them. No server change.
- **Limits:** there is no list route for waiting runs, so the page reads at most 50 workflows (newest 100 runs of each) and 50 enforce assignments, one request at a time, every minute, and says when it did not check everything.
- **Checked:** web tests and build; `make fmt-check lint build test`. In a browser against a local server, a second owner approved a workflow run and an enforcement (the latter at phone width); both audit events were written.
- **Not run:** PostgreSQL/RabbitMQ tests. In the browser, not an `approval` step or an `apply` step (covered by web tests only).

## 2026-12-16 — Web UI: the bell counts approvals; approve from a phone (96.2)

- **Changed:** the "Needs you" bell counts waiting approvals together with Hosts that need you (key checks among them); it opens Approvals when something waits there, which links to those Hosts.
- **Changed:** at 720 px and narrower the top bar is one row (search is its icon), the four tabs show without icons and the sidebar has no collapse button. No server change.
- **Checked:** web tests and build; `make fmt-check lint`; docs tests. By hand at 390 px against a local server and a systemd test host: a second owner approved a held apply in the browser, the file changed, and its `operation.approved` audit event matched a CLI approval's.
- **Not covered:** the Hosts table is still wider than a phone's screen.

## 2026-12-16 — Web UI: approve held runs and applies (96.1)

- **Added:** the Approvals page and the waiting run's page show what a held run or apply would do (program and arguments, or items with desired state and the plan's observed changes, and target Hosts) with Approve and Reject, through the existing approve/reject, provenance and plan routes. No server change.
- **Security:** only an owner who did not start it can decide (the server enforces this); Approve stays disabled until the whole change is shown; control and formatting characters are spelled out and Host text is rendered as text.
- **Not covered:** the bell and phone layout (96.2); workflow, enforcement and rollout approvals (96.3, 96.6).

## 2026-12-16 — Web UI: review fixes for the first-check pages (95)

- **Security:** the key check now asks for the last 8 characters of each fingerprint (was 6) and hides them in the key the server saw, so they cannot be typed from the page. Host names are quoted in the CLI commands the Host page and setup guide show.
- **Fixed:** the setup guide claimed "Your first run succeeded" after any success and counted a failed run as step 3; a success after a failed run is now noticed when the run is submitted from the drawer or retried.
- **Tests and docs:** added cases for a Host or its keys changing during the comparison and for the Copy button; updated the web UI page and the ADR-102 index row. Checked: `npm test`, `tsc --noEmit`, docs tests. Not checked in a browser.

## 2026-12-16 — Web UI: check a host key and first success (95.2)

- **Added:** an owner can approve a Host's first SSH keys in the UI by typing the last 6 characters of each fingerprint the server saw, through the existing `POST /hosts/:id/trust` with the reviewed generation and fingerprints (protected environments are confirmed by name). The first successful run is marked; the empty Runs page follows the calm-moment rules, and Quiet mode hides Rivet and the friendly lines.
- **Security:** the UI never sends `replace`: a changed key stays fail-closed and only `hosts trust --replace` changes it. A malformed fingerprint cannot be trusted, and a Host that changes during the comparison restarts it. No server change.
- **Changed:** the Host page no longer suggests `hosts trust` for every Host that needs attention, only for key problems.

## 2026-12-16 — Web UI: Start here and Add a host (95.1)

- **Added:** an owner can add a Host in the UI (name, address, access profile, labels, current environment) and is shown the Host check's Ready reason, with **Test again**. A server with no Hosts opens on a three-step **Start here** guide; it can be skipped and is reachable from the account menu.
- **Changed:** the disabled "Add host" and setup guide on "No hosts yet" are on. Operators and Readers see it disabled with who can add, because the server lets only an owner bind an access profile. Access profiles and host key approval stay CLI commands the page shows.
- **Not built:** the design's demo hosts, "Invite a teammate" step, per-step Skip and connection options have no endpoint or belong to later phases.

## 2026-12-16 — Web UI: retry a run's failed hosts (94.3)

- **Added:** **Retry failed hosts** on the run page. It previews the command and Hosts, then starts a new run on the failed and timed-out Hosts only; `Lost`, `Interrupted`, cancelled and no-longer-managed Hosts are listed and left out. It is disabled for a Reader. Each of the two runs links the other.
- **Added:** `GET /api/v1/managed/operations?retryOf=ID` lists a run's retries. Migration 47 adds `operations.retry_of` and a partial index, because `retryOf` was only in the sealed spec. Retries made before the migration are not listed on the old run.
- **Checks:** `make fmt-check tidy-check vet lint test-race test-postgres vuln shellcheck test-hooks test-web` passed; `gosec` passed with `-exclude-dir=.claude` (a stray worktree there fails `make gosec`). Retried a failed run in a browser against a local server with two SSH hosts; the Reader state was tested in `npm test` only.

## 2026-12-16 — A retry run records which run it retries (94.2)

- **Added:** optional `retryOf` on `POST /api/v1/managed/operations`, returned in the run's `spec` and recorded as `retry_of` in the `operation.created` audit event; `run --retry-failed` sends it. The server accepts it only for a finished run of the same workspace, with the same program or capability input, on hosts of that run that did not succeed. It grants nothing and needs no migration (it is in the sealed spec). Against an older server, which refuses the unknown field, the CLI sends the run again without it and warns.
- **Not done:** the web UI's "Retry failed hosts" (94.3).
- **Checks:** `make fmt-check lint build test` with Node 24 and `make test-postgres` passed, and `TestRetryOf` also passed on PostgreSQL. Not run: a real older server (the CLI fallback is tested against a fake), e2e and HA.

## 2026-12-16 — Web UI: Runs list and run page (94.1)

- **Added:** `/runs` lists runs newest first with a host count per state and older pages on request; `/runs/:id` shows each host's state, exit code and output apart, live over `GET /operations/:id/events`, with cancel for operators and owners. The Run drawer links to the run's page. No server or API change: the stream already carries each host's output, so the page does not call the per-target output endpoint.
- **Not done:** retry failed hosts (94.2). The list does not follow the environment picker, because the API has no such filter.
- **Checks:** `npm --prefix web test` (27 tests), `make web` (typecheck and build) with Node 24, and `go test ./docs/...` passed. By hand in a browser against a local server with two SSH containers (executor built from the agent repository): the list, a partly failed run, and output of a running run arriving without a reload. The reader view was tested in jsdom only. `make lint test test-postgres`, HA and e2e were not run; no Go code changed.

## 2026-12-16 — Run templates in the web Run drawer (93.4)

- **Added:** the Run drawer offers templates first: parameter boxes, the template's default Hosts (previewed and held to their hash) or chosen ones, the revision shown is the one run, and the started run names the template and revision. Readers see names and descriptions with the button disabled and who can run.
- **Changed:** ADR-106 is indexed as Implemented; the web UI user page covers templates.
- **Checks:** `fmt-check tidy-check vet lint test-race test-postgres vuln shellcheck test-hooks build smoke` and `npm --prefix web test` passed (`GOWORK=off`, Node 24). `make gosec` failed only on files in local worktrees under `.claude/`; gosec with that folder excluded passed. By hand on a local server: a run started from a template in the browser recorded its name and revision on the Operation and `operation.created`; it failed as expected without executor builds. The reader view was tested in jsdom only. HA, soak, the agent and root-executor e2e, and a run on a real Host were not run.

## 2026-12-16 — Run templates: server, API and CLI (93.3)

- **Added:** run templates (ADR-106): numbered immutable revisions, migration `000046` (additive, SQLite and PostgreSQL, definitions sealed and included in key rewrap), `/api/v1/managed/run-templates`, `template` in place of `task` on `POST /managed/operations`, audit `run_template.created|published|deleted`, and the template ID, name and revision on the Operation and its `operation.created` event.
- **Added:** `machinarchy templates` and `machinarchy run --template NAME --param K=V`.
- **Not done:** the web Run drawer (93.4). `run --retry-failed` of a templated run does not record the template.
- **Checks:** `make fmt-check lint build test test-postgres` passed with `GOWORK=off` (build with Node 24). `make security`, the race detector, HA, e2e and a run against a real Host were not run.

## 2026-12-16 — ADR-106 accepted (93.2)

- **Decided:** the owner accepted ADR-106 with its proposed answers, so stage K D18 is (a): run templates are a server resource. The vision and ADR index say so. Nothing is implemented.
- **Checks:** `GOWORK=off go test ./docs/...` passed. No code changed.

## 2026-12-16 — Run template ADR proposed (93.1)

- **Added:** ADR-106 (Proposed, not accepted), a draft answer to stage K D18: a run template is a server resource with numbered revisions that fills in a run and grants no permission. Nothing is implemented.
- **Checks:** `GOWORK=off go test ./docs/...` passed. No code changed.

## 2026-12-16 — K1 review fixes

- **Fixed:** a failed refetch keeps the page (a `/me` blip no longer closes the Run drawer; lists and Host pages keep their data), a refused hosts stream is opened again, "Run on this host" works outside the picked environment, and Escape works after a run is submitted.
- **Tests:** stored run output reaches operators and owners, not readers; web tests for both event streams and the failures above.
- **Build and CI:** npm in Dependabot, `make audit-web` in CI, and the Node version is checked on every UI target.
- **Docs:** ADR-105 marked implemented; the release workflow needs no Node (it builds only the CLI).
- **Checks:** `make fmt-check lint build test test-web shellcheck test-hooks` and `make audit-web` passed; a browser run against a local server covered the environment and Escape fixes (the submit reply was stubbed). HA tests, `make security` and the image build not run.

## 2026-12-16 — Loading, empty and error states in the web UI (92.4)

- **Added:** `web/src` gear Spinner (always with words), grey shapes after 300 ms, a "No hosts yet" screen (Rivet with the wrench, a CLI command with Copy, "Add host" and the setup guide disabled until K4), a "Server not reachable" page that retries every 10 s, plain errors with Retry, and "No host matches" with Clear filter.
- **Added:** Quiet mode in the account menu (kept per browser): hides Rivet and friendly lines and stops animations.
- **Ported:** only Rivet's wrench pose, coloured from `tokens.css`. The empty-state command is `hosts add web-01 10.0.1.1`; the design's `--address` flag does not exist.
- **Not done:** the design page's "taking longer than usual" card, starting-run state, "Copy error details" and filter suggestions.
- **Checks:** `tsc --noEmit`, `npm --prefix web test` (13 tests), `GOWORK=off go test ./docs/...`, `go test ./...`, and a browser look at the states against a stand-in API, not a real server. `make test-postgres` not run (no Go changes).

## 2026-12-16 — Loading, empty and error states in the brand book

- **Docs:** `docs/brand/README.md` gains rules for loading, empty and error states, and lists `docs/brand/components/`.
- **Added:** `docs/brand/components/`: the design system's component code (Rivet, EmptyState, Spinner, lamps) with notes, as a reference for `web/src`.
- **Design:** the web UI design file has a new page, "Loading and empty": starting up, server not reachable, Hosts and Host detail loading, no hosts after the guide is skipped, filter matches nothing, host failed to load, and the Run drawer while a run starts.
- **Not changed:** no code.
- **Checks:** `GOWORK=off go test ./docs/...`, run later on the same day.

## 2026-12-16 — Document the web UI (92.2)

- **Added:** `docs/user/web-ui.md` (sign in, find a Host, run a program, limits of this version), linked from `docs/README.md`.
- **Docs:** `getting-started.md` covers building the UI, `make web-dev` and getting the pinned executor builds for `MACHINARCHY_EXECUTOR_DIR`; `prerequisites.md` lists Node.js 22.12+. `docs/brand/README.md` no longer says components start at K4.
- **Checks:** `GOWORK=off go test ./docs/...` passed. The executor download commands were not run.

## 2026-12-16 — Verify the K1 slice (92.1)

- **Fixed:** the Run drawer disabled its button for a role `viewer` that does not exist, so a `reader` got an enabled button (the server still refused the run). It now enables only for `owner` and `operator`.
- **Added:** tests that event streams end ahead of the request deadline and when the server stops, and that a reader cannot press Run.
- **Docs:** ADR-105's header now says Accepted, as the index does.
- **Checks:** `make fmt-check lint build`, `npm --prefix web test` (6 tests), `make test test-postgres` passed. By hand in a browser on a `make build` binary with `MACHINARCHY_EXECUTOR_DIR` set: sign-in, host page, `uptime` on an SSH container with its output shown. HA and e2e not run.

## 2026-12-16 — Draft stage K (web UI) in the product vision

- **Docs:** `docs/product/product-vision.md` §5 gains stage K: phases K1–K8 with scope, exit checks and dependencies, a starting point, and owner decisions on run templates (D18), an MCP server (D19) and which editing forms come first (D20). Header and §5 intro mention stage K; stage I's "Interfaces" no longer lists the web UI.
- **Why:** ADR-102 to ADR-105 decide stage K and cite K1–K4 and K8, but the vision had no stage K, so `/roadmap` could not plan it.
- **Limits:** the earlier stage K draft (screens-per-phase table, D18–D25) is not in the repository. K1, K2 (run templates), K3 (run output), the K4 exit check and K8 (editing) follow the ADRs; K5–K7 and D18–D20 are proposals to review, and their numbers may differ from that draft. `docs/brand/README.md` says components start at K4, which this draft does not follow (K1 builds them).
- **Accepted:** the owner accepted stage K as drafted on 2026-12-16; the stage heading says so. D18–D20 stay open (D18 gates K2, D20 gates K8).
- **Not changed:** no code.
- **Checks:** `GOWORK=off go test ./docs/...` passed.

## 2026-12-16 — Web UI thin slice (stage K1) and ADR-105

- **Added:** `web/` (React, TypeScript, Vite): sign-in, app frame, Hosts list, Host detail and a Run drawer with live output; other tabs say "Coming soon". Embedded with `go:embed` and served by the API listener with its own content security policy.
- **Added:** Server-Sent Events `GET /api/v1/managed/hosts/events` and `GET /api/v1/managed/operations/{id}/events`; streams end within the request deadline and on shutdown.
- **Build:** `make build` builds the UI first (Node 22.12+); `make web`, `test-web`, `web-dev`; a Node stage in the `Dockerfile`; Node and web tests in CI.
- **Docs:** ADR-105, API spec regenerated.
- **Fixed after browser testing:** a refused or timed-out connection now shows "Can't connect"; the account menu closes on Escape and outside clicks; the Hosts sidebar entry stays selected on a Host page; command output no longer wraps; a missing executor is explained in the Run drawer.
- **Limits:** the server needs `MACHINARCHY_EXECUTOR_DIR` (set in the image) to run programs on SSH Hosts; a bare `make build` binary has none. `docs/developer` and user docs not updated.
- **Checks:** `npm test` (5 tests), `GOWORK=off go test ./...`, `make build`, `make fmt-check` and `make lint` passed; a Docker image build passed before the web-only fixes. Tried in a browser against a throwaway SQLite server and SSH container: sign-in, Hosts list, Host detail, a run with live output, light and dark. `test-postgres`, HA and e2e not run.

## 2026-12-16 — Web UI decisions for stage K (ADR-102, ADR-103, ADR-104)

- **Added:** three accepted ADRs from the stage K design. ADR-102 (D26): the first UI release is read-mostly plus five actions (add a host, check its key, start a run, follow its output, approve). ADR-103 (D27): top tabs with a collapsible section sidebar, and one job per colour (orange brand and main button, purple selection, blue links and focus, yellow needs you, grey-green done, warm iron greys). ADR-104 (D28): no workspace picker until a server has several workspaces.
- **Docs:** rows added to `docs/adr/README.md`.
- **Not changed:** no code; D18–D25 (run templates, MCP, UI stack) are still open.
- **Checks:** `go test ./docs/` not run here (no Go in this environment).

## 2026-12-16 — Brand colours: roles, warm iron and purple selection

- **Changed:** `docs/brand/tokens.json` and `tokens.css` match the design system again. Orange (`ember`) is only the brand and the main button. Greys are warm iron instead of navy. New `select` and `select-soft` (purple) mark what you picked; `accent` (blue) stays for links, focus and working; `attention` is yellow (needs you); `done` is a calm grey-green (approved, finished).
- **Docs:** `docs/brand/README.md` has a colour-role table, the quiet top-bar Run button, the lamp and gear motion, and where Rivet may appear (calm moments only, with a Quiet mode); links to the design system and the web UI design file.
- **Not changed:** no code, no assets.
- **Checks:** both token files are byte-for-byte the design system's; README links point at existing files. `go test ./docs/...` not run here.

## 2026-12-15 — `make test-postgres` needs only Docker

- **Changed:** `scripts/db/test-postgres.sh` now writes `pg_dump` and `pg_restore` wrappers that run the tools inside the PostgreSQL container (`docker exec -i`, URL pointed at the container's port) and sets `MACHINARCHY_TEST_PG_BIN_DIR` to them, unless the caller already set it. `TestRestoreExercise/postgres` no longer depends on host client tools or their version.
- **Why:** a host `pg_dump` 15.1 against the PostgreSQL 16 container failed the test with a version mismatch; the target should run on any machine or CI runner with Docker alone.
- **Docs:** `CONTRIBUTING.md` and `docs/operator/maintenance.md` say the target needs only Docker; running against your own server still needs host tools.
- **Checks:** `TestRestoreExercise` passed through the script with host `pg_dump` 15.1 unused; full `make test-postgres` passed (it includes the split `store/resources` from #181); shellcheck passed. GitHub CI not run.

## 2026-12-15 — Split `store/resources` into cluster packages (91.2, part 2)

- **Changed:** `internal/store/resources` is now four sub-packages behind one facade. `core` (database handle, `DataCipher`, audit, JSON/SQL helpers, lease fence check, `InsertHostEvent`, config policy decision insert), `hosts` (Hosts, events, access profiles, groups, relationships), `operations` (Operations, agent commands, facts, packages, schedules, outbox and leases, rewrap) and `configs` (configurations, plans, rollouts, policies, workflows and runs). `resources.Store` embeds the cluster stores, so `store`, `bootstrap`, `agents` and tests keep using `resources.New`/`resources.Store` unchanged; `NewDataCipher`, `ErrUnsealedData`, `InsertHostEvent`, `AgentCommandChannel` and `HostKeysQuery` stay exported from `resources`.
- **Why:** the 1,271-line `store.go` and 38 files in one package hid which aggregates depend on which. Cycles between clusters were removed by moving shared helpers to `core`; `configs` depends on `operations` (it submits Operations and queues agent commands), never the reverse.
- **Not changed:** SQL, behavior, schema, and the public method set of `resources.Store`. Per-aggregate packages were not done (cycles); three clusters were chosen with the owner.
- **Docs:** `docs/developer/architecture.md` names the packages; two flow docs point at the moved files.
- **Checks:** `make build test` and `golangci-lint` on `internal/store/...` passed; see the commit for PostgreSQL/race results.

## 2026-12-15 — Split `store/resources/store.go` by responsibility (91.2, part 1)

- **Changed:** `internal/store/resources/store.go` (1,271 lines) is now `store.go` (Store, constructor, shared helpers), `hosts.go`, `host_events.go`, `operations.go` and `operation_values.go`. Same package, same behavior; moves only. Its entry is removed from the size-guard allow list in `internal/architecture_test.go`.
- **Why:** first step of splitting `store/resources` into cluster packages (config, operations, hosts, shared core).
- **Checks:** `go build ./...`, `go test ./internal/` passed; store tests below.

## 2026-12-15 — Layering rules on the current layout (91.1)

- **Tests:** `internal/architecture_test.go` gains `TestDomainImportsNoOtherLayer` (`domain` imports only `domain` and `platform`) and `TestUseCasePackagesImportNoAdapter` (`service`, `controlmanager`, `dispatch`, `eventing`, `jobs` import no adapter). Adapter-to-adapter and controller rules already existed. Both new rules have a reviewed-exception map by exact package pair; both are empty because the current code has no violations.
- **Not changed:** no production code, no file moves. Both rules were shown to fail on a temporary forbidden import (removed).
- **Checks:** `go test ./internal/` passed; `make build test lint` below.

## 2026-12-15 — ADR-101: stay at 0.x after stage J (90.4)

- **Added:** `docs/adr/ADR-101-stay-at-0x-after-stage-j.md` and its row in `docs/adr/README.md`; D13 in `docs/product/product-vision.md` marked decided.
- **Why:** the owner decided to stay at 0.x; the ADR states what 0.x promises (breaking changes only in minors, as `feat!` with upgrade notes; forward-only upgrades; ADR-052 stays Deferred).
- **Not changed:** no code, no version change.
- **Checks:** docs-only; `go test ./docs/...` passed.

## 2026-12-14 — J5: baselines and targets for the product measures (90.3)

- **Docs:** `docs/operator/maintenance.md` has a baseline and a proposed target for each measure in vision §8, and 500-host benchmark figures on SQLite; the vision links to it. Not measured: time to understand a failure with `explain`; the share of disruptive changes with plan, limits and gates has no production data.
- **Test:** the real-Host e2e now asserts that a second plan after a rollout reports every Host compliant, over SSH and through agents.
- **Observed, cause not investigated:** in `test/ha`, Hosts created during a burst were all reconciled 4 min after a `SIGTERM` of one Control Manager and 10 s after a `SIGKILL`.
- **Checks:** root-executor e2e (SQLite), `TestHighAvailability` with database delivery (broker partition skipped), `-bench Fleet500` (SQLite) passed; `go test ./docs`, `golangci-lint run ./test/e2e/` and `make fmt` passed. Not run: HA with NATS or RabbitMQ, the e2e on PostgreSQL, the race detector.

## 2026-12-14 — J5: 500-host benchmark, drift timing and soak (90.1)

- **Added:** `BenchmarkFleet500`; `TestScaleDrift` (`MACHINARCHY_HA_SCALE=500`); `MACHINARCHY_HA_SOAK_HOSTS` runs the soak with that many SSH hosts in detect mode and fails on a late or incomplete drift check. The stand-in executor answers `config.observe`.
- **Fixed (test):** the soak did not judge memory where `process_resident_memory_bytes` is not exported (macOS): it read 0 and always passed. It now falls back to `go_memstats_sys_bytes`.
- **Docs:** `docs/operator/maintenance.md` (500-host figures), `docs/operator/observability.md`.
- **Results (PostgreSQL, one laptop, stand-in executor):** first drift check of all 500 hosts in 1 min 30 s. A 35 min soak passed: 2087 Operations succeeded, 3 agent reconnects, 3 drift checks per assignment, longest gap 15 min 54 s, goroutines flat; memory was **not** measured in that run. A 10 min soak without the 500-host fleet measured memory and passed.
- **Known limit:** an earlier 35 min soak failed because one drift plan had 199 of 200 hosts compliant. The cause is unknown (the test did not report the host then; it does now) and it did not recur in the next run.
- **Checks:** `make test`, `make test-race`, `make lint` (changed test packages), `make vuln`, `gosec` on the stand-in executor passed. Not run: `make test-ha` scenarios, the 2 h soak (90.2), a 500-host soak that measures memory.

## 2026-12-14 — J4: upgrade note for agents enrolled before 0.38.3 (89.6)

- **Docs:** `docs/operator/upgrade-notes.md` says that a Host-bound agent enrolled before 0.38.3 keeps its agent ID as Host ID and rejects signed catalogs, how to tell, and how to re-enroll it. No code changed.
- **Why not on renewal:** `RenewResponse` has no Host ID, so sending it would need a protocol change and an agent release.
- **Confirmed by:** reading the agent: `renew` updates lease fields only, and `installCatalog` validates against the stored Host ID. Not run: an already-enrolled agent against an upgraded controller, or the re-enrollment steps on a real host.
- **Checks:** `go test` for `./internal/agentgateway` (binding tests), `./internal/store` (SQLite; its capability contract covers a new key taking over a bound Host), `./docs` and `./internal/cli/commands` passed; `make fmt` changed nothing. Not run: PostgreSQL, lint (no Go change), e2e.

## 2026-12-14 — J4: real-Host e2e on PostgreSQL in CI (89.5)

- **Changed:** the `real-hosts` job is now a matrix, `sqlite` and `postgres`. The `postgres` leg starts a PostgreSQL 16 service and requires it, so the root-executor e2e cannot fall back to SQLite there. `test/systemd/run.sh` uses no database and runs on the `sqlite` leg only. Both legs gate `ci-gate` and releases. No product or test code changed.
- **Docs:** `.github/WORKFLOWS.md`, `deployments/testing/README.md`.
- **Limits:** the matrix has not run on GitHub. The e2e check that the secret value is not stored in the clear reads the database file, so it runs on SQLite only.
- **Checks:** root-executor e2e on a local PostgreSQL 16 container passed (712 s); `make test-race` (no PostgreSQL or AMQP servers), `make lint` and `make vuln` passed. `make security` stops at `gosec` with 11 findings, all under the untracked local `.claude/worktrees/` copies, none in the repository's own files. Not run: the SQLite e2e again, a workflow linter (`actionlint` not installed).

## 2026-12-14 — Name 0.38.3 as the release with the ADR-099 and ADR-100 breaking changes

- **Changed:** `CHANGELOG.md` 0.38.3 now lists both breaking changes, and `docs/operator/upgrade-notes.md` says 0.38.3 instead of "Unreleased". Both shipped in that release through #159, whose `ci:` title kept them out of the generated notes.
- **Not done:** the v0.38.3 release page on GitHub still omits them.
- **Checks:** `go test ./docs/...`.

## 2026-12-15 — Brand: add docs/brand

- **Added:** `docs/brand/` with the brand book (`README.md`), the story behind the name (`LORE.md`), colour, type, spacing and radius tokens for dark and light themes (`tokens.json`, `tokens.css`), SVGs of the logo, lockups, mascot (Rivet), banner and flag with notes (`assets/`). `docs/README.md` links it under a new Brand section.
- **Why:** a shared brand for the README, docs and the web UI proposed as stage K; until now there was none in the repository.
- **Not changed:** no product code; the README, CLI and server do not use the brand yet. The lockup SVGs set the wordmark as live text in Chakra Petch, not outlines.
- **Checks:** text and background colour pairs checked for WCAG contrast in both themes (4.5:1 for text, 3:1 for borders, focus and status marks); orange `ember` on light surfaces is 2.4:1 and is documented as fill only. `go test ./docs` failed on links to a missing `components/`; those links were removed. `go test ./docs` passed after that. Not run: other tests.

## 2026-12-14 — Fix: a graceful stop no longer drops queued Host checks

- **Fixed:** on stop, the Host prober halted at once while the engine was still draining its queue into it, and a check finishing then had its result write cancelled. The events behind those checks were already acknowledged, so the Hosts stayed unchecked until the next periodic resync (4 min observed in `test/ha`). The prober now stops after the engine, then finishes queued and running checks within a quarter of the shutdown timeout.
- **Not changed:** a crash, or checks that do not finish in that time, are still recovered by the resync.
- **Checks:** `make test` and `make lint` passed; `-race` passed for `internal/dispatch/...`, `internal/bootstrap` and `internal/controlmanager`. The `test/ha` SIGTERM burst scenario, which stalled in 2 of 4 instrumented runs before the fix, reconciled all 120 Hosts within 45 s in 8 of 8 runs after it (one took 30 s, cause not checked). Not run: the other HA scenarios, the root-executor e2e, PostgreSQL store tests.

## 2026-12-14 — AI files: move the change log under docs/history

- **Changed:** `ChangeLogAI.md` is now `docs/history/changelog-ai/ChangeLogAI.md`. The `pre-commit` hook, the rotation script, their tests and the `CONTRIBUTING.md` link follow it. Rotated entries still go to the local `docs/ai/changelogs/`.
- **Changed:** `AGENTS.md`, `CONTRIBUTING.md`, the history index and the CI list of untested files use the new paths. The local roadmap is now `.plan/PLAN.md`, and the audit notes are kept locally in `docs/history/audit/`.
- **Checks:** `make fmt build test lint test-hooks shellcheck` and `go test ./docs` on macOS. Not run: the GitHub workflow.
- **Removed:** `.claudeignore`; Claude Code does not read it, and `.claude/settings.json` already denies the secret and data paths.

## 2026-12-14 — AI workflow: fix the command guard test in CI

- **Fixed:** CI blocked `git config --list`. The likely cause is that it is the one tested command where the guard passes a missing `awk` array element to a function, which `gawk` may reject; this is not reproduced. The key is now copied to a string first.
- **Changed:** a failing guard test now prints the guard's message.
- **Checks:** `make shellcheck test-hooks` on macOS; the guard tests on Debian with `mawk`, using a stand-in for `jq`. Not run: `gawk`, the GitHub workflow.

## 2026-12-14 — AI workflow: fix review findings in the command guard and checks

- **Fixed:** the Claude Code command guard now checks the file of an input redirection wherever it stands (`$(<.env)`, `< .env cat`), no longer takes `<<` inside quotes, comments or arithmetic as a heredoc, and ignores quotes inside comments. Each of these let a blocked command through.
- **Changed:** `.claude/settings.json` also denies the file tools `.env.development`, `.env.dev`, `.env.test`, `.env.testing`, `.env.staging`, `.env.stage`, `.env.production`, `.env.prod` and `.env.ci`. This narrows the earlier "env files except `.env.example`": the file tools are denied only the listed names, while the Bash guard blocks every `.env.*` except the example.
- **Added:** `make test-hooks` runs the four hook and rotation tests; CI and `make verify-full` run it. `make shellcheck` now also covers `.claude/hooks/` and `.githooks/`. The developer guides say so, including that the guard needs `jq`.
- **Checks:** `make shellcheck test-hooks` (97 guard cases) on macOS; the guard and rotation tests on Debian with `mawk`, using a stand-in for `jq`; `go test ./docs`. Not run: the GitHub workflow, the Git hook and gofmt tests on Linux, the deny rules in a live session, other Go tests (no Go change).

## 2026-12-14 — AI workflow: independent review before merge

- **Added:** `AGENTS.md` asks for `/review` in a fresh session before merging. The command, `.claude/commands/review.md`, is local like `/next` and `/roadmap` (git ignores it), so other clones do not have it. It reviews the branch against its base and the `PLAN.md` acceptance criteria and does not edit files.
- **Limits:** the command has not been run yet.
- **Checks:** `go test ./docs`. Not run: other tests (no code change).

## 2026-12-14 — AI workflow: shorten the change log window to 7 days

- **Changed:** `scripts/dev/rotate-changelog.sh` now moves entries older than 7 days (was 30), and the file was rotated again; it is about 186 KB. `AGENTS.md` and `CONTRIBUTING.md` say 7 days.
- **Checks:** `scripts/dev/test-rotate-changelog.sh`, `shellcheck` and `go test ./docs` passed; the log plus the local archives held the same text before and after. Not run: Linux, other Go tests (no Go change).

## 2026-12-14 — AI workflow: keep 30 days in the change log

- **Changed:** entries older than 30 days leave `ChangeLogAI.md` for monthly files under `docs/ai/changelogs/`; `docs/ai/` is in `.gitignore`. This first run moved 43 entries (26 October to 13 November 2026). `AGENTS.md` and `CONTRIBUTING.md` say so.
- **Added:** `scripts/dev/rotate-changelog.sh` does the move; `scripts/dev/test-rotate-changelog.sh` tests it.
- **Limits:** the archive exists only where the script ran (not in other clones or new worktrees); earlier commits still hold the text. Rotation is run by hand. Almost all current entries are recent, so the file shrinks only from about 694 KB to 615 KB.
- **Checks:** `scripts/dev/test-rotate-changelog.sh`, `scripts/dev/test-githooks.sh`, `shellcheck` and `go test ./docs` passed; the kept file plus the archives equalled the previous file byte for byte. Not run: Linux, other Go tests (no Go change).

## 2026-12-14 — AI workflow: enforce more repository rules automatically

- **Changed:** the `pre-commit` hook rejects a commit that does not change `ChangeLogAI.md` (merges and message-only amends excepted; `CHANGELOG_CHECK=skip` for a fixup) and one that stages `PLAN.md`, `.plan/` or `.claude/commands/`. It applies to everyone who has the hooks enabled. `CONTRIBUTING.md` says so.
- **Changed:** the Claude Code guard also blocks `git add` of everything, `git config` changes to signing and hook settings, and the changelog skip.
- **Changed:** `.claude/settings.json` asks before merge, rebase, amend, stash and commands that discard changes, denies edits to `CHANGELOG.md`, and sets `GOWORK=off` so a `go.work` outside the repository is not used.
- **Limits:** the ask rules match the usual command form only (`git -C . merge` is not matched), and `git commit -a` is not blocked.
- **Checks:** `scripts/dev/test-githooks.sh` (12 cases), `scripts/dev/test-claude-guard.sh` (75 cases) and `shellcheck` passed on macOS Bash 3.2; the settings file parses as JSON. Not run: the ask and deny rules one by one, Linux, Go tests (no Go change).

## 2026-12-14 — AI workflow: format Go files after Claude edits them

- **Added:** `.claude/hooks/gofmt-edited.sh`, a `PostToolUse` hook for Claude Code's Edit and Write tools, runs `gofmt -w` on an edited `.go` file (not under `vendor/`), so it matches `make fmt`. A file that does not parse is reported to Claude; a missing `jq` or `gofmt` is ignored. `scripts/dev/test-claude-gofmt.sh` tests it.
- **Limits:** Go files written by a shell command or a generator are not formatted; the Git pre-commit hook still rejects them.
- **Checks:** `scripts/dev/test-claude-gofmt.sh` (8 cases, macOS Bash 3.2), `shellcheck` and `scripts/dev/test-claude-guard.sh` passed; the hook formatted a throwaway file in a live session. Not run: Linux, Go tests (no Go change in the repository).

## 2026-12-14 — AI workflow: protect secrets and block dangerous commands

- **Added:** `.claude/settings.json` denies Claude Code's file tools the local secret files (env files except `.env.example`, `data/`, PEM, key and token files, `.ssh/`, `.secrets/`), denies push, hard reset, clean, recursive forced removal and the flags that skip hooks or signing, and allows the usual build, test and read-only git commands without a prompt.
- **Added:** `.claude/hooks/guard-secrets.sh` checks every Bash command for the same paths and commands, because file rules do not cover everything a shell can do; a hook that times out or cannot start blocks the command too. `scripts/dev/test-claude-guard.sh` tests it (needs `jq`).
- **Changed:** `.gitignore` tracks `.claude/settings.json` and `.claude/hooks/`; the rest of `.claude/` stays local, even where a clone's own exclude file hides the folder.
- **Limits:** a guard against mistakes, not a security boundary: a script, a Make target or a recursive search that never names a secret file can still read it. Write rules are left out because Claude Code matches file writes against Edit rules. The Claude Code sandbox is not enabled.
- **Checks:** `scripts/dev/test-claude-guard.sh` (55 cases, macOS Bash 3.2) and `shellcheck` passed; the settings file parses as JSON, and the hook blocked a probe in a live session. Not run: the permission rules one by one, Linux, Go tests (no Go change).

## 2026-12-14 — CI: fewer Dependabot runs

- **Dependabot:** minor and patch bumps are grouped into one pull request per ecosystem, and the OpenTelemetry modules into one. Major bumps and the agent protocol module stay separate. `main` requires up-to-date branches, so fewer pull requests also means fewer reruns.
- **CI:** pull requests that change only `deployments/infra.docker-compose.yml`, `release.yml` or `template-docker.yml` now skip the build, test, security, image and real-Host jobs, as documentation changes do; no pull request job used those files. The `changes` output `docs_only` is now `untested_only`. `ci-gate` is unchanged.
- **Limits:** a bad compose change or release-workflow bump is no longer seen by any pull request check (none tested it before either).
- **Checks:** the skip filter from `ci.yml` run locally against skipped and non-skipped paths, both YAML files parsed, and `go test ./docs/` passed. Not run: the workflow on GitHub, `actionlint` (not installed), Dependabot (it reads the config only from `main`).

## 2026-12-14 — J4: configuration path through the agent transport (89.4)

- **Added:** `TestPrivilegedTaskThroughTheRootExecutorService` starts a second agent systemd container and runs `testConfigurationPath` (plan, canary rollout, drift in detect mode, enforce) over the two agent Hosts, after `testLocalConvergence`. The SSH run is unchanged apart from the path now taking a name, so both runs can use one controller. Agent enrolment is shared between the two agent Hosts.
- **Limits:** SQLite only; PostgreSQL in CI is 89.5. Canary failure and the health gate are not covered.
- **Changed:** on failure, `testLocalConvergence` now prints the agent's state file (envelopes and key seed blanked) and the root executor journal; the earlier dump matched nothing.
- **Timing failure and fix:** `testLocalConvergence` (89.3a) could fail depending on wall-clock time, and so could the whole e2e. The agent ran a new catalog at once and again at its next offset slot; when both fell in one 150 s replay window the root executor refused the second as `replayed`, and the agent skipped an interval, longer than the test waits. Fixed in `machinarchy-agent` (`598bf51`, branch `ai/fix-local-run-replay-window`); until that is in the agent `main`, which CI builds, this e2e can still fail there.
- **Checks:** `golangci-lint run ./test/e2e/...` passes. Root-executor e2e (SQLite): passes with the fixed agent (692 s); with agent 9f7cbe0 it failed twice in `testLocalConvergence`. Not run: PostgreSQL, the CI workflow.

## 2026-12-12 — J4: agent-local convergence on a real agent (89.3a)

- **Added:** `test/e2e/local_convergence_test.go`, run inside the root-executor e2e on the agent systemd container: the agent is set to keep catalogs, an `enforce` assignment with `localConvergence` (300 s interval) is enforced by the controller and its catalog installed, then the agent is cut off from the controller with an iptables rule (no restart: a restarted agent blocks in registration while the controller is unreachable, which is a separate agent gap and not covered here), the file is changed, and the test waits for the agent alone to restore it. After reconnecting, the controller must show the local run with the changed item and no suspended catalog.
- **Changed:** the agent gateway now uses the bound Host resource ID as the gateway HostID (`internal/agentgateway`, `internal/domain/resource/agent.go`, `internal/store/agents`) with unit and store contract tests. The root-executor test image gets `iptables`. The call runs after the socket-count assertions because the 1 min drift checks also use the executor. `real-hosts` e2e step timeout 900 s to 1800 s for the longer run.
- **Limits:** step 89.3 is only partly done. The plan, rollout and drift path through the agent transport (needs a second agent Host) and a PostgreSQL run of the e2e are not covered.
- **Checks:** `MACHINARCHY_E2E_ROOT_EXECUTOR=1 go test ./test/e2e -run RootExecutorService` passed (572 s, SQLite); `go build ./...`, `go vet` and `go test -race` for `internal/agentgateway`, `internal/domain/...`, `internal/store/...` passed. Not run: PostgreSQL e2e, full suite, golangci-lint, the CI workflow itself.

## 2026-12-12 — J4: configuration path on real systemd Hosts over SSH (89.2)

- **Added:** `test/e2e/config_path_test.go`, run inside `TestPrivilegedTaskThroughTheRootExecutorService` (so by the `real-hosts` job): on two SSH systemd containers (pinned executor carries the tasks, root executor service changes the Hosts) it plans an assignment (nothing written), applies it as a rollout with a canary (`batchSize` 1, `canarySize` 1; one Host per batch, both succeed), changes a file by hand and waits for the periodic drift check to report `drift` while detect mode leaves it alone, then switches the assignment to `enforce` and waits for the controller to restore the file and the next check to report `compliant`.
- **Changed:** the e2e server runs with `MACHINARCHY_DRIFT_CHECK_INTERVAL=1m` (the minimum) and a second SSH Host container; the test takes about 5 minutes (was about 1.5). `.github/WORKFLOWS.md` now says `real-hosts` gates `ci-gate` and releases (stale since 89.1); `deployments/testing/README.md` lists the fourth container.
- **Limits:** a canary that fails and aborts the rollout, and the health gate, are not covered here. Only the SQLite engine ran locally; the PostgreSQL run and the agent transport are 89.3. Containers share the runner's kernel and use a stock `sshd`.
- **Checks:** `MACHINARCHY_E2E_ROOT_EXECUTOR=1 go test ./test/e2e -run RootExecutorService` passes locally (306 s, SQLite, Docker on macOS). See the commit for the others.

## 2026-12-12 — J4: `real-hosts` gates CI and releases (89.1)

- **Changed:** the agent gateway now uses the bound Host resource ID as the gateway HostID (`internal/agentgateway`, `internal/domain/resource/agent.go`, `internal/store/agents`) with unit and store contract tests. The root-executor test image gets `iptables`. The call runs after the socket-count assertions because the 1 min drift checks also use the executor. `real-hosts` is now a need of `ci-gate` and of the release job (`.github/workflows/ci.yml`). It passed on GitHub for commit 736b635 (pull request run 48883599892), including the root-executor e2e. A skipped run (docs-only, release commit) still passes the gate.
- **Limits:** containers share the runner's kernel and use a stock `sshd`; they do not prove kernel behavior or `sshd` hardening.
- **Checks:** workflow YAML parse and the GitHub run above; the gated run itself not yet seen. Local full suite not run.

## 2026-12-11 — Fix size guard failure in `internal/bootstrap/runtime.go`

- **Fixed:** `TestNoFileExceedsSizeLimit` failed in CI: `runtime.go` had grown to 1022 lines (cap 1019) through the D14–D16 steps. The read-only secret and profile binding types moved to `internal/bootstrap/bindings.go` (no behavior change); the allow-list cap for `runtime.go` is now 967.
- **Checks:** `go test ./internal/` and `./internal/bootstrap/`, `go vet`, `make lint` pass. Full race suite not run locally.

## 2026-12-11 — J3: shellcheck SC2015 in two scripts (fix for 88.1)

- **Fixed:** CI's `make shellcheck` (newer shellcheck than the local one) reported SC2015 (`A && B || C`) in `scripts/dev/bench-real-hosts.sh` and `scripts/smoke.sh` cleanup functions. They are now `if` blocks with the same behavior: errors from `down`, `kill` and `wait` are still ignored.
- **Checks:** `make shellcheck` passes locally, local shellcheck 0.11.0 did not report SC2015 before the change, so the CI run is the real check. `bash -n` on both scripts passes. `make smoke` not run.

## 2026-12-11 — J4: real systemd Hosts in CI (89.1)

- **Added:** CI job `real-hosts` (`.github/workflows/ci.yml`, D12 option a): runs `test/systemd/run.sh` (pinned executor over SSH on a systemd container) and `TestPrivilegedTaskThroughTheRootExecutorService` (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, SSH host, agent host and prepared host) on the runner's Docker, with `machinarchy-agent` checked out. Runs on pushes and pull requests unless docs-only or a release commit. `.github/WORKFLOWS.md`, `deployments/testing/README.md` and the vision text updated.
- **Not done:** it is not in `ci-gate` or the release needs until it has passed on GitHub. Containers share the runner's kernel and use a stock `sshd`, so they do not prove kernel behavior or `sshd` hardening.
- **Checks:** workflow YAML parses; not run on GitHub; `test/systemd/run.sh` passes locally (8 of 8 subtests); the root-executor e2e could not run locally: the sibling `machinarchy-agent` checkout lacks a `go.sum` entry for `golang.org/x/net@v0.64.0`, so the Linux agent does not build (agent repo, not changed). Full suite, race, HA not run.

## 2026-12-11 — J3: upgrade test from the previous release's database (88.5)

- **Added:** `TestUpgradeFromThePreviousRelease` (`internal/store/upgrade_release_test.go`). It builds the real schema of the previous release (the embedded migrations up to `previousReleaseSchema` = 45, v0.38.2's last), writes a user, membership, Host and Operation with SQL valid at that schema, opens the store with this build, and checks the data is served and that new Hosts and users can be created. SQLite always; PostgreSQL with `MACHINARCHY_TEST_POSTGRES_URL` (`make test-postgres`). Raise `previousReleaseSchema` when a release is cut.
- **Changed (test support only):** the migrator has an unexported `stopAfter` limit that only `export_test.go` (`MigrateUpTo`) sets; `newFixtureOf` in the contract tests can return an unmigrated fixture. No production behavior change.
- **Checks run:** `go build ./...`, `go vet ./internal/store/`, `gofmt`; `TestUpgradeFromThePreviousRelease` on SQLite and PostgreSQL 16 (`scripts/db/test-postgres.sh`) pass; the rest of `internal/store/...` passes on both engines except `TestRestoreExercise/postgres`, which fails because the local `pg_dump` is 15.1 and the server is 16 (environment, not this change). Not run: full suite, race detector.
- **Limits:** the data is a small seed, not a dump written by a real v0.38.2 binary; the Operation row is checked by count only (its sealed data is not readable).

## 2026-12-11 — J3: the release job waits for the HA scenarios (88.4)

- **Changed:** decision D11 (a): `orchestrate-release` in `.github/workflows/ci.yml` now needs `ha` as well as `checks`, `test`, `coverage`, `security` and `images`, so a release is cut only from a commit whose three HA engine jobs passed. A failed or cancelled `ha` job blocks it; on the release commit `ha` is skipped, which still passes. `ha` stays off pull requests and out of `ci-gate`. `.github/WORKFLOWS.md` updated.
- **Cost:** releases start about 25 minutes later.
- **Checks:** workflow reviewed by reading only; the YAML parses; not run on GitHub.

## 2026-12-11 — J3: deflake `TestDetachedPollHostKeyFailureQueuesAHostRecheck` (88.3)

- **Fixed:** the test waited 30 s for the poller's recheck although it takes 5–13 s alone, so a loaded full suite could exhaust it; the deadline is now 90 s, as in the sibling detached tests. `hostKeyRechecks` also kept `root-executor-changed` calls (only `" executor-changed"` was dropped); it now keeps only `host-key-rejected` calls. Test-only change.
- **Cause not reproduced:** 9 runs under `-race` and `make`-less load passed before the change; the fix follows from timing and the filter, not from an observed failure.
- **Checks:** `go vet ./internal/dispatch` and the two host-key recheck tests ×5 with `-race` pass; full suite, HA, PostgreSQL not run.

## 2026-12-11 — J3: `make gosec` passes (88.2)

- **Fixed:** standalone `gosec` ignores `//nolint:gosec`, so it reported 6 findings the lint run already excluded (G304 on user-chosen file paths in `audit.go`, `audit_prune.go`, `runexport.go`; G101 on audit action names in `internal/domain/audit.go`). Each is now a reviewed `// #nosec <rule> -- <reason>` exclusion, which both gosec and golangci-lint honor. No behavior change.
- **Checks:** `make gosec` 0 issues (with `.claude/` excluded: local gitignored worktrees there are scanned by default and hold copies of old code); `make lint` 0 issues; `go test ./internal/domain/ ./internal/cli/...` pass. Full suite, HA, PostgreSQL not run.

## 2026-12-11 — J3: shellcheck gates CI (88.1)

- **Fixed:** `scripts/dev/setup-local.sh` began with a blank line before the shebang (SC1128); removed it.
- **Added:** CI step `make shellcheck` after Vet in the checks job (`.github/workflows/ci.yml`; shellcheck is preinstalled on GitHub's ubuntu runners, not verified here).
- **Checks:** `make shellcheck` passes locally; CI workflow not run.

## 2026-12-11 — J2: ADR-100 production requires agent client certificates (87.6)

- **Added:** decision D16 (a) as the owner confirmed it: an unset `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` resolves to `required` in production when the agent gRPC listener is served, otherwise `optional` (`AgentGatewayConfig.WithClientCertDefault`, called from `bootconfig.Load`). Explicit values are kept. `docs/adr/ADR-100-production-requires-agent-client-certificates.md` amends ADR-069, ADR-050 and ADR-079 (back-links, index rows; the "no released agent presents a certificate" text corrected, agents present one from 0.2.0). Agents docs, upgrade note, threat model and `.env.example` updated.
- **Supported agents checked:** the controller supports agents from 0.4.0 (runbook), all of which present a certificate over TLS.
- **Breaking:** production installations that serve the listener and never set the variable now refuse agents without a certificate and TLS-terminating proxies; set `optional` to keep the old behavior. Listed in `docs/operator/upgrade-notes.md` as "Unreleased".
- **Not built:** a startup warning for explicit `optional` in production.
- **Checks:** see commit; HA, PostgreSQL and e2e tests not run.

## 2026-12-11 — J2: ADR-099 production requires `MACHINARCHY_SSH_ALLOWED_CIDRS` (87.5)

- **Added:** decision D15 (a) as the owner confirmed it: in production `bootconfig.Load` refuses to start unless `MACHINARCHY_SSH_ALLOWED_CIDRS` lists at least one CIDR or IP (`0.0.0.0/0` for every public address). Development is unchanged. `docs/adr/ADR-099-production-requires-ssh-allowed-cidrs.md` amends ADR-037 and ADR-041 (back-links, index rows); upgrade note, `.env.example`, threat model and runbook updated.
- **Breaking:** production installations with no CIDRs, including the container image defaults, no longer start. Listed in `docs/operator/upgrade-notes.md` as "Unreleased".
- **Not built:** runtime egress configuration with in-app approval (D15 c, ADR-041 step-up); the check applies to every process type, including ones that never dial.
- **Checks:** see commit; HA, PostgreSQL and e2e tests not run.

## 2026-12-11 — J2: ADR-098 `tofu` host keys in production (87.4)

- **Added:** decision D14 as the owner chose it: `tofu` stays allowed in production when set explicitly, instead of being refused. The server logs a warning at every start in that case (`Config.HostKeyPolicyWarning`, `internal/platform/bootconfig/sshpolicy.go`, logged from `internal/bootstrap/runtime.go`). `docs/adr/ADR-098-tofu-host-keys-in-production.md` amends ADR-029; operator docs updated.
- **Unchanged:** defaults (`approve` in production, `tofu` in development) and the `source=tofu` audit event. Agent promotion for password or `tofu` Hosts is backlog, not built. The warning is log-only.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go test` for `bootconfig`, `bootstrap` and `docs`, and `golangci-lint` on the touched packages pass. HA and PostgreSQL tests not run.

## 2026-12-11 — J2: ADR-097 workspace-scoped secrets (87.3)

- **Added:** `docs/adr/ADR-097-workspace-scoped-secrets.md` records workspace-scoped secrets (migration `000045`, AAD v3, v1/v2 re-sealed on rewrap, installation-wide names, audit chain and keys) against ADR-026, 027 and 083; index row "Implemented". ADR-083 §2 is amended (`Amended by` back-link and index note).
- **Known limitation:** read from the code in `internal/secrets/secrets.go`, migration `000045` and the 61.1 changelog entry; store-level queries and tests were not re-read.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J2: ADR-096 drift checks and enforcement limits (87.2)

- **Added:** `docs/adr/ADR-096-drift-checks-and-enforcement-limits.md` records the shipped cadence, enforcement limits, windows, suppression and event triggers (F1–F3, F5) from `docs/operator/observability.md`, which it reuses as source; index row "Implemented".
- **Known limitation:** numbers were taken from the operator documentation and spot-checked in code (minimum interval, 3 attempts, 20 pauses, 5 minute event cooldown); 8 calm intervals, 20 checks per step and the 7/30 day pause limits were not re-read.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J2: ADR-095 agent-local convergence (87.1)

- **Added:** `docs/adr/ADR-095-agent-local-convergence.md` checks the shipped catalogs (v0.22.0) against each ADR-080 §2 rule, citing the controller code and agent ADR-0015; index row "Partially implemented".
- **Known limitation:** D17 is not answered by the owner. The ADR records the recommended lower controller ceiling (e.g. 4 h) as a recommendation; the code still allows windows up to 24 h. The agent-side rules were read from agent ADR-0015, not re-tested here.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J1: upgrade notes for breaking changes (86.7)

- **Added:** `docs/operator/upgrade-notes.md`: per-release table of breaking and behaviour changes (0.3.0–0.8.0 recreated databases, 0.24.1 hardening, 0.38.0 sealing), checked against `CHANGELOG.md`; linked from `docs/README.md`, `docs/operator/README.md` and `maintenance.md`.
- **Known limitation:** controller/agent version compatibility is not tabulated; "Release notes owed" in the plan was matched to changelog entries, not re-run on a live upgrade.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J1: stale "nothing implemented" ADR status text (86.6)

- **Changed:** the `**Status:**` line of ADR-074, 076, 077, 078, 079, 080 and 084 no longer says "Nothing here is implemented"; each now says it is implemented and points to the index row. ADR-093 already read correctly. ADR-075's dated implementation notes ("not implemented, as of 44.3/46.2") are history, left as is.
- **Checks:** `GOWORK=off go test ./docs/...` passes (docs only).

## 2026-12-11 — J1: ADR "Amended by" back-links (86.5)

- **Changed:** 26 ADRs that later ADRs amend (23 of them new, ADR-059, 062 and 065 already had one) gain an `**Amended by:**` line naming each amending ADR; generated from the `**Amends:**` lines, plus ADR-084 amending ADR-076 §5. The plan said 28; the lines name 26 distinct ADRs.
- **Added:** `docs/adr_amends_test.go`: every ADR named on an `**Amends:**` line has an `**Amended by:**` line linking the amender.
- **Checks:** `GOWORK=off go test ./docs/...` passes (docs only).

## 2026-12-11 — J1: phase, pull request and release table (86.4)

- **Added:** `docs/history/phases.md` maps phases and stages to pull requests and first releases, from `git log` and `CHANGELOG.md`; linked from `docs/history/README.md`. Phases 2–18 are left to this changelog.
- **Known limitation:** PRs #88 and #89 are not on `main` as separate commits and have no row; stage D rows are labelled 47–51 as a group.
- **Checks:** `GOWORK=off go test ./docs/...` passes (docs only; history is not link-checked).

## 2026-12-11 — J1: ADR index statuses match releases (86.3)

- **Changed:** `docs/adr/README.md`: 19 ADRs whose rows said "Accepted" or "Partially implemented" with "not implemented yet" notes now read "Implemented" with the release or roadmap step (ADR-057, 058, 062, 070–074, 076–080, 084–088, 091–093). Notes of ADR-094 and others already correct are untouched.
- **Added:** `docs/adr_index_test.go`: each ADR file has exactly one index row, each row points at an existing file, and each status is an allowed word.
- **Not done:** status lines inside the ADR files (86.6) and `Amended by` links (86.5). Release numbers for ADR-076 to 079 are given as the stage D range, not per step.
- **Checks:** `GOWORK=off go test ./docs/...` passes. No other tests run (docs and a docs test only).

## 2026-12-11 — J1: status.md lists shipped capabilities per stage (86.2)

- **Changed:** `docs/product/status.md` gains "Shipped capabilities by stage" (stages A–H and the extra phases, each with releases, capabilities and known limits, from `CHANGELOG.md` and the plan). The workflow bullet no longer says "not yet released" (v0.29.0), and Phase 7 status points to the table.
- **Not done:** the rest of the document (older phase text) is not rewritten; the ADR index, `Amended by` links and upgrade notes are 86.3–86.7. Stage A–C rows summarise the vision's phases, not each pull request.
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run.

## 2026-12-11 — ADR template and leftover ADR wording

- **Added:** `docs/adr/TEMPLATE.md` (status line records acceptance only, `Amends`/`Amended by`, references to pull requests and releases instead of plan steps), linked from `docs/adr/README.md` with the rule that an amending ADR adds `Amended by` to the one it amends.
- **Changed:** "Proposed decision" headings in ADR-005 to ADR-018 and "Decision (proposed)" in ADR-066 now read "Decision"; ADR-066's answered open questions point to its owner decisions; ADR-006 drops "if the owner approves this ADR". Migrations 000007 to 000010 named in ADR-066, 071, 072 and 073 are marked as now part of baseline 000017 (ADR-055). The product vision's header states that stages A–H are released, stage J is proposed and stage I is backlog. No decision changed.
- **Not done here:** the `Amended by` back-links, ADR status corrections and the ADR gaps found in the review are stage J work (J1, J2).
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run.

## 2026-12-11 — Stage J draft: ADR review findings and decisions D14–D17

- **Added (proposed, not accepted):** phase J2 "Decisions match the code" in `docs/product/product-vision.md`: ADRs recording agent-local convergence (F4, which ADR-080 §2 requires), drift-check cadence, enforcement limits, windows, suppression and event triggers (F1–F3, F5) and workspace-scoped secrets (migration `000045`), plus amendments of ADR-029, ADR-037/041 and ADR-069 with the code changes they need. Owner decisions D14 (`tofu` in production), D15 (production egress default), D16 (agent client certificates required in production) and D17 (offline catalog window). J1 also adds `Amended by` back-links with a docs test and fixes stale status text inside ADRs. Former J2–J4 are now J3–J5; the stage allows five phases.
- **Why:** a review of all ADRs found that F4 shipped without its required ADR, that ADR-029 (TOFU rejected), ADR-037 (no permitted destinations), ADR-041 (approval for widening egress) and ADR-069 (no agent presents a client certificate; agent v0.13.1 does) differ from the code, and that 28 amended ADRs do not name what amended them.
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run. The agent claim was checked against the agent repository source at its latest tag, not against the version the controller pins.

## 2026-12-11 — Draft stage J (production readiness) in the product vision

- **Added (proposed, not accepted):** stage J in `docs/product/product-vision.md` §5. It runs before the stage I backlog and has four phases: J1 makes the docs match what shipped (`status.md`, ADR index statuses and a docs test for them, a phase → pull request → release table, upgrade notes still owed); J2 makes checks hold releases (shellcheck in CI, gosec, the flaky detached-poll test, HA before release, an upgrade test from the previous release); J3 runs the configuration path against real systemd Hosts in CI over SSH and the agent; J4 measures the D6 profile (about 500 Hosts, 15-minute drift checks, a recorded 2 h soak, §8 targets). Gated on the owner accepting the stage and the new decisions D11 (what holds a release), D12 (where real Hosts come from in CI) and D13 (what the exit means for versioning).
- **Why:** stages A–H are released, so the roadmap had no phases left. Many phase exits record HA, root-executor or real-Host checks as not run; the CI evidence for each starting point is in `.github/workflows/ci.yml`, `test/systemd`, `test/e2e/privileged_test.go` and `test/bench`.
- **Changed:** decision D6 is shown as decided (2026-12-09, about 500 hosts, 15-minute drift checks) in the vision and in `docs/operator/maintenance.md`, matching the drift-check entry below. It has not yet been measured at that size.
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run.

## 2026-12-11 — Fix flaky tampered-session denial test

- **Fixed:** `TestCredentialDenialPaths` replaced the last two characters of the session JWT with `xx`. The final base64url character carries unused padding bits, so about 1 in 1000 sessions decoded to the same signature and stayed valid (seen once in CI on postgres, PR 157). The test now changes a character inside the signature (`tamperToken`), which always alters the decoded bytes. Test-only; no production change.
- **Checks:** `go test -count=3 -run TestCredentialDenialPaths ./internal/bootstrap` passes (sqlite engine locally; postgres leg not run).

## 2026-12-11 — Split `cli/commands` into one package per command group (Phase 65.4)

- **Changed:** `internal/cli/commands` (one package of 81 files) is now 20 command-group packages (`access`, `account`, `assignments`, `audit`, `compliance`, `configs`, `envs`, `explain`, `home`, `hosts`, `management`, `members`, `policies`, `runs`, `schedules`, `settings`, `tokens`, `trace`, `version`, `workflows`) plus `commands/shared` for the helpers more than one group uses (listing and pagination, run execution and watching, configuration/policy clients, output helpers). The split was generated from a type-checked dependency graph, so shared declarations were exported mechanically (e.g. `printMessage` is `shared.PrintMessage`). `commands` keeps `registry.go` (`DefaultGroups`, `Home`). No behaviour or output change; the CLI goldens, schema and vocabulary tests are unchanged and still run from `commands` as black-box tests of the whole tree.
- **Added:** `TestCommandPackagesDoNotImportEachOther` (`internal/architecture_test.go`): groups may import only `shared`. The `oversizedFiles` allow list follows the moved files (`accessentries.go` dropped under the limit and left the list). Test hooks `hosts.SetAddPoll` and `home.SetBudget`; `shared.PollInterval` is exported for the run-poll hook. `hostsimport_parse_test.go` and `sendnote_test.go` moved to `commands/hosts`. Doc links in `docs/developer/flows` updated.
- **Limitations:** `shared` is large (about 2.4k lines) because the run helpers, `get`, `configs` client and schedule helpers are used by many groups; shrinking it (e.g. moving run helpers into a `runs` API) is not done. Tests still live in `commands` rather than beside each group, except the two moved. Archived spec notes (`docs/reference/cli-spec/M*-notes.md`) still name the old file paths.
- **Checks:** `make build`, `make lint`, `make smoke`, `go test ./internal/... ./docs` and `make test` pass (`make test-postgres` and HA not run).

## 2026-12-11 — Size guard for Go files (Phase 65.3)

- **Added:** `TestNoFileExceedsSizeLimit` (`internal/architecture_test.go`) fails on a non-test Go file over 600 lines. The 14 current offenders sit on an `oversizedFiles` allow list capped at their current length; the test also fails when a listed file grows, drops under the limit (remove the entry) or no longer exists. No production code changed.
- **Checks:** (`GOWORK=off`) `go test -count=1 ./internal/`, `make fmt` and `make lint` pass.

## 2026-12-11 — Group top-level folders into `jobs/` and `platform/` (Phase 65.2)

- **Changed:** moved `factshistory`, `outputretention` and `auditanchor/job` under `internal/jobs/` (`jobs/auditanchor` keeps package name `job`, imported with an alias), and `telemetry`, `buildinfo`, `sessionkey`, `healthcheck`, `runtimeconfig`, `bootconfig` under `internal/platform/`. Imports, ldflags (`mk/config.mk` via `BUILDINFO_PKG`, `Dockerfile`, `release.yml`), CLI import guard, `internal/README.md` code map and docs paths follow. No behaviour change. Archived `docs/history` paths are left as written.
- **Renamed:** `hostaccess.HostReconciler` is a read-only access probe (resolves the profile revision, checks authentication, no remote mutation), not a controller, so it is now `AccessChecker` (`NewAccessChecker`, file `access_checker.go`) and stays in `hostaccess`; avoids confusion with `controlmanager`. Swagger text for `see AccessChecker` updated by hand.
- **Checks:** `make build`, `make fmt`, `make smoke`, `machinarchy version` (ldflags injection), `make lint` and `go test -count=1 ./...` pass (`make test-postgres`, HA and `make vuln` not run). Also lowercased one error string in `store/secrets` that lint flagged.

## 2026-12-11 — Split `store/management` into `store/runtimeconfig` and `store/secrets` (Phase 65.1)

- **Changed:** the combined `internal/store/management` package is now `internal/store/runtimeconfig` (revisions, process status) and `internal/store/secrets` (Secret Store). `store.Stores.Management` is replaced by `Stores.RuntimeConfig` and `Stores.Secrets`; each has its own `New` and audit appender. No behaviour, schema or API change. Contract test `management_audit_contract_test.go` is renamed `config_secret_audit_contract_test.go` and covers both stores. Docs: `docs/developer/architecture.md`. `.gitignore` gains `!internal/store/secrets/`, because the existing `secrets/` rule would otherwise leave the new package untracked.
- **Limitations:** logger names are now `store-runtimeconfig` and `store-secrets` (was `store-management`). Each package carries its own small copies of the `New`, `bind`, `ts` and `audit` helpers.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go vet ./...`, `make fmt`, `go test` on all packages except `test/e2e`, and `scripts/db/test-postgres.sh` (`postgres:15-alpine`) pass. `test/e2e` fails to build the sibling `machinarchy-agent` (missing `go.sum` entry for `golang.org/x/net`), unrelated to this change. HA, lint and gosec not run.

## 2026-12-11 — Soak profile on the HA harness (Phase 67.7)

- **Added:** `TestSoak` (`test/ha/soak_test.go`) and `make test-soak` (`SOAK` duration, default 2 h, at least 10 m): steady Operations (capability, attached, detached), an agent reconnect every 10 minutes, `go_goroutines` and `process_resident_memory_bytes` sampled every 30 s from both API replicas and both Control Managers; it reports start and end values and fails when the last quarter's average exceeds the first quarter's (after a 10% warm-up) by 25% plus 20 goroutines or 50% plus 32 MiB. Opt-in (`MACHINARCHY_HA=1`, `MACHINARCHY_HA_SOAK`), not in CI. `TestSoakJudgement` runs without Docker. Alert examples and the soak are documented in `docs/operator/observability.md`.
- **Limitations:** a deliberately leaking build is shown by synthetic leaking series in `TestSoakJudgement`, not by a leaking binary (no production test hook was added). Agents have no `/metrics`, so they are not sampled; no host checks are in the load mix. Margins are untuned. The 2 h run was not executed.
- **Checks:** (`GOWORK=off`) `go vet`, `golangci-lint` on `./test/ha/` and `go test -run TestSoakJudgement` pass; `make -n test-soak` prints the expected command. The soak itself (Docker), HA, PostgreSQL and full-suite tests not run.

## 2026-12-11 — Opt-in pprof on the metrics listener (Phase 67.6)

- **Added:** `MACHINARCHY_PPROF_ENABLED` (default `false`, flag `--pprof-enabled`) serves `/debug/pprof/` on the metrics listener beside `/metrics`. It is refused at startup without `MACHINARCHY_METRICS_LISTEN_ADDR`; the API listener never serves it. With pprof on, the metrics listener's write timeout is 5 minutes so a 30 s CPU profile completes. Documented in `docs/operator/observability.md` (including that heap profiles can hold secret bytes and the listener must stay internal) and `.env.example`.
- **Changed:** the metrics listener now routes with a method-aware mux; a non-GET request to `/metrics` returns 405 instead of 404.
- **Limitations:** the metrics listener has no authentication; the Control Manager's operations server has no pprof.
- **Checks:** (`GOWORK=off`) `go vet`, `golangci-lint` and `go test -race -count=1` on `internal/transport/http/...` and `internal/bootconfig/...` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Fleet growth test (Phase 67.5)

- **Tests:** `TestFleetNoGrowth` in `test/bench` runs 2 and then 10 more Operations over the 100-host fleet and fails if goroutines grow by more than 5, or heap by more than 1.5× plus 16 MiB. It skips under `-short`. Observed: 13 goroutines and about 3.3 MiB both times. The fleet benchmark helpers now take `testing.TB`; its execute case is unchanged in behavior. No production code changed.
- **Limitations:** SQLite and a fake connector only; it is a short run, not the soak profile (67.7).
- **Checks:** (`GOWORK=off`) `go vet`, `golangci-lint` and `go test -race -run TestFleetNoGrowth ./test/bench/` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Goroutine leak check in package tests (Phase 67.4)

- **Tests:** `internal/dispatch`, `controlmanager`, `agentgateway`, `transport/grpc`, `delivery/brokered`, `delivery/database`, `broker/nats` and `broker/rabbitmq` run `goleak.VerifyTestMain`: a package whose tests leave a goroutine running now fails. `go.uber.org/goleak` v1.3.0 is a new test dependency. `broker` and `delivery` hold no tests of their own. `delivery/database` has no tests yet, so its check covers nothing until it gets some.
- **Fixed:** the RabbitMQ test helper left idle management HTTP connections open (the first leak the check found); it now uses its own client and closes them. No production code changed; no leak was found in it.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go vet` and `golangci-lint` on the broker and delivery packages, and `go test -race -count=1` on the packages above plus `internal/bootstrap`, pass, with RabbitMQ tests run against `rabbitmq:4.1-management-alpine`. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — One cancellation poller per Operation (Phase 67.3)

- **Fixed:** every running SSH target read its Operation's state from the database every 250 ms. Targets of one Operation now share one poller, so these reads grow with Operations, not targets. The poller stops when its last target stops watching, and each read is limited to 5 seconds so a hung one cannot hide a cancellation from all targets.
- **Limitations:** sharing is per controller process; cancellation is still polled, and the detached poller is unchanged.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go test -race ./internal/dispatch/...` and `golangci-lint` on `internal/dispatch/...` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — RabbitMQ publish dedupe no longer scans every ID (Phase 67.2)

- **Fixed:** each RabbitMQ publish walked the whole 15-minute map of message IDs under the publish lock to find expired ones. IDs are now also queued in publish order, so a publish touches only the expired ones. What is deduplicated, and for how long, is unchanged.
- **Limitations:** the dedupe is still held in one process and not shared between controllers.
- **Checks:** (`GOWORK=off`) `go build ./...` and `golangci-lint` on `internal/broker/rabbitmq` pass. `go test -race` on `internal/broker/...`, `internal/agentgateway`, `internal/bootstrap` and `test/e2e` (clean export of `machinarchy-agent` HEAD) passes against `rabbitmq:4.1-management-alpine`. `BenchmarkDedupe`: 224 ns at 100 IDs, 620 ns at 1,000,000. The full suite, PostgreSQL and HA tests not run.

## 2026-12-11 — Bounded Host recheck throttle (Phase 67.1)

- **Fixed:** the SSH dispatcher kept an entry for every Host that ever failed host-key verification. Entries older than the one-minute recheck interval are now dropped, in a sweep at most once per interval when a new recheck is recorded.
- **Limitations:** after failures stop, the entries of the last interval stay until the next recheck.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go test -race ./internal/dispatch/...` and `golangci-lint` on `internal/dispatch/ssh` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — `hosts tag` retries when the host changed

- **Fixed:** `machinarchy hosts tag` failed with "the host changed while you were working on it" when the server recorded a check of the host between the command's read and write, which made `make smoke` fail in CI. It now reads the host again and applies the named tag changes, up to five attempts. A host that moved to another environment needs that environment confirmed.
- **Limitations:** other host commands that send a revision still report the conflict.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint`, `go test ./internal/cli/...` and `make smoke` (10 runs) pass. The full suite, race detector, PostgreSQL and HA tests not run.

## 2026-12-11 — Unit tests for the dispatch adapters (Phase 62.4)

- **Tests:** `internal/dispatch/ssh` gains tests for fact collection (masking, withholding, failure classes), the outcomes of privileged tasks and the error classes; `internal/dispatch/agent` for secret delivery and refusal, results from the wrong agent, local runs, catalog answers and results that cannot be stored. Own-package coverage goes from 3.5% to 18.0% (SSH) and 4.4% to 31.9% (agent). No production code changed.
- **Not covered here:** the attached, detached, poller and prepare paths and the command sweep are still tested only through `internal/dispatch`.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint smoke vuln`, `make test-race` and `make test-postgres` (`POSTGRES_IMAGE=postgres:15-alpine`) pass. `test/e2e` passes with `-race` against a clean export of `machinarchy-agent` HEAD; against the sibling checkout it failed to build the agent (missing `go.sum` entry). `make gosec` reports 17 issues, including in `.claude/worktrees`; its gosec rules in `make lint` pass. `test/systemd` and HA tests not run.

## 2026-12-11 — Injected clocks for expiry and schedule decisions (Phase 62.3)

- **Changed:** these now read an injectable clock instead of `time.Now` directly, so tests can set the time: approval expiry (runs, config plans and applies, rollouts, workflow runs) and schedule times in `internal/service`; lease and outbox times in the Control Manager engine; the Host leases of the prober and detached poller; agent lease and command expiry in the agent gateway. No intended behaviour change.
- **Not changed:** the resource store's lease fence check, target lease renewal (driven by its ticker) and other timestamps still use the wall clock.
- **Tests:** approval expiry and the next schedule firing (`internal/service/managed_clock_test.go`) and agent lease expiry (`internal/agentgateway/clock_test.go`) at set times. The engine, prober and poller clocks have no new test.
- **Checks:** (`GOWORK=off`) `make fmt`, `make lint`, `go test` on `service`, `controlmanager`, `agentgateway`, `dispatch/...` and `bootstrap`, and the new tests with `-race` (`service`, `agentgateway`) pass. The full suite, PostgreSQL and HA tests not run.

## 2026-12-11 — Deadlines for background contexts (Phase 62.2)

- **Changed:** loading the task signing key during startup now times out after 30 seconds instead of waiting without limit on the database or key provider (`internal/bootstrap/runtime.go`).
- **Documented:** every other `context.Background()` in non-test files under `internal/` (outside `cli`) either already had a deadline or now says in a comment why it has none.
- **Checks:** (`GOWORK=off`) `make fmt`, `go build ./...`, `make lint` and `go test` on the touched packages pass. No test covers the new timeout. The full suite, race detector, PostgreSQL and HA tests not run.

## 2026-12-11 — Bounded agent gRPC rate limiters (Phase 62.1)

- **Fixed:** when the agent gRPC service held more than 100,000 rate limiters, it dropped all of them, which reset the limit of every client. It now keeps at most 100,000 and evicts only the least recently used one (`internal/transport/grpc/limiters.go`).
- **Limitations:** an evicted client starts again with a full burst.
- **Checks:** (`GOWORK=off`) `make fmt`, `go test -race ./internal/transport/grpc/`, `go build ./...` and `make lint` pass. The full suite, PostgreSQL and HA tests not run.

## 2026-12-11 — Typed workspace ID (Phase 61.6)

- **Changed:** server code passes workspaces as `domain.WorkspaceID` (`internal/domain/workspace.go`) instead of a bare `int`, so the compiler refuses a user ID, limit or other integer in its place. `domain.DefaultWorkspaceID` has the new type. JSON, SQL, hashes and sealed-data formats are unchanged. No intended behaviour, API or schema change.
- **Not changed:** the CLI's anchor reader (`internal/cli/anchorcheck`) keeps `int`, because the CLI imports no server package (ADR-035).
- **Tests:** declarations and fakes use the new type; assertions are unchanged.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint smoke`, `make test-race` and `make test-postgres` (PostgreSQL 15) pass, with `test/e2e` against a clean export of `machinarchy-agent` HEAD. `test/systemd` was only compiled (`go vet -tags systemd`). HA tests not run.

## 2026-12-11 — Command structs for repository writes (Phase 61.5)

- **Changed:** the 17 repository writes in `internal/domain/resource` that took five or more arguments besides the context (Host, Host Group, Access Profile, Operation target and dispatch, agent lease and result, secret audit) now take a named command struct (`internal/domain/resource/commands.go`), so values of the same type cannot be swapped by position. Service and CLI method signatures are unchanged. No intended behaviour, API or schema change.
- **Tests:** callers and test fakes pass the new structs; assertions are unchanged.
- **Checks:** (`GOWORK=off`) `make fmt-check lint smoke`, `go vet ./...`, `make test` pass, `-race` on the touched packages, and `make test-postgres` (PostgreSQL 15) pass. `test/e2e` could not build the sibling `machinarchy-agent` checkout (uncommitted `go.mod`/`go.sum`); it passes against a clean export of its HEAD. HA tests not run.

## 2026-12-11 — Dispatcher task registry (Phase 61.4)

- **Changed:** the dispatcher picks how to run a non-program task over SSH from a registry keyed by connector and task name (`internal/dispatch/dispatcher.go`), replacing a chain of conditions. A task not in it still goes to the agent path, so an unknown task on an SSH Host fails with `not_an_agent_host`. No intended behaviour change.
- **Tests:** the registry is checked against the task definitions, and an unknown task on an SSH Host is covered.
- **Checks:** (`GOWORK=off`) `make fmt-check lint vet build smoke`, `go test -race ./internal/dispatch/...` and `go test ./...` pass, except that `test/e2e` could not build the sibling `machinarchy-agent` checkout (uncommitted `go.mod`/`go.sum`); it passes against a clean export of its HEAD. PostgreSQL and HA tests not run.

## 2026-12-11 — Split ManagedResourceService by aggregate (Phase 61.3)

- **Changed:** the use cases of the one `ManagedResourceService` type now live on per-aggregate services (Hosts, Access Profiles, Host Groups, Operations, schedules, the config services, workflows) and a few shared parts, each listing only its own dependencies (`internal/service/managed_services.go`). `ManagedResourceService` remains as their composition, so its constructor and callers are unchanged. The HTTP handlers depend on one narrow interface per service. A test keeps every service at 25 methods or fewer. No intended behaviour, API or schema change.
- **Tests:** service tests reach replaced dependencies through `setDependency` or the owning service; assertions are unchanged.
- **Limitations:** controllers still take the whole composition. Some services refer to each other (for example enforcement and assignments).
- **Checks:** (`GOWORK=off`) `make fmt lint smoke`, `go vet ./...`, tests of `internal`, `pkg`, `cmd` and `test`, and `-race` on `internal/service`, `internal/transport/...`, `internal/bootstrap` and `internal/controlmanager`, pass. `test/e2e` ran against a clean export of `machinarchy-agent` HEAD because the sibling checkout does not build. PostgreSQL and HA tests not run.

## 2026-12-11 — Refuse unsealed Operation data (Phase 61.2)

- **Security:** Operation data is read only in the sealed form with a key ID and row-bound AAD. The fallback that decrypted values without AAD, which a database writer could move between rows, is removed, with `pkg/crypto.Encrypt`/`Decrypt` and `store.Config.PreviousSecrets`.
- **Upgrade:** no release wrote the old form. A database from a development build that still holds it needs `secret rewrap` on release 0.37 first. Otherwise the server starts, logs how many values are unsealed, and reading them or rewrapping the key fails.
- **Docs:** `docs/operator/maintenance.md`, ADR-056.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint build smoke vuln test-postgres` (PostgreSQL 15) pass. `make test-race` passes except `test/e2e`, which failed to build the sibling `machinarchy-agent` checkout (uncommitted `go.mod`/`go.sum`); `test/e2e` passes with `-race` against a clean export of its HEAD. HA tests and PostgreSQL 16 not run.

## 2026-12-11 — Scope secrets to a workspace (Phase 61.1)

- **Changed:** migration `000045` adds `workspace_id` to `secret_metadata` and `secret_versions`; existing rows move to the default workspace. Every secret lookup and change is scoped to the caller's workspace, and another workspace's secret is reported as not found. New secret values use AAD v3, which binds the workspace to the wrapped data key and the value. v1 and v2 rows still open, and a key rewrap re-seals them as v3. System secrets stay in the default workspace. No API or CLI change.
- **Upgrade:** a release without this change cannot open v3 secrets, so upgrade all replicas together.
- **Limitations:** multiple workspaces are still not offered. Secret names remain unique across the installation, secret audit events stay on the default workspace's chain (ADR-083), and v1/v2 rows move to v3 only when the key is rotated.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint build smoke test-race`, and `make test-postgres` on PostgreSQL 15, pass. End-to-end tests used a clean export of `machinarchy-agent` 0.13.1 because the sibling checkout had uncommitted changes. HA tests and PostgreSQL 16 not run.

## 2026-12-11 — Enable stricter linters (Phase 60.6)

- **Changed:** `.golangci.yml` also runs `contextcheck`, `noctx`, `rowserrcheck`, `sqlclosecheck`, `exhaustive`, `nilerr`, `gocritic` and `gocognit`, and its `std-error-handling` comment now matches the configuration. Database rows are closed in a deferred function literal so `sqlclosecheck` can see it, listeners are opened with `net.ListenConfig`, a few `gocritic` findings are rewritten and four store tests check `rows.Err`. No intended behaviour change.
- **Limitations:** test files and test-support packages are excluded from some linters; intentional cases carry a `//nolint` with a reason. 72 functions over the `gocognit` limit are marked rather than split.
- **Checks:** (`GOWORK=off`) `make fmt-check lint vet build api-docs`, `go test ./...` pass. Race detector, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Typed principal accessor in the HTTP middleware (Phase 60.5)

- **Changed:** authentication stores the principal with `middleware.SetPrincipal` under an unexported key, and handlers read it with `middleware.Principal`. The `principal`, `user_id`, `username` and `user` context strings are gone; `GET /api/v1/me` takes the username from the principal. No API behaviour change.
- **Checks:** (`GOWORK=off`) `make fmt`, `make lint`, `go build ./...`, `go test ./internal/transport/... ./internal/bootstrap/ ./internal/` pass. Race detector, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Type the target error classes (Phase 60.4)

- **Changed:** every error class the controller writes on a target is a `resource.ErrorClass` constant (`internal/domain/resource/error_class.go`), replacing the string literals in `internal/dispatch` and the Operation controller. The OpenAPI document gains a `resource.ErrorClass` enum, and a test fails when it and the constants differ. Stored and returned values are unchanged.
- **Limitations:** the set is open: codes reported by a Host's agent or executor are stored as they come and are not all in the enum. Rollout, workflow and plan view classes remain strings.
- **Checks:** (`GOWORK=off`) `make api-docs`, `make lint`, `go vet ./...`, `go test ./internal/... ./pkg/...` pass. Race detector, e2e, PostgreSQL and HA tests not run.

## 2026-12-11 — Close layering leaks in service and dispatch (Phase 60.3)

- **Changed:** `service` and `dispatch` import no store or adapter, enforced by `internal/architecture_test.go` (`service` also not `pkg/sshclient`). Agent command and operation ID constructors, host CA parsing, secret value masking, the executor prepare types and the host access, executor, agent secret and broker errors moved to `internal/domain/resource`; the adapter packages keep their names as aliases where they used them. The agents API no longer imports `internal/broker`. No behaviour, API, CLI or schema change.
- **Checks:** (`GOWORK=off`) `make fmt`, `make lint`, `go build ./...`, `go vet ./...`, `go test ./internal/... ./pkg/...` pass. Race detector, PostgreSQL and HA tests not run.

## 2026-12-11 — Check store capabilities at compile time (Phase 60.2)

- **Changed:** the service, dispatcher and bootstrap take composite store ports (`resource.HostStore`, `resource.ApplicationOperationStore`, `resource.DispatchStore`, `store.OperationBackend`, `store.ProfileBackend`) with `var _` checks, replacing their runtime type assertions. A store lacking a capability no longer compiles. The three assertions left (output masker, sudo preparer, atomic owner creation) say why they are optional. No API, CLI or schema change.
- **Limitations:** the service's `nil` checks on those capabilities can no longer trigger and were not removed.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke` pass. PostgreSQL and HA tests not run.

## 2026-12-11 — Build ManagedResourceService from one factory (Phase 60.1)

- **Changed:** `NewManagedResourceService` takes a `ManagedResourceDeps` struct and refuses a missing repository or execution policy; its eight setters are gone. The API and every controller build it through one bootstrap factory, so the scheduler now has the secret reader and agent bindings the others already had. No API, CLI or schema change.
- **Checks:** (`GOWORK=off`) `go test ./...`, `make fmt-check tidy-check vet lint build smoke` pass; `go test -race` passes for `internal/service`, `internal/bootstrap`, `internal/hostaccess` and the managed resource handlers. PostgreSQL and HA tests not run.

## 2026-12-11 — Record who reviewed a configuration revision (Phase 84.3)

- **Added:** `configs create` and `configs publish` take `--git --review-url URL --reviewed-by NAME…`; the API takes `review` (ADR-094 §1, §2). It is stored on the revision, kept after the configuration is deleted, added to the audit event, and shown by `configs show`, `configs revisions` and `trace`. With `ifChanged`, a review is recorded even if the document did not change, unless the latest revision already has one.
- **Policy:** new Config Policy check `reviewed_revision` with optional `minApprovers` (§3).
- **Schema:** additive migration 000044, both dialects.
- **Limitations:** the review is the publisher's statement; the server checks its form only. A server from before this change cannot read a policy revision with the new check.
- **Docs:** `docs/user/commands.md`, ADR-094 status, API spec regenerated.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. All tests pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`). `make gosec` and `make shellcheck` fail with findings in files this change does not touch. `make test-ha` and a pipeline against a real Git host not run.

## 2026-12-11 — Promote and roll back a config assignment (Phase 84.7)

- **Added:** `assignments promote NAME --from OTHER` and `assignments rollback NAME --to N|sha256:…`, with `POST …/config-assignments/{id}/promote` and `/rollback` (ADR-094 §5). Each moves the assignment under the rules of an update, then plans it; nothing is applied. Refused while a plan, apply or rollout of the assignment is unfinished. If no plan can be created the move stands and the answer says why. No migration.
- **Audit:** new events `config_assignment.promoted` and `config_assignment.rolled_back`, written with the move: both revision numbers, the new digest and, for a promotion, the source assignment and its resource version.
- **Docs:** `docs/user/commands.md`, `docs/operator/execution.md`, ADR-094 status, API spec regenerated.
- **Not implemented:** review evidence and `reviewed_revision`.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. All tests pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`). `make gosec` and `make shellcheck` fail with findings this change did not introduce. `make test-ha` not run.

## 2026-12-11 — Name configuration revisions by digest (Phase 84.2)

- **Added:** `configs show`, `assignments create` and `assignments update` take `--revision sha256:DIGEST`; the API takes it as a config assignment's `revision` and in `GET …/configurations/{id}/revisions/sha256:…` (ADR-094 §4). It names the newest revision of that configuration with the document; the assignment pins its number. A stored document that does not match its digest is refused (409). No migration.
- **Docs:** `docs/user/commands.md`, ADR-094 status, API spec regenerated.
- **Not implemented:** review evidence, `reviewed_revision`, promote and rollback.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. All tests pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`); with the default PostgreSQL 16 image, `TestRestoreExercise` fails because the local `pg_dump` is 15. `make gosec` and `make shellcheck` fail with findings in files this change does not touch. `make test-ha` not run.

## 2026-12-11 — Accept ADR-094, review and promotion (Phase 84.6)

- **Changed:** ADR-094 and its index entry are Accepted by the owner.
- **Not implemented:** documentation only.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests not run.

## 2026-12-11 — Propose review and promotion (Phase 84.5)

- **Added:** `docs/adr/ADR-094-review-and-promotion.md` (status Proposed) and its index entry: review evidence sent by CI on publish, a Config Policy check that can require it, revisions named by digest, and promote and rollback that each create a plan and an audit event.
- **Not implemented:** documentation only; the ADR waits for the owner's acceptance.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests not run.

## 2026-12-11 — Add the compliance report (Phase 83.3)

- **Added:** `GET /api/v1/managed/compliance-report` and `machinarchy compliance report PACK [--environment E | --host H]` (ADR-093 §3–§5): `pass`, `fail` or `unknown` with a reason per Host and check, the drift check behind each item, and counts per environment. Needs `inventory:read` and `operations:read`. It is computed when read; no migration.
- **Incomplete reports:** no check passes if there are more than 200 assignments or if the targets of an assignment that declares a pack item cannot be resolved.
- **Docs:** `docs/user/commands.md`, ADR-093 status, API spec regenerated.
- **Limitations:** a pass shows what a drift check observed, not that a Host is secure; Hosts that have reported no facts are `unsupported_platform`. The counts evaluate every selected Host on each request.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. `make gosec` and `make shellcheck` fail with findings in files this change does not touch. All tests also pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`, run after the code commit). `make test-ha` and a report from real Hosts not run.

## 2026-12-11 — Add built-in compliance baseline packs (Phase 83.2)

- **Added:** packs `debian-base` and `debian-ssh` (ADR-093 §1) and `machinarchy compliance packs` / `packs show NAME`, which prints a pack as a configuration document and warns on standard error about SSH lockout (§2, §6). The server serves them from `GET /api/v1/managed/compliance-packs` (`inventory:read`), since the CLI may only use the HTTP API (ADR-035).
- **Docs:** `docs/user/commands.md`, new "Compliance baselines" section, which says the checks are optional and change nothing until applied; API spec regenerated.
- **Not implemented:** the compliance report (83.3).
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint build smoke` and `go test ./internal/... ./docs/...` pass; `go test -race` passes on the CLI, domain, service, transport and bootstrap packages. PostgreSQL, `make test-ha` and applying a pack to a real host not run.

## 2026-12-11 — Accept ADR-093, compliance baselines (Phase 83.6)

- **Changed:** ADR-093 and its index entry are Accepted by the owner.
- **Not implemented:** documentation only.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests not run.

## 2026-12-11 — Propose compliance baselines and reports (Phase 83.5)

- **Added:** `docs/adr/ADR-093-compliance-baselines.md` (status Proposed) and its index entry: built-in baseline packs made of configuration items, and a compliance report computed from drift-check observations.
- **Not implemented:** documentation only; the ADR waits for the owner's acceptance.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests, race detector, PostgreSQL and `make test-ha` not run.

## 2026-12-11 — Combine Phase 82 with the Go 1.27.5 upgrade

- **Changed:** merged `ai/p82-policy-enforcement` into `ai/go-1.27.5`, so one pull request carries both.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint build smoke vuln test` pass on the merged code. Race detector, PostgreSQL and `make test-ha` not run on it.

## 2026-12-11 — Upgrade Go to 1.27.5 and `golang.org/x/net` to v0.64.0

- **Security:** clears the called vulnerabilities `make vuln` reported (GO-2026-7037, 7038, 7039, 7049, 7051, 7052).
- **Changed:** `go.mod` (also `golang.org/x/crypto` v0.60.0, required by the new `x/net`), `go.sum`, the Dockerfile build image digest and the Go version in `README.md`.
- **Checks:** (`GOWORK=off`) `make vuln tidy-check verify` and `docker build --target build .` pass. Race detector, PostgreSQL, `make test-ha` and the full runtime image not run.

## 2026-12-11 — List Config Policy decisions (Phase 82.10)

- **Added:** `GET /api/v1/managed/config-assignments/{id}/decisions` and `machinarchy assignments decisions NAME` list what enforcing Config Policy revisions allowed or blocked, newest first, at most 100 (ADR-092 §5). Needs `inventory:read`.
- **Docs:** `docs/user/commands.md` (new "Enforcing a config policy" section: test, publish, read decisions), API spec, ADR-092 status.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint smoke` pass; `make test-race` (full suite, SQLite) failed only on the pinned CLI command list, and `./internal/cli/...` passes with `-race` after adding `decisions` to it; `make test-postgres` passes on PostgreSQL 15. Fail, in code or versions this step did not change: `make vuln` (advisories fixed in Go 1.27.5 and `golang.org/x/net` v0.64.0), standalone `make gosec`, `make shellcheck` (`scripts/dev/setup-local.sh` SC1128). `make test-ha`, PostgreSQL 16 and a real agent not run.

## 2026-12-11 — An enforcing Config Policy stops enforce mode and agent catalogs (Phase 82.9)

- **Added:** enforce mode leaves out the Hosts an enforcing Config Policy blocks, using no attempt, and applies the others. If all are blocked the check is held with the policy, revision and rule (ADR-092 §3).
- **Added:** no catalog is signed for a blocked Host and one it holds is withdrawn. Hosts without an agent are not part of the catalog decision.
- **Added:** decisions on the paths `enforce_mode` and `agent_catalog`. A catalog decision has no plan. A decision that allows is stored in the same transaction as the Operations or catalog.
- **Note:** an agent that does not receive the withdrawal runs its catalog until it expires.
- **Not implemented:** decisions are not listed by API or CLI (82.10).
- **Docs:** `docs/user/commands.md`, ADR-092 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/dispatch/... ./internal/controlmanager/... ./internal/agentgateway/... ./internal/cli/... ./internal/transport/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint`, and on PostgreSQL 15 `./internal/store/` and `./internal/service/ -run 'ConfigPolic|Catalog|Enforce'` pass. PostgreSQL 16, the full suite, `make test-ha` and a real agent not run.

## 2026-12-11 — An enforcing Config Policy stops rollouts and workflow runs (Phase 82.8)

- **Added:** starting, approving and resuming a rollout, and starting a workflow run with an apply step, are refused with HTTP 409 when an enforcing Config Policy blocks a Host to be changed (ADR-092 §3).
- **Added:** a rollout pauses instead of releasing a blocked batch, and a workflow run pauses before a blocked apply step, including the other steps of its parallel stage. The reason names the policy, revision and rule.
- **Added:** the decision that allows a batch or apply step is stored in the same transaction as its Operations. A start, approval or resume sends nothing, so only its refusals are stored.
- **Note:** starting a workflow run checks every Host its apply steps would change, whatever the step's condition.
- **Not implemented:** enforce mode and agent catalogs (82.9) are not stopped; decisions are not listed by API or CLI (82.10).
- **Docs:** `docs/user/commands.md`, ADR-092 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/dispatch/... ./internal/controlmanager/... ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint`, and on PostgreSQL 15 `./internal/store/` and `./internal/service/ -run 'ConfigPolic|ConfigRollout|WorkflowRun|ConfigApply|Approv'` pass. PostgreSQL 16, the full suite and `make test-ha` not run.

## 2026-12-11 — Add `.claudeignore`

- **Added:** `.claudeignore` lists build output, local data, `go.sum` and `docs/history/archive/` as paths an AI assistant should not scan. It is a convention only, not an access control.
- **Checks:** none applicable; no tests run.

## 2026-12-11 — An enforcing Config Policy stops a manual apply and an approval (Phase 82.7)

- **Added:** a manual apply, and the approval of a held `config.apply`, are refused with HTTP 409 when the latest revision of an enforcing Config Policy has a violation for a Host to be changed (ADR-092 §2–§4). The whole apply is refused and the message names the policy, revision and rule. An enforcing revision that cannot be read blocks every Host; a database error sends nothing.
- **Added:** every such decision, allowed or blocked, is stored (table `config_policy_decisions`, added to the unreleased migration 000043, both dialects). An allowed one is written in the transaction of the apply or approval; a blocked one is also the `config_policy.blocked` audit event. Identical decisions are stored once and the latest 100 per assignment are kept.
- **Changed:** the plan output of the CLI says "the plan blocks nothing" instead of "they block nothing".
- **Not implemented:** rollouts, workflow runs (82.8), enforce mode and agent catalogs (82.9) are not stopped; decisions are not listed by API or CLI (82.10).
- **Upgrade note:** a development database that already ran migration 000043 does not get the new table.
- **Docs:** `docs/user/commands.md`, ADR-092 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/dispatch/... ./internal/controlmanager/... ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite; the baseline upgrade test did not drop the new table, was fixed and `./internal/store/` rerun), `make fmt-check vet lint`, on PostgreSQL 15 `./internal/store/`, and on PostgreSQL 16 `./internal/store/...` subpackages and `./internal/service/ -run 'ConfigPolic|ConfigApply|Approv'` pass. On PostgreSQL 16 the restore exercise in `./internal/store/` failed because the local `pg_dump` is version 15. The full suite and `make test-ha` not run.

## 2026-12-11 — A Config Policy revision has a mode (Phase 82.5)

- **Added:** `mode: report` (default) or `mode: enforce` in a Config Policy revision (ADR-092 §1), stored beside the document and returned by the API. Migration 000043 (both dialects) makes every existing revision `report`.
- **Not implemented:** `enforce` blocks nothing yet; enforcement and the decision record are roadmap 82.7–82.10.
- **Docs:** `docs/user/commands.md`, `docs/api/swagger.{json,yaml}`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite; one test that used `mode` as an unknown field was updated and `./internal/domain/...` rerun), `make fmt-check vet lint`, and on PostgreSQL 15 `./internal/store/...` and `./internal/service/ -run ConfigPolic` pass. PostgreSQL 16, the full suite and `make test-ha` not run.

## 2026-12-11 — A Config Policy document can be tested before publishing (Phase 82.4)

- **Added:** `POST /api/v1/managed/config-policy-tests` and `machinarchy policies test -f FILE` (ADR-092 §6). For every assignment as it is now it returns the violations and the Hosts that would be blocked if the document were enforced. Read-only; needs `inventory:read`. At most 100 assignments are listed, violating ones first, with at most 500 blocked Hosts each; totals are always given.
- **Not implemented:** `mode: enforce` and blocking (82.5).
- **Docs:** `docs/user/commands.md`, `docs/api/swagger.{json,yaml}`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-11 — Config Policy revisions can be scoped (Phase 82.3)

- **Added:** an optional `scope` of `environments` and `hosts` in a Config Policy revision (ADR-092 §1). Names or IDs are accepted on write and stored as IDs. A plan is evaluated only against revisions covering one of its Hosts; a revision without a scope covers every Host, as before. No migration.
- **Fixed:** `machinarchy policies --help` no longer says plans do not show violations.
- **Not implemented:** nothing blocks a change; testing (82.4) and enforcement (82.5) are next.
- **Docs:** `docs/user/commands.md`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-11 — ADR-092 accepted (Phase 82.2)

- **Docs:** the owner accepted ADR-092 (Config Policy enforcement); its status and the ADR index say so.
- **Not implemented:** scope, testing and enforcement are roadmap 82.3–82.5.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-11 — ADR-092 proposed: Config Policy enforcement (Phase 82.1)

- **Docs:** `docs/adr/ADR-092-config-policy-enforcement.md` proposes an `enforce` mode and a Host/environment scope on Config Policy revisions, which paths a violation stops, a record of every decision, and a read-only test before publishing. ADR index updated.
- **Not implemented:** nothing in the code changes; the ADR waits for the owner (82.2).
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-11 — Plans show their declared impact (Phase 81.8)

- **Added:** a plan view has an `impact` section: the declared Host Relationships that lead to a Host the plan may change, direct and transitive, at most 5 steps and 100 entries (`truncated` when more). `machinarchy assignments plan` prints it.
- **Unchanged:** computed when the plan is read; the plan hash, approval and apply are as before.
- **Docs:** `docs/user/commands.md`, `docs/api/README.md`, regenerated `docs/api/`, ADR-091 status.
- **Fixed:** the route authorization matrix test did not list the Host Relationship routes added in 81.7 and failed. It now does: listing for every role, create and delete for operators and owners.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./...` with PostgreSQL 15 and RabbitMQ 4 passed except that matrix test; `./internal/bootstrap/` passed after the fix. `make fmt-check vet lint`, `make smoke` and `make vuln` pass (`tidy-check` too). `make gosec` fails on 16 findings in `internal/domain/audit.go` and CLI file-path code, and copies of them under `.claude/worktrees/`; none is in code changed here. `make test-ha` not run.

## 2026-12-10 — Host Relationships can be declared (Phase 81.7)

- **Added:** `GET`/`POST /api/v1/managed/host-relationships`, `DELETE .../{id}` and `machinarchy hosts relationships [create|delete]`. Hosts are named by ID or name; an ambiguous name is refused. Listing needs `inventory:read`, changes `inventory:write`.
- **Not implemented:** plans do not show relationships yet (roadmap 81.8).
- **Docs:** `docs/user/commands.md`, `docs/api/README.md`, regenerated `docs/api/`, ADR-091 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/ ./docs/...` (SQLite) passes after adding the new subcommand to the command-tree test; `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-10 — Host Relationships are stored (Phase 81.5)

- **Added:** the Host Relationship type, migration 000042 (`host_relationships`, SQLite and PostgreSQL) and its repository: at most 1000 per workspace and 100 per Host, each create and delete audited (`host_relationship.created`, `host_relationship.deleted`). Deleting a Host deletes the relationships naming it in the same transaction.
- **Not implemented:** nothing can declare one yet. The API and CLI are roadmap 81.7, the plan's `impact` section 81.8.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/store/... ./internal/domain/...` on SQLite and PostgreSQL 16 pass except `TestRestoreExercise/postgres` (local `pg_dump` 15 is older than the server); that test and the new ones pass on PostgreSQL 15. `go test ./internal/service/ ./internal/ ./docs/...`, `make fmt-check vet lint` pass. The full suite and `make test-ha` not run.

## 2026-12-10 — Plans show what depends on a drifted item (Phase 81.4)

- **Added:** in a plan, each drifted item lists as `dependents` every item of that Host that `requires` it, directly or through others, including compliant ones; `machinarchy assignments plan` prints them as `required by`. Items in conflict on the Host are left out.
- **Unchanged:** derived when the plan is read; nothing is stored, and the plan hash, approval and apply are as before.
- **Not implemented:** Host Relationships (ADR-091) are roadmap 81.5.
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./docs/...` (SQLite), `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-10 — ADR-091 accepted (Phase 81.2)

- **Docs:** the owner accepted ADR-091 (Host Relationships); its status and the ADR index say so.
- **Not implemented:** Host Relationships and the plan's `impact` section are roadmap 81.5.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — ADR-091 proposed: Host Relationships (Phase 81.1)

- **Docs:** `docs/adr/ADR-091-host-relationships.md` proposes operator-declared "depends on" relationships between Hosts or their services, listed in a plan with their transitive dependents. ADR index updated.
- **Not implemented:** nothing in the code changes; the ADR waits for the owner (81.2).
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — CI: build checks and race tests run in parallel

- **Changed:** the `verify` job is split into `checks` (tidy, gofmt, vet, build, smoke, lint), `test` (race tests in three shards: `service`, `store` with `dispatch`, and all other packages) and `coverage` (joins the shard profiles into the same `machinarchy-coverage` artifact). `ci-gate` and the release job need all three. `make coverage` takes `TEST_PKGS` (default `./...`).
- **Why:** `verify` took 9m16s, of which race tests were 7m08s. The new duration is not measured.
- **Note:** Go caches use new keys, so runs start cold until a push to `main` has saved them.
- **Checks:** the workflow YAML parses and every `needs` names a job; the shard script, run locally with `make` stubbed, selects every package exactly once (1 + 2 + 92); `make coverage TEST_PKGS=…` on three small packages and the profile merge work; `go test ./docs/` passes. `actionlint`, the full test suite and the workflow on GitHub not run.

## 2026-12-10 — Faster tests: SQLite databases are migrated once per package

- **Changed (tests only):** new `internal/testutil/sqlitetest` migrates one SQLite database per test binary and copies it for each fixture, instead of running every migration each time (about a second under the race detector). Tests of migrations and upgrades still run them. PostgreSQL fixtures are unchanged and are now the slower part.
- **Measured locally** (`go test -race`, PostgreSQL 15, the five slowest packages together): 469s before, 311s after. `service` 466s → 304s, `store` 347s → 263s, `dispatch` 159s → 116s, `bootstrap` 190s → 151s, `agentgateway` 156s → 106s. The effect on CI time is not measured.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./...` with PostgreSQL 15, `make fmt-check vet lint tidy-check` pass. `make vuln`, `make smoke`, PostgreSQL 16 and `make test-ha` not run.

## 2026-12-10 — Revisions published from a Git commit (Phase 80.3)

- **Added:** `machinarchy configs create|publish --git` (with `--git-rev`, `--git-repository`) reads the document from a commit and records commit, path and repository on the revision (ADR-090). The API takes an optional `source` on both writes and `ifChanged` on publish (200 with the latest revision when the document is the same). The source is shown by `configs show`, `configs revisions` (new `COMMIT` column), `trace`, and in the revision, explain and provenance responses; it is in the publish audit event and kept after the Configuration is deleted.
- **Security:** the server does not contact Git and does not verify a source; it refuses user information, queries and fragments in the repository address, and the CLI removes them first.
- **Schema:** migration 000041 adds a `source` column to `configuration_revisions` and `configuration_revision_history`, both dialects.
- **Compatibility:** an older server refuses `--git` (unknown member, 400).
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`, ADR-090 status.
- **Checks:** (`GOWORK=off`) `make fmt fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` with PostgreSQL 16 passes except `TestRestoreExercise`, where the local `pg_dump` 15 refuses a 16 server; that test passes on PostgreSQL 15. `make shellcheck` fails on `scripts/dev/setup-local.sh` (SC1128, file not changed here). Standalone `make gosec` (lint includes gosec) and `make test-ha` not run.

## 2026-12-10 — ADR-090 accepted (Phase 80.2)

- **Docs:** the owner accepted ADR-090 (Git source); its status and the ADR index say so.
- **Not implemented:** `--git` and the revision source are roadmap 80.3.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — ADR-090 proposed: Git source (Phase 80.1)

- **Docs:** `docs/adr/ADR-090-git-source.md` proposes that the CLI publishes revisions from a Git commit and records commit, path and repository on each; the server never contacts Git, and the source is not verified by it. ADR index updated.
- **Not implemented:** nothing in the code changes; the ADR waits for the owner (80.2).
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — Plans show Config Policy violations (Phase 79.4)

- **Added:** each new plan (requested or drift check) is evaluated against the latest revision of every Config Policy (ADR-089 §3). The result is stored with the plan and shown as `configPolicies` in the plan API and by `machinarchy assignments plan`.
- **Unchanged:** detect only. The plan hash, approval, apply, rollouts, workflows, enforce mode and exit codes do not depend on violations.
- **Schema:** the unreleased migration 000040 also adds `config_plan_policy_results`, both dialects. A database that already ran the earlier 000040 (a development build of 79.3) does not get the table and must be recreated.
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`, ADR-089 status.
- **Checks:** (`GOWORK=off`) `make fmt fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` with PostgreSQL 16 passes except `TestRestoreExercise`, where the local `pg_dump` 15 refuses a 16 server; that test passes on PostgreSQL 15. `make shellcheck` fails on `scripts/dev/setup-local.sh` (SC1128, file not changed here). Standalone `make gosec` (lint includes gosec) and `make test-ha` not run.

## 2026-12-10 — Config Policy resource (Phase 79.3)

- **Added:** Config Policies (ADR-089): named, versioned rules from a closed set, read strictly (YAML or JSON). API `/api/v1/managed/config-policies` and CLI `machinarchy policies`. Reading needs `inventory:read`; create, publish and delete need an owner's login session and are audited (`config_policy.*`). At most 20 per workspace.
- **Schema:** migration 000040 adds `config_policies` and `config_policy_revisions`, both dialects.
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`, ADR-089 status.
- **Not implemented yet:** nothing evaluates a Config Policy; plans show no violations (79.4).
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check smoke` pass; `go test -race -count=1 ./...` passes on SQLite and on PostgreSQL 15. PostgreSQL 16, `make vuln`, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — ADR-089 accepted (Phase 79.2)

- **Docs:** the owner accepted ADR-089 (detect-only Config Policies); status updated in the ADR and `docs/adr/README.md`.
- **Planned, not implemented:** evaluation, API and CLI follow in 79.3.
- **Checks:** (`GOWORK=off`) `go test ./docs/...` pass.

## 2026-12-10 — ADR-089: detect-only Config Policies (Phase 79.1)

- **Docs:** proposed `docs/adr/ADR-089-config-policies.md`: owner-managed, versioned rules from a closed set, evaluated when a plan is created and shown in it, changing no hash, approval or apply. Indexed in `docs/adr/README.md`.
- **Planned, not implemented:** no code or schema changed; the ADR awaits the owner's decision.
- **Checks:** (`GOWORK=off`) `go test ./docs/...` pass.

## 2026-12-10 — `trace` command for applied configuration (Phase 78.2)

- **Added:** `machinarchy trace run RUN-ID` and `machinarchy trace plan PLAN-ID`: the revision and who published it, who requested the plan, every apply with its runs, hosts and approval decisions, and (owner login session) the audit events. `-o json|yaml` prints the whole record.
- **Docs:** `docs/user/commands.md`.
- **Known limitations:** people are shown by user ID; usernames appear only on audit events.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` on SQLite passes; a temporary test confirmed the CLI type decodes every field of the server's response. PostgreSQL, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — Applies stay traceable after deletion (Phase 78.4)

- **Changed:** deleting a configuration assignment now keeps its applied plans and their apply Operation links, and deleting a Configuration keeps who published each revision, so both provenance endpoints still answer. Plans that were never applied are still removed. Everything else treats a deleted plan as gone, as before.
- **Schema:** migration 000039 adds `config_plan_history`, `config_apply_history` and `configuration_revision_history`, filled in the deleting transaction and read only by provenance. They hold no item content.
- **Fixed:** provenance no longer lists a `configuration.deleted` event as one of the revision's events.
- **Known limitations:** nothing deleted before this migration can be recovered. The history rows have no retention limit.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 passes. PostgreSQL 16, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — Provenance of applied configuration (Phase 78.1)

- **Added:** `GET /api/v1/managed/config-plans/{id}/provenance` and `GET /api/v1/managed/operations/{id}/provenance`: the revision and who published it, who requested the plan, every apply of the plan (older ones included; a rollout or workflow run counts as one) with its Operations, Hosts and approval decisions, and the audit events that name them.
- **Access:** readers and above; audit events only for an owner's login session.
- **Store:** reads every apply Operation of a plan; the audit listing can filter by plan ID. No schema change.
- **Docs:** `docs/user/commands.md`, OpenAPI spec.
- **Known limitations:** no CLI yet (78.2). Deleting an assignment deletes its plans, so its applies can then be traced only through the audit trail. An enforce apply is recorded under the assignment's last editor; the standing approval's event is not linked. Up to 200 Operations are listed.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 passes. PostgreSQL 16, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — Migration lock wait no longer hits statement_timeout

- **Fixed:** waiting for the PostgreSQL migration lock was cancelled after `statement_timeout`, so a replica starting during another's long migration failed, and `TestPostgresStatementTimeout` failed in CI when packages migrated in parallel. The wait is now bounded by the migration timeout only.
- **Tests:** regression test that holds the lock longer than the statement timeout.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint` pass. New test fails without the fix with the CI error. Full `go test -race -count=1 ./...` with PostgreSQL 16: all pass except `TestRestoreExercise` (local `pg_dump` 15 against a 16 server) and one NATS e2e readiness timeout; after a final small refactor, `internal/store` and `test/e2e` rerun on PostgreSQL 15 pass. `make test-ha` not run.

## 2026-12-10 — Explain API and CLI (Phase 77.2)

- **Added:** `machinarchy explain host NAME` and `machinarchy explain item ASSIGNMENT ITEM`, over `GET /api/v1/managed/hosts/{id}/explain` and `GET /api/v1/managed/config-assignments/{id}/items/{item}/explain`. The output puts the reasons first, then the last apply, the last plan, the desired items and, for owners with a session, audit events.
- **Access:** readers and above; changes and Host messages still need `runs:execute`. An unknown item is a 404.
- **Docs:** `docs/user/commands.md`, OpenAPI spec. No schema change.
- **Not implemented:** actors are shown as user IDs outside audit events. A rollout that has not reached a Host is not given as a reason.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint vuln smoke` pass; `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 passes. `make tidy-check` passed before the final lint fixes. PostgreSQL 16, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run. Not tried against a real Host.

## 2026-12-10 — Explain read model (Phase 77.1)

- **Added:** a service read model that explains one Host, or one item of a configuration assignment: desired items, the pinned revision, the last plan and last apply with who made them, and why anything was skipped, failed or is held back. Audit events of the assignment are included for workspace owners with a session only; callers without `runs:execute` see classes, not changes or Host messages.
- **Store:** new reads for an assignment's plans and a Host's latest apply; the audit listing can filter by target. No schema change.
- **Not implemented:** no API or CLI yet (77.2). A rollout that has not reached a Host is not given as a reason.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make test` and `make test-postgres` on PostgreSQL 15 pass. Race detector, PostgreSQL 16, `make test-ha` not run.

## 2026-12-10 — Workflow API, CLI and run status (Phase 85.3)

- **Added:** workflows are usable through `/api/v1/managed/workflows` and `/api/v1/managed/workflow-runs/{id}` (create, publish, read, start, pause, resume, abort, approve, reject) and `machinarchy workflows`. A run's status shows batches and, for each stage, step and Host, state, failure or skip reason, timing and Operation; each workflow has a run history, newest first.
- **Fixed:** the API server's service now gets the identity store that workflow runs require.
- **Docs:** `docs/user/commands.md`, `docs/operator/execution.md`, `docs/product/status.md`, ADR-088, OpenAPI spec. No schema change.
- **Not implemented:** deleting a workflow, scheduled workflow runs.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 pass. PostgreSQL 16 not run; `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Declared compensation in workflow runs (Phase 85.2)

- **Added:** when a step with `onFailure: compensate` fails on a Host, the `compensate` steps of every step that succeeded there run, the last such step's first; then the Host stops (ADR-088 §7). `stop`, the default, sends nothing more. Each compensation Operation is audited (`workflow.run_compensation_started`).
- **Behaviour:** the failure threshold pauses the run after compensation. A failed, timed-out or refused compensation pauses it at once with reason `compensation_failed`. A paused or aborted run sends no compensation. A step refused by the execution policy is now stored as a failed result. No schema change.
- **Not implemented:** no API or CLI (85.3).
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, except `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15); it passes against PostgreSQL 15. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Parallel stages and step conditions in workflow runs (Phase 85.1)

- **Added:** workflow runs execute `parallel: true` stages and `when.hostMatches` conditions (ADR-088 §7). The steps of a parallel stage start together and the run goes on only when all of them ended. A false condition skips the step for that Host, recorded as `skipped` with reason `condition_false`; it is not a failure.
- **Safety:** all steps of a parallel stage are checked before anything is sent, and its approval steps are decided before any of its steps starts. A condition that cannot be evaluated refuses the run, or pauses it later. No schema change.
- **Not implemented:** compensation is still refused (85.2). No API or CLI (85.3).
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, with two exceptions: `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15) passes against PostgreSQL 15, and `TestPostgresStatementTimeout` timed out waiting for the migration lock in the full run and passed when rerun alone. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Apply and health check steps in workflow runs (Phase 76.5)

- **Added:** workflow runs execute `apply` and `health_check` steps (ADR-088 §2, §4). Whoever starts a run passes one reviewed plan, by ID and hash, for each assignment the steps name (owner decision; ADR-088 §4 amended). An apply step sends only the planned changes; a health check waits its delay, observes every item and fails any Host that is not compliant.
- **Safety:** each batch is checked against every plan before its first step. The approval policy for `config.apply` holds the whole run. While a run that applies an assignment is unfinished, that assignment takes no other apply, rollout or run; a changed or deleted assignment aborts the run. Secret references resolve for a run's health check under the same rules as a rollout gate.
- **Schema:** migration 000038 adds `workflow_run_plans` and `workflow_runs.check_at`.
- **Not implemented:** no API or CLI (85.3). Parallel stages, conditions and compensation are still refused (85.1, 85.2). A version with two apply steps of one assignment is refused.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, except `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15); it passes against PostgreSQL 15. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Workflow runs execute sequential steps (Phase 76.4)

- **Added:** a workflow run takes fixed Hosts through the steps of one version in batches, each step an ordinary Operation, started by a new workflow controller (ADR-088 §4–§8). A failed Host takes no later step; at the failure threshold (default 1) the run pauses and sends nothing further. A Host without a result 5 minutes after the step's timeout counts as failed and the Operation is cancelled. As for rollouts, a run with no Host left to run ends `completed`, with the failures recorded.
- **Safety:** the execution setting and allow list, the stored actor, the approvals and each Host's generation and Access Profile are checked again before each step; a Host under an `enforce` assignment without an active window or suppression is sent nothing. Approval is needed when the policy asks for it over all the run's Hosts, and at each `approval` step; never by whoever created or last resumed the run. A Host is in at most one unfinished run.
- **Schema:** migration 000037 adds `workflow_runs`, `workflow_run_hosts`, `workflow_run_results` and `workflow_run_claims`. New `workflow.run_*` audit events.
- **Not implemented:** no API or CLI (85.3), so nothing outside the service can start a run yet. A run refuses `apply` and `health_check` steps (76.5), and parallel stages, conditions and compensation (85.1, 85.2). Runs are not pruned by retention.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, except `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15); it passes against PostgreSQL 15. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Versioned workflow resource with validation (Phase 76.3)

- **Added:** workflows with numbered, immutable versions (ADR-088 §1): strict YAML or JSON parsing, the five step kinds, size and count bounds, and the execution policy applied to every command when a version is written. Domain, service and store only.
- **Security:** writing needs `runs:execute`, reading `operations:read`. Documents are sealed at rest and included in key rewrap; arguments, task input and the digest are hidden without `runs:execute`; audit events (`workflow.created`, `workflow.published`) record the name and version only.
- **Schema:** migration 000036 adds `workflows` and `workflow_versions`.
- **Not implemented:** no API, CLI, delete or execution. `parallel`, `when` and `compensate` are validated and stored, but nothing acts on them.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `go test ./...` (SQLite), and on PostgreSQL 15 `go test ./internal/store/` and the workflow service test pass. `make test-postgres` (PostgreSQL 16) failed only in `TestRestoreExercise` because the local `pg_dump` is version 15. Race detector, `make vuln`, `make smoke` and `make test-ha` not run.

## 2026-12-10 — ADR-088 accepted (Phase 76.2)

- **Changed (docs only):** the owner accepted ADR-088 (multi-step workflows).
- **Not implemented:** there is no workflow resource or execution yet (76.3, 76.4, 85.1–85.3).
- **Checks:** `GOWORK=off go test ./docs/...` pass. No code changed, so no other checks run.

## 2026-12-10 — Workflow ADR proposed (Phase 76.1)

- **Docs:** ADR-088 proposes multi-step workflows (vision G4): versioned stages of `run`, `capability`, `apply`, `health_check` and `approval` steps, run over Hosts in batches through ordinary Operations; plans and approval fixed when a run is created; `hostMatches` conditions, per-step timeouts, `stop` or declared `compensate`. It scopes out a Host maintenance state, expressions and step outputs. Indexed in `docs/adr/README.md`.
- **Status:** proposed only; awaits owner acceptance (76.2). Nothing implemented.
- **Checks:** `go test ./docs/...` pass. No code changed, so no other checks run.

## 2026-12-10 — Data race in a dispatch test fixed

- **Fixed (test only):** the parallel subtests of `TestConfigSecretsOnAgentHosts` shared the parent's `err`, which could fail a run with the race detector.
- **Checks:** (`GOWORK=off`) `make fmt`, `go test -race -count=20 -run TestConfigSecretsOnAgentHosts ./internal/dispatch/` and `make coverage` (full suite with race detector) pass.

## 2026-12-10 — Rolling back an assignment, documented and tested (Phase 75.5)

- **Docs:** rollback is moving an assignment to an earlier revision, then a normal plan and apply (owner's choice over a rollback command). `docs/operator/execution.md` lists what that restores per item type and how to compensate for the rest; `docs/user/commands.md` links to it.
- **Tests:** a rollback sends nothing until applied, sends only what the earlier revision declares, and aborts an unfinished rollout; an explicit `absent` item removes what it leaves behind.
- **Limitations:** no new behavior. Nothing refuses a rollback of items that cannot be undone. The per-type host behavior is taken from the item documentation and was not tried on a real Host.
- **Checks:** (`GOWORK=off`) `make fmt`, `make fmt-check tidy-check vet lint`, `go test ./docs/...`, `make vuln`, `make smoke`, `make test-postgres` on PostgreSQL 15 and the rollback, rollout and apply service tests on PostgreSQL 16 pass. `make coverage` (race detector) failed once on an existing data race between parallel subtests in `internal/dispatch/config_secrets_test.go`, which this change does not touch; every other package passed, and `go test -race ./internal/dispatch/` passed on rerun. `TestRestoreExercise` failed on PostgreSQL 16 and passed on 15. `make test-ha` not run.

## 2026-12-10 — Batch size limit per assignment (Phase 75.4)

- **Behavior:** an assignment may set `maxBatchSize`, the most Hosts changed at once (owner's choice of blast-radius limit, vision G3). An apply without a rollout that would change more is refused; so is a rollout whose `batchSize` or `canarySize` is larger. The limit is checked again before each batch, which pauses the rollout. Detect mode only, since enforce applies are not batched (ADR-085 §6). Without it nothing changes.
- **API and CLI:** optional `maxBatchSize` on config assignments; `assignments create|update --max-batch-size N` (`0` removes it). An older client that updates an assignment drops the limit, because an update replaces the whole definition.
- **Schema:** migration 000035 adds `config_assignments.max_batch_size`; the assignment audit events record it.
- **Not implemented:** no limit on the total Hosts of a rollout beyond `maxTargets`, and no failure cap.
- **Checks:** (`GOWORK=off`) `make fmt`, `make api-docs`, `make fmt-check vet lint`, `go test ./...`, `make test-postgres` on PostgreSQL 15, and the service batch-limit, rollout, apply and assignment tests on PostgreSQL 16 pass. Race detector, `make vuln`, `make smoke`, `make test-ha` and real Hosts not run.

## 2026-12-10 — Second approval after a rollout's canary (Phase 75.3)

- **Behavior:** a rollout that needs approval and has a canary now needs two (ADR-087): the first covers the canary, the second is asked once the canary has succeeded and passed its health gate. Nothing is sent while it waits; rejection or expiry aborts. Other rollouts, and those created before the upgrade, keep one approval.
- **API and CLI:** `POST /config-rollouts/{id}/approve` and `/reject` take `{"stage": 1|2}` (no body means 1) and refuse a stage that is not waiting; `assignments rollout approve|reject --stage`. `GET /config-rollouts/{id}` adds `twoStages` and `secondApproval`.
- **Security:** neither approval may come from whoever started the rollout, nor the second from whoever last resumed it. The store refuses a release after the canary without a stored second approval. New audit event `config_assignment.rollout_approval_requested`; approval, rejection and request events name the stage.
- **Schema:** migration 000034 adds `config_rollouts.two_stages`, `created_by_user_id` and `second_approval`.
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 `make test-postgres` plus the rollout and apply service tests pass. No real Hosts; `make test-ha` not run.

## 2026-12-10 — ADR-087 accepted (Phase 75.2)

- **Changed (docs only):** the owner accepted ADR-087 (second approval after a canary). The Proposed status added to the ADR index for it is removed again.
- **Not implemented:** one approval still covers a whole rollout.
- **Checks:** `GOWORK=off go test ./docs/...` and `make fmt` pass.

## 2026-12-10 — ADR-087 proposed: second approval after a canary (Phase 75.1)

- **Added (docs only):** `docs/adr/ADR-087-canary-stage-approval.md`, status Proposed: a rollout that needs approval and has a canary asks for a second approval before the other Hosts. The ADR index gains the Proposed status again.
- **Not implemented:** one approval still covers a whole rollout.
- **Checks:** `GOWORK=off go test ./docs/...` and `make fmt` pass.

## 2026-12-10 — Health gates between rollout batches (Phase 74.4)

- **Added:** `rollout.healthGate.delaySeconds` (0–3600, default 60) on `POST /config-plans/{id}/apply`, and `assignments apply --health-gate [--health-gate-delay]` (ADR-086 §3–§6). `GET /config-rollouts/{id}` and `assignments rollout show` show each batch's gate and the Hosts that failed it.
- **Behavior:** after every batch but the last, `config.observe` checks every item on the Hosts that succeeded; the next batch is released only when all are compliant. Anything else, including no result in 20 minutes, pauses the rollout. Resume runs the gate again. Rollouts without a gate are unchanged.
- **Security:** the checks made before a release also run before a gate sends anything. Secrets of a gate's Operations resolve through the rollout's plan, only while that gate is checking and the rollout is running. Resume also confirms protected environments of the Hosts still to be checked. New audit events `config_assignment.rollout_gate_started`, `_gate_passed`, `_gate_failed`.
- **Schema:** migration 000033 adds `config_rollouts.health_gate_delay` (-1 = no gate) and `gates`.
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 `make test-postgres` plus the rollout and apply service tests pass. No real Hosts; `make test-ha` not run.

## 2026-12-10 — Rollouts can start with a canary batch (Phase 74.3)

- **Added:** `rollout.canarySize` on `POST /config-plans/{id}/apply` and `assignments apply --canary-size` (ADR-086 §2): the first batch has that size, from 1 to one less than the Hosts to change. `GET /config-rollouts/{id}` and `assignments rollout show` show it.
- **Behavior:** one failed canary Host aborts the rollout, whatever the failure threshold, also while paused. A canary Host refused at release means nothing is sent to any Host. Rollouts without a canary are unchanged.
- **Schema:** migration 000032 adds `config_rollouts.canary_size`, default 0.
- **Not implemented:** health gates (74.4).
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 `make test-postgres` plus the rollout and apply service tests pass. No real Hosts; `make test-ha` not run.

## 2026-12-10 — ADR-086 accepted (Phase 74.2)

- **Changed (docs only):** the owner accepted ADR-086 (canary batches and health gates). The Proposed status added to the ADR index for it is removed again.
- **Not implemented:** canary and health-gate code starts with 74.3.
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — ADR-086 proposed: canary batches and health gates (Phase 74.1)

- **Added (docs only):** `docs/adr/ADR-086-canary-health-gates.md`, status Proposed: a rollout may start with a canary batch that must fully succeed, and may observe each batch's items after a delay before releasing the next. The ADR index gains the Proposed status again.
- **Not implemented:** nothing in the code changes until the owner accepts the ADR (74.2).
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — Start, watch, resume and abort a rollout (Phase 73.5)

- **Added (API):** `POST /config-plans/{id}/apply` takes `rollout` (`batchSize`, `failureThreshold`); `GET /config-rollouts/{id}` returns state, reason and per-batch and per-Host results; `POST .../pause`, `/resume`, `/abort`, `/approve`, `/reject`. CLI: `assignments apply --batch-size --failure-threshold` and `assignments rollout show|pause|resume|abort|approve|reject`.
- **Security:** resume needs `runs:execute`, confirms the protected environments of the unreleased Hosts again, and is refused when the approval no longer holds, the assignment changed or the lifetime ended. Approve and reject need `runs:approve` and someone other than whoever started the rollout. New audit events `config_assignment.rollout_approved`, `rollout_rejected`, `rollout_resumed`.
- **Changed:** reading the apply of a rolled-out plan covers all released batches, has `rolloutId`, and stays `pending` until the rollout ends.
- **Beyond ADR-085 §4:** abort also withdraws a rollout that waits for approval.
- **Not implemented:** web UI; listing rollouts (the ID comes from the start request or from reading the plan's apply).
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 the store tests and the rollout and apply service tests pass. The 100-Host exit check is a service test with simulated Host results; no real Hosts. `make test-ha` not run.

## 2026-12-10 — Rollouts release one batch at a time and pause on failures (Phase 73.4)

- **Added:** a `config_rollout` controller (ADR-085 §2–§5). It records each released Host's result, releases the next batch only when the previous one's Operations have ended, and pauses when failures reach the threshold. A Host that no longer matches the rule, changed, or gained a conflicting item is sent nothing and counts as failed. State and Operations are written in one version-checked transaction, so a restart or second replica cannot release a batch twice.
- **Fails closed:** the rollout is aborted when its assignment changed, after 24 hours, or when nobody approved it in time; it pauses when its actor or approver lost the permission, the policy newly requires approval, a Host is in an unconfirmed protected environment, or the rule matches more than `maxTargets`.
- **Audit:** `config_assignment.rollout_batch_released`, `rollout_paused`, `rollout_aborted`, `rollout_completed`, by `rollout-controller`.
- **Not implemented:** there is no API or CLI, so nothing can start, approve, resume or abort a rollout yet (73.5); reading the apply of a rolled-out plan still shows only its latest batch.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make test-postgres POSTGRES_IMAGE=postgres:15-alpine`, the rollout and apply service tests on PostgreSQL 15, `make vuln` and `make smoke` pass. `make test-ha` not run.

## 2026-12-10 — Rollout state is stored (Phase 73.3)

- **Added:** a rollout type with its validation (ADR-085): batch size, failure threshold (default 1), batches fixed at creation in plan order, per-Host planned items and fingerprints, per-batch status. Migration 000031 adds `config_rollouts` and `config_rollout_hosts` (both engines, additive). Creating a rollout is audited as `config_assignment.rollout_created`.
- **Rules:** an assignment has at most one unfinished rollout and takes no apply while it has one; assignments in `enforce` mode are refused. Applies without a rollout behave as before. Deleting an assignment removes its rollouts, as it removes its plans.
- **Not implemented:** nothing creates, releases or pauses a rollout yet (73.4), and there is no API or CLI (73.5).
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test -race ./internal/domain/... ./internal/store/...`, `make test-postgres POSTGRES_IMAGE=postgres:15-alpine`, and `go test` for `internal`, `internal/service`, `internal/bootstrap`, `internal/transport/...`, `internal/controlmanager` and `docs` pass. `make test-ha`, e2e and the full suite not run.

## 2026-12-10 — ADR-085 accepted (Phase 73.2)

- **Changed (docs only):** the owner accepted ADR-085 (batched rollouts). The Proposed status added to the ADR index for it is removed again.
- **Not implemented:** rollout code starts with 73.3.
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — ADR-085 proposed: batched rollouts (Phase 73.1)

- **Added (docs only):** `docs/adr/ADR-085-rollouts.md`, status Proposed: a config apply may be released in batches that pause at a failure threshold. The ADR index gains a Proposed status.
- **Not implemented:** nothing in the code changes until the owner accepts the ADR (73.2).
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — Agent gateway store calls have a deadline (Phase 59.4)

- **Fixed:** the store calls of agent registration, lease renewal and signature-key lookup, and delivery provisioning, are bounded by the gateway's connect timeout (default 5s) and end when the request is cancelled; before, a hung database held them forever. Register and renew answer a retryable `unavailable`; a message whose key cannot be looked up is refused as before.
- **Known limitation:** the live-lease check for results and command streams still uses the caller's context only.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test -race` for `internal/agentgateway`, `internal/transport/grpc` and `internal/bootstrap`, `go test` for `internal`, `docs` and `test/e2e`, and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.

## 2026-12-10 — `__Host-` session cookie that expires with the session (Phase 59.3)

- **Changed (security):** in production the session cookie is `__Host-auth_token`, so a sibling subdomain cannot plant it; `auth_token` is ignored there. Development keeps `auth_token`.
- **Fixed:** the cookie's `Max-Age` and `Expires` follow `MACHINARCHY_SESSION_TTL` instead of a fixed 24h.
- **Upgrade note:** existing browser sessions end; log in again. Scripts that send the cookie must use the new name. Bearer tokens are not affected.
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `go test` for `internal/transport/...`, `internal/cli/...`, `internal/bootstrap`, `internal`, `docs` and `test/e2e`, `go test -race` for `internal/transport/http/...` and `internal/bootstrap`, and `make smoke` pass. Not tried with a real browser. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/operator/settings.md`, regenerated OpenAPI files.

## 2026-12-10 — Cookie-authenticated writes must be same-origin (Phase 59.2)

- **Added (security):** a `POST`, `PUT`, `PATCH` or `DELETE` under `/api/v1` authenticated by the session cookie needs `Sec-Fetch-Site: same-origin`, or an `Origin` that is the request host or in `MACHINARCHY_CORS_ALLOWED_ORIGINS`; otherwise 403, audited as `authz.denied` with target `cross_origin`. In production a plain-http origin of the same host is refused. Bearer requests are exempt.
- **Upgrade note:** a script that sends the session cookie must also send `Origin`. Behind a proxy that rewrites `Host`, the public origin must be configured.
- **Known limitation:** `POST /api/auth/logout` is outside the guard.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test` for `internal/transport/...`, `internal/cli/...`, `internal/bootstrap`, `internal`, `docs` and `test/e2e`, `go test -race` for `internal/transport/http/...` and `internal/bootstrap`, and `make smoke` pass. Not tried with a real browser. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/operator/settings.md`, `docs/operator/observability.md`.

## 2026-12-10 — One strict JSON body decoder for the API (Phase 59.1)

- **Changed (security):** every route with a body decodes it with `internal/transport/http/jsonbody`. A body that is not `application/json` (form, `text/plain`, none declared) gets 415 and is not read, so an HTML form can no longer post to the API. Unknown members and trailing values get 400. Replaces `c.Bind`, `bindStrict` and the runtime-config decoder.
- **Upgrade note:** clients that send extra fields or a non-JSON content type now fail.
- **Changed:** the runtime-config routes are bounded by the server body limit (default 1 MiB) instead of their own 2 MiB truncation.
- **Not done:** the CSRF guard for cookie sessions (59.2); routes without a body still accept any request.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test` for `internal/transport/...`, `internal/cli/...`, `internal/bootstrap`, `internal`, `docs` and `test/e2e`, `go test -race` for `internal/transport/http/...` and `internal/bootstrap`, and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/api/README.md`, regenerated OpenAPI files.

## 2026-12-09 — JSON logging before configuration loads (Phase 58.3)

- **Fixed:** `api`, `controlmanager` and `monolith` install the JSON logger at `info` before loading configuration, so a configuration error is a JSON line on stdout (before: plain text on stderr). The configured level applies once it is loaded.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go build ./...`, `go test ./cmd/... ./internal/ ./docs/...` and `make smoke` pass. Race detector, PostgreSQL, `make test-ha` and the full suite not run.

## 2026-12-09 — Log lines carry a `component` attribute (Phase 58.2)

- **Implemented:** `store.Config` takes a logger and bootstrap hands every part it builds the process logger with `component` set: `store-migrations`, `store-accounts`, `store-resources`, `store-agents`, `store-management`, `control-manager`, `host-prober`, `scheduler`, `drift-checker`, `dispatcher`, `operation-controller`, `facts-refresh`, `packages-refresh`, `facts-history`, `output-retention`, `audit-anchor`, `denial-audit`, `token-audit`, `agent-keys`, `agent-secrets`, `agent-delivery`. Broker, delivery, gateway and gRPC lines already had one.
- **Known limitation:** direct `slog` calls (for example in bootstrap, and the HTTP server's error log) still have no `component`.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go build ./...`, `go test -race` for `internal/store/...`, `internal/bootstrap`, `internal` and `docs`, and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.

## 2026-12-09 — `MACHINARCHY_LOG_LEVEL` overrides the stored log level (Phase 58.1)

- **Fixed:** the variable (or `--log-level`, or the bootstrap file) was replaced by the stored `logging.level` right after start. When set, it now pins the level of that process, also across later configuration publishes. Unset, the stored level applies and hot reload works as before. A `log level` line at start shows level and source.
- **Upgrade note:** a deployment that already sets the variable (the old `.env.example` set `info`) no longer follows `logging.level`; remove it to change the level at runtime. `.env.example` now leaves it commented out.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test -race` for `internal/bootconfig`, `bootstrap` and `runtimeconfig`, `go test ./internal/ ./docs/...` and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/operator/settings.md`, `docs/developer/local-environment.md`.

## 2026-12-09 — Events trigger early drift checks (Phase 72.1)

- **Implemented:** a `detect` or `enforce` assignment is checked before its interval when it changed, or when a Host it matches had an event (agent enrolment, agent reconnect after an expired lease, changed facts). At most once per 5 minutes after its previous check; events in between collapse into one. Early checks share the 20-per-step budget. Log line `drift check handled` has a `trigger` field.
- **Schema:** migration `000030_config_host_events` (SQLite and PostgreSQL), one row per Host.
- **Known limitations:** the cooldown is fixed, not configurable; it is per assignment, so a Host matched by several assignments can get one early check from each. A Host that starts matching only through a label or group change triggers nothing. Not tried against a real agent.
- **Checks (GOWORK=off):** `make fmt`, `make vet`, `make lint`, `go test -race ./...` (SQLite), PostgreSQL 15 for `internal/store/...`, `service`, `agentgateway`, `controlmanager`, `bootstrap` and `transport/...`, `make smoke`, `make test-ha`, `make vuln` and `make tidy-check` pass. With the default PostgreSQL 16 image, `TestRestoreExercise` fails locally because the installed `pg_dump` is 15. Fuzz, `make images` and a run with a real agent not done.
- **Docs:** `docs/operator/observability.md`, `docs/developer/architecture.md`.

## 2026-12-09 — Local runs of agent catalogs are stored and shown (Phase 71.2c)

- **Implemented:** results of runs an agent made on its own are stored once by agent and `operation_id`, however often it repeats them after reconnecting (migration `000029_config_local_runs`, SQLite and PostgreSQL). A run is kept only if that agent holds the catalog at that revision or a later one; of its output only item IDs, statuses and error classes are kept; the newest 20 per assignment and Host stay. Local runs are not enforcement attempts.
- **Implemented:** the assignment drift view has a `local` list (and each Host drift entry a `local` object): delivery state, `notConvergingLocally`, catalog expiry, last local run with changed and failed items, dropped results, and `catalogSuspended`. `assignments drift` and `hosts drift` print it. Swagger regenerated.
- **Deviation:** `catalog_suspended` is shown in the drift views, not as a Host status condition, which the Host check overwrites.
- **Known limitation:** the controller signs a new revision at half the validity, and the agent starts it with fresh failure and flapping counters. While an agent is connected, its own suspension therefore lasts at most that long (30 minutes by default). The controller's enforcement suspension (70.1) still removes the catalog. No audit event or metric for local runs; not tried against a real agent.
- **Checks (GOWORK=off):** `make fmt-check`, `make vet`, `make lint`, `go test -race ./...` (SQLite), PostgreSQL 15 for `internal/store/...`, `service`, `agentgateway`, `controlmanager`, `bootstrap` and `transport/...`, `make smoke`, `make test-ha`, `make vuln` and `make tidy-check` pass. `tidy-check` first failed on two `go.sum` lines of protocol v0.1.12 left by 71.2a; they are removed. Fuzz, `make images` and a run with a real agent not done.
- **Docs:** `docs/user/commands.md`, `docs/operator/observability.md`.

## 2026-12-09 — Controller delivers and withdraws agent-local catalogs (Phase 71.2b)

- **Implemented:** a newly signed catalog is queued for the agent as `catalog.install`, in the same transaction, and sent again if that command expired undelivered. `catalog.remove` is queued, and repeated until answered or the catalog expires, when the Host may no longer hold it: a maintenance window or suppression, a suspended item (70.1; the Host's whole catalog goes), a lost standing approval or editor permission, a changed assignment (local convergence or enforce turned off), a Host that no longer matches, or a Host moved to another agent. Migration `000028_config_catalog_delivery` (SQLite and PostgreSQL): catalog commands share the `agent_result_acks` queue (new `type`, `input`); `config_catalogs` records the delivery state and the agent's result code.
- **Implemented:** a Host is stored as not converging locally when the agent answers `local_convergence_disabled`, or takes an install and never answers (`unanswered`: an agent too old to know the command discards it). The next signature tries again; pushed applies are unaffected.
- **Limitations:** the delivery state is stored and a refusal is logged, but no API or CLI shows it yet. Results of local runs are still acknowledged and dropped (71.2c). A deleted assignment sends no removal; its catalogs run until they expire, as on an offline Host. Not tried against a real agent.
- **Checks (GOWORK=off):** `go test -race ./...` (SQLite) pass; `make lint`; `internal/store/...`, `internal/service`, `internal/agentgateway`, `internal/controlmanager` on PostgreSQL 15 pass. Smoke, HA and `make security` not run.
- **Docs:** `docs/user/commands.md`.

## 2026-12-09 — Controller signs agent-local convergence catalogs (Phase 71.2a)

- **Implemented:** the controller pins `machinarchy-agent/protocol` v0.1.14, the release with catalogs that carry no fingerprints (ADR-0015 D9). An enforce assignment may set `localConvergence` (API, CLI `--local-convergence`, `--local-interval` default 15m, 5m to 24h, `--local-window` default 1h, at least twice the interval, at most 24h); other modes refuse it. Migration `000027_config_local_convergence` (SQLite and PostgreSQL) adds those columns and the table `config_catalogs`: the last signed catalog per assignment and Host, with its revision, validity and the excluded items.
- **Implemented:** `SyncConfigCatalogs`, run by the drift checker after each step, signs one `agentv1.Catalog` per matched Host that an agent serves, and signs it again at half its validity or when the assignment changes (the catalog revision grows each time). It issues only where an enforce apply would act: standing approval valid, last editor still able, no whole-assignment pause or Host suppression, protected-environment Hosts only if the approval names them, at most `maxTargets` Hosts. Items that use a secret, items that require one, and items another assignment also manages are left out and listed on the stored catalog.
- **Not implemented (71.2b, 71.2c):** delivery of `catalog.install`/`catalog.remove`, removal on pause or suspension, storing local results, not-converging-locally state, offline and reconnect tests. No audit event per issued catalog (the assignment's approval and changes are audited). The controller does not yet verify that the agent runs a version with catalog support.
- **Checks (GOWORK=off):** `go test -race ./...` (SQLite), `make lint`, and `internal/store`, `internal/service`, `internal/controlmanager` on PostgreSQL 15 pass; smoke and HA not run. `TestProtocolGoldenFixtures` now also verifies the three catalog fixtures of the protocol module.
- **Docs:** `docs/user/commands.md`; swagger regenerated.

## 2026-12-09 — Maintenance windows and suppression of enforcement (Phase 70.2)

- **Decision (owner, 2026-12-09, recommendation accepted):** windows live on the assignment; a window is a blackout (no enforcing inside it), not an allow-window; suppression covers enforcement only and never hides drift. Deviation from the recommendation: setting a pause needs what editing an assignment needs (`inventory:write` and `runs:execute`), not an owner, because an editor can already switch the assignment to `detect`; every pause is audited with its reason.
- **Added:** migration `000026_config_enforcement_pauses` (SQLite and PostgreSQL). A **window** (`startsAt`, `endsAt`, at most 7 days, starting within a year, whole assignment) and a **suppression** (starts now, at most 30 days, whole assignment or one Host) with a required reason (1 to 200 characters). While one holds, `EnforceConfigCheck` applies nothing and counts no attempt: the check is `held` with the reason (a suppressed Host alone is left out and the others are applied); the assignment shows `enforcement.state: paused`. At most 20 pauses that have not ended per assignment. API: `GET|POST /api/v1/managed/config-assignments/{id}/pauses`, `DELETE .../pauses/{pauseId}`; the drift view has a `pauses` list. CLI: `assignments pause NAME --until T --reason R [--from T | --host H]`, `assignments resume NAME PAUSE-ID`, pauses listed by `assignments drift`. Audit: `config_assignment.enforcement_paused` and `config_assignment.enforcement_resumed`. Swagger regenerated; docs in `docs/operator/observability.md` and `docs/user/commands.md`.
- **Limitations:** times are absolute UTC instants (no recurrence, no time zone); a pause covers an assignment or a Host, not one item; an assignment edit does not end a pause; no notification when one ends; not tried on a live controller. Suspension from 70.1 still has no manual resume other than editing the assignment.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make api-docs`, and with PostgreSQL 15 (`POSTGRES_IMAGE=postgres:15-alpine`): `./internal/store/...`, `./internal/service`, `./internal/controlmanager`, `./internal/bootstrap`, `./internal/transport/...` (passed). **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`.

## 2026-12-09 — Suspend enforcement of items that keep drifting (Phase 70.1)

- **Added:** an item on a Host that is still drifted after its last allowed enforce apply (3 per assignment version) is now suspended once, with a reason and time, instead of being held silently. Migration `000025_config_enforcement_suspension` (SQLite and PostgreSQL) adds `suspended_at` and `suspended_reason` to `config_enforcement_attempts`. The check's enforcement record says how many items were suspended. `GET /api/v1/managed/config-assignments/{id}/drift` has a new `suspended` list (host, item, attempts, since, reason; current assignment version only) and `machinarchy assignments drift` prints it. A suspension ends with the row: an assignment edit or a calm period of compliance.
- **Limitations:** a failed apply and drift that returns after a successful apply are not told apart (one reason); no suspension audit event or metric, no manual resume (edit the assignment); maintenance windows and suppression are 70.2; not tried on a live controller.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make api-docs`, and with PostgreSQL 15 (`POSTGRES_IMAGE=postgres:15-alpine`): `./internal/store/...`, `./internal/service`, `./internal/controlmanager`, `./internal/bootstrap`, `./internal/transport/...` (passed). **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`.

## 2026-12-09 — Standing approval of enforce assignments (Phase 69.2)

- **Added:** ADR-078 §3 standing approval. An `enforce` assignment is now saved where `config.apply` needs approval under the run approval policy (counted at `maxTargets`) or a matched Host is in a protected environment, but acts as `detect` until an owner other than its last editor approves it: `POST /api/v1/managed/config-assignments/{id}/approval` (body `expectedResourceVersion`; owner login session only; 403 for the last editor, 409 for a stale version, 400 in detect mode, where no approval is needed, or for a revision with secret references) and `machinarchy assignments approve NAME`. The approval (`ConfigStandingApproval`, table `config_standing_approvals`, migration `000024`, SQLite and PostgreSQL, audited as `config_assignment.enforcement_approved`) is bound to the assignment `resourceVersion`, the revision's document SHA-256 and `maxTargets`; any edit ends it, as does an approver who left or lost `runs:approve`. While it holds, the apply Operations are not held again (`prepareApply` takes `standing`); every re-apply is still audited. In protected environments it also names the exact Hosts matched at approval time; a Host that newly matches there is observed only (no attempts counted) until an owner approves again, and the assignment's stored `confirmEnvironment` must cover the environment. `GET` of one assignment (API and `assignments show`) now has a computed `enforcement` state: `active`, `awaiting_approval`, `approval_outdated`, `held`.
- **Changed:** `ErrEnforceNeedsApproval` and the save-time refusal of `enforce` under an approval policy are removed (the 69.1 behavior of refusing at save). Enforcement of a revision with secret references is still held (ADR-079 acceptance is separate; not built).
- **Limitations:** approval is per assignment, not per Host in unprotected environments (a Host matching later is within `maxTargets`, as ADR-078 accepts); an approval stays stored while the policy lets the apply run unapproved, and counts again if the policy later holds it again at the same version, revision and `maxTargets`; no API or CLI view of attempts yet; secret-bearing enforcement, flapping suspension and maintenance windows are later phases.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make api-docs`, and with PostgreSQL 15 (`POSTGRES_IMAGE=postgres:15-alpine`; the default 16 image fails the existing `pg_dump` restore test): `./internal/store/...`, `./internal/service`, `./internal/controlmanager`, `./internal/bootstrap`, `./internal/transport/...` (passed). **Not run:** `make smoke`, `make test-ha`, a live controller with a real approval policy and protected environment.

## 2026-12-09 — Enforce mode: bounded re-apply on drift (Phase 69.1)

- **Added:** assignments accept `mode: enforce` (`assignments create|update --mode enforce`). The drift checker now also checks `enforce` assignments; when a check's plan is complete the Control Manager (`EnforceConfigCheck`) applies the drifted items through the existing apply path (fingerprints, allow lists, host scope, `maxTargets`, audit), as the assignment's last editor rebuilt from storage (`storedPrincipal`, shared with schedules). `ApplyConfigPlan` was split so `prepareApply` builds the Operations without storing them. Bounds: at most 3 applies per item and Host per assignment version, backoff of one then two check intervals, attempts forgotten after 8 calm intervals, only a check no older than one interval is enforced, each check once, 20 per step. Migration `000023_config_enforcement` (SQLite and PostgreSQL): `config_enforcements` (one row per handled check, with outcome and reason) and `config_enforcement_attempts`. Audit source `drift-enforce`; metric `machinarchy_drift_enforcements_total{outcome}`. Swagger regenerated; docs in `docs/operator/observability.md`, `docs/operator/threat-model.md`, `docs/user/commands.md`.
- **Fails closed (owner 2026-12-09: split standing approval into 69.2):** `enforce` is refused at save time where `config.apply` needs approval under the current policy; a later policy change, a revision with secret references, or a Host in a protected environment records the check as `held` and the assignment acts as `detect`. Nothing here implements the standing approval of ADR-078 §3.
- **Limitations:** no API or CLI view of attempts or why an item stopped (log line `drift enforcement handled` and the tables only); a check counts attempts before the apply is stored, so an apply refused because the previous one still runs uses an attempt; flapping detection, suspension and maintenance windows are F3; not tried on a live controller or real hosts.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make test-postgres` and `./internal/service ./internal/controlmanager ./internal/bootstrap ./internal/transport/...` on PostgreSQL 15 (passed), `make api-docs`. **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`, enforcement on a live controller.

## 2026-12-09 — Drift classification, API and CLI (Phase 68.3)

- **Added:** the latest periodic drift check is classified as `compliant`, `drift`, `error` (could not observe; transient), `acknowledged` (assignment edited after the check), `checking` or `unknown`, per assignment and per host. API: `GET /api/v1/managed/config-assignments/{id}/drift` (class, per-host class, drifted item IDs, error classes, recent history) and `GET /api/v1/managed/hosts/{id}/drift` (needs `inventory:read` and `operations:read`; no changes or messages). CLI: `assignments drift NAME` and `hosts drift NAME` (exit 0 whatever the state; `-o json|yaml`). Service: `GetConfigAssignmentDrift`, `GetHostDrift`; `ErrNoDriftChecks` now maps to 400. Swagger regenerated; docs in `docs/operator/observability.md` and `docs/user/commands.md`.
- **Interpretation:** "acknowledged change" is implemented as a check made against an older assignment version than the current one (the owner has since edited the rule); the roadmap did not define it. No new exit code was added for drift.
- **Limitations:** nothing stores the class, it is computed on read from the latest check's plan; a host view reads at most 200 assignments and each assignment's latest plan; `hosts show` and `assignments show` do not print the drift (use the `drift` commands); no alerting, enforce (F2), windows (F3) or event triggers (F5); "drift within the interval" is not tested on a live controller.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed after adding the two routes to the authorization matrix in `internal/bootstrap/authz_matrix_test.go`), `make test-postgres` and `./internal/service ./internal/bootstrap ./internal/transport/...` on PostgreSQL with `POSTGRES_IMAGE=postgres:15-alpine` (passed), `make api-docs`. **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`.

## 2026-12-09 — Periodic drift checks of detect assignments, with history (Phase 68.2)

- **Added:** a `drift-check` controller observes every config assignment in `detect` mode once per `MACHINARCHY_DRIFT_CHECK_INTERVAL` (default `15m` after owner decision D6 of 2026-12-09 — about 500 hosts; minimum `1m`; `0` turns it off). A check is an ordinary `config.observe` plan with no creator and audit source `drift-check`; it changes no host. `ManagedResourceService.CheckConfigAssignment` makes and records it (the plan builder was split out of `PlanConfigAssignment` as `planAssignment`, behaviour unchanged). Migration `000022_config_reconciliations` (SQLite and PostgreSQL) stores the reconciliation history; `ConfigReconciliationRepository` finds due assignments and lists the history. At most 20 checks per step per workspace; an assignment with a running plan is skipped; a rule that cannot be planned is recorded as `refused` and retried only after the interval. Metrics `machinarchy_drift_checks_total` and `machinarchy_drift_check_failures_total`. Docs: `docs/operator/observability.md`, `docs/developer/architecture.md`.
- **Limitations:** nothing shows the history or classifies drift yet (68.3); the history row is written after the plan, not in the same transaction; checks follow the interval only, not assignment or revision changes (F5); no enforcement (F2). Checks start by default on upgrade for installations that have `detect` assignments.
- **Checks run** (all with `GOWORK=off`, because the parent `go.work` shadows the pinned agent module): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make test-postgres` with `POSTGRES_IMAGE=postgres:15-alpine` plus `./internal/service ./internal/controlmanager ./internal/bootconfig ./internal/bootstrap` on PostgreSQL (all passed; with the default image 16 only `TestRestoreExercise` fails, on the local `pg_dump` 15 mismatch). **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`, a long-running check that drift is found within the interval on a live controller.

## 2026-12-09 — `pre-push` hook refuses unsigned commits

- **Added:** `.githooks/pre-push` blocks pushing commits that no remote has and that carry no signature; `scripts/dev/setup-local.sh` requires it with the other hooks; `CONTRIBUTING.md` says so. (Branch written 2026-12-05, merged 2026-12-09.)
- **Limits:** it checks that a signature exists, not that GitHub shows it as Verified, and runs only where `core.hooksPath` is `.githooks`.
- **Checks run:** manual push test in a scratch repository (unsigned refused, signed accepted, branch deletion accepted); `shellcheck .githooks/pre-push`. No Go tests (no Go change).

## 2026-12-09 — CLI schema goldens for `hosts packages`, `hosts import`, `config show` (Phase 57.1)

- **Added:** `-o json|yaml` schema goldens (names and types, N-01/N-02) for `hosts packages`, `hosts import` and `config show` in `internal/cli/commands/testdata/schema/`, run by `TestOutputSchemas`. `config show` is shape-only because it prints file paths.
- **Limitations:** other `-o` commands still lack goldens (`hosts agent`, `audit prune`, `run` approve/cancel/exec results, `switch` server list, schedule and host-group writes); not planned further. The parent `go.work` shadows the pinned agent module, so checks ran with `GOWORK=off`.
- **Checks run:** `go test ./internal/cli/...` and `golangci-lint run ./internal/cli/...` (both with `GOWORK=off`), `go vet`, `make fmt`. **Not run:** full suite, PostgreSQL, e2e.

## 2026-12-09 — `ci-gate` job as the only required check

- **Changed:** `ci.yml` has a `ci-gate` job that needs `changes`, `docs`, `verify`, `security` and `images` and fails when one failed or was cancelled (skipped passes); `WORKFLOWS.md` says to require only it.
- **Why:** the rulesets `protect-main` and `protect-release-branches` require push-only jobs (`ha`, release, publish, scan, sign) that never report on a pull request, so pull requests wait forever. Same fix as in machinarchy-agent.
- **Not done:** the live rulesets still list the old checks. After this merges and `ci-gate` has reported once, the owner replaces the required checks with `ci-gate` alone (a security setting, not changed here).
- **Checks run:** YAML parse of `ci.yml`. **Not run:** actionlint, and no run on GitHub yet.

## 2026-12-09 — Item dependencies: `requires`, ordering and skipped results (Phase 56.4)

- **Added:** a configuration item may hold `requires`. The protocol's document check (ADR-084 §2) refuses unknown ids, self-references, duplicates, over-limit lists and cycles on write; tests cover each refusal and that the canonical form keeps the edge. Plan and apply inputs carry `requires` only between the items they include (a conflicting item at plan time, a compliant one at apply time). The plan lists each item's `requires`; the apply shows `skipped` items with class `dependency_failed` and `blockedBy`; the CLI prints "(after …)" in plans and "(blocked by …)" plus a `skipped` count in applies. API: `requires` on plan items and `blockedBy` on apply items; swagger regenerated.
- **Changed:** pins agent protocol v0.1.12 and executor v0.12.0 (checksums are the release's `checksums.txt` digests). The controller accepts `skipped` only from `config.apply`, only with class `dependency_failed` and one to 16 `blockedBy` ids it sent as that item's `requires`; anything else is an invalid result. A target with a skipped item and no failed one ends `items_skipped`; with a failure it stays `items_failed`.
- **Limitations:** edges exist inside one revision only; a dependency compliant at plan time is not observed again at apply. The stage E exit checks and a real-host run of ordering are owner steps (56.5). The end-to-end test was not extended for `requires`.
- **Checks run:** with `GOWORK=off` (the parent `go.work` points at an agent checkout still at v0.11.0): `go test` for `internal/domain/...`, `internal/service`, `internal/cli/...`, `internal/transport/...` (before the new tests, then the new ones focused), `make api-docs`, `make fmt`.

## 2026-12-09 — Accept ADR-084 and amend ADR-076, ADR-077 and the provider contract (Phase 56.2)

- **Changed:** ADR-084 is Accepted (owner, with the proposed answers to its two open points: `blockedBy` lists direct dependencies; compliant dependencies are not observed again at apply). ADR-077 §1 now allows `requires`; ADR-076 §5 says a dependency is not a conflict; the provider contract gets the ordering rule, the `skipped` status, the `dependency_failed` class and a test line.
- **Planned, not implemented:** the agent protocol field and executor (56.3), and the controller side (56.4).
- **Checks run:** none applicable (docs only).

## 2026-12-09 — Propose ADR-084 for item dependencies (Phase 56.1)

- **Added:** `docs/adr/ADR-084-item-dependencies.md`, status Proposed: `requires` between items of one revision, topological order with document-order ties, cycles refused on write, a `skipped` result with `blockedBy` and class `dependency_failed`, `items_skipped` in reports. Indexed in `docs/adr/README.md`.
- **Planned, not implemented:** all of it; it amends ADR-077 and the provider contract only when the owner accepts it (step 56.2). Two open points are listed for the owner.
- **Checks run:** none applicable (docs only). **Not run:** a link check (the repository has none).

## 2026-12-09 — `user` and `group` items (Phase 55.2)

- **Added:** configurations accept `user` and `group` items for local accounts (the rules are the agent's ADR-0013); two users or two groups with one name conflict, and a user and a group may share a name. Parser tests cover the refusals. The root-executor end-to-end test creates a group and a user over SSH and agent, requires identical results, an unchanged second apply and a refusal outside the scope.
- **Changed:** pins agent protocol v0.1.11 and executor v0.11.0; the checksums are the release asset digests GitHub reports. The default 60 s limit still applies to account items.
- **Security:** account changes run as root, limited by `config.observe|apply user|group NAME` allow-list lines, one exact name each, plus `config.apply group G` for each group a user would join, leave or have as primary; the executor refuses protected accounts and groups whatever the scope says. Membership of a privileged group such as `sudo` gives root once the account can log in.
- **Limitations:** a Host needs a root executor service of 0.11.0 or later. Passwords, SSH keys, sudo rules and home directories are not managed. Items are not ordered, so a user whose group is new takes a second apply. A started `useradd`/`usermod`/`userdel` outlasts a cancel or deadline. End-to-end covers creating a group and a user on Debian 12; modification, removal and protected accounts are left to the agent repository's harness.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln smoke` pass; `make test-race` passes (SQLite only; no PostgreSQL or RabbitMQ run); a 20 s fuzz run of the `FuzzParseConfiguration*` target passes. the root-executor end-to-end test passes locally on SQLite (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, v0.11.0 binary, Debian 12 containers; not run by CI) after the test items were given fixed `uid` and `gid`: without them the two hosts picked different IDs and the account items' fingerprints differed between SSH and agent. **Not run:** the PostgreSQL race run, HA, image builds.

## 2026-12-09 — Block releases on a cancelled check

- **Changed:** the release job does not run when a job it needs ends as `cancelled`.
- **Why:** `!failure()` alone lets a single cancelled check through.
- **Files:** `.github/workflows/ci.yml`, `ChangeLogAI.md`.
- **Checks run:** YAML parse of `ci.yml`. **Not run:** actionlint, and no cancelled or release run on GitHub.

## 2026-12-09 — Skip CI checks on release merges

- **Changed:** Release Please pull requests now run `verify`, `security` and `images`; the push that merges one skips them and goes straight to the release and images. The image build, scan and sign jobs state their own status conditions so the skipped checks do not skip them.
- **Why:** do not repeat checks after the release pull request is approved; same flow as `machinarchy-agent`.
- **Files:** `.github/workflows/{ci,release,template-docker}.yml`, `.github/WORKFLOWS.md`, `ChangeLogAI.md`.
- **Checks run:** YAML parse of the workflows. **Not run:** actionlint, Go tests, and no run on GitHub.
- **Limitations:** safe only with required, up-to-date status checks; the `main` ruleset listed none on 2026-12-09.

## 2026-12-09 — `service` items (Phase 54.2)

- **Added:** configurations accept `service` items for systemd units: running or stopped, enabled or disabled (the rules are the agent's ADR-0012); two items with one unit name conflict. Parser and time-limit tests cover them. The root-executor end-to-end test starts and enables a unit over SSH and agent and requires identical results.
- **Changed:** pins agent protocol v0.1.10 and executor v0.10.0; the checksums are the release asset digests GitHub reports. A `config.apply` with a `service` item has a 300 s time limit instead of 60 s (900 s with a `package` item).
- **Security:** root control of units, limited by `config.observe|apply service NAME` allow-list lines, one exact name each; the executor never stops or disables its protected units.
- **Limitations:** a Host needs a root executor service of 0.10.0 or later. A plan keeps the 60 s limit. A started systemd job outlasts a cancel or deadline. Many slow units in one apply can exceed 300 s. End-to-end covers starting and enabling on Debian 12; stopping, disabling and protected units are left to the agent repository's tests.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln` pass; `make smoke` failed once at "tag host" with a host-changed conflict and passed on three reruns; `make test-race` with PostgreSQL 16 and RabbitMQ and the agent source at v0.10.0 passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15), which passes against PostgreSQL 15; the root-executor end-to-end test passes locally on SQLite (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, not run by CI); a one-off test against the v0.9.0 agent source confirms that its providers fail a `service` item with `unsupported_item`; a 30 s fuzz of the configuration parser passes. Not run: the root-executor test on PostgreSQL, HA, image builds.

## 2026-12-08 — `package` items (Phase 53.2)

- **Added:** configurations accept `package` items for apt and dnf (the rules are the agent's ADR-0011); two items with one package name conflict. Parser tests cover the refusals. The root-executor end-to-end test installs a package from a local repository over SSH and agent and requires identical results.
- **Changed:** pins agent protocol v0.1.9 and executor v0.9.0; the checksums are the release asset digests GitHub reports. A `config.apply` with a `package` item has a 900 s time limit instead of 60 s.
- **Security:** installing runs package scripts as root, limited by `config.observe|apply package NAME` allow-list lines, one exact name each.
- **Limitations:** a Host needs a root executor service of 0.9.0 or later. A plan keeps the 60 s limit, which a slow dnf metadata refresh could exceed. A started package change outlasts a cancel or deadline. End-to-end covers apt on Debian 12 and installing only; dnf and removal are tested by the agent repository's harness.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln smoke` pass; `make test-race` with PostgreSQL 16 and RabbitMQ and the agent source at v0.9.0 passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15), which passes against PostgreSQL 15; the root-executor end-to-end test passes locally on SQLite (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, not run by CI); a one-off test against the v0.8.0 agent source confirms that its providers fail a `package` item with `unsupported_item`; a 30 s fuzz of the configuration parser passes. Not run: the root-executor test on PostgreSQL, HA, image builds.

## 2026-12-08 — `directory` items (Phase 52.3)

- **Added:** configurations accept `directory` items, which share the path namespace of `file` items (ADR-076 §5; the rules are the agent's ADR-0010). Parser tests cover the refusals and path conflicts; the root-executor end-to-end test applies a directory over SSH and agent.
- **Changed:** pins agent protocol v0.1.8 and executor v0.8.0; the checksums are the release asset digests GitHub reports.
- **Limitations:** a Host needs a root executor service of 0.8.0 or later and `directory` allow-list lines; items are not ordered, so a `file` inside a new directory takes a second apply. The distribution harness runs in the agent repository, not here.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln smoke` pass; `make test-race` with PostgreSQL 16 and RabbitMQ passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15), which passes against PostgreSQL 15; the root-executor end-to-end test passes locally (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, not run by CI), building the agent from a local checkout one dependency commit behind its `main`; a 30 s fuzz of the configuration parser passes.

## 2026-12-08 — First supported distributions (Phase 52.1)

- **Decided (owner):** stage E item types target Debian 12 and 13, Ubuntu 24.04 and 26.04 LTS, and Rocky Linux 9, on amd64 and arm64; recorded in ADR-067, which no longer lists this as an open question.
- **Limitations:** documentation only. The test harness is not built and no item type has been verified on these distributions; vendor support dates were not checked.
- **Checks run:** `go test ./docs/`.

## 2026-12-08 — Apply results, API and CLI (Phase 51.2)

- **Added:** `POST /api/v1/managed/config-plans/{id}/apply` applies the plan named by its hash, `GET` on the same path returns the latest apply per Host and item, and `machinarchy assignments apply PLAN-ID` (`--status`, `--wait-timeout`, `--dry-run`, `-o json|yaml`) does both. Applying the same plan again reports `unchanged`.
- **Changed:** a `config.observe` or `config.apply` target with a `failed`, `not_run` or `unknown` item is now `Failed` with `items_failed` and keeps its results (item provider contract §6); before it was `Succeeded`. Plans show the same per-item results as before. An answer that does not match the items sent is `invalid_result` and its output is not stored.
- **Security:** applying needs `runs:execute` and protected-environment confirmation; changes and messages are hidden from callers without it. Host answers are checked against the signed input on both transports.
- **Limitations:** a held apply is still approved one Operation at a time; an apply is cancelled through its Operations, and a task cancelled after it was sent has no item results; a queued apply is not cancelled when its assignment changes; only the latest apply of a plan is readable; there is no list of plans or applies.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln api-docs` pass; `make test-race` with PostgreSQL 16 and RabbitMQ passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store/...` and `internal/service` pass with `-race` on PostgreSQL 15; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1` on SQLite and on PostgreSQL 16, applying a plan over SSH and agent twice (`changed`, then `unchanged`) and finding the Hosts compliant afterwards; `make test-ha` passes on database, NATS and RabbitMQ delivery (it runs no configuration task). After a last CLI exit-code fix, `make fmt fmt-check vet lint` and `go test -race ./internal/cli/... ./docs/` pass. The CLI was tested against a fake server, not a real one. The SSH system-facts e2e test skipped (needs Linux); images, fuzz and smoke targets were not run.

## 2026-12-08 — Apply a plan with per-item fingerprints (Phase 51.1)

- **Added:** the service can create `config.apply` Operations from a complete plan the caller names by its hash (ADR-078 §2). Each Host gets only the items found drifted on it, with the planned fingerprints and the plan's key, so a Host that changed since refuses the item with `stale_plan` and writes nothing. Hosts with identical changes share an Operation. Migration 000021 (`config_apply_operations`); audit action `config_assignment.applied`.
- **Security:** needs `inventory:read`, `operations:read` and `runs:execute`; protected environments are confirmed by the caller. The whole apply is refused if the plan is not complete, the assignment, a Host, its Access Profile, the rule's match or a conflict changed since, or an apply of the assignment is unfinished. The approval policy counts every Host of the apply, so splitting avoids no approval; approval is refused once the assignment changed. Secret values are resolved for apply Operations under the same owner acceptance as for plans.
- **Limitations:** no API or CLI submits an apply yet (Phase 51.2). An apply held for approval is approved one Operation at a time, and Hosts in different states each have their own. A queued apply is not cancelled when its assignment changes afterwards. A target with a failed item (including `stale_plan`) is still reported `Succeeded`; the item results say what failed (Phase 51.2).
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln api-docs` and `go test ./docs/` pass; `make test-race` with PostgreSQL 16 and RabbitMQ passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store/...` and `internal/service` pass with `-race` on PostgreSQL 15; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, including a `stale_plan` apply over SSH and agent that writes nothing. The SSH system-facts e2e test skipped; images, HA, fuzz and smoke targets were not run.

## 2026-12-08 — Plan secret references on agent Hosts (Phase 50.7)

- **Added:** an assignment with secret references is now planned on agent Hosts too, with the same results as on SSH Hosts. The gateway serves `Secrets`; the signed command binds each value when it is sent, and command rows and broker messages keep references only. Metric `machinarchy_agent_gateway_secret_requests_total{outcome}`.
- **Security:** values are given only for that agent's signed, fresh request over its live lease and client certificate (required here even with `CLIENT_CERT=optional`), for its unexpired command with a running target and current binding, while the owner's acceptance holds. Agent results are masked as SSH results are, by the stored task and not the agent's claim; no free text is kept when a value cannot be read again, and output that is not a task result is dropped (`invalid_result`). Agents older than 0.7.0 are not sent such tasks.
- **Changed:** secret binding moved to `internal/dispatch/core`, shared by SSH and agent dispatch; the store reads a request command by ID (no schema change). Corrected the outdated statement that released agents send no client certificate.
- **Limitations:** apply is not implemented; an agent target audits `secret.resolved` at each send, request and result; a command that expired before the agent started it gets no value; a refusal found only at send time leaves the command to expire (`agent_command_undelivered`); values are not encrypted to the agent key beyond TLS.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint build vuln api-docs` pass; `make test-race` with PostgreSQL 16 and RabbitMQ and `make test-postgres` pass except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store` passes with `-race` on PostgreSQL 15; the new gateway tests pass with database (SQLite, PostgreSQL), NATS and RabbitMQ delivery; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, planning a secret-backed file over SSH and agent over TLS, and that test also passes with `MACHINARCHY_E2E_BROKER_ENGINE=nats`. The SSH system-facts e2e test skipped (needs Linux); images, HA, fuzz and smoke targets were not run.

## 2026-12-08 — Plan secret references on SSH Hosts (Phase 50.3)

- **Added:** an assignment whose revision has secret references can be planned on SSH Hosts (ADR-079 §2–§4). Values are resolved per Host at dispatch, bound to the signed task with a fresh salt and sent on the session's standard input; they and the salts are not stored.
- **Security:** only accepted Hosts with an unchanged binding are planned; others are `failed` with `acceptance_required`. A new authorizer re-checks assignment, plan, Operation, Host and acceptance for every resolution (`secret_access_denied`). Each value sent is audited first as `secret.resolved`; nothing is sent if that fails. Results of such tasks are masked, and secret-backed items keep no message or content values.
- **Limitations:** a plan reaching an accepted agent Host is refused (Phase 50.7); apply is not implemented; the root executor service must be 0.7.0 or later; a Host that holds a value can still return it in an encoding the masker does not know; finding the plan of an Operation has no index of its own.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint vuln build` pass; `make test-race` with PostgreSQL 16 passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store/...` and `internal/service` pass with `-race` on PostgreSQL 15; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, including a secret-backed plan over SSH. The RabbitMQ and SSH system-facts e2e tests skipped; images, HA, fuzz and smoke targets were not run.

## 2026-12-08 — Pin the agent release that delivers secret values (Phase 50.6)

- **Changed:** protocol module v0.1.6 → v0.1.7 and the pinned executor v0.6.0 → v0.7.0; the checksums are the release asset digests GitHub reports for v0.7.0. The contract test now verifies the `secrets_request` and `secrets_response` fixtures.
- **Limitations:** the controller resolves and sends no secret value yet and does not serve the gateway `Secrets` method; configurations with secret references are still refused.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint build vuln test-race` pass; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, building the agent from the sibling checkout. The RabbitMQ and SSH system-facts e2e tests skipped. The published v0.7.0 binaries were not downloaded or run; images, PostgreSQL, HA, fuzz and smoke targets were not run.

## 2026-12-08 — CLI for config plans (Phase 50.5)

- **Added:** `machinarchy assignments plan NAME` requests a plan, waits and shows per-Host, per-item results, changes and conflicts; `--id PLAN-ID` reads one again; `--wait-timeout`, `-o json|yaml`, `-q`. Server and Host strings are sanitized in the text output.
- **Exit codes:** 0 observed (drift included), 7 conflicts, 8 some Hosts failed, 9 all failed, 10 waits for approval, 5 wait timeout, 1 expired. Unknown states and statuses never count as success.
- **Limitations:** apply is not implemented; revisions with secret references still cannot be planned; there is no list of plans.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint build test` pass; `go test -race` on `internal/cli/...`, `docs/` and `internal/` passes. The command was tested against a fake server, with a contract test of the plan types; it was not run against a real server, and the e2e, PostgreSQL, HA and smoke targets were not run.

## 2026-12-08 — Plan a config assignment (Phase 50.1)

- **Added:** `POST /api/v1/managed/config-assignments/{id}/plans` observes the matched Hosts with `config.observe`, and `GET /api/v1/managed/config-plans/{id}` returns per-Host, per-item results with a hash over them (ADR-076 §5, ADR-078 §3). Items another assignment also manages on a Host are reported as `conflict` and not sent. Reading changes, messages and the hash needs `runs:execute`.
- **Database:** migration 000020 (`config_plans`, `config_plan_operations`) for SQLite and PostgreSQL. New audit action `config_assignment.planned`.
- **Security:** the plan's fingerprint key is removed from every Operation response; Host results that do not answer exactly what was asked are `invalid_result`.
- **Limitations:** no CLI command; apply is not implemented; revisions with secret references are refused until Phase 50.3; plans are kept until their assignment is deleted; no plan runs on an interval.
- **Checks run:** with `GOWORK=off`: `make fmt-check tidy-check vet lint vuln` pass; `go test -race ./...` with PostgreSQL 16 passes after adding the two routes to the authorization matrix (that package rerun), except `TestRestoreExercise/postgres`, which cannot run here because the local `pg_dump` is 15; `make test-postgres` (store packages, restore exercise included) passes on PostgreSQL 15; the e2e suite passes, including the plan over SSH and agent hosts in systemd containers (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`). The RabbitMQ and SSH system-facts e2e tests skipped; `make test-ha`, fuzz, images and smoke were not run. `gosec` on `internal/service` and `internal/store` reports nothing.

## 2026-12-08 — Clearer package names (Phase 64.2)

- **Changed:** pure renames under `internal/`: `config` → `bootconfig`, `cli/config` → `cli/profile`, `store/sqlx` → `store/sqldialect`, `transport/grpcserver` → `transport/grpc`. Imports, code map, architecture test, `make fuzz` targets and current docs updated. No behaviour change.
- **Unchanged:** history documents and ADR texts keep the old paths.
- **Checks run:** `make build test` and `make lint` (0 issues) pass; `go vet` with `-tags systemd` for Linux reports nothing in the renamed packages. `make fuzz` and the real-agent compatibility test were not run.

## 2026-12-08 — Settings page: two settings with no effect

- **Fixed:** `docs/operator/settings.md` now says `operations.workers` and `operations.timeoutSeconds` have no effect, and that `controlManager.workers` sets how many Operations a process runs at once.
- **Known limitation:** both settings are still accepted and reported as restart-required. Removing or wiring them in is not planned.
- **Checks run:** `go test ./docs/` passes. The finding comes from reading the code, not from a running instance.

## 2026-12-08 — One name for the dispatcher (Phase 64.1)

- **Changed:** "Operation worker" is now "dispatcher" in identifiers (`bootstrap.NewDispatcher`, `secrets.WorkloadDispatcher`), comments, error messages and current docs. No behaviour change.
- **Release note:** the start log message `operation worker started` is now `dispatcher started`; update log searches and alerts.
- **Kept:** the secret workload value `operation-worker` and the `machinarchy_operationworker_*` metric names. ADRs, `docs/history/`, older entries here and the R4 row of `product-vision.md` keep the old name as records.
- **Checks run:** with `GOWORK=off`: `make fmt`, `go build ./...`, `go vet ./...`, `go vet -tags systemd ./test/systemd/` (also `GOOS=linux`), `make test`, `make lint`, `go test ./docs/`, and `go test -race` on dispatch, bootstrap, secrets, hostaccess and controlmanager pass. `make test-ha` (which searches the renamed log message) and the systemd test were not run.

## 2026-12-08 — Documentation link check (Phase 66.5)

- **Added:** `docs/links_test.go` fails on a broken relative link or anchor in tracked Markdown (not `docs/history/`), and on a page under `docs/` that cannot be reached by links from `docs/README.md`. `go test ./...` runs it; a new CI job, `docs`, runs it on documentation-only pull requests, which skip `verify`.
- **Fixed:** the CLI specification summary now links its other pages; one link to a moved page in an older entry below was retargeted.
- **Limitations:** external URLs are not fetched; anchors in non-Markdown files (such as `#L10`) are not checked; the Markdown parsing is a small approximation of GitHub's, not a full parser. The `docs` job is not a required check unless added to branch protection.
- **Checks run:** with `GOWORK=off`: `make fmt`, `go build ./...`, `make test`, `go test -race ./...`, `make lint`, `govulncheck ./...` and `go test ./docs/` with an empty module cache and no proxy pass; `ci.yml` parses as YAML. The new CI job has not run. PostgreSQL, broker and e2e suites were not required to run (they skip without their services); HA, fuzz and images were not run.

## 2026-12-08 — Documentation matched to the code (Phase 66.4)

- **Fixed:** the ADR index no longer says PostgreSQL `LISTEN/NOTIFY` is missing (ADR-007; it wakes agent command delivery) or that nothing of ADR-075–079 is implemented. `pkg/readme.md` no longer claims the packages are independent of `internal`.
- **Changed:** the ADR index defines one set of status words, and superseded ADRs link their replacements. `product-vision.md` §2 drops its dated status table in favour of `status.md`; the "last synced" date is gone from `status.md`.
- **Added:** a note in `docs/embed.go` on why it lives in `docs/`; `pkg/` and `internal/transport/http/v1/` readmes list their folders.
- **Limitations:** status lines inside ADR files were not rewritten, and other index rows were not re-audited against the code.
- **Checks run:** `make fmt`, `go build ./...`, `go test` for `./internal/`, `./internal/transport/...` and `./pkg/...` passed; relative link paths in tracked Markdown (not `docs/history/`) resolve, apart from three regex patterns in code spans that the script misreads. Anchors, the full suite, race and security checks not run.

## 2026-12-08 — Operator guide split into pages (Phase 66.3)

- **Changed:** `docs/operator/operations.md` is now `deploy.md`, `settings.md`, `agents.md`, `execution.md`, `observability.md` and `maintenance.md`, indexed by `docs/operator/README.md`. Sections moved whole; agent headings are one level higher; cross-page references became links. References elsewhere (docs, `.env.example`, Compose files, Go comments) were updated.
- **Changed:** the CI documentation-only list names the new pages; `runbook.md` still runs the full jobs because a test reads it.
- **Fixed:** the custom fact key pattern, which 66.2 had rewritten as if it were a link.
- **Limitations:** links from outside the repository to `operations.md` break; older change log entries keep the old name. Content was not otherwise reviewed. No automated link check yet (66.5).
- **Checks run:** a script confirmed every old section lands in one page (largest 314 lines) and checked relative links and anchors in 149 Markdown files (`docs/history/` excluded); the one miss is in an older change log entry. `make fmt`, `go build ./...` and `go test ./...` with `GOWORK=off` pass. The changed CI workflow was parsed as YAML but not run.

## 2026-12-08 — Documentation grouped by reader (Phase 66.2)

- **Changed:** pages moved into `docs/user/`, `docs/operator/`, `docs/developer/`, `docs/reference/cli-spec/` and `docs/product/`; `docs/SECURITY.md` is now `operator/threat-model.md`, `docs/ROADMAP.md` is `product/status.md`, and the use cases are `user/api-walkthrough.md`. `docs/adr/`, `docs/api/` and `docs/history/` keep their paths. Links, code comments, test paths and the CI documentation-only list follow. Entries below name the old paths.
- **Changed:** `cli/example-cli.md` is now the "Examples" section of the CLI guide. `examples/example.md` is merged into getting started; its parts about removed CLI commands, per-account workspaces and a required NATS broker were outdated and dropped.
- **Changed:** because tests now read `docs/user/*.md`, a change to the API walkthrough runs the full CI jobs; changes to the glossary or walkthroughs alone now skip them.
- **Fixed:** a broken anchor in the CI page; the threat model links the disclosure policy.
- **Limitations:** links from outside the repository to old paths break. `operations.md` is not split yet (66.3); page contents were not otherwise reviewed. No automated link check yet (66.5).
- **Checks run:** a script over 141 Markdown files (417 links, `docs/history/` excluded) found only 3 matches that are regular expressions in text, not links; `make fmt`, `go build ./...` and `go test ./...` with `GOWORK=off` pass; the merged CLI examples were also run through the docs parser test, where only `--help` is reported. `ci.yml` parses as YAML; CI itself, PostgreSQL, broker and e2e suites were not run.

## 2026-12-08 — Documentation index (Phase 66.1)

- **Added:** `docs/README.md` lists the documentation under user, operator, developer and product headings, with a reading order for newcomers; `README.md` has a "Start here" section that links to it.
- **Limitations:** no page was moved, split or rewritten (planned: 66.2–66.4). No automated link check yet (planned: 66.5).
- **Checks run:** a script confirmed that relative links and anchors in `docs/README.md` and `README.md` resolve. No code changed; Go tests not run.

## 2026-12-08 — Stable `make api-docs` output

- **Fixed:** `TargetLost` is now declared in the `TargetState` const block (`operation.go`), not in `detached.go`. Swag collects enum values file by file in an unfixed order, so a type split across files could reorder between runs. `docs/api/swagger.{json,yaml}` now list `Lost` last. No behavior change.
- **Limitations:** another enum type split across files would be unstable the same way; no check prevents it.
- **Checks run:** with `GOWORK=off` (swag v1.16.4): `make api-docs` once, then 20 more runs with byte-identical output; `go build ./...`, `go vet ./internal/domain/...`, `go test ./internal/...`, `gofmt -l internal` — all pass. PostgreSQL, broker and e2e suites were not run.

## 2026-12-08 — History documents moved to `docs/history/` (Phase 63.6)

- **Changed:** `docs/archive/` is now `docs/history/archive/` and `docs/architecture-review-cm.md` is in `docs/history/`, so current docs are not mixed with old records. `docs/history/README.md` says the folder is frozen. Links, one code comment and the CI documentation-only list follow.
- **Changed:** `docs/architecture.md` no longer sends readers to `AUDIT/`, which is not in the repository.
- **Added:** one line in `CONTRIBUTING.md` on `CHANGELOG.md` and `ChangeLogAI.md`.
- **Not done:** `AUDIT/` was planned to move too; it is untracked and excluded locally, and the owner chose to keep it out of the repository. `AUDIT` ids in comments and docs are unchanged.
- **Note for release notes:** external links to the old paths no longer work.
- **Limitations:** links in `docs/history/archive/` that were already broken (`decisions/…`, one absolute local path) are left as they were.
- **Checks run:** a one-off link check of tracked Markdown (no link broken by this change); `rg` finds no old path outside the history folder and this log. As the last step of the phase, with `GOWORK=off`: `make tidy-check fmt-check vet build lint smoke vuln` and `go test -race -count=1 ./...` passed. Not run: `make test-ha`, `make fuzz`, `make images`, and the CI workflow itself.

## 2026-12-08 — Comment rule and five package comments (Phase 63.5)

- **Added:** a "Comments" section in `CONTRIBUTING.md`: plain words first, ADR and AUDIT ids only as "see".
- **Changed:** the package comments of `dispatch`, `controlmanager`, `hostaccess`, `agentgateway` and `service` follow it. The `agentgateway` one was out of date (it described a shared token, JetStream only and no Operation integration), and the `service` one named only API tokens. Comments only; no behaviour change.
- **Limitations:** other comments in the code were not rewritten; the rule's wording is not checked automatically.
- **Checks run:** with `GOWORK=off`: `make fmt lint`, `go build ./...`, `go test ./internal/`, `go vet` of the five packages. `make api-docs` was run repeatedly and left `docs/api` unchanged or only reordered `resource.TargetState` (6 of 8 runs); that is not part of this change and nothing in `docs/api` was committed. The full suite was not run.

## 2026-12-08 — A comment on every `internal/` package (Phase 63.4)

- **Added:** plain-words package comments for `internal`, `auditanchor/job`, `domain/resource`, `store/postgres` and the `runtime-config` and `secrets` HTTP packages; a test in `internal/architecture_test.go` fails for a package without one. `domain/resource` was missing from the plan's list; `fakeexecutor`, which was on it, already had a comment.
- **Note:** the `domain/resource` comment sits in `access_profile.go`. The reason first given here (that a new `doc.go` reordered an enum in the generated API docs) was wrong: `make api-docs` reorders `resource.TargetState` at random between runs (found in 63.5). No behaviour or API docs change.
- **Checks run:** with `GOWORK=off`: `make fmt lint api-docs` (no change to `docs/api`), `go build ./...`, `go vet ./internal/...`, `go test` of `./internal/`, `domain`, `auditanchor`, `store/postgres` and `transport` packages; the new test was seen to fail with a comment removed. The full suite was not run.

## 2026-12-08 — Walkthroughs of a command run and an agent capability run (Phase 63.3)

- **Added:** `docs/flows/`: an index and two step-by-step walkthroughs, each step naming a file and function with what happens and what can fail, and a diagram per flow; linked from `README.md` and `internal/README.md`. `CONTRIBUTING.md` says that changing a named step includes updating its page.
- **Limitations:** written from reading the code, not from tracing a live run; nothing checks the pages automatically. Configuration plan and apply are not covered (not built yet).
- **Checks run:** a one-off script confirmed that relative links resolve and that each function named as a step exists in the linked file. No code change, so no Go tests were run.

## 2026-12-08 — Glossary (Phase 63.2)

- **Added:** `docs/glossary.md`: one plain sentence per term, what each is not to be confused with, and a link to the code; linked from `internal/README.md`.
- **Limitations:** nothing checks that the definitions stay true; the link check is not yet automated (66.5).
- **Checks run:** a one-off script confirmed that relative links and anchors in `docs/glossary.md` and `internal/README.md` resolve; all 21 listed terms have an entry; `go test ./internal/ ./docs/`.

## 2026-12-08 — Code map for `internal/` (Phase 63.1)

- **Added:** `internal/README.md`: one row per top-level folder (what it is, what to go there for) and the tested dependency rules; linked from `README.md` and `CONTRIBUTING.md`. A new test in `internal/architecture_test.go` fails when a folder has no row.
- **Limitations:** the test checks that a row exists, not that its text is still true, and does not report rows for removed folders.
- **Checks run:** with `GOWORK=off`: `make fmt lint`, `go vet ./internal/`, `go test ./internal/ ./internal/agentgateway/ ./internal/cli/`; the new test was seen to fail with a row removed; relative links in the three Markdown files resolve. The full suite was not run.

## 2026-12-08 — Configuration tasks run over SSH and the agent (Phase 49.1, ADR-076, ADR-078, ADR-081)

- **Changed:** pinned executor is agent v0.6.0 and the protocol module `v0.1.6`. The checksums are the release asset digests GitHub reports.
- **Added:** `config.observe` and `config.apply` in the task table: privileged, SSH and agent, input checked as `configv1.TaskInput` (at most 64 KiB encoded). Only the controller may create them; submissions and schedules are refused. The SSH dispatcher sends their input; an agent older than 0.6.0 fails the target with the existing too-old class; their results update the `RootExecutor` condition on both transports.
- **Limitations:** nothing in the controller creates these tasks yet (50.1). `hosts prepare` cannot write the scope lines they need. SSH hosts prepared with an older root executor must be prepared again. An agent whose output limit is set below 64 KiB can fail a result that succeeds over SSH.
- **Checks run:** with `GOWORK=off`: `make fmt-check tidy-check vet build lint vuln smoke test-race`; `make test-postgres` (`POSTGRES_IMAGE=postgres:15-alpine`); `make test-ha` (database, NATS, RabbitMQ); `test/e2e` with `MACHINARCHY_E2E_ROOT_EXECUTOR=1` against agent v0.6.0 source, and the Linux-only SSH/agent facts test in a Linux container — all pass; the RabbitMQ agent e2e test was skipped. An earlier `test-race` run failed once in `TestDetachedPollHostKeyFailureQueuesAHostRecheck`; it then passed 20 times alone and in the full rerun, so it is treated as flaky and left unchanged. `gosec` reports five findings, all in files this change does not touch.

## 2026-12-07 — Provider contract: nothing to change is `unchanged` (Phase 48.1)

- **Changed (owner decision):** `docs/architecture-provider-contract.md` §2: `stale_plan` applies only when something would be written; an empty diff returns `unchanged` whatever the planned fingerprint. Rule 4 as written failed a second apply of the same plan, against rule 5 and vision D5's exit check.
- **Elsewhere:** the agent repository implements this (its ADR-0008, branch `ai/p48-file-provider`, not released). The controller has no provider code.
- **Checks run:** `git diff --check`. No code change, so no tests run.

## 2026-12-07 — CLI for configurations and assignments (Phase 47.5, ADR-076, ADR-078, ADR-079)

- **Added:** `machinarchy configs` (list, show, revisions, create, publish, delete) and `machinarchy assignments` (list, show, create, update, delete), documented in `docs/cli/commands.md`; `secret create --purpose configuration-item`.
- **Behavior:** assignment writes preview the hosts, confirm protected envs and bind the rule to the preview. A write involving a secret reference sends the owner's login session; the server enforces it.
- **Changed:** the run preview omits an empty `Limits` line.
- **Limitations:** nothing observes or changes a host yet. `assignments create` always needs `--max-targets`, also for named hosts. The CLI tests use a fake API; the CLI is not tested against a real server.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass with `GOWORK=off` (`tidy-check` and `build` ran before a last test-only edit); on PostgreSQL 15, `internal/store/...`, `internal/service` and `internal/bootstrap` pass. `gosec` on `internal/cli` reports four G304 findings in files this step did not change. `test-ha` and `test/e2e` not run.

## 2026-12-07 — Configurations and assignments are managed over the API (Phase 47.4, ADR-076, ADR-078, ADR-079)

- **Added:** `/api/v1/managed/configurations` (with immutable revisions) and `/api/v1/managed/config-assignments`, `detect` mode only, with the access rules listed in `docs/SECURITY.md`; secret purpose `configuration-item`; accepted Hosts and `acceptanceRequired` for secret-bearing assignments.
- **Changed:** the unreleased migration `000019_configurations` also stores the last editor's API token (`updated_by_token`). A development database that already applied the earlier `000019` must be recreated.
- **Limitations:** no observation, plan, apply or secret resolution; accepted Hosts are not enforced anywhere yet. No CLI (47.5), including for creating `configuration-item` secrets. Retiring a secret version does not check revisions that refer to it.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass with `GOWORK=off`; on PostgreSQL 15, the store and service packages and the route authorization matrix pass, with negative tests per role, token and foreign workspace. `test-ha` and `test/e2e` against real agents not run.

## 2026-12-07 — Configurations and assignments are stored (Phase 47.3, ADR-076)

- **Added:** migration `000019_configurations` for both dialects (`configurations`, `configuration_revisions`, `config_assignments`) and a workspace-scoped repository. Database triggers refuse updates to a revision; a Configuration with an assignment cannot be deleted. Every write is audited with names, numbers and the document digest, never content.
- **Limitations:** nothing exposes this yet (47.4, 47.5); authorization is not checked in the store. Documents, including inline content, are stored unencrypted. The number of Configurations, revisions and assignments is not bounded.
- **Checks run:** new contract tests and the extended upgrade-from-baseline test on SQLite and PostgreSQL 15 (`make test-postgres`); `make fmt-check tidy-check vet build lint test-race vuln` pass with `GOWORK=off`. `test-ha`, `smoke` and `gosec` not run.

## 2026-12-07 — Configuration documents are parsed and canonicalized (Phase 47.2, ADR-076, ADR-077)

- **Added:** domain types for Configurations, revisions and assignments; strict YAML/JSON parsing with the ADR-077 bounds (no anchors, aliases, merge keys, tags, duplicate keys or second document), RFC 8785 canonical form with SHA-256, refusal of two items with one target key, and the list of secret references. Errors name items, fields and codes, never values. The assignment mode is `detect` only.
- **Changed:** the agent protocol module is `v0.1.5` (`config/v1` types); the parser is tested against its fixtures and added to `make fuzz`.
- **Limitations:** nothing stores or exposes these yet (47.3–47.5). Conflicts between assignments belong to planning (Phase 50).
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln` pass with `GOWORK=off`; the new fuzz target ran 90 s without failure. `test-postgres` (no store change), `test-ha`, `smoke` and `gosec` not run.

## 2026-12-07 — Release Please commits through a GitHub App

- **Changed:** `release.yml` runs Release Please with a short-lived GitHub App token (`actions/create-github-app-token`, pinned by SHA) instead of `MY_GITHUB_TOKEN`, so GitHub can sign the release commit. The release-notes edit and asset upload use a second App token limited to contents; `MY_GITHUB_TOKEN` is no longer used.
- **Required before merging:** the App and the `RELEASE_APP_CLIENT_ID` and `RELEASE_APP_PRIVATE_KEY` secrets (`.github/WORKFLOWS.md`).
- **Known limitations:** not verified until a release run on `main` produces a commit that GitHub shows as verified.
- **Checks run:** both workflow files parse as YAML. `actionlint` (not installed), the workflows themselves and Go tests (no Go change) not run.

## 2026-12-07 — Install the root executor service over SSH (Phase 46.3, ADR-075 §4.4)

- **Added:** the owner-only `executor.prepare` task and `machinarchy hosts prepare` install, update or remove the root executor service on SSH hosts with a separate access entry that has `sudo`. It always waits for a second owner, cannot be scheduled or retried, and writes an `executor.prepare` audit event before changing a host.
- **Security change:** the credential authorizer now releases a profile that is not the Host's own, only for an approved `executor.prepare` that names it (ADR-054 amended). The store accepts such a target only while it waits for approval.
- **Differences from the plan:** the CLI flag is `--access`, not `--profile` (CLI wording rules); the root steps are one fixed script under `sudo -n sh -c`.
- **Known limitations:** needs systemd and two owners; the unit files are copies of agent 0.4.0's; the access entry with `sudo` is not restricted to this task; after a signing key rotation the task must be run again.
- **Checks run:** new unit, service, store, authorizer and dispatch negative tests; `make fmt-check vet lint tidy-check test-race vuln`; store, service and dispatch tests on PostgreSQL 15; `test/e2e` including the opt-in systemd containers (real `sudo` install, change and removal, and a login without `sudo`; the agent built from the sibling checkout, not the pinned release; Docker Desktop only). `make gosec` has 5 findings, none in the new files. `test-ha`, `shellcheck`, image builds and a host without systemd (unit test only) not run.

## 2026-12-07 — Replicas starting together seed the runtime configuration once

- **Fixed:** API replicas starting together on an empty database could all create runtime configuration revision 1; the losers exited with a duplicate-key error. They now take the stored revision, and `runtime_config.seeded` is audited once. This made `make test-ha` fail before it reached a scenario.
- **Checks run:** new concurrent-seed test on PostgreSQL 15 (failed before the fix, passes after); `fmt-check`, `vet`, `lint`, `test-race`; `test-postgres` (PostgreSQL 15); `test-ha` (all scenarios on all three engines). Run on `HEAD` plus this change only, with `GOWORK=off`. E2E and security scans not run.

## 2026-12-07 — arm64 images contain arm64 binaries

- **Fixed:** `Dockerfile` gave `TARGETOS` and `TARGETARCH` defaults, which overrode the platform being built, so the `linux/arm64` server and CLI images held an amd64 binary. The defaults are gone.
- **Known limitations:** images already published are not repaired; a new release is needed. No CI check inspects the architecture of a built image. Publishing now compiles once per platform, so it takes longer.
- **Checks run:** local `docker buildx build` of `server` and `cli` for `linux/amd64` and `linux/arm64`, and without `--platform`; `file` shows the matching architecture, and the arm64 server binary starts under emulation. Published images not inspected; multi-platform push not run.

## 2026-12-07 — Faster CI from pull request to release

- **Changed:** `images` runs beside `verify` instead of after it (release still needs `verify`, `security` and `images`). HA scenarios run as one job per delivery engine; `make test-ha` takes `HA_ENGINES` and still runs all three by default.
- **Changed:** Go module and build caches move from `setup-go` to `actions/cache` (pinned by SHA): restored with fallback keys, saved only by pushes. Measured before: any `go.sum` change started cold, and the repository held 13 GB of caches against a 10 GB quota.
- **Removed:** QEMU setup in `template-docker.yml`; no build step runs under emulation. `.github/WORKFLOWS.md` updated.
- **Known limitations:** time savings are estimates from past runs until the workflows run on GitHub. Published `arm64` images contain an amd64 binary (`Dockerfile` sets `ARG TARGETARCH=amd64`); found here, fixed in the entry above.
- **Checks run:** both workflow files parse as YAML; `make test-ha GO=echo` selects the same three commands as before and rejects an unknown engine. `actionlint` (not installed), the workflows themselves, `make test-ha` and Go tests (no Go change) not run.

## 2026-12-07 — Privileged tasks reach the root executor service (Phase 46.2, ADR-075 §4)

- **Added:** the `executor.probe` task, marked privileged in the task table, runs only in a host's root executor service over both transports. SSH sends a privileged signed request; the gateway signs privileged agent commands with the host ID. Agents older than 0.4.0 get nothing (`agent_version_unsupported`). `executor.` is now a reserved task prefix.
- **Added:** typed target failures (`privileged_executor_missing`, `privileged_executor_denied`, `task_not_allowed_on_host`), the `RootExecutor` Host condition, and migration `000018_host_root_executors` for both dialects (upgraded in place from 000017).
- **Changed:** the agent protocol is `v0.1.4` and the pinned executor `v0.4.0`.
- **Docs:** trust model in `docs/SECURITY.md`; install and allow-list guidance in `docs/operations.md`; runbook errors and reasons; ADR-075 notes.
- **Limitations:** `hosts prepare` (46.3), `executor.upgrade` and privileged `exec.run` are not offered. The condition changes only when a privileged task runs.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass (race run included `test/e2e`); `make test-postgres` passes on PostgreSQL 15 (on 16 the restore exercise fails because the local `pg_dump` is 15). `MACHINARCHY_E2E_ROOT_EXECUTOR=1` systemd container test passes on Docker Desktop (amd64): probe over SSH and agent, and the missing, denied, not-allowed, bad-signature and wrong-target refusals. Replayed and expired requests are covered here only as result mapping, not against the real service. `make gosec` (5 findings) and `make shellcheck` (SC1128) fail as before. **`make test-ha` fails as committed:** two API replicas race to seed the runtime configuration (`runtime_config_revisions_pkey`), also at d18e777 before this change. It passes for all three delivery engines on a scratch copy with a temporary retry of that seeding, which is not committed.
