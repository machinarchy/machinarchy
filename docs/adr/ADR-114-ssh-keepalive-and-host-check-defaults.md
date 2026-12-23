# ADR-114: SSH sessions are kept alive and healthy Hosts are checked every few minutes, unless the owner chose otherwise

**Status:** Accepted 2026-12-23 (owner, with an interval of 10 minutes; drafted by Claude at the owner's request)
**Date:** 2026-12-23
**Amends:** ADR-074 (§4, note of 2026-12-04: a `Ready` SSH Host is checked again every 10 minutes by default, not every week)
**Builds on:** ADR-008, ADR-024, ADR-074

## Context

- A `Ready` SSH Host is checked again after `reconciliation.sshHostCheckSeconds`, one week by default (`internal/platform/runtimeconfig/config.go`), plus a fixed share of up to a tenth of that per Host (`nextCheck` in `internal/controlmanager/host_controller.go`). A run that cannot connect asks for a check at once (`internal/dispatch/ssh/recheck.go`), but a Host that nothing runs on can be dead and show Healthy for a week.
- `ssh.keepaliveSeconds` is 0, off. Go already sends TCP keepalives on every connection: after 15 s of silence, then every 15 s, nine times. So an idle session on a cut network ends after about 150 s. TCP keepalives do not help when the other computer still answers but its SSH server is stuck, when a proxy in between answers for it, or while sent data waits for an answer. Such a run hangs until its own time limit.
- Every revision stores all settings (ADR-024). A server that started with the weekly default has `604800` written in its first revision and in each one published since. A new default in the code does not reach it, and the stored number does not say whether a person chose it.
- For the keepalive a stored revision holds nothing when it is off (`omitempty`), whether it was never set or was set to 0.

### Load of the checks

One check is one SSH login that runs no command. Measured on 2026-12-23 with the application's own client against OpenSSH in a container, 40 checks per row, the network delay added in the client:

| Round trip | Median check | 95th percentile |
|---|---|---|
| none (same computer) | 0.08 s | 0.11 s |
| 20 ms | 0.22 s | 0.25 s |
| 100 ms | 0.86 s | 0.89 s |
| 200 ms | 1.64 s | 1.66 s |

For 500 `Ready` SSH Hosts and one Control Manager with the default 16 probe slots, calculated with 0.9 s per check (100 ms away) and the average spread:

| | Week (today) | 15 min | 10 min | 5 min |
|---|---|---|---|---|
| Checks per second | 0.0008 | 0.5 | 0.8 | 1.6 |
| Probe slots in use, of 16 | 0 | 0.5 | 0.7 | 1.4 |
| Host controller steps per second, of 20 allowed (`workQueue.ratePerSecond`) | 1.7 | 2.7 | 3.3 | 4.8 |
| Hosts before that rate is the limit | 6,000 | 3,700 | 3,100 | 2,100 |
| Logins per Host and day | 0.14 | 91 | 137 | 274 |
| Longest time until a dead, unused Host stops showing Healthy | 7.7 days | 17 min | 11.5 min | 6 min |

- The last row is the interval, its spread, and 10–30 s for the check that fails.
- All 500 due at once, as at the first start after the upgrade: about 30 s.
- 50 of 500 Hosts that drop packets: each holds a slot for 10 s, about 1.7 slots on average. All 500: one round takes about 5 minutes, so the slots are full while it lasts. That is already so today, because a Host that is not `Ready` is checked every 5 minutes (`reconciliation.managedHostResyncSeconds`). This ADR does not change that setting.
- A check writes the Host's row once, and on PostgreSQL takes and releases its lease. It writes no audit entry and no event.

## Decision

### 1. Healthy SSH Hosts are checked every 10 minutes

The default of `reconciliation.sshHostCheckSeconds` becomes 600. The range (300–2592000), the spread and `ProbeOverdue` stay as they are. Agent Hosts are not affected.

Load does not decide between 5, 10 and 15 minutes. What does is how long a wrong Healthy is acceptable against how many logins each server writes to its log. The owner chose 10 minutes on 2026-12-23.

### 2. The keepalive is on, every 30 seconds

The default of `ssh.keepaliveSeconds` becomes 30. The range (10–300) and the rule stay: a session whose keepalive stays unanswered for three intervals is closed. Because the request goes out on the interval, a dead session ends 90–120 s after its last answer. In a test with a frozen server and an interval of 2 s it ended after 6.9 s; without a keepalive it hung until the time limit.

It covers every command that the dispatcher runs over SSH. One shorter than the interval sends none. Host checks send none.

### 3. Servers with stored settings

**Keepalive:** a missing value means the default, as it does for `sshHostCheckSeconds` and `targetLeaseSeconds`. An explicit `0` means off, and is now stored as `0`. So every existing server gets the keepalive at its next start. An owner who had turned it off cannot be told apart from one who never set it and has to publish `0` again.

**Host check:** at start, after the settings are read and before anything uses them, a server whose current value is the old default replaces it if nobody ever chose another one:

- it acts only if every stored revision holds `604800` or no value for this setting;
- it publishes one new revision that differs only in this setting, with no user as its author and a change note that names this ADR. It is audited like any other revision, and earlier revisions stay as they are (ADR-024);
- the expected revision guards it, so of several processes that start together one publishes and the others read the result;
- it cannot happen twice. The new revision holds another value, so a week that is published or rolled back to later is the owner's choice and stays.

A value other than `604800` is never touched. An owner who wrote exactly one week on purpose, and never anything else, gets 10 minutes and has to publish the week again.

Both settings are read at process start. During a rolling upgrade a process of the old version keeps the old values until it is replaced.

### 4. What the owner is told

The upgrade notes name both changes, the logins to expect, and how to go back: `ssh.keepaliveSeconds: 0` and `reconciliation.sshHostCheckSeconds: 604800`, then a restart. The server logs the change of a stored setting once, with the old and the new value.

## Consequences

- Healthy means "reached within about the last 11 minutes" instead of "within the last week".
- Each server sees about 137 more logins a day from Machinarchy in its authentication log. Tools that report every login need an exception for that address.
- A server whose password or key was changed is noticed within minutes. From then on it gets a failed login every 5 minutes, as any Host that is not `Ready` does today, but without anyone having started a run. A strict lockout rule can lock the login.
- A session that gets no answer for 90–120 s is closed, although it might have recovered, for example while a virtual machine is moved. The run then fails as a lost connection and the command may still be running on the host. Detached runs do not depend on one session.
- More than about 3,000 SSH Hosts on one Control Manager need a longer interval or a higher `workQueue.ratePerSecond`.
- Checks show that login works. They do not show that a command can run.

## Alternatives considered

- **New defaults for new servers only, and a note for the others:** no stored setting changes by itself, but the servers in use today keep showing dead Hosts as Healthy unless their owner reads the note.
- **Read a stored `604800` as "the default":** needs no new revision, but nobody could choose one week any more, and the stored settings would not say what the server does.
- **Replace every stored `604800`, whatever the history says:** simpler, but it would undo the choice of an owner who changed the value and came back to it.
- **A database migration that edits the stored settings:** revisions are immutable and carry a checksum (ADR-024).
- **Check only whether the port answers:** cheaper and without a login, but it misses a changed host key and a login that no longer works, and OpenSSH 9.8 and later can block an address that connects often without logging in.
- **Rely on TCP keepalives:** they end a session on a cut network after about 150 s, but not one with a stuck SSH server.
