# ADR-142: Agents are updated from Machinarchy, a few hosts first, and a host goes back by itself when its new agent does not return

**Status:** Proposed 2027-01-01 (from an idea the owner liked on 2026-12-27; for the owner to decide). Nothing is built.
**Date:** 2027-01-01
**Decides:** how a host with the agent gets a new version without anybody on the machine, and what has to vouch for that version
**Amends:** ADR-075 (§4.4: `agent.update` takes the place of `executor.upgrade`), ADR-135 (§3: the image also carries the signature and the differences of its agent release; §5: a paste may hold the line `agent.update`)
**Builds on:** ADR-066, ADR-085, ADR-086, ADR-125, ADR-133, ADR-134

It would also amend two records of the agent repository: its ADR-0007 (D3, §2 and §5: the task, the units) and its ADR-0016 (§2: which lines a paste may add). This change does not touch that repository.

## Context

- A host over SSH gets a new program with its next task. A host with the agent gets it when somebody runs the installer there. One run updates both programs: the agent (`/usr/local/bin/machinarchy-agent`) and, where it is installed, the root service (`/usr/local/libexec/machinarchy/executor`). They are the same build.
- `hosts`, `hosts show` and the page of a host already say which version an agent has and that the server carries a newer one (`internal/cli/commands/hosts/agentversion.go`). They print the command. Somebody still has to log in to each machine.
- The agent runs as `machagent` and cannot replace itself. Only the root service could.
- The protocol has a task `executor.upgrade`. It does not help here:
  - It replaces the program of the root service, not the agent.
  - The agent sends **its own** program for it (`internal/forward/forward.go` of the agent repository). It has no way to get another one.
  - The signed task names the SHA-256, and nothing else vouches for the program. An older version is accepted too. Whoever has the signing key and the account `machagent` is root with it. So `hosts prepare` and the paste both refuse to add the line.
  - The controller never sends it.
- The root service is started by systemd for one connection and ends after it. It is not there to watch anything.
- The state file is decoded strictly. An agent that finds a field it does not know does not start.
- An update is the one change that can take every host away at once, together with the way to repair it.

## Decision

### 1. A person starts it, and the host has to allow it

```sh
machinarchy hosts update-agent web-03
machinarchy hosts update-agent -l tier=web          # a few first, then the rest
machinarchy hosts update-agent -l tier=web --dry-run
```

- Nothing updates by itself. The server offers exactly one version: the release that it carries.
- It is a change like others: the approval rules, protected environments and the record apply. Only an owner starts it, in a login session.
- The host allows it with the line `agent.update` in `/etc/machinarchy/executor/allow`. Without it the host refuses (`task_not_allowed_on_host`), as today. It is off after an installation.
- The line may come with the paste, when the person asks for it. `hosts prepare` never writes it, because it writes nothing on hosts with the agent. An old line `executor.upgrade` does not count as this one.
- Hosts without the root service, and agents in a container, stay with the installer. The answer names them and prints the command.

### 2. The signing key is not enough: the release has to be signed too

- Each agent release gets a small statement: the name, the version, the platform, the SHA-256 and the size of the program, and the oldest version that can be updated this way. It is signed with a **release key** (Ed25519) that no Machinarchy server has.
- The public half is built into the program. There are two: the one in use and a spare, so that the key can be changed.
- The root service installs a program only when **both** hold: the controller signed the task for this host, and the release key signed the statement for exactly these bytes. No setting turns the second one off.
- **Never backwards.** The version comes from the signed statement, not from the task. It must be newer than at least one of the two installed programs and older than neither. Going back on purpose is done by root on the host, as today. Going back by itself (§4) uses the program that is on the disk and needs no task.
- The task `executor.upgrade` ends with this: a new root service does not offer it. It has neither protection.
- What exists today is not enough. The checksums of a release are not signed. The attestation at GitHub is, but checking it needs `gh` or a large library in the root service, and usually the internet.

### 3. Only the difference travels, and the root service unpacks nothing

- The agent gets the command, and asks the agent gateway for the program with a new call, `Build`. It names the SHA-256 of the program it has. The server answers with the difference from that one, or with the packed program when it has no difference for it.
- The agent builds the finished program from that, in memory, and hands the finished bytes to the root service on the socket, as `executor.upgrade` does today. The root service counts them, computes the SHA-256 and compares. So no unpacker runs as root.
- The differences from the last five releases are made with the release and lie in the image. They are not signed. A wrong one gives a wrong SHA-256, and the host refuses it.
- Sizes on amd64: 13.2 MB plain, 5.2 MB packed, 0.30 MB from 0.13.4 to 0.13.5, about 1.2 MB from 0.12.0 to 0.13.5 (zstd). For 200 hosts that is 60 MB instead of 1 GB.
- `Build` answers only an agent with a live lease and its client certificate, while it holds such a command. It sends pieces of at most 256 KiB and can go on where it stopped.

### 4. A guard on the host watches, and puts the old version back

The root service only prepares. Then it starts a second unit, the **guard** (`machinarchy-update.service`), which lives as long as the trial. The guard runs from a copy of the root service that was there before the update, `/usr/local/libexec/machinarchy/guard`. So what watches is never what is being tried.

**Before anything changes**, the root service

1. checks both signatures, the version and the SHA-256, and that no configuration is being applied;
2. lets the new program read the settings and the state file, as `machagent` and without writing. If it cannot, the update ends here;
3. copies itself to `guard` and lets that copy check itself;
4. puts the old programs beside the new ones, in the same folders, so that going back is a rename and needs no free space;
5. writes down what it is about to do (`/var/lib/machinarchy-executor/update.json`), on the disk before the first rename.

If one of these fails, the host is as it was.

**What counts as good.** A lease alone does not. The server sees the lease renewed with the new version, and then sends a signed task, `agent.update_done`. It reaches the root service through the new agent, and the root service tells the guard. That shows everything at once: the new agent connects, takes commands and reaches the root service. Root also does not have to believe a file that belongs to the agent. When it arrives while the guard is going back already, it comes too late: what was written down first counts.

**The worst case, step by step.** The clock starts when the guard stops the old agent. The transfer comes before it, and the old agent works until then.

| Time | What happens | Limit |
|---|---|---|
| 0:00 | The guard stops the old agent | 35 s, then the guard kills it, whatever its unit says |
| 0:35 | The new program takes its place and is started | 5 s |
| 0:40 | The new agent tries to connect | 120 s |
| 2:40 | No `agent.update_done`. The guard stops the new agent | 35 s, then it is killed |
| 3:15 | The old program is put back and started | 5 s |
| 3:20 | The old agent connects. Its first try is at once; three tries that fail cost about 22 s | 25 s |
| **3:45** | **The host is back on the old version** | 75 s to spare |

When all goes well, the agent is away for a few seconds.

**If the guard itself fails.** It has no restart. When it crashes, or after 3:30 at the latest (`RuntimeMaxSec=210`), systemd ends it and starts a third unit, `machinarchy-update-undo.service`, which puts the old version back from what was written down. From 3:30: 5 s to end the guard, 35 s to stop the agent, 5 s to change, 25 s to connect. That is **4:40**, the longest way there is. If the undo unit fails as well, the next start of the machine tries again.

**Then the root service.** Its program changes only after the agent counts as good, at 2:40 at the latest. The guard renames it, opens the socket and sends an empty request. The new root service has to refuse it in the right form and with the new version, within 10 seconds. Otherwise the guard puts the old one back, 5 seconds later. The new agent stays, because it is connected, and an older root service works with it. So **the guard restores the root service**, and the guard is replaced only at the start of the next update, by a root service that has been shown to work.

### 5. What can happen in these minutes

| What | What the host does |
|---|---|
| The new agent crashes at once | The guard sees two ends, or one with exit code 78, and goes back without waiting for the two minutes |
| It starts and cannot connect | The table in §4: back at 3:45 |
| It connects and takes no commands | The same, because `agent.update_done` does not arrive |
| The machine restarts or loses power | `machinarchy-update-undo.service` runs at a start of the machine, before the agent, when an update is written down. What was not good yet goes back to the old version, before the agent starts. The five minutes count from the start of the machine |
| Power is lost in the middle of a rename | The old or the new file is there, whole. The note says what to do with it |
| Power is lost while the root service is changed | The old root service comes back. The agent counted as good and stays new |
| The server is down in these minutes | The host goes back. It cannot tell a broken agent from a server that is away, and going back is always safe. The server sees the old version when it returns, and the rollout stops |
| The network is gone for everybody | The old version runs again in time. It connects when the network is back |
| The disk is full | The note cannot be written before the change, so nothing changes. Later only renames are needed |

**The state file.** Three rules keep it readable for the old version:

- A new version writes no new field into it while it is on trial. It sees that by a folder in `/run` that systemd makes for the guard and removes when the guard ends. It starts no local catalog run in that time, and the server sends it nothing but `agent.update_done`.
- Before its first write it keeps a copy beside the state file. If the old version cannot read the file after going back, it uses the copy. Both run as `machagent`; root never writes there. The copy names an older lease once, which the server accepts (ADR-134 §1).
- Every release is tested: it makes a trial, goes back, and the last five releases have to read what it left.

### 6. A few hosts first, and the first that does not return stops it

- The first batch has 3 hosts (`--first N`), the next ones 10. The next batch starts when every host of the last one is good.
- **One host that is not good stops everything.** This number cannot be raised. Hosts of later batches get nothing. Hosts of the same batch finish or go back by themselves. So the first 3 hosts can be away for some minutes, and no more.
- A host is good when both programs have the new version. When only the root service went back, it is not good, and the server says which part is old. It is `undone` when it is back with the old one. It is `lost` when nothing was heard for 15 minutes: 10 for getting and checking the program, 5 for the change.
- Hosts that are not connected, too old, without the root service or used by two machines are left out at the start, with the reason. They do not count as failed.
- During its update a host gets no other work. The server starts only when nothing runs there, and holds back what comes until the end.
- The rules are those of a rollout (ADR-085 §2 to §5, ADR-086 §2): fixed batches, one approval for all of them, pause, resume, abort, 24 hours. Its record is a new one, because a rollout today belongs to an assignment and a plan.

### 7. The units

| Directive | Root service `machinarchy-executor@` | Guard and undo (new) |
|---|---|---|
| `NoNewPrivileges` | Not set. Stays: its tasks administer the host | `true`. They start only `systemctl` |
| `ProtectSystem` | Not set. Stays, for the same reason | `strict` |
| `ReadWritePaths` | Not set | `/usr/local/bin`, `/usr/local/libexec/machinarchy`, `/var/lib/machinarchy-executor` |
| `RuntimeDirectory` | Not set | `machinarchy-update` for the guard: the sign that a trial is on (§5) |
| `ProtectHome`, `PrivateTmp` | `true`, stay | `true` |
| `ProtectClock`, `ProtectKernelModules`, `ProtectKernelTunables`, `ProtectControlGroups` | `true`, stay | `true`, and `ProtectKernelLogs`, `ProtectHostname` |
| `CapabilityBoundingSet` | Not set. Stays | Empty. Root owns the files, and systemd does the stopping |
| `SystemCallFilter` | Not set. Stays | `@system-service` |
| `RestrictSUIDSGID`, `RestrictNamespaces`, `LockPersonality`, `MemoryDenyWriteExecute` | Not set. Stay | `true` |
| `RestrictAddressFamilies`, `PrivateNetwork` | Not set | `AF_UNIX` only, no network |
| `KillMode` | Default (`control-group`), stays. That is why the guard needs a unit of its own: whatever the root service starts ends with it | Default |
| `RuntimeMaxSec`, `TimeoutStopSec` | 3700 and 20 s, stay | 210 and 5 s for the guard |
| `MemoryMax`, `TasksMax` | Not set. Stay | 256 MB, 32 |

- Nothing that exists is loosened. The unit of the agent does not change.
- **An update never changes a unit.** A release that needs other units says so in its statement (the oldest version it can come from), and those hosts need the installer once. The first release with this feature is such a one.

### 8. Old and new beside each other

- **An older agent** is never sent the task: the server looks at the version first and answers `agent_version_unsupported`. If it came anyway, an agent from 0.4.0 rejects it (`capability_unavailable`).
- **An older server** never sends it and does not know `Build`. A newer agent works with it as today.
- **A new agent with an older root service:** `unknown_task`. Nothing changes.
- No new protocol version is needed (ADR-125 §1): these are new tasks and a new call, and the release of the agent says who knows them.

## Threats

What a thief of the **signing key** can do. Whoever has it also has to speak to the agents, so in practice they hold the server or the network in front of it.

| With | What the thief can do | What stands against it |
|---|---|---|
| The line `agent.update` | Move the host to a newer genuine release. That may be one between, with a fault that is known by now. Take the agent away for some minutes, again and again | They cannot bring a program of their own, nor an older one (§2) |
| A task that names the SHA-256 of a harmful program | Nothing | The release key did not sign it |
| An old task sent again | Nothing | The command ID, the expiry, the host ID, and a version that is not newer |
| The programs as `deploy` of ADR-143 | All that this user can do | See there |
| **Both lines** | The two together, and no more: a newer genuine release, and code as this user. That code can use up memory or the network, so that an update goes back. It reaches neither the files, the socket nor the guard. If a release between has a hole for local users, the two add up to root | §2. Without the release signature the first line alone would be root, and the second would not matter any more |

- **The release key stolen alone:** nothing. No host takes a program without a task from its server.
- **Both keys stolen:** root on every host with the line. That is why they lie in different places.
- **The account `machagent` taken over:** it can hold back an update, or send `agent.update_done` on for a version that does not work well. It cannot make one. It can lie about versions, as today.
- **A mistake in a genuine release:** the most likely one. §4 and §6 are for this. They find an agent that does not come back, not one that comes back and does something wrong.

## What is shown here, and what has to be measured

**By design:** who watches, that the old program is on the disk before the change, the order of the steps, the sum of the limits, and that no later batch starts.

**Measured while it is built,** on real machines with systemd, not only in containers: Debian 12 and 13, Ubuntu 24.04, Alma 9, amd64 and arm64.

1. The whole of §5, each row, with the time. The power is cut at every step between two writes.
2. That the guard can stop and start units with these protections, and that SELinux lets the renamed programs start.
3. That an agent connects within 25 seconds after going back, with the real network of a slow line.
4. That the undo unit really runs before the agent at a start.
5. The size of the differences for each new release, and the memory that the agent needs to build the program.

The release does not come out with a row of §5 above five minutes.

## Build order

1. **Agent repository first:** the release key and the statement in the release, then the protocol (`agent.update`, `agent.update_done`, `Build`), then the root service, the guard, the undo unit and the installer. One release with all of it. It goes to the hosts by hand, once.
2. **This repository:** the statement and the differences in the image, `Build` in the gateway, the task, the rollout, the CLI, then the web UI.
3. The first real update is the next release of the agent.

A security review by somebody who did not write the code comes before each of the two releases.

## Consequences

- After one more round by hand, updates need nobody on the machines.
- A release of the agent needs a second key, and somebody has to keep it. Without it no update from Machinarchy is possible, and the installer still works.
- Two new units and one more copy of the program (13 MB) on each host with the root service.
- The image grows by about ten differences, each 1.2 MB or less today.
- The agent repository gets a library for zstd. Today it has none.
- A server that restarts during an update takes the running batch back. That costs time and no host.
- Not covered: updates without a person, going back from Machinarchy, hosts without the root service, containers, changes of the units, and the new version of the CLI or the server.

## Alternatives considered

- **Only the signing key vouches, as for `executor.upgrade` today:** no second key to keep. But then the line is root for whoever steals the signing key, and no careful owner should write it.
- **The lease as the sign that it worked:** simpler, and no extra task. But root would read a file of the agent, and an agent that renews its lease and takes no commands would count as good.
- **The root service waits by itself:** no new unit. But it ends with its connection, it is replaced in the same update, and after a power cut nobody is there.
- **A timer of systemd as the guard:** it survives a crash of the guard. But it runs a program as well, and that one must not be the new one either. The undo unit does the same with less.
- **The agent keeps two versions and chooses:** no root needed for going back. But the part that chooses would belong to `machagent` and could be changed by it.
- **Unpack as root:** the agent would only pass on bytes. But then a parser for packed data runs as root.
- **The agent looks for updates by itself:** nobody said yes to it, and all hosts would change at once.
- **Only packages for `apt` and `dnf`:** known to every admin. But we would keep a package source, closed networks would need a copy, and nothing goes back by itself.
- **Send the whole program each time:** no differences to make. It is 1 GB instead of 60 MB for 200 hosts.

## Open questions

1. Must a release key vouch for each program, besides the signing key? The idea of 2026-12-27 did not have it. **Recommended: yes.** It costs a second key to keep, but without it whoever steals the signing key is root on every host with the line.
2. If so, where does the release key lie? **Recommended: in a protected environment of the agent repository at GitHub, where the owner confirms each release; the spare one offline.** It is away from every server, and a release does not depend on one laptop.
3. May only owners start an update, or operators too? **Recommended: only owners.** It replaces a program that runs as root, as `hosts prepare` does.
4. After the first hosts, does the rest go on by itself? **Recommended: yes, and `--pause-after-first` waits for a person.** A failure stops it anyway, and a rollout that waits is easily forgotten.
5. May the line come with the paste for a new host? **Recommended: yes, when the person asks for it with `--updates`.** With the release signature it is no longer a way to root, and otherwise somebody has to log in once more.
