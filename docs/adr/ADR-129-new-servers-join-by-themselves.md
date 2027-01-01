# ADR-129: New servers join by themselves with a join token, which decides their environment and tags

**Status:** Accepted 2026-12-26 (owner), as proposed that day. What a check from the side of its users showed is written in. Being built (roadmap 158): join tokens (158.1), joining over SSH (158.2) the CLI with its start script (158.3) and `--forget-after` (158.4); through the agent the server half (158.5a), not yet its start script.
**Date:** 2026-12-26
**Amended by:** [ADR-135](ADR-135-agents-join-with-one-paste.md) (2026-12-27, not built yet): §2 and §6, the installer finds out the ID of the host by itself, and can prepare the server for configurations
**Amended by:** [ADR-134](ADR-134-one-agent-identity-one-machine.md) (2026-12-27, not built yet): Consequences, a copied server that has a join token becomes a host of its own
**Decides:** how a server that was just created appears in Machinarchy without anybody adding it
**Amends:** ADR-029 (a host key may also come from the server itself, with a join token), ADR-050 (beside one-time enrolment, a token for several servers), ADR-059 (`Register` takes a join token too)
**Builds on:** ADR-055, ADR-069, ADR-073, ADR-076, ADR-078, ADR-079, ADR-096, ADR-108, ADR-111, ADR-112, ADR-116, ADR-126, ADR-128

## Context

- The owner wants hosts to come and go like pods in Kubernetes: nobody keeps a list of them. A new one appears with its labels, and whatever selects these labels reaches it. In an Ansible inventory file, somebody writes down every server.
- Half of this exists. The server keeps the hosts. Runs, groups, schedules and assignments find them by tags, also hosts that came later.
- The other half is missing. Over SSH a person adds the hosts and approves their keys. With the agent each host needs a one-time token from an owner, valid for at most 24 hours, that no API token can make. So a tool that creates servers cannot bring them in.
- A shared agent token exists for development. It has no limit and no end, makes no host, and production refuses it.
- ADR-050 rejected one credential for all agents, because one stolen copy would be every host. A token that only lets a server in is something else: each server keeps an identity of its own, its SSH host key or its agent key.
- Over the agent, free commands and templates do not run (`exec.run` has only the SSH connector, `internal/domain/resource/task.go`). Only the actions of the agent and configurations do.

## Decision

### 1. A join token lets a limited number of servers in

```sh
machinarchy hosts join-tokens create web --env staging --tag tier=web --access deploy --max 20 --expires 7d
machinarchy hosts join-tokens              # environment, tags, 3 of 20 in, until when
machinarchy hosts join-tokens revoke web
```

- An owner makes it in a login session, as the one-time tokens of today. It has a name, an environment, tags, an access entry, a limit and an end.
- `--max` is required, 1 to 200. It counts the hosts that came in with this token and still exist, so removing one makes room.
- It ends after 24 hours, or after `--expires`, at most 90 days.
- It is shown once, inside a start script. The server keeps only its hash.
- When it is revoked or over, no new server gets in. Hosts that are in stay.
- A group that grows at night would then have servers that nobody manages, and nobody would notice. So `hosts join-tokens`, the bell of the web UI and a metric say when a token ends within a week, is full, or has refused a server.

### 2. Over SSH first, through the agent second

The access entry of the token decides the way in.

**An SSH entry comes first,** because everything works there: commands, templates and configurations.

1. The CLI prints a short start script. It goes into the start settings of a cloud server (cloud-init), into Terraform, or is run by hand.
2. On the new server, the script makes the login of the access entry and lets its public key in (ADR-108). Then it sends the server's name and SSH host keys to `POST /api/v1/join`, with the token.
3. Machinarchy makes the host, trusts these host keys and connects. Nobody compares a fingerprint: the keys came over HTTPS from a machine that holds a valid token. The audit event says so.

The address is the one the request comes from (`MACHINARCHY_TRUSTED_PROXIES` applies), never one that the machine names. Otherwise whoever has the token could name another server, and that server would get what is meant for the tags of the token. The SSH network rules stay as they are; an address outside them is refused. Decided 2026-12-29 after the security review: a join with an `X-Forwarded-For` header is refused unless a trusted proxy sent it and it names exactly one address, outside the trusted ranges (one address: second review, 2026-12-30, as a proxy appends to what its caller sent). With two proxies in a chain the outer one has to overwrite the header and the inner one pass it on unchanged. A server behind an address in those ranges therefore cannot join through a proxy. A range that covers client addresses still lets a caller inside it name an address outside it, so the list has to name proxies only.

**An agent entry comes second,** for servers that Machinarchy cannot reach. The agent registers with the join token in place of its one-time token, and needs no change for that. To use configurations there, the installer of the agent has to change: `--privileged` asks for the ID of the host, which exists only after joining. As built (2027-01-01): `Register` makes the host and binds the agent in one transaction; every refusal is that of a wrong token; the same key with the same token gets its own host again, and an agent whose host came in another way is refused. A token is for SSH or for agents from the moment it is made, whatever its access entry becomes.

### 3. The token decides, not the machine

- Environment, tags and access entry come from the token. The machine can neither choose nor change them, because environment and tags are what most rules select by. They are not all: a rule can also select by name or by `facts.`, and both come from the machine. A rule such as `name=prod-db-*` or `include: [prod-db-07]` therefore also reaches a server that joined under that name, also the name of a host that was removed. Such a rule should select by a tag, which the machine cannot set. An environment beside the name is not enough: a token for web servers in `prod` still reaches `environment=prod,name=db-*`, and the CLI puts only `environment=` in front of a selector by itself (corrected 2027-01-02). A tag does not help where an import file lists the name: the import finds a host by its name and environment and gives it the tags of the file. This holds over SSH and for agents (corrected 2027-01-01 after the security review of 158.5a; limiting selection by name is planned as phase 168, not built, see below).
- The name comes from the machine. A name that is taken is never taken over: the new host gets a short ending, such as `web-01-3f2a`.
- A join is refused like a wrong token when the token's maker is no longer a workspace owner, or when its environment is protected and was not when the token was made (decided 2026-12-30 after the security review). A token made for a protected environment keeps the confirmation given then.
- When a host already has this address:
  - It came in with the same token and shares a host key: it is the same server. Nothing is added, so the script may run twice, also after the server gained a key type. The keys the host trusts stay as they are, and the answer names the ones sent beside them (2026-12-30): a public host key can be read by anyone, so it must not add trust.
  - It came in with the same token, has only other host keys, is as the token made it (not edited, same environment and tags, and since 2026-12-30 named by no relationship) and is shown to be gone: the checks made for joins have got no answer for 5 minutes, or one found the address presenting one of the new server's keys (the 5 minutes since 2026-12-30: one check may meet a server that restarts; an answer, or two minutes without a check, starts the time again). The cloud has given the address to a new server, which takes the place of the old one. Else the join is refused. Decided 2026-12-29 after the security review: two servers behind one address must not remove each other. The start script asks again for about 15 minutes, while the old server may still be going. Decided 2026-12-30 after the second review: the stored probe is not used, because its age depends on the check intervals, which may be days.
  - Any other host: the join is refused. Since 2026-12-30 a refusal that only an owner can lift (this one, an edited host, one in a relationship, an access entry that cannot be used) is 403, so the start script stops; 409 means try again.
- **Limits of this check** (security review, recorded 2026-12-30): only hosts whose endpoint is written as an IP address are compared. A host added by a name that leads to the address is not found, so the server joins as a second host with the token's tags and environment. Two joins from one address with two tokens at the same moment can also both make a host, as the lock is per token. Resolving names and a unique address are later work.

### 4. What reaches the new server

- Everything that selects its tags, as for any host: runs, schedules and assignments. An assignment finds it at its next check, by default within about 15 minutes (ADR-096).
- In `enforce` mode the server then gets its configuration without anybody. In a protected environment it is only looked at until an owner approves the new list of hosts (ADR-078 §3).
- Never a secret by itself: an owner accepts exact hosts (ADR-079 §2).
- When a token is made, the CLI lists the assignments and schedules that these servers will get, with their limits. It warns when the token lets in more than one of them allows, because one host above `maxTargets` stops the whole assignment.
- An assignment may be there before its first server (ADR-128 §3).
- What a configuration may touch there is still decided on the machine, by its own list (`/etc/machinarchy/executor/allow`).

### 5. A server that is gone

It stays in the list as `cannot connect` until somebody removes it. With `--forget-after 7d` on the token, Machinarchy forgets a host that came in with this token and has not answered for so long. The time counts only while Machinarchy itself was running and asking, so a server that was switched off for a week forgets nobody when it starts. The machine is never touched, its runs stay, and the audit trail says why it went. Without the option nothing goes by itself. Each pass of the job checks the watched hosts itself. Decided 2026-12-29 after the security review: only a server that gave no answer to the connection itself counts as silent (not one whose SSH handshake failed, or a check that never dialed), and nothing is counted while no SSH host of the workspace answers, because the fault may then be the network of Machinarchy. Nor is anything counted while three or more watched hosts, and more than half of them, are silent (second review, 2026-12-30). So after a large scale-down the gone hosts stay until the owner removes them or enough others join; an outage of a smaller part of the network is still not noticed. For a server with an agent, silence is an agent without a live lease, and the host that has to answer is one with another agent: an SSH host shows nothing about the port that agents call (2027-01-01). Its silence starts when it last came in, also between two passes, and an agent that comes back before its host is removed keeps it, because the removal ends its identity for good (ADR-134 §5). A host whose check says nothing, such as one without an agent, does not count as one of the watched hosts when most of them are silent (2027-01-01, after the security review).

### 6. Not in the first version

An owner's yes for each new server · joining by the identity that a cloud gives its servers · join tokens made with an API token · a start script that also prepares the server for configurations (with stage M6) · the web UI, where one line to copy should be the first way to add a server.

## Consequences

- With a file for what servers with a tag should be (ADR-128), and a token that gives the tag, a group of servers can grow and shrink without anybody touching Machinarchy.
- It is also the shortest way for servers that run already: one line on each. Today somebody installs the key on each server, adds the host and compares the fingerprint of its key.
- The new server has to reach Machinarchy over HTTPS, and Machinarchy has to reach it over SSH. A Machinarchy on a laptop cannot be joined from a cloud.
- Commands and templates work at once on a server that joined. For configurations it has to be prepared, as any host (stage M6).
- Whoever steals a join token can add machines of their own, up to the limit and until the end. These machines see the commands and configurations for the environment and the tags, and those of rules that select by a name or by facts that they choose (§3). They get no secret, take over no host, start nothing and approve nothing. One token for each group, a short end and `revoke` keep the damage small.
- The start settings of a cloud server can be read by programs on that server, so a token has to be seen as something that will leak one day.
- A new route needs no sign-in. Unknown tokens are counted against the client's network and slowed down like wrong passwords, and the route has its row in the authorization test. The token is looked up by its hash first, so one that lets a server in never waits for what others sent from the same address (2026-12-30, after the security review): 256 random bits cannot be guessed. Attempts at once are bounded either way. A full token answers like an unknown one whatever stands at the address, unless the join would add no host there.
- Behind an address that several machines share, SSH cannot reach them one by one. These need the agent. The same holds where something hides the address of the caller, such as a proxy that is not in the trusted list.
- Copies of a server that was started before have the same host keys or the same agent key. An image has to be made before the first start.
- Tried on 2026-12-26 in a throwaway copy of `main`. Over SSH, two new servers joined with one token, and `uptime` and a template ran on both a few seconds later; a third, over the limit, was refused. With today's agent, unchanged, joining worked too. A server with a taken name got an ending, and the plan of an assignment made earlier included a server that joined later; it read nothing there, because these agents had no root part. Not tried: a real cloud, HTTPS, the rules for addresses in §3, `--forget-after`.

## Alternatives considered

- **The agent first:** nearly no new code. But free commands and templates do not run there, so the first thing people try on a new server would fail.
- **Ask the cloud for its servers,** as an Ansible inventory plugin does: no token on the servers. But our server would hold a credential for each cloud and need code for each.
- **Let in by a name pattern such as `web-*`:** the machine chooses its name, so this checks nothing.
- **A one-time token for each server, made with an API token:** the safest. But something has to ask for it before each server starts, and a group that grows by itself cannot do that.
- **The machine says its own tags:** then a stolen token gives every configuration, not only that of one group.

## Open questions

One, since 2027-01-01: may a rule select a host that joined by its name alone, before an owner confirmed the name (§3)? Planned as phase 168 with an ADR of its own; not built, so nothing is restricted today.

Answered by the owner on 2026-12-26, each as recommended:

1. Does a server that joins a protected environment get in at once? **Yes.** An owner made the token for this, with a limit and an end, and typed the name of the environment. Enforcement there waits for an owner anyway.
2. Do servers that are gone leave the list by themselves? **Only when the token says so** (`--forget-after`).
