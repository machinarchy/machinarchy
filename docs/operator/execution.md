# Execution and host keys

Running commands on hosts: approval, host keys, detached and privileged execution, schedules and stored output.

## Run approval

By default every run starts as soon as an operator or owner confirms it. You can
make some runs wait for a second person (ADR-066). Both rules are off unless set.
People without the right to run can be allowed to [ask for a
run](#asking-without-the-right-to-run).

- `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS` (`0` = off, otherwise 1-200): a run on
  more hosts than this waits. For agent capabilities, this rule skips the
  read-only ones (`runtime.info`, `system.facts`, `service.status`,
  `system.packages`) and covers
  every other name, such as `service.control`.
- `MACHINARCHY_RUN_APPROVAL_PROGRAMS`: comma-separated program names or paths;
  a run whose first argument is one of them (or has that base name) waits.
  No spaces or wildcards. A capability run waits when its exact name is listed
  (for example `service.control`), read-only or not. Listing `exec.run` holds
  every program run.
  A program that starts another one does not hide it: the list is also matched
  against what stands behind `sudo`, `doas`, `env`, `nice`, `ionice`, `timeout`,
  `nohup`, `setsid`, `time`, `xargs`, `systemd-run` and `busybox`, also nested
  and after their options. While a list is set, a run also **waits when that
  program cannot be told**: a shell runs a text (`sh -c`), `su` or `runuser`
  is given more than a user name, or a wrapper has an option that is not known.
  This is not a sandbox. A script, or a program not named here (such as `flock`,
  `stdbuf`, `chroot`, `nsenter`, `watch`, `find -exec` or `ssh`), can still
  start a listed one; list that program too if it matters.
- `MACHINARCHY_RUN_APPROVAL_TTL` (default `1h`, `1m` to `168h`): a run nobody
  decided in this time is cancelled (state `Cancelled`, approval decision
  `expired`) by the Control Manager, checked every 30 seconds.

Whoever starts a run can also **ask for approval by choice** (`askApproval` in the
API, `machinarchy run --ask-approval`): the run is held in the same way though no
rule asks. When no other owner could approve it, it is refused with 409 instead of
waiting for nobody. A schedule cannot ask.

A held run says why it waits in `spec.approvalReasons`: `program`,
`program_unknown`, `hosts`, `root`, `asked` for by choice, and `role` with the
`environments` where its author may not run now. Who may not see the
arguments sees `asked` only. `POST /api/v1/managed/operations/preview` with `run`
(a task or a template) says the same before the run is sent, with who could
approve it (`other`, `self` for the only owner, `nobody`) and whether the program
is allowed. It answers this only for a caller who may run on all of these hosts, or
may ask for it, and the submission decides again.

A held run has the state `PendingApproval`; the Operation controller only
starts queued runs, so it cannot start. `POST /api/v1/managed/operations/{id}/approve`
(or `/reject`) needs the owner-only permission `runs:approve` and is refused for
the person who started the run, even an owner. In a workspace with one owner,
that owner [confirms](#a-workspace-with-one-owner) it instead. Approving queues the run exactly
as submitted; rejecting cancels it. Each outcome is a chained audit event
(`operation.approved`, `operation.confirmed`, `operation.rejected`, `operation.approval_expired`; the
creation event carries `approval: required`, and `approval_asked: by_choice` when
its actor asked). A host with a waiting run cannot be
deleted. The controller's own fact refresh is never held.

**The author's right is checked again at the approval** (ADR-139 §6), for every
waiting run and with or without the setting below. People lose a role and hosts move
to another environment while a run waits. The reason `role` says where the author may
not run now, worked out on each read. An approval must name these environments in
`roleMissingIn`; when one is not named, also because it came after the owner looked,
it is refused with 409 `author_role_missing` and nothing starts. The web UI and the CLI send what they
showed. An approval of a run whose author is no longer a member cancels it; where only
an owner may start a task, the author must still be one. A config apply is stricter: it
cannot be approved while its author lacks the right.

**Revoking an API token does not end its waiting runs.** The reason `role` then
names every environment of the run, and an owner who names them can still start it (not
a config apply). After a token leaked, reject what it left waiting (`machinarchy run --state PendingApproval`).

**Removing a member cancels what of theirs waits:** runs, rollouts and workflow runs
that wait for a decision and of which nothing has run. Each is an audit event with the
reason `member_removed`. A rollout or workflow run that has begun stays: its next
approval is accepted, and it then pauses instead of starting more, because whoever
started it is gone.

**Accounts one person set up count as one person for 7 days** (ADR-122), so that
nobody approves their own change with a second account. An account is set up by
whoever adds it, invites it (counted from the day the invitation is accepted),
gives out a new activation link for it or raises its workspace role. The server follows this back from the person who asked
and from the owner who approves, over the last 7 days. If both lead to the same
account, the approval is refused with 403. The message says who set up which
account, and from when this owner may approve:

- An owner cannot approve the changes of an operator they added this week, nor the
  other way round after making that operator an owner.
- Two people whom the same owner added this week cannot approve for each other.
- Raising a role starts the 7 days again, for the person who raised it.
- Removing an account does not shorten the wait.

This holds for runs and applies, both stages of a rollout, workflow runs and the
[enforcement](observability.md#enforce-mode) of an assignment. For a rollout or a
workflow run, whoever started it and whoever last resumed it both count. Any owner
who is not connected this way can approve at once, and rejecting never waits. The wait
is not a setting. Accounts from before the upgrade to this rule do not wait, nor do
accounts set up within 24 hours after the first account of the server. Approvals
that were already given stay valid.

<a id="a-workspace-with-one-owner"></a>
**A workspace with one owner** has nobody else who could approve, so the only owner
may *confirm* a held change with a [fresh code](settings.md#a-fresh-code-for-dangerous-changes)
from their authenticator app (ADR-123 §6). They use the same button or command. It
covers their own change and the change of an account they set up in the last 7 days,
for runs and applies, both stages of a rollout, workflow runs and enforcement, and it
is bound to the same hosts, arguments, stage and version as an approval.

- **It is recorded as `confirmed`, never as `approved`**, with a note that says why it
  was theirs: "confirmed by the only owner, who also asked for it", or who set up whom.
  The history, the API (`decision`, `note`) and the audit trail (`operation.confirmed`,
  `config_assignment.rollout_confirmed`, `workflow.run_confirmed`,
  `config_assignment.enforcement_confirmed`) keep the two apart. It stops a stolen
  session and a slip, not the person.
- **Not while a second owner exists**, and not within 7 days after an owner was
  removed or lost the role; the refusal says from when. Owners lost before the upgrade
  to this version are not known to the server and do not count.
- **Not for [preparing a host](#preparing-an-ssh-host)**, which gives root on it, and not with an API token.
- An owner without a second factor sets one up first. Rejecting your own request is
  still refused; cancel it.
- **Adding a second owner ends it at once**, and that owner can approve your changes
  only 7 days later. In between nobody can decide them, so add the second owner on the
  first day of the server, or a week before you need them.

Upgrading: a server that already sets `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS`
starts holding large `service.control` runs; automation that expects them to
start at once gets `PendingApproval` (CLI exit code 10).

<a id="asking-without-the-right-to-run"></a>
### Asking without the right to run

With `MACHINARCHY_RUN_REQUESTS_ENABLED=true` (default `false`) somebody who may only
look can ask for a run, and nothing starts without an owner's yes
([ADR-139](../adr/ADR-139-a-reader-asks-an-owner-starts.md)). Set it for every process
that serves the API. It takes effect with a restart. Switched off again, what waits
already can still be decided.

- **Who:** signed-in members. An API token never asks; it is refused as before. A
  member who is an operator in some environments asks as soon as one host is outside
  them, and then the whole run waits.
- **What:** one program with its arguments, at most 1,000 bytes and without characters
  that nobody sees. No template, no agent capability, no plan or apply, no schedule and
  no workflow. The execution policy, protected environments and the target rules hold
  as for every run.
- **How:** with `askApproval`, `machinarchy run --ask-approval`, or the button **Ask for
  approval**. Without it the answer is 403 and says that one can ask.
- **How many:** at most 5 of one person wait at once and 20 in 24 hours, then 409
  `run_request_limit`. The limits are not a setting.
- **What the owner sees:** the full command, first of all that the person may only look
  and where, and every other reason to wait. The yes starts this one run and gives no
  right to run more. Who may approve is as above, also for accounts that one person set up.
- **What the person sees:** their own command and reason, the state and the exit code of
  each host, never the output. They can cancel what they asked for. Other readers see
  neither the command nor the reason.

By asking, a member can learn whether a single command is allowed. The list of allowed
programs is not shown. A command can also send data elsewhere by itself, as with every
run. Turn this on when at least two owners look at requests.

Not covered: notifications of waiting runs (list them with `machinarchy run
--state PendingApproval`), approval by more than one person, and changing the
rules without a restart.

## SSH host keys

A Host does not need a hand-entered fingerprint. The Host controller scans its
SSH host keys before anything authenticates; the scan sends no credential and
follows the egress policy. The Access Profile's `hostKeyPolicy` then decides:

| Policy | What happens | Use |
|---|---|---|
| `tofu` | The keys seen on first contact (every algorithm the host offers) are pinned automatically and audited as `resource_host.host_key_trusted` with `source=tofu`. Allowed only with private-key authentication; a password profile falls back to `approve`. | Networks you trust at enrolment time |
| `approve` | The Host waits with `HostKeyPendingApproval` and `status.observedHostKeys`. An owner runs `machinarchy hosts trust NAME` (typed check of the key, or `--fingerprint` in a script), or `--all-pending [-l TAGS]` to be asked about each host in turn; `--yes` never approves a key. | Production default |
| `ca` | Hosts present SSH host certificates signed by a CA listed in the profile's `hostCertificateAuthorities` (authorized_keys format), for the dialed host name. No per-host data. | Fleets with an SSH CA |
| `pinned` | Only fingerprints set in `spec.accessTarget.trust` are trusted. Without one nothing connects. | Keys verified out of band |

A profile without a policy uses `MACHINARCHY_SSH_HOST_KEY_POLICY`: `tofu` in
development and `approve` in production by default, or `pinned`.

Setting `tofu` in production is allowed, because some owners cannot approve keys
one by one. The server then logs a warning at every start: the first key a Host
presents is pinned, so someone on the path at first contact can be pinned.
Prefer `approve` or `pinned`, or move the Host to an agent. Pins made this way
are audited with `source=tofu`, so they can be reviewed later (ADR-098).

**Safety rules:**
- **A changed key is never accepted automatically.** If a host presents a key
  that is not trusted, the Host becomes `HostKeyChanged`, and the condition
  names both the presented and the trusted fingerprints. No login is tried. An owner must check the change out of band and run
  `machinarchy hosts trust NAME --replace`.
- **One trusted key is enough.** A server usually has three keys (Ed25519,
  ECDSA, RSA). The controller asks for the types of the trusted keys first. If
  it does not know their types, it asks for the other types too before it says
  `HostKeyChanged`; these connections end before the login. The `ca` policy
  does not search.
- **A second trusted key does not hide a change.** If the server shows another
  key of a type that is trusted, the Host is `HostKeyChanged`, also when a
  second trusted key would still match: a replaced key is what an owner must
  hear about. Only the keys that the server shows are compared, so a change of
  a key that is not asked for is not noticed.
- **Moving a Host clears its trust.** Changing a Host's endpoint (owner only)
  clears its trusted keys, unless new ones are sent with the change, and the
  new endpoint is scanned again.
- **Approval names exact keys.** It sends the exact fingerprints the owner
  reviewed and the spec generation they saw, so a key that changed in the
  meantime is not trusted by mistake.
- **A scan is all or nothing.** It opens one connection per key type
  (Ed25519, ECDSA, RSA). If one of them still fails after a retry, the scan
  fails and nothing is pinned or offered for approval. An incomplete set would
  break later connections that negotiate the missing type.

**Scans are rate limited.** Each scan connection ends before authentication.
OpenSSH 9.8 and later (`PerSourcePenalties`, `noauth`) penalises an address
that makes many such connections and then refuses all of them for a while,
including real logins.

The controller therefore reuses a Host's last scan for 10 minutes while the
Host waits for approval or reports `HostKeyChanged`. A spec change, such as
an approval or a new endpoint, triggers a fresh scan right away.

If a Host shows `ConnectionFailed`, and sshd logs `srclimit_penalise` for the
controller's address, wait out the penalty. Do not restart the controller in a
loop. To exempt the controller, use `PerSourcePenaltyExemptList` in
`sshd_config`.

## Dropped connections

A busy SSH server drops new connections before the login (`MaxStartups` in
`sshd_config`, by default from 10 unfinished logins on). The controller tries
such a connection again, without `--retry`:

| What happened | Tried again |
|---|---|
| The server closed or reset the connection before its host key was accepted | up to 3 times, after about 0.5, 1 and 2 s |
| The server did not answer the TCP connection | once |
| Port closed, address not allowed, unknown name, host key not trusted, login refused | no |
| Anything after the host key was accepted | no |

Until the host key is accepted no password, key or command was sent, so a new
try cannot send a password twice or run a command twice. Tries end with the
time limit of the run or the check; what is shown is then the last reason the
server gave, not the time limit. This also holds for Host checks; a scan for
host keys has its own rule, above. The log names the number of tries
(`SSH connection opened after retries`, `SSH connection failed after retries`).
If the second line shows often for one server, raise its `MaxStartups` or lower
the run's `concurrency`.

## Slow servers and several addresses

`ssh.connectTimeoutSeconds` (10 by default) bounds the TCP connection and, after
it, the SSH key exchange and login. Raise it for a server that takes long to
check a login. When a name has both IPv6 and IPv4 addresses, the second family
is tried 300 ms after the first, so an address that does not answer does not use
up the time of the other. Every address is checked against the network policy
before any of them is dialed.

## Password login

A password profile signs in with the SSH `password` method. A server with
`PasswordAuthentication no` and `KbdInteractiveAuthentication yes` asks for the
password as a question instead; the controller answers one hidden question with
the password and nothing else. The password is sent once. A server that asks
for more, such as a one-time code, is not answered: the Host says that the
server asked for more than the password. Use an SSH key there, or let that
login user sign in with the password alone.

## Detached execution

A run with `detach: true` (the CLI's `run --detach`, and any run with a timeout over 15 minutes) does not keep an SSH session open.

**How it runs:**
- Short sessions per host install the executor if needed and start the command under a supervisor.
- The worker's poller then reads the state and output with short sessions, one per target, every 5 s for the first minute, then less often, up to every 30 s.
- A run may last up to 24 hours (`timeoutSeconds` up to 86400; attached runs keep 900 s).
- `concurrency` is how many hosts run at once: a launched target counts until it is final, not only while it is being launched, so `--concurrency 1` never has two hosts running together. Without a number a detached run works on all its hosts together (up to 200); how many launches go out at the same moment is bounded by the dispatcher. With `concurrency` 10, 200 hosts × a 5-minute command take about 100 minutes.

The command is started by the uploaded executor, which keeps one owner-only
directory per target under `<state root>/exec/ops/`, holding `stdout` and
`stderr` (each capped at the profile's `execution.maxOutputFileBytes`, 100 MiB
by default) and the exit status. A finished target's directory is removed once
the controller has read it; the executor sweeps leftovers after 7 days.

### Executor upload

Every command run and `system.facts` run on an SSH host goes through the
`machinarchy-agent` executor (`exec --stdio`, ADR-075). The server image
carries one release of the agent for Linux amd64 and arm64, packed as it was
published (ADR-135). Before a task starts
(each attempt of an attached retry, and each detached launch), the controller:

1. checks the platform and the SHA-256 of the executor on the host;
2. if it is missing or differs, uploads the released `.tar.gz` (about 5 MB); the
   host writes the program out of it to a temporary name, checks its checksum
   and renames it;
3. keeps this build and one older one.

It is stored as `<state root>/executor/machinarchy-agent-<version>-<sha256>`
(directory and file mode `0700`); the state root is the profile's
`execution.stateRoot`, by default `$HOME/.local/state/machinarchy`. A failed
upload or a checksum mismatch **fails the target** and sets the Host's
`Executor` condition (see the runbook). Host checks upload nothing; a host no
run has reached has no `Executor` condition.

**Host requirements:** Linux amd64 or arm64; a POSIX `sh` with `sha256sum`,
`gzip`, `mktemp`, `head`, `tail` and `wc` (no `tar`); a state directory owned by the login user on a filesystem
that allows execution; a clock within 2 minutes of the controller's. Other
hosts can be inventoried but not run on.

The server loads the release from `MACHINARCHY_EXECUTOR_DIR`, set in the image:
the two packed files and `install.sh`. A file that is missing or differs from
its pinned checksum, or a packed file with another program in it, stops the
process at startup. Empty (the default of a binary built from source) means SSH command
and facts runs fail with `executor_unavailable`.

### Privileged tasks

A privileged task runs only in the host's **root executor service** (ADR-075 §4,
agent 0.4.0): systemd Linux amd64 or arm64. The controller marks the task in its
signed request; the resident agent, or the uploaded executor over SSH, forwards
it to `/run/machinarchy/executor.sock` and never runs it itself. Which tasks are
privileged is fixed by task name. The one you can submit is `executor.probe`,
which writes the command ID to `/var/lib/machinarchy-executor/probe` as root and
returns the service's version. `config.observe` and `config.apply` are also
privileged, but only the controller may create them: a requested
[plan](../user/commands.md#planning-an-assignment) creates `config.observe` and
[applying it](../user/commands.md#applying-a-plan) creates `config.apply`. They
need agent 0.6.0 and a root executor of that version. Use the probe to check an
installation:

```sh
machinarchy run --on tier=web --do executor.probe
```

It needs the same permission and approval as any task that changes a host. It
is sent once and never retried.

**Install**, once per host, as root:
- agent hosts: the command of `hosts add --agent` installs it
  ([installing the agent](agents.md#enrolling-a-host)); with the installer from
  GitHub, `install.sh --privileged --host-id ID` (see the agent
  repository's systemd guide); it adds the agent's user to `machinarchy-exec`;
- SSH hosts: [`hosts prepare`](#preparing-an-ssh-host), or the same files from
  your own tooling with the login user added to `machinarchy-exec`.

`ID` is the host's ID in the controller. The service trusts the keys in
`/etc/machinarchy/executor/trusted-keys`; update it when the
[signing key is rotated](agents.md#rotating-the-controller-signing-key), or privileged
tasks fail with `bad_signature`.

**Allow list.** `/etc/machinarchy/executor/allow` holds one task name per line
and is empty after installation: the service runs nothing until the host owner
adds a name. Add only what the host needs. `executor.probe` is harmless;
`exec.run` allows any command as root and the controller does not submit it as
privileged; leave `executor.upgrade` off unless the root executor may be
replaced remotely. Configuration tasks take scope lines instead of a bare name
(`config.apply file /etc/myapp/`, see the agent repository's systemd guide);
`hosts prepare --for ASSIGNMENT` adds them to an SSH host, or prints a command to
paste on a [host with the agent](agents.md#enrolling-a-host), and
`machinarchy assignments allow-list NAME` [prints them](../user/commands.md#what-a-host-must-allow).

#### Preparing an SSH host

`hosts prepare` installs the service over SSH without the agent and adds the
exact lines to the host's allow list (ADR-133):

```sh
machinarchy hosts prepare --for web-nginx --access sudo-admin --dry-run  # look and show
machinarchy hosts prepare --for web-nginx --access sudo-admin
machinarchy run ID --approve                                             # another owner
machinarchy access remove sudo-admin                                     # when it is done
```

**First a look.** The task `executor.look` reads the allow list with the host's
own login. It changes nothing and needs no approval; only an owner can start it.
The server then works out each host's new list. The command shows every line that
stays, is added or is taken out, with the name, login and revision of the access
entry that has `sudo`. The approver sees the same in the CLI and the web UI, in the
CLI also with `--quiet`. If something changed between showing and storing, such as
the assignment, the command shows what was stored instead and how to cancel it. If the login cannot read the list, or the list is over 48 KiB, the
look ends with `allow_list_unreadable` and nothing goes on.

**What it adds.** `--for` adds the lines an assignment needs, at the revision it
uses now. `--allow` adds one line: `executor.probe`, `system.facts`, or
`config.observe` or `config.apply` for one exact target. It never adds a folder
(a path that ends in `/`), `exec.run` or `executor.upgrade`: write those by hand
if they are wanted. Its lines stand in a block between two marks. Everything
outside that block stays as it is, byte for byte. A list from an older
`hosts prepare` counts as written by hand.

**Taking lines back.** `--drop-unused` takes out the lines from assignments that
no assignment of the host needs any more, `--drop LINE` one line of the block. A
line written by hand is removed by hand. `--remove` takes the service away; the
file stays when somebody wrote anything into it by hand, also only a comment.

`--access` names a second SSH access entry whose login can run `sudo -n`
(passwordless `sudo` for `sh`, which is full root). It must not be the host's own
entry. The host's own login needs no `sudo`; it only joins `machinarchy-exec`.
The host's pinned SSH keys apply to both. The task, `executor.prepare`:

- is made by the server for an owner in a login session, from a look. It
  **always** waits, whatever the approval settings say: for another owner, or in
  [a workspace with one owner](#a-workspace-with-one-owner) for that owner to
  confirm it. The only owner types the name of the host (for several hosts the name
  of the assignment, without one their number) and a fresh code, for at most 10
  hosts in one run, under the same limits as every confirmation. `--drop`,
  `--drop-unused` and `--remove` need the same. When `machinarchy run ID
  --approve` cannot read the list of members, it asks for that name too, also with
  `--yes` (a script then gives `--confirm NAME`). A confirmation is mailed to that
  owner when mail is set up, and the audit event before the change says `decision`
  `confirmed`. A replica of an older version refuses to start such a run
  (`approval_missing`);
- cannot be scheduled or retried, and prepares at most 50 hosts;
- waits up to two minutes for another prepare on the same host to end
  (`/run/machinarchy-prepare.lock`), so two runs cannot overwrite each other's list.
  The second one then finds another list and ends with `allow_list_changed`;
- does not start when it was made by a version with other rules for these lines: ask
  again. It stays readable;
- changes nothing when the host's list is not the one that was shown
  (`allow_list_changed`): run `hosts prepare` again;
- leaves the list alone also when it changes while the host is being prepared. The
  program, key or service may be changed by then (`allow_list_changed_late`): look
  at the host and run `hosts prepare` again;
- is for the login that was shown. If the host's access entry was changed or got
  new credentials since, nothing is written (`login_user_changed`): ask again;
- sends the pinned build straight into a root-owned directory, checks its
  SHA-256 there, then writes the host ID, the controller's current public key
  and the unit files, the allow list last, and enables the socket;
- upgrades the build and key at the same time. Run it without any lines after a
  signing key rotation: the list stays;
- with `--remove`, stops and deletes the service and takes the login out of
  `machinarchy-exec`. The task ledger in `/var/lib/machinarchy-executor` and the
  group are kept;
- names in the host's result (`otherLogins`) every other account that is still
  in `machinarchy-exec`, such as the login of an earlier preparation. They stay
  members: to take one out, run `gpasswd -d NAME machinarchy-exec` on the host;
- refuses a host that has the `machinarchy-agent` unit: use the agent's
  installer there;
- records an `executor.prepare` audit event (host, version, key fingerprint, lines
  added and taken out with their SHA-256, SHA-256 of the list before and after,
  assignments, login user, requester, approver) before it changes anything, and
  `executor.prepared` with the outcome after it. Lines of more than 256 characters
  together are in the run only, and the event has their SHA-256.

Needs systemd, Linux amd64 or arm64, `flock` (util-linux) and `sudo`; `su` and `doas` are not
supported. A failure before the root step changes nothing. One during it can
leave some files written, but the allow list is the old one or the whole new one.
`hosts prepare` again completes the change. Error classes are in the
[runbook](runbook.md#privileged-task-errors).

**Host condition.** `RootExecutor` shows what the last privileged task found
(present with its version, missing or denied). Host checks send nothing
privileged, so a host no privileged task has run on has no such condition, and
the condition is not updated by installing or removing the service.

**How a command runs.** The controller sends one signed request on the
session's stdin; no argument you typed is on the SSH command line. The program
is started with `execve`, **without a shell**: shell syntax and builtins need
an explicit `sh -c` (which the execution policy must allow). It starts in the
login user's home directory with umask `077`, no stdin, and the session's
`PATH` plus the standard system directories. The request is signed with the
controller key (the one agents pin) and names the host, Operation, target and
attempt.

An attached run keeps up to 128 KiB of each stream, the first 15 KiB and the
tail, and the stored result keeps its usual 64 KiB bound.

**Supervisor** of a detached run, chosen by the executor: `systemd-run` as root
with a running system manager; otherwise `systemd-run --user` when the user has
lingering on (`loginctl enable-linger USER`) and a reachable user manager;
otherwise `setsid`. The Access Profile's `execution.supervisor` values `auto`,
`systemd` and `setsid` no longer change this; `attached` still refuses detached
runs with `detached_disabled_by_profile`.

Under systemd, cancel and timeout also kill processes that left the command's
process group (a daemon that double-forks), through the unit's cgroup. Under
`setsid` such processes survive; this is a known limitation. With `setsid` and
logind's `KillUserProcesses=yes` a detached run stops with the session: enable
lingering.

**Timeouts and cancel** are enforced twice:
- on the host, by the executor (TERM, then KILL after 10 s) and systemd's `RuntimeMaxSec`;
- by the poller, which sends a cancel if a detached command is still running 60 s past its deadline.

A cancel does not hide a result. A command that ended before the cancel reached
it keeps its state, exit code and output, also while a run with `--retry` waits
for its next try, which then does not start. The run itself ends `Cancelled`.
For every other host the command may have run in part.

**Lost.** A target ends `Lost` when its outcome cannot be known. It is never retried:

| Error class | Cause |
|---|---|
| `supervisor_lost` | The supervisor died without recording an exit: a reboot, the OOM killer, or the unit stopped |
| `state_missing` | The target directory disappeared |
| `unreachable` | The host stayed unreachable past the deadline plus 5 minutes |
| `unreachable_during_cancel` | The host stayed unreachable for 5 minutes after a cancel |

**Restarts are safe.**
- Commands keep running on the hosts while workers restart. Nothing is marked `Interrupted`, and the poller picks the targets up again.
- A worker killed after a target became `Running` but before its launch was recorded sent nothing; the target ends `Interrupted` (`dispatch_lost`) and is not launched.
- A launch whose reply was lost is adopted if the command started, and launched again (up to 3 attempts) if it provably did not.
- A command never starts twice: the executor refuses a repeated command ID and adopts an existing target directory.

**Output.**
- Each stream keeps its first and last 15 KiB plus the total size.
- `GET …/operations/{id}/targets/{hostId}/output?stream=&from=` serves it by byte offset, live while the command runs. `machinarchy run ID --host NAME --follow` uses it.
- New output appears at the poll interval: 5 s for the first minute, then up to 30 s.
- Only callers allowed to run commands can read output; readers see the `progress` sizes only.

**Avoid changing a Host during a run.** A change to the Host's spec (endpoint, trust) means the credential check no longer matches the Operation, so polls stop and the target ends `Lost`.

**The last list seen.** After a look and after a prepare the server keeps the
lines of each host's allow list, without comments, and the time (ADR-133 §8). It
is used only to say what is left: an import names the hosts that lack a line, or
of which nothing is known. A change made by hand on the host is not seen until
the next look. Nothing is allowed or skipped because of it, and it is removed
with the host. With `--for`, hosts that have the agent are left out and their
lines are printed; `assignments plan` and `apply` print them when such a host
refuses.

## Batched rollouts

An apply of a config plan may be released in batches
([ADR-085](../adr/ADR-085-rollouts.md); commands:
[Rolling out in batches](../user/commands.md#rolling-out-in-batches)). The
Control Manager releases the next batch when every run of the previous one has
ended. A host fails when its result is anything but success, or when it changed
since the plan, in which case it is sent nothing.

| State | Meaning |
|---|---|
| `pending_approval` | The approval policy counts every host of the rollout; nothing is sent until an owner approves, within `MACHINARCHY_RUN_APPROVAL_TTL`. With a canary, this happens [twice](#second-approval-after-a-canary) |
| `running` | Releases batches |
| `paused` | The failure threshold was reached, a health gate failed, someone paused it, or a release is no longer allowed; the reason says which |
| `completed` | Every batch finished; failures of the last batch do not pause it |
| `aborted` | Aborted or rejected, a canary host failed, the assignment changed, or the lifetime ended |

- It pauses instead of releasing when whoever started or last resumed it can no
  longer run it, the approver lost `runs:approve`, the policy newly requires
  approval, a host is in a protected environment that was not confirmed, or the
  rule matches more than `maxTargets`.
- <a id="batch-limit"></a>An assignment may set `maxBatchSize`, the most hosts
  changed at once (1 to 200, `detect` mode only). An apply without a rollout that
  would change more hosts is refused, as is a rollout whose `batchSize` or
  `canarySize` is larger. The limit is checked again before each batch, and a
  batch over it pauses the rollout. Changing the limit changes the assignment,
  which aborts its unfinished rollout. It bounds each release, not the total: a
  rollout still reaches every host of its plan, up to `maxTargets`.
- A rollout may start with a canary batch of its own size
  ([ADR-086](../adr/ADR-086-canary-health-gates.md)). One failed canary host
  aborts it, whatever the failure threshold, even while it is paused; it cannot
  be resumed. If a canary host changed since the plan, nothing is sent to any
  host.
- <a id="second-approval-after-a-canary"></a>A rollout that needs approval and
  has a canary needs two ([ADR-087](../adr/ADR-087-canary-stage-approval.md)).
  The first covers the canary. When the canary has succeeded, and passed its
  health gate if there is one, the rollout waits again and sends nothing until
  an owner approves stage 2, within `MACHINARCHY_RUN_APPROVAL_TTL`; the 24 hour
  lifetime is not extended. Whoever started the rollout cannot give either
  approval, and whoever last resumed it cannot give the second. Rejecting stage 2
  aborts the rollout and leaves the canary hosts changed. Rollouts created before
  the upgrade keep one approval.
- A rollout may check health between batches
  ([ADR-086](../adr/ADR-086-canary-health-gates.md) §3). After every batch but
  the last it waits for the delay, then observes **every** item of the revision
  on the hosts of that batch that succeeded. The next batch is released only if
  every one answers `compliant` within 20 minutes. A drifted or failed item, a
  failed or changed host, a batch with no succeeded host or a missing result
  pauses the rollout, whatever the failure threshold. Resume runs the same gate
  again; no gate can be skipped. A gate checks what the Configuration declares
  and probes no application.
- A rollout ends 24 hours after it started. To continue, plan again.
- An assignment has one unfinished rollout at most and takes no other apply
  meanwhile. Assignments in `enforce` mode cannot be rolled out.
- Audit events: `config_assignment.rollout_created`, `_approval_requested`,
  `_approved`, `_rejected` (these three name the stage),
  `_batch_released`, `_gate_started`, `_gate_passed`, `_gate_failed`,
  `_paused`, `_resumed`, `_aborted`, `_completed`. Automatic ones name
  `rollout-controller`.

## Rolling back

No host keeps a copy of its earlier state. To roll back, move the assignment to
an earlier revision, which also plans it, then apply the plan as any other
change:

```bash
machinarchy assignments rollback web --to 1
```

```bash
machinarchy assignments apply PLAN-ID
```

- Moving the assignment changes no host in `detect` mode. In `enforce` mode the
  server may apply the earlier revision on its own; to review a plan first, run
  `assignments update web --mode detect` before (with
  `--local-convergence=false` if it is on).
- It is refused while a plan, apply or rollout of the assignment is unfinished:
  wait, [abort the rollout or cancel the runs](../user/commands.md#applying-a-plan).
  Plans made before the move can no longer be applied.
- The rollback needs the same permissions and approvals as any apply, and obeys
  [`maxBatchSize`](#batch-limit). If either revision refers to a secret, moving
  the assignment is owner-only.

### What an earlier revision restores

A rollback applies **what the earlier revision declares**. An item or setting it
does not have is left as it is on the host. Only `file` and `service` items are
fully reversible, and only for what the earlier revision declares; the rest need
compensation. Nothing enforces this: read the plan before applying it.

| The newer revision | Rolling back | Compensation |
|---|---|---|
| Changed a `file` both revisions declare | Restores its content, owner, group and mode | None |
| Added a `file` or `directory` | Leaves it | Publish a revision that marks it `state: absent` (a directory must be empty) |
| Took over a file that no earlier revision declared | Leaves the new content | Declare the wanted content in a new revision; the old content is not saved anywhere |
| Removed a `directory` (`state: absent`) | Creates it again, empty | None: only an empty directory is ever removed |
| Changed a `service`'s `state` or `enabled` | Restores what the earlier revision declares. A service is never restarted, so it does not reread a restored file | Declare a setting the earlier revision leaves out; restart by hand |
| Installed a `package` | Leaves it installed unless the earlier revision declares it `absent`; new dependencies stay either way | Publish `state: absent`; remove unwanted dependencies by hand |
| Removed a `package` | Installs whatever version the repository offers now | Install the old version by hand if it matters |
| Added a `user` or `group` | Leaves it | Publish `state: absent`; its files stay, and a later account may get the same ID |
| Removed a `user` or `group` | Creates a new account, with a locked password and possibly another ID | Declare `uid` or `gid` beforehand, or fix file ownership and restore the password by hand |
| Changed a `user`'s `shell`, `comment`, `group` or `groups` | Restores those the earlier revision declares | Declare the ones it leaves out |

To compensate, publish a new revision with the earlier items plus the explicit
removals, move the assignment to it and plan again. To remove items in order, use
[`requires`](../user/commands.md#item-order).

## Workflows

A workflow is a named, versioned list of stages of steps that the server takes a
set of hosts through, a batch at a time
([ADR-088](../adr/ADR-088-workflows.md)). Commands:
[workflows](../user/commands.md#workflows).

```yaml
apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - id: drain
        kind: run
        argv: [/usr/local/bin/lb-client, drain]
        timeoutSeconds: 120
        compensate:
          - {id: restore, kind: run, argv: [/usr/local/bin/lb-client, enable], timeoutSeconds: 120}
  - steps:
      - {id: restart, kind: run, argv: [systemctl, restart, app], timeoutSeconds: 300, onFailure: compensate}
  - steps:
      - {id: confirm, kind: approval}
  - steps:
      - {id: enable, kind: run, argv: [/usr/local/bin/lb-client, enable], timeoutSeconds: 120}
```

| Step kind | Does | Fields |
|---|---|---|
| `run` | Runs one program | `argv`, `timeoutSeconds` |
| `capability` | Runs one agent task | `task`, `input`, `timeoutSeconds` (optional) |
| `apply` | Applies a reviewed plan of an assignment | `assignment` |
| `health_check` | Observes every item of an assignment's planned revision | `assignment`, `delaySeconds` |
| `approval` | Waits for another user | none |

- Steps of a stage run one after the other, or together with `parallel: true`.
- `when: {hostMatches: {selector: "tier=web"}}` skips the step on other hosts.
- A host that fails a step takes no later step. With `onFailure: compensate`,
  the `compensate` steps of every step that succeeded on it run first, in
  reverse order; the default is `stop`.
- The run pauses when `failureThreshold` hosts failed, or at once when a
  compensation fails. It ends 24 hours after it started, paused or not.
- No shell: `argv` is a list, fixed in the version, checked against
  [the execution setting and allow list](#run-approval) when written, when the
  run starts and at each step.
- A run needs approval where the same commands or apply would, over all its
  hosts. It is approved by someone other than whoever started or last resumed
  it. An `approval` step always waits.
- `apply` and `health_check` steps need a plan of the assignment, made and
  reviewed before the run starts. While the run is unfinished, an assignment it
  applies takes no other apply or rollout. A host takes part in one unfinished
  run at most.
- Pause and abort start nothing further and do not cancel steps already sent.
- Audit events: `workflow.created`, `workflow.published`, and
  `workflow.run_created`, `_batch_started`, `_approval_requested`, `_approved`,
  `_rejected`, `_paused`, `_resumed`, `_aborted`, `_completed`,
  `_compensation_started`.
- Not available: deleting a workflow, starting one on a schedule, and a host
  maintenance state.

## Scheduled runs

The Control Manager (or the monolith) runs each enabled schedule as its own
controller step at its next firing time; a change to a schedule wakes it at
once, and a scan every 30 seconds catches what was missed. It creates at most
one Operation per scheduled time (ADR-073, ADR-074 §5). Manage them with `machinarchy schedules`
([CLI](../user/commands.md#schedules)).

- **Give the Control Manager the same `MACHINARCHY_RUN_APPROVAL_*` settings as
  the API.** A split deployment that sets them only on the API fires without
  approval. The Control Manager logs the policy it applies at start.
- Only the latest due time inside `startingDeadlineSeconds` runs; earlier ones
  are counted as missed. A time is skipped while the previous Operation of the
  schedule is unfinished, including one waiting for approval.
- A schedule whose principal is no longer a member, was demoted to reader, or
  used a token that is revoked, expired or deleted is **suspended**: disabled,
  with `status.suspendedReason`, until someone enables it.
- A time refused by a check is recorded with a reason (`execution_not_allowed`,
  `protected_environment`, `host_unavailable`, `access_profile_unavailable`,
  `group_not_found`, `no_targets`, `too_many_targets`, `invalid_definition`)
  and the timetable moves on. A storage failure is retried while the starting
  deadline allows.
- Nothing sends a notification. Watch `machinarchy_schedule_firings_total`
  (by `outcome`), `machinarchy_schedule_failures_total`, the `schedule.*` audit
  events and `status.lastFiring`.

## Run output retention

Output can contain secrets a command printed, so it can be cleared before the
run itself is deleted (ADR-066). A database created by a release after 0.53.0
clears it after 30 days by default; an older database keeps it until you set an
age (ADR-119):

- `MACHINARCHY_RUN_OUTPUT_RETENTION` (for example `720h`; minimum `24h`; `0` =
  keep it as long as the run; empty = the default of the database, which is
  logged at start). A Control Manager sweep (every 10
  minutes, idempotent, safe with several replicas) clears the output of runs
  that finished longer ago than this.
- Only finished runs are touched. The run, its state, each target's state, exit
  code and error class, and the audit events stay. A cleared target reports
  `outputExpired: true`. Clearing is permanent: export what you need first.
- Each sweep that clears output writes one audit event, `operation.output_expired`
  (counts and the cutoff, never output), and increments
  `machinarchy_run_output_swept_total`; failures increment
  `machinarchy_run_output_sweep_failures_total`.
- Export before output expires: `machinarchy run ID --export FILE` or
  `GET /api/v1/managed/operations/{id}/export` (execute permission; audited as
  `operation.exported`; finished runs only).
- The argument list of a run stays until the run itself is deleted, see below.

## How long finished work is kept

Finished work is deleted for good after a set age, counted from its end
(ADR-119). A Control Manager sweep does it every 10 minutes:

| Setting | Default | What it deletes |
|---|---|---|
| `MACHINARCHY_QUIET_CHECK_RETENTION` | `168h` (7 days) | Drift checks that found every item compliant, and refused checks |
| `MACHINARCHY_RUN_RETENTION` | `8760h` (1 year) | Finished runs that belong to no plan, rollout or workflow run |
| `MACHINARCHY_CHANGE_RETENTION` | `8760h` (1 year) | Applies, rollouts, workflow runs, plans a person asked for, and drift checks that found drift or an error |

- Give hours (`2160h` is 90 days). `0` keeps the group for ever; the minimum is
  `24h`. Set the same values on every server.
- **Never deleted:** anything unfinished or waiting for approval; the latest
  check of each assignment and the latest one that ended; the latest finished
  apply of each assignment with its plan; the latest ended run of each schedule.
  An apply that was rejected, expired or cancelled before it started changed
  nothing and does not count as the latest.
- A plan goes together with its check, applies, rollouts and all their runs. A
  plan that a workflow run used goes after that workflow run.
- What a check found is recorded when it ends. A check from before this was
  recorded counts as one that found something.
- Audit events stay and keep the ID. Asking for a deleted run answers that there
  is no such run and that finished work is deleted after its retention; the
  server does not remember which IDs existed.
- Export what you need longer: `machinarchy run ID --export FILE`.
- Each batch writes one audit event per workspace, `retention.work_deleted`
  (kind, counts and the cutoff), and counts in `machinarchy_work_deleted_total`
  (by `what`); failed passes count in `machinarchy_work_retention_failures_total`
  and are repeated. With several servers, one of them sweeps at a time.
- What a pass kept, for example because somebody worked with it, is looked at
  again within a day.
- The database file does not shrink by itself, see
  [disk space](maintenance.md#disk-space-after-old-work-is-deleted).
