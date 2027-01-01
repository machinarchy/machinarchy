# ADR-143: Programs run over the agent as one normal user that the host names, and never without that name

**Status:** Proposed 2027-01-01 (from an idea the owner liked on 2026-12-27; for the owner to decide). Nothing is built.
**Date:** 2027-01-01
**Decides:** whether a host with the agent runs programs and templates, as whom, and who says so
**Amends:** ADR-075 (implementation notes of 2026-12-04: command runs are no longer only for SSH), ADR-081 (§2: `exec.run` also runs on hosts with the agent)
**Builds on:** ADR-066, ADR-106, ADR-111, ADR-133, [ADR-142](ADR-142-agents-are-updated-from-machinarchy.md)

It would also amend two records of the agent repository: its ADR-0006 (§1: the resident agent takes no program) and its ADR-0007 (D1, §2 and §5: what the agent forwards, the tasks, the units), and "Product scope" in its `AGENTS.md`. This change does not touch that repository.

## Context

- Programs and templates run over SSH only. A host with the agent has facts, packages, services and configurations. The rule is one line: `exec.run` has the connector `ssh` (`taskDefinition` in `internal/domain/resource/task.go`).
- A run on `--on all` with both kinds of hosts names the hosts with the agent and asks whether to leave them out; a script needs `--skip-unsupported`. Schedules and workflows refuse such a target as a whole.
- A host behind a router can be reached only through its agent. Today `uptime` is not possible there.
- The agent refuses `exec.run` on purpose. Whoever steals the signing key could otherwise run anything on every host with the agent.
- The agent runs as `machagent` with `NoNewPrivileges=true` and no capabilities, so it cannot become another user. Only the root service can.
- The root service knows `exec.run` already, but only from a login over SSH, and then as root. The line `exec.run` in the allow list means exactly that. It must not get a second meaning.

## Decision

### 1. The host names one user, in the file that says what it allows

```text
# /etc/machinarchy/executor/allow
exec.user deploy
```

- Off by default. Without this line the answer is as today.
- It is a line of its own kind, with a new task name. `exec.run` keeps its meaning (root, from SSH only), and an older root service ignores the new line.
- Root writes it: by hand, or with the installer on that machine, `sudo bash agent.sh --run-as deploy`. The installer checks the name by the rules of §2, shows what `sudo -l -U deploy` lists, and writes nothing when that user may use `sudo` at all.
- No paste and no command that the server prints contains it. `hosts prepare` and the paste refuse the line already today, as every line they do not know. Whoever controls the server could otherwise hide a user name in a long paste.
- The text of the installer and the page that explains it say: **whoever steals the signing key of Machinarchy can then do on this host what `deploy` can do.**

### 2. Where the name comes from, and which users are refused

**The message has no user.** The signed task is `exec.user` with the list of arguments and nothing else. Decoding is strict, so a message with `user`, `uid`, `run_as` or any other field is refused (`invalid_request`), and nothing starts. There is also no field that says which user the server expects.

**The file.** The service opens `/`, `etc`, `machinarchy`, `executor` and `allow` one after the other, each from the one before, and follows no link. Each folder must be a real folder of root that neither its group nor others can write. The file must be a regular file of root, not writable by group or others, and at most 64 KiB. Today the service checks the last folder and the file; the check of the folders above is new, and holds for the other files there too. If anything is wrong, nothing runs.

**The line.** Exactly `exec.user`, one space and a name of the form `[a-z_][a-z0-9_-]{0,31}`. No number, no list, no comment behind it. Two such lines, or one that is written wrongly, allow no program. Other lines go on working.

**The user.** It is looked up in `/etc/passwd` and `/etc/group`, and only there. A user from LDAP or SSSD is not found, as for the items `user` and `group`. Refused are:

| Who | Why |
|---|---|
| `root`, and every name with the user ID 0 | It is root |
| `machagent` | It can read the key of the agent |
| User IDs below 1000, and `nobody` | They belong to a service: `postgres` reads the database, `www-data` the site. The items of a configuration use the same limit |
| A name or user ID that stands in the file twice | Nobody can say who is meant |
| Members of `root`, `sudo`, `wheel`, `admin`, `docker`, `lxd`, `incus`, `incus-admin`, `libvirt`, `disk`, `shadow`, `machagent` and `machinarchy-exec`, also as their main group, and of every group with the ID 0 | These groups amount to root, or to the agent. It is refused, and not started without the group: otherwise the program would have other rights than the person expects |

- **This is a help and not a guarantee.** The service cannot see that `deploy` owns a script which root runs every night, or a rule in `sudoers`. The page says: make a user for this, with no password, no `sudo` and only the folders it needs.
- A user without a login shell is fine, since no shell is started. Whether the account is locked or expired is not checked. To stop programs, take the line away.

**When.** The service reads the file and the user for each program, after all other checks and right before the start, and keeps nothing. It starts the program with the numbers it has just checked.

**The file changes between the approval and the run.** Then the host's file counts, as it is at the start:

- The line is gone: nothing runs (`programs_not_allowed_on_host`).
- Another name: the program runs as that one. Root on the host decides this, and no approval stands above root. The result says as whom it ran. If that is not the name the approver saw, the run shows both, with a warning.

### 3. A service of its own starts the program

The root service of today is made to change the host, and has little protection. So programs get a unit of their own, `machinarchy-run.socket` and `machinarchy-run@.service`. It is the same program in another mode. It knows only `exec.user`, and the old service does not know it.

- It checks as the root service does: who calls, the signature, the host ID, the time, a list of used command IDs of its own, the allow list.
- Then it starts the program with the user ID, the main group and the groups from §2. These are set before the first byte of the program runs. The part that waits stays root, to stop the program and to answer.
- One connection is one program, and at most 8 connections are open, as today.

| Directive | Root service today | Programs (new) | Why |
|---|---|---|---|
| `NoNewPrivileges` | Not set | `true` | `sudo`, `su` and every other setuid program stay without effect. Root may still become `deploy`, because that gives up rights |
| `CapabilityBoundingSet` | Not set | `CAP_SETUID`, `CAP_SETGID`, `CAP_KILL` | To become the user, and to stop its processes. The program itself has none |
| `AmbientCapabilities` | Not set | Empty | Nothing is handed on |
| `ProtectSystem` | Not set | `full` | `/usr`, `/boot` and `/etc` are read-only, for the part that runs as root too |
| `ReadWritePaths` | Not set | Not set | `/home`, `/srv`, `/var` and `/opt` stay writable where the user may write. A drop-in of the host can open more |
| `ProtectHome` | `true` | Not set | The program starts in the home of its user, as over SSH |
| `InaccessiblePaths` | Not set | `/root`, `/run/machinarchy`, `/etc/machinarchy-agent`, `/var/lib/machinarchy-agent`, `/var/lib/machinarchy-executor` | The program reaches neither socket, whatever group it is in |
| `PrivateTmp` | `true` | `true` | Files in `/tmp` are gone after the run. Over SSH they stay |
| `PrivateDevices` | Not set | `true` | No disks |
| `ProtectClock`, `ProtectKernelModules`, `ProtectKernelTunables`, `ProtectControlGroups` | `true` | `true`, and `ProtectKernelLogs`, `ProtectHostname` | A normal user may not do this anyway |
| `SystemCallFilter` | Not set | `@system-service`, and a refused call gives an error instead of killing | It has to let root change the user |
| `RestrictSUIDSGID`, `RestrictNamespaces`, `RestrictRealtime`, `LockPersonality` | Not set | `true` | Fewer ways to attack the kernel. Containers without root do not work |
| `MemoryDenyWriteExecute` | Not set | Not set | Java, Node and others need it |
| `RestrictAddressFamilies` | Not set | `AF_UNIX AF_INET AF_INET6 AF_NETLINK` | As for the agent |
| `KillMode` | Default (`control-group`) | The same, written down | What the program leaves behind ends with it |
| `RuntimeMaxSec`, `TimeoutStopSec` | 3700, 20 s | The same | Above the longest run of one hour |
| `MemoryMax`, `TasksMax` | Not set | Half of the memory and 1024 tasks, for all programs together (a slice) | A program must not take the host down, nor the agent |
| `UMask` | `0077` | `0077` | As over SSH |
| `StateDirectory` | `machinarchy-executor` | `machinarchy-run` | The used command IDs |

- The unit of the agent and the one of the root service do not change.
- A host that needs less protection for its programs changes it with a drop-in. Machinarchy cannot.

### 4. What the program gets, and what it does not

| | |
|---|---|
| User and groups | The user, its main group, and its groups from `/etc/group`. None of root |
| Capabilities | None |
| Environment | Only `HOME`, `USER`, `LOGNAME`, `SHELL`, `PATH` (fixed) and `LANG=C.UTF-8`. Nothing from systemd, from the agent or from the message |
| Folder | The home of the user. If it is missing, the program does not start |
| Open files | Three: `/dev/null` to read, and two pipes for the output. Not the connection to the agent, not the journal, no file of root |
| Sockets | Neither of the two services. Those that the user may open, such as the system D-Bus |
| Login | None: no PAM, no session, no limits from `limits.conf`, no agent for SSH keys, no profile of a shell |

- **`sudo` does not work,** also where `deploy` may use it without a password. It says so itself. What needs root goes through a configuration.
- **But this is no wall.** A program can leave something behind that runs later without this protection: a line in `~/.bashrc`, a key in `authorized_keys`, or a service in the systemd of the user when that one is on. There `sudo` works again. So a user with `sudo` and no password is root for whoever holds the signing key. That is why the installer refuses one (§1).

### 5. The same rules as over SSH

- **What is asked for stays `exec.run`.** People, templates, the allowed programs, approval, environments and the record see no difference. Only on the way to a host with the agent the server turns it into `exec.user`. A list of arguments, no shell.
- **These rules live on the server.** The host does not know the allowed programs. They stop a person, not a thief of the signing key.
- **Which hosts can.** The agent reads the name and reports it with the facts. So the preview says "12 hosts over SSH, 3 as deploy" before anybody says yes. It is a hint: the host decides. A host that has reported nothing counts as one that cannot.
- **`--on all`** takes these hosts in. The others are left out and named, as today, with a new reason: this host allows no programs.
- **Templates** work as they are. The server makes the list of arguments before it sends anything.
- **Schedules and workflows** take these hosts too, and go on refusing a target with one that cannot. If a host takes its line away later, that host fails with the reason, and the others run.
- **Limits.** One hour, as for every attached run. The number of hosts at once counts hosts with the agent too. On one host at most 3 programs run at once by default, so that one of the four workers of the agent stays free for configurations. Output: 64 KiB for each stream, the beginning and the end. Over SSH it is 128 KiB, but here it travels inside a signed result.
- **Cancel.** It takes the same way as for a configuration. New: the agent closes only its half of the connection. The service sends TERM, after 10 seconds KILL, and then still answers. So the record says "cancelled", not "unknown". What is left in the unit ends with it.
- **No answer** means unknown, and it is never started again by itself. `--retry` tries again only after an exit code.
- **The record** says as whom it ran, on each host, with exit code and output. The host keeps one line: time, run, user, outcome. Never the arguments.
- **Not in the first version: `--detach`.** Hosts with the agent are left out of such a run and named.

### 6. Old and new beside each other

- **An older agent** is not sent the task: the server looks at the version first. If it came anyway, an agent from 0.4.0 rejects it (`capability_unavailable`), and nothing runs.
- **A new agent with an older root service** finds no second socket (`privileged_executor_missing`).
- **An older server** never sends it. It ignores the new field in the facts, and leaves these hosts out as today.
- No new protocol version is needed (ADR-125 §1).

## Threats

What a thief of the **signing key** can do. They also have to speak to the agents, so in practice they hold the server or the network in front of it.

| With | What the thief can do | What stands against it |
|---|---|---|
| The line `exec.user deploy` | Everything that `deploy` can do on this host: read and change its files, use its keys, reach what the host reaches, compute. No approval, no allowed programs and no record hold them back | The host chose this user. §2, and the protection of §3 against going further |
| The same, as another user | Nothing | The message has no user, and the file belongs to root |
| An old message sent again | Nothing | The command ID, the expiry, the host ID |
| Code as `deploy`, and a hole in the kernel or in a program of root | Root | §3 makes it harder. Updates of the host |
| The line `agent.update` ([ADR-142](ADR-142-agents-are-updated-from-machinarchy.md)) | A newer genuine release, nothing of their own | The release signature |
| **Both lines** | The two together. They can first choose a genuine release between with a known hole for local users, and then use it as `deploy`. They can also make an update go back, by using up memory or the network | The release signature and "never backwards" are what keeps this below root. **Without them both lines together are root at once, so this ADR relies on ADR-142 §2 wherever both are on** |
| `config.apply` lines too | What those lines allow, as today. A line for a user or a group can put `deploy` into `docker` | Then `deploy` is refused (§2) |

- **The account `machagent` taken over:** it sees the arguments and the output of each program, and can hold back or invent an answer. It can start nothing, because it cannot sign.
- **Arguments and output** lie in the state file of the agent until the run is over and the server has confirmed the result. Over SSH they do not. Nothing in them is masked, because there is no login with a secret that the server knows.
- **A mistake in the new service** is a mistake in a program of root. It reads the same small message as the one of today, and has three capabilities instead of all.

## What the implementation has to show

1. On a host behind a router, `uptime` and a template run as `deploy`.
2. Refused, each with a test: a program that is not allowed, a host without the line, a message with a user in any form, each row of the table in §2, a file or folder of the wrong owner or mode, a link in each place.
3. From inside a program: its user, groups, capabilities, environment and open files are exactly those of §4. `sudo` without a password fails. Both sockets are out of reach.
4. The line changes, and goes away, between the approval and the start.
5. Cancel, time limit, a program that hides its children, a lost connection, a restart of the agent.
6. Real machines with systemd: Debian 12 and 13, Ubuntu 24.04, Alma 9 with SELinux. Whether the filter for system calls lets root change the user is only known then.

## Build order

1. **Agent repository first:** the task and the field in the facts, then the new service with its units, then the forwarding and the installer.
2. **This repository:** `exec.run` for hosts with the agent, the preview and the record, then schedules and workflows, then the web UI, the threat model and the guide.
3. New units come only with the installer. So each host needs it once. If ADR-142 is accepted too, both sets of units go into the same agent release, and once is enough.

A security review by somebody who did not write the code comes before the agent release.

## Consequences

- A host behind a router can do what a host over SSH can, as far as a normal user goes.
- On hosts with this line, "the signing key is root only for what the list names" is no longer the whole truth: it is also this user. The threat model says so.
- Some programs behave differently than over SSH: no `sudo`, `/etc` and `/usr` read-only, an own `/tmp`, no containers without root, nothing goes on after the end. The guide has the list.
- The audit log of Linux does not connect these programs to a login, because there is none.
- Two kinds of hosts stay. Detached runs and `sudo` are only for SSH.
- Not covered: detached runs, a second user on one host, a list of programs on the host, files to or from the host.

## Alternatives considered

- **As `machagent`:** nothing new as root. But this user can read the key of the agent, so each program could act as the host.
- **As root, with a list of programs:** one mistake in the list is root. `systemctl`, `vi` and `find` are enough for it.
- **The user in the message, and a list of users on the host:** more choice for each run. But then the thief chooses, and always the strongest.
- **The name that the approver saw goes along, and the host compares:** the program would not run as another user than shown. But then the message has a user after all, and a person who reads it cannot tell that it only compares.
- **`User=` in the unit, set by a drop-in:** systemd would change the user, and no part of us would be root. But nobody checks the user then, the line stands in another place than everything else a host allows, and the keys and the list of used commands would have to be readable for that user.
- **A file of its own for the name:** simpler to read for a program. But then two files say what a host allows.
- **Start it from the root service of today:** no new unit. But the program would have no home and no limits, and `sudo` would work.
- **SSH through the connection of the agent:** everything works as over SSH. But then there are two ways to do one thing, and a login more on each host.
- **A list of programs on the host as well:** it would hold back a thief too. But a list that is useful has an interpreter or an editor in it. It can come later.

## Open questions

1. Does `sudo` stay without effect, also where the user may use it? **Recommended: yes.** Otherwise a stolen signing key is root on each host whose user has such a rule.
2. Are users with an ID below 1000, such as `postgres`, refused? **Recommended: yes.** They own the data of a service, and a user for this purpose is made in a minute.
3. If the host names another user by the time of the run, does the program run and say so? **Recommended: yes.** Root on the host decides, and a check would need a user in the message.
4. Is ADR-142 built first? **Recommended: yes.** A fault in the new service has to reach every host quickly, and by hand it does not.
