# ADR-140: One webhook tells the team that something waits or a schedule does not work

**Status:** Proposed 2027-01-01 (Claude, for the owner to decide). Nothing is built.
**Date:** 2027-01-01
**Decides:** how Machinarchy tells a team outside its own pages that something waits for approval or that a schedule failed, was refused or was suspended: where the address is kept, what is sent, how often it is tried, and where it may go
**Amends:** ADR-066 (§3: what waits for approval is also told by a message), ADR-073 (§7 and §8: a refusal, a suspension and a failed run also write a message), ADR-123 (§5: turning on an address for messages needs a fresh code)
**Builds on:** ADR-017, ADR-026, ADR-060, ADR-115, ADR-124, ADR-126, ADR-139

## Context

- A run that needs a second person waits at most one hour by default, then it is cancelled (`DefaultRunApprovalTTL`). Nobody is told. An owner sees it at the bell, if they have the web UI open; otherwise the person who asks copies a link and sends it. ADR-066 and ADR-073 name this gap under "Not covered".
- A schedule that is suspended runs no more until somebody turns it on. A nightly backup can be missing for weeks before anybody looks.
- What exists already:
  - Events that are written in the transaction of their cause, claimed by one process at a time, retried, set aside and deleted after a while (`outbox_events` and `outbox_deliveries`; `Claim`, `Retry`, `Quarantine` in `internal/store/resources/operations/outbox.go`, `Prune` in `outbox_prune.go`). They are made for several groups of readers, and one is used today.
  - Sealed columns with a key that can be changed (`DataCipher` in `internal/store/resources/core/sealed.go`, `sealedColumns` in `operations/rewrap.go`).
  - `pkg/netpolicy`, which looks a name up once, checks every answer and dials the address that it checked.
- What does not fit as it is:
  - The network policy is built only from the SSH settings (`targetPolicyProvider` in `internal/bootstrap/policies.go`), with port 22 by default. Its refusals name the address that was found and give advice about `ssh.*` (`pkg/netpolicy/refusal.go`).
  - `MACHINARCHY_PUBLIC_URL` is read only when mail or the agent gateway is configured (`loadMail` in `internal/platform/bootconfig/mail.go`, `loadAgentGateway` in `agentgateway.go`), and checked only for mail.
  - The runtime configuration keeps every revision in plain text and can go back to an older one. That is no place for a secret address.
- What chat tools take, **by their documentation, not tried**: Slack, Mattermost, Google Chat and Discord (at its address with `/slack` at the end) all take a JSON body with `text` alone. None of them documents what it does with fields it does not know, and there are many public reports that Google Chat refuses such a body with 400 ([one of them](https://support.atlassian.com/jira/kb/fix-400-errors-with-json-payloads-in-google-chat-webhooks-via-jira-cloud)). So one rich body for everybody is not safe. None of them documents that it checks a signature.

## Decision

### 1. One address for the workspace, set by an owner

- A new table `message_endpoints` holds at most one address that is **on** and one **draft** per workspace. A row keeps: ID, state, form (§5), the address and the signing secret (both sealed, each with its own AAD, both added to `sealedColumns`), the host name for showing, which kinds are ticked, who made it and when, the result of the last test, the public address of the test (§6), and since when messages do not arrive.
- The address, the form and the secret of a row never change. A new address is a new draft with a new ID and a new secret.
- Only an owner in a signed-in session sets it (`runtime:manage`, `RequireHuman`). An API token cannot.
- **Turning it on needs a fresh code** (`SpendFreshCode`, with a use of its own). The address goes on receiving who runs what after the session that set it has ended or was taken away, so a stolen session must not be enough. Saving a draft, testing it, changing the ticks and turning it off need none.
- After saving nobody reads the address again, also not an owner. Owners see the scheme and the host (`https://hooks.slack.com`), never a character of the path or query. Everybody else sees: on or off, which kinds, and whether messages arrive.
- The audit trail records turned on, ticks changed, turned off, stopped arriving and arriving again, with the row's ID and the host name. It never holds the address. Somebody whose address has its secret in the host name shows that secret to owners.
- The routes are under `/api/v1/messages`, in the form of ADR-126.

### 2. Off until a test has arrived

1. The owner enters the address, picks the form and saves. That is the draft. The API checks only its shape (§8), and opens no connection, as ADR-124 wants it for SSH. So a firewall can keep the API from going out.
2. **Send a test** writes a message of the type `test` for that draft. The Control Manager sends it on the same path as every other message, so the test proves the network that counts. One try; the page asks for the result. If nothing took the message within 2 minutes, the page says that the Control Manager does not answer.
3. A 2xx answer says only that the other side took it. The page then asks: "Do you see it in your channel?" The owner answers with **Turn it on** and the fresh code. The server refuses this when the last test of exactly this draft was not answered with 2xx, or is older than 24 hours.
4. Turning it on makes the draft the active row and deletes the one before, in one transaction. Until then the old address keeps working.

- A second test is refused while one is under way, and for 10 seconds after it. A draft is deleted after 24 hours without a test, or 24 hours after its last one.
- **Nothing is sent about the past.** Messages are written only while a row is on, so turning it on starts with an empty queue. Turning on also clears what §4 remembers about schedules.
- **Turning it off** deletes the row with its address and secret. What still waits to be sent ends unsent.

### 3. What is told

| Type | When | Written in |
|---|---|---|
| `approval.waiting` | A command, a preparation of a host, a plan or an apply waits for approval | `CreateOperation`, `insertFired`, `CreateConfigPlan`, `CreateConfigApply` |
| `approval.waiting` | A rollout waits, before it starts or after its canary; a workflow run waits, as a whole or at a step | `CreateConfigRollout`, `CommitConfigRollout`, `CreateWorkflowRun`, `CommitWorkflowRun` |
| `schedule.failed` | A run of a schedule ends `Failed`, `PartiallySucceeded`, `TimedOut` or `Interrupted`, the states the bell counts (`badRuns` in `web/src/schedules.ts`) | `UpdateOperation`, in the one write that finishes it |
| `schedule.refused` | A time of a schedule was refused by a check | `CommitFiring` |
| `schedule.suspended` | A schedule was suspended | `CommitFiring` |
| `messages.more` | The limit of §4 was reached | with the message it takes the place of |
| `test` | §2 | the request |

- **Rollouts and workflow runs are included**, although they are records of their own and not runs. They wait for the same people under the same time limit. A team that turned this on would take silence for "nothing waits".
- There are two ticks, both on at first: something waits for approval; a schedule does not work.
- Applies and plans can become several runs, one for each group of hosts with the same items, in one transaction. That is **one** message.
- Not told:
  - Checks that Machinarchy starts by itself. They have no author, and one that waits would be told again at every interval.
  - Enforcement that waits for an approval. It has no time limit and nothing is cancelled; until then it only records what differs.
  - A time that was skipped or missed. Missed means that the server itself was not there, and after a restart it would be told for every schedule at once. Both stay at the schedule and the audit trail, and a missed time at the bell.
  - A scheduled run that was rejected, cancelled or ran out of time while it waited. That it waited was told.

### 4. Not more than people read

- **A schedule** is told once when it stops working, not every time. `schedules` gets two columns: when it was last told, and whether a run of it succeeded since. Failed and refused are told when it was never told, or 24 hours ago, or a run succeeded since and it was told at least 1 hour ago. A suspension is always told, because it happens once. These columns do not raise the revision of the schedule.
- **In all** at most 20 messages of each tick in any 60 minutes, counted in the transaction that writes them. In place of the 21st comes one `messages.more`: "More is waiting than is told here", with a link to the page. Then nothing until the count is below the limit. Two transactions at the same moment can go over it by a few. A schedule that this limit left out counts as not told.
- So somebody who asks for many runs cannot fill the channel. They can hide a request behind their own, and `messages.more` says so. ADR-139 §8 limits what one reader can ask for; operators have no such limit.

### 5. What is sent

`POST` with `Content-Type: application/json` and the headers of §7. The owner picks one of two forms:

- **Chat**: `text` alone. For Slack, Mattermost, Google Chat and Discord.
- **Data**: `text` and the fields below. For a receiver of one's own.

| Field | Type | In |
|---|---|---|
| `type`, `id`, `createdAt`, `text`, `url` | string; the time in RFC 3339, UTC | all |
| `what` | string: `command`, `preparation`, `plan`, `apply`, `rollout`, `workflow`, `other` | `approval.waiting` |
| `askedBy` | string, the user name; missing when that account is gone | `approval.waiting` |
| `byToken` | boolean: an API token of that person asked | `approval.waiting` |
| `program` | string, the name only; for `command` | `approval.waiting` |
| `name` | string: the assignment or workflow; missing for a command | `approval.waiting` |
| `hosts` | number | `approval.waiting`, `schedule.failed` |
| `environments`, `moreEnvironments` | array of at most 10 strings; number of those left out | `approval.waiting` |
| `expiresAt` | string, time | `approval.waiting` |
| `schedule` | string, the name | `schedule.*`; `approval.waiting` when a schedule started it |
| `failedHosts`, `state` | number; string, the state of the run | `schedule.failed` |
| `reason` | string, a code of `firingRefusal` or of the suspension, without what follows a colon | `schedule.refused`, `schedule.suspended` |

A receiver ignores fields and types that it does not know. New ones may be added; the meaning of one never changes.

`approval.waiting`, in the data form (in the chat form only `text` is there):

```json
{"type": "approval.waiting", "id": "0b6f5b0e-6a0c-4f6e-9d55-0c1f5f0f4a11", "createdAt": "2027-01-01T14:02:09Z",
 "text": "`olena` asks to run `systemctl` on 3 hosts in `production`. It is cancelled at 2027-01-01 15:02 UTC if nobody says yes. https://machinarchy.example.com/runs/5d0c1f5e-2f43-4b0e-8a53-6b1f0b0a7c21",
 "url": "https://machinarchy.example.com/runs/5d0c1f5e-2f43-4b0e-8a53-6b1f0b0a7c21",
 "what": "command", "askedBy": "olena", "byToken": false, "program": "systemctl", "hosts": 3,
 "environments": ["production"], "moreEnvironments": 0, "expiresAt": "2027-01-01T15:02:09Z"}
```

The others, without `id`, `createdAt` and `url`:

```json
{"type": "approval.waiting", "what": "rollout", "name": "web-base", "askedBy": "petro", "byToken": true, "hosts": 40, "environments": ["production"], "moreEnvironments": 0, "expiresAt": "2027-01-01T15:02:09Z",
 "text": "An API token of `petro` asks to roll out `web-base` to 40 hosts in `production`. It is cancelled at 2027-01-01 15:02 UTC if nobody says yes. https://machinarchy.example.com/approvals"}
{"type": "schedule.failed", "schedule": "nightly-uptime", "state": "PartiallySucceeded", "hosts": 8, "failedHosts": 1,
 "text": "The schedule `nightly-uptime` failed on 1 of 8 hosts. https://machinarchy.example.com/runs/7e1b…"}
{"type": "schedule.refused", "schedule": "nightly-uptime", "reason": "no_targets",
 "text": "The schedule `nightly-uptime` did not run: it reaches no host. https://machinarchy.example.com/schedules"}
{"type": "schedule.suspended", "schedule": "nightly-uptime", "reason": "member_removed",
 "text": "The schedule `nightly-uptime` is suspended: the person it runs as is no longer a member. It runs no more until somebody turns it on. https://machinarchy.example.com/schedules"}
{"type": "messages.more",
 "text": "More is waiting for approval than is told here. https://machinarchy.example.com/approvals"}
{"type": "test",
 "text": "This is a test from Machinarchy. Nothing happened. https://machinarchy.example.com/settings"}
```

- **Never sent:** arguments, output, the typed reason, host names and addresses, the name of an access entry, an error text. The typed reason is free text: it can hold a secret, call everybody in a channel, or ask for a quick yes. The message says nothing about it, and the page shows it.
- **The program** is the last part of its path. Behind `sudo`, `env` and the like it is the program that the approval rules find (`programsOf` in `internal/domain/resource/approval_wrappers.go`). If they cannot tell, it is the first word, such as `sudo`. An assignment such as `env TOKEN=…` is never taken for a program.
- **Names in `text`** are made harmless, because a user name may hold anything but spaces and `@` (`validUsername`), and the server checks no characters in the name of an environment. Letters, digits, space and `. - _ / +` stay. Every other character becomes `?`, so `<!channel>`, `@everyone`, `<users/all>`, `*`, a backtick, `|` and `https://` do nothing. Then the name is cut to 64 characters with `…` and set in backticks. Escaping as `&lt;` is not used: only Slack documents it, and it does not stop `@channel` in Mattermost. A name that looks like `evil.example` may still be drawn as a link.
- `text` names at most 3 environments and then "and N more", and stays under 1,000 characters. Names in the other fields are as they are, cut to 255 characters; a receiver has to escape them itself.
- The text is made when the message is sent, in English, with times in UTC. The queue holds only the type, the ID of its subject, the ID of the row that it was written for and, for a schedule, the code of the reason.

### 6. The link

- It starts with `MACHINARCHY_PUBLIC_URL` of the **Control Manager**, which then reads it also without mail and agents. It is checked as for mail, and in production it must be `https`, as ADR-115 decided for sign-in. It never comes from a request: the sender has none, and a `Host` header is chosen by whoever asks.
- If it is missing, wrong, or names `localhost` or a loopback address, the test fails and says which setting to set. So messages cannot be turned on. The process starts all the same.
- The target is the page where somebody can act:
  - one run that waits or failed: `/runs/<id>`, which has the buttons. `/approvals` would make people look for it;
  - an apply or plan of several runs, a rollout, a workflow run, `messages.more`: `/approvals`, because their own pages send people there to decide (`web/src/pages/RolloutPage.tsx`, `PlanPage.tsx`);
  - a schedule that was refused or suspended: `/schedules`.
- The link holds no token and approves nothing. Chat tools open links by themselves to show a preview. Whoever opens it signs in, and the approval has all its checks (ADR-066, ADR-122, ADR-139). **A message is a hint, never permission.**

### 7. Signature

The form of [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md), so that receivers can use a library:

| Header | Value |
|---|---|
| `webhook-id` | the ID of the message, the same at each try |
| `webhook-timestamp` | Unix time in seconds of this try |
| `webhook-signature` | `v1,` and the base64 of HMAC-SHA256 over the bytes `<webhook-id>.<webhook-timestamp>.<body as sent>` |

- The secret is 32 random bytes, written `whsec_` and base64; the key is the bytes. It is made with the draft and shown once in that answer. A new secret is a new draft with a test, as in §2, so the receiver can be changed before the old one goes.
- A receiver compares in constant time, refuses a time more than 5 minutes from its own, and remembers IDs for at least an hour, because a message can come twice (§9).
- **Chat tools check nothing of this.** There, whoever knows the address can write into the channel in our name. That is why the address is a secret and the link leads to a sign-in.

### 8. Where it may go

- **The address**: `https` only, a host in ASCII, no user name or password, no fragment, at most 2,048 characters. Path and query are kept exactly, because Google Chat has its key in the query. The server adds nothing: the page fills in `/slack` for Discord where people can see it.
- **The network** is checked by the Control Manager with a `netpolicy.Policy` of its own, and `DialContext`, for every try. So a name that points elsewhere tomorrow is checked tomorrow. Connections are not kept open.
  - By default: every public address, port 443. Private, loopback, link-local and metadata addresses are refused.
  - `MACHINARCHY_MESSAGES_ALLOWED_CIDRS`: for a Mattermost in one's own network, such as `10.1.2.0/24`. By the rules of `pkg/netpolicy`, a list with an entry closes everything outside it, the public addresses too. Metadata addresses stay closed even in a list.
  - `MACHINARCHY_MESSAGES_ALLOWED_PORTS`: default `443`.
  - They are settings of the deployment and not of the web UI, because an owner's session must not open the inner network. Every Control Manager needs the same.
- **No redirect is followed.** It would carry the message, and perhaps the secret address, somewhere nobody tested.
- **No proxy is used**, also when `HTTPS_PROXY` is set: a proxy looks the name up itself, and the check would mean nothing. A server that reaches the internet only through a proxy cannot use this.
- **TLS** 1.2 or later, with the certificate checked against the system's authorities. There is no switch to skip that. A private authority is added with `SSL_CERT_FILE` or `SSL_CERT_DIR` of the process, where Go reads it.
- **The answer**: at most 4 KiB are read and thrown away. Only the status counts.
- **What people see of a failure** is one of: `status` with the number, `no_connection`, `tls`, `timeout` after the connection, `no_public_url`. A name that does not exist, a refused address and a closed port are all `no_connection`, and all are tried equally often, so the page is no way to look around in the network. The log of the Control Manager says which of the three it was, without the address.
- The address, and every error text that could hold it (`url.Error`, `netpolicy.Refusal`), stays out of logs, audit, metrics, traces, answers of the API and `last_error_class`. A test looks for it there.

### 9. Queue, tries and order

- A message is one row in `outbox_events`, of a new type `machinarchy.message.requested`, and one delivery for a new group, `messages`. It is written in the transaction of its cause, if a row is on and the kind is ticked. Either both are there or none. A failure to write it fails the cause, as for every other event.
- The **Control Manager** sends, in one worker beside the others (`backgroundWorkers` in `internal/bootstrap/process.go`), also in the monolith. The API writes rows and sends nothing. With only an API running, messages wait.
- Each process claims one message at a time, for 60 seconds, and waits a second between two. Two Control Managers do not take the same one (`FOR UPDATE … SKIP LOCKED`; SQLite allows one Control Manager).
- **At least once.** If the process stops after the answer and before it is recorded, the next one sends the message again, with the same ID. In a chat people see it twice. Order is not promised; `createdAt` tells it.
- **Five tries**: at once, then after 10 seconds, 1 minute, 5 minutes and 15 minutes; about 21 minutes in all. Each has 10 seconds from the lookup of the name to the end of the answer. Claiming counts as a try, so a process that stops in the middle uses one up. This is much shorter than Standard Webhooks advises, because a message about a run that waits an hour is of no use tomorrow.

| Answer | What happens |
|---|---|
| 2xx | Delivered |
| 408, 429, 5xx, timeout, TLS, no connection, which includes an address that the policy refuses | Next try. `Retry-After` is followed when it is longer, up to 15 minutes |
| Every other status, 3xx too | Failed at once. Another try would get the same answer |

- **Before every try** the sender looks again: is the row it was written for still on, does the thing still wait, is its time limit ahead, is a message about a schedule less than 1 hour old, and is the public address the one of the test (§10)? If not, the message ends **not needed** and is not sent: it is set aside with that class (`Quarantine`), because `Acknowledge` keeps no class and it would look delivered. A run can still be decided in the moment of sending; its page then says so.
- **When a message fails for good**, the row remembers since when. Owners see it on the page of the setting and as a line at the bell. The audit trail gets one event, and another when a message arrives again. **Nothing turns itself off**, also not on 404 or 410: the next message is tried as usual. Otherwise one bad hour at the other side would end the messages for good, and nobody would be told of that.
- `machinarchy_messages_total{type,outcome}` counts delivered, retried, failed and not needed. `machinarchy_messages_failing` is 1 while they do not arrive.
- The list of what was sent, for owners, and "Your team was told at 14:02" at a run are read from these rows. `Prune` deletes them, delivered after 7 days and the others after 30, without a change.

### 10. Migration, restore, removal

- One migration, for both databases: the table and the two columns of `schedules`. An update sends nothing, because there is no row.
- A backup holds the address and the secret, sealed. A server restored from it on another machine with the same keys would send to the real channel. So nothing is sent while `MACHINARCHY_PUBLIC_URL` differs from the one of the test, and the page asks for a new test. That also holds after moving the server to a new name. **A copy with the same keys and the same public address does send.** The page on restoring has to say: leave that setting out for a drill.
- An older version after this migration does not know the group `messages`; what waits stays and is older than an hour when a newer one comes back.

### 11. What the drawn screens have to change

| Screen (`docs/design/screens/`) | Drawn | Decided |
|---|---|---|
| Messages | The end of the address, `…mple` | Scheme and host only |
| Messages | "404, tried 5 times" | "404", tried once; five tries for 5xx and no connection |
| MessagesSetup | Chips for five tools | The chips pick the form: the four chat tools *chat*, "Something else" *data*. That one shows the secret, once |
| MessagesTested | **Turn it on** | The same, and then the code |
| MessagesRefused | The reason | The words of §8, no detail of the network |
| PhoneMessage | A link with the words "See it and decide" | The address itself, in `text`. Labels are written differently in each tool |
| PhoneMessage, Messages | "at 15:02" | Date and UTC, because the server does not know where the reader is |
| RunPanelTold | "Your team was told in its chat at 14:02" | Only after a 2xx. Before that, or when it failed, **Copy the link** stays. "in its chat" goes: it may be another receiver |

## Threats

| Threat | Answer | What is left |
|---|---|---|
| A stolen owner session sends who runs what to its own address | Fresh code to turn it on, audit event with the host name, the page shows who set it and when | Within a session it can change the ticks or turn messages off |
| The address leaks from our side | Sealed, never read back, kept out of logs and errors | It is in the memory of the Control Manager, and its key is where the database key is |
| Somebody who has the address writes false messages | The link leads to a sign-in; the page shows the truth | People can be sent to a false page. A new address from the chat tool ends it |
| Whoever asks for a run puts text into the channel | No typed reason; names made harmless (§5) | A user name can still be a word that misleads |
| A reader of the channel learns too much | Names and counts only | The channel sees who runs which program where, also people who may not see that in Machinarchy |
| The webhook is used to reach the inner network | Policy at each dial, no redirect, no proxy, one word for all failures | An owner can make the server post a fixed body to public addresses, one every 10 seconds |
| A flood | §4 | A real request can be hidden; `messages.more` and the page show it |
| An old message is played back | Time in the signature, ID | Chat tools do not check |

## Consequences

- A team hears of a waiting run while it can still be decided, and of a schedule that stopped.
- Silence proves nothing: the other side, the network or the Control Manager can be down. The bell stays, and so does **Copy the link**.
- The Control Manager opens HTTPS connections to an address that a person typed in the web UI, for the first time. The threat model, the firewall advice and the pages that say "Nothing sends a notification" have to change (`docs/operator/execution.md`, `docs/operator/threat-model.md`, `docs/user/web-ui.md`).
- An owner without a second factor cannot turn it on, as for every other action of ADR-123 §5.
- Every held run, rollout and workflow run reads one more row in its transaction, and so does every failed scheduled run.
- A schedule that fails for a second reason within a day is not told again. The page shows it.
- Tests that are needed: one that finds every place where something begins to wait, so that a new one without a message fails; both databases and two Control Managers for the claim and for a stop between answer and record; the signature against the example of the specification; names with markup, the longest names, and `env TOKEN=…`; every class of answer with its tries; a name that turns to a private address between save and send; the search for the address in logs, audit, metrics and API answers; no message for a run decided meanwhile; nothing sent after a restore under another public address; the limits of §4.
- Before the release somebody sends the messages to a real Slack, Mattermost, Google Chat and Discord. Until then the documentation must not say that they work.
- Not covered: a second address or one per environment, email, chat integrations with buttons, a message to one person, quiet hours, other languages, other events (a host that is gone, a failed run that no schedule started), a message when something was decided, a setting in the CLI.

## Alternatives considered

- **The address in the environment**, like mail and the audit anchor: no table and no sealing. But then the person at the machine has to restart two processes for each try, and "on only after a test arrived" cannot be kept.
- **The address in the runtime configuration**: has a page and revisions, but in plain text, and going back to an old revision would turn on an address that nobody tested.
- **One body with all fields for everybody**: simpler, and the first plan. It may be refused by Google Chat, see the context.
- **Email**: needs an address and a wish for each person, and mail is off on many servers.
- **Send from the API, at once**: the answer to a request would depend on a chat tool, and a stop in between would lose the message. The process that faces people would also have to reach the internet, which ADR-124 takes away from it for SSH.
- **Ask the chat for the answer, with buttons**: whoever can write in the channel, or knows the address, could approve. An approval needs the person and often a fresh code.
- **A sender of its own with its own table**: the same claims, tries and cleaning a second time.
- **Turn off after many failures**: see §9.

## Open questions

1. **Must turning it on ask for a fresh code?** Recommended: yes. It means that an owner needs a second factor first. Without it, a stolen session can set up a listener that stays.
2. **May the whole channel see who runs which program in which environment?** Members who may not see that in Machinarchy may be in that channel. Recommended: yes, with one sentence about it on the page. The other way is "Something waits for approval" and a link, which tells an owner too little to hurry.
3. **Are rollouts and workflow runs part of the first version?** Recommended: yes, for the reason in §3. Leaving them out saves four of the eight places that write a message.
4. **Once per trouble, and again after 24 hours?** Recommended: yes. The other way is never again until it works, which is quieter and easier to forget.
