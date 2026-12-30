# ADR-134: One agent identity belongs to one machine, and it ends with its host

**Status:** Accepted 2026-12-27 (owner), as proposed that day. The main parts were tried in a throwaway copy. §1, §2, §3 and §5 are built (roadmap 161.3 to 161.5; `--forget-after` comes with ADR-129); the rest is not yet.
**Date:** 2026-12-27
**Decides:** what happens when two machines use the same agent identity, and when an identity ends
**Amends:** ADR-050 (an identity belongs to one machine and ends with its host), ADR-069 (§2: a replaced agent is revoked without anybody asking), ADR-095 (§1: a replaced agent stops, it is not sent `catalog.remove`), ADR-129 (Consequences: a copied server that has a join token becomes a host of its own)
**Builds on:** ADR-059, ADR-064, ADR-082, ADR-083, ADR-100

## Context

- An agent makes a key when it joins and keeps it in `/var/lib/machinarchy-agent/state.json`. This key is its identity. Whoever copies the machine copies the key too: a cloned virtual machine, a snapshot that is started beside the original, an image that was made after the first start.
- **The server does not notice it.** Tried on 2026-12-26 with 0.60.0 and agents 0.13.5: a copy of `web-01` got 10 of 12 jobs, and an approved change of `/etc/motd`. Machinarchy said "web-01 applied". On web-01 nothing had changed.
- So the record can be wrong about the one thing it is there for: what happened on which server.
- An identity does not end either:
  - `hosts remove` leaves it valid. The agent goes on renewing its lease without a host, and the CLI cannot revoke it any more, because it looks up the host first.
  - When another machine takes the place of a host, the identity of the old one stays valid too.
  - After `revoke-agent` the agent stops with exit code 78. The CLI then says to enrol it again. That does not help: the agent comes back with its old key, which is never let in again, and stops again until somebody deletes the state file.

## Decision

### 1. The server notices two machines

- An agent renews its lease every 15 seconds. It names the lease it got last, and gets a new one. Every supported agent does that. The server has never compared it.
- **One machine** names the newest lease. After a lost answer, or a start from an older state, it names an old one once and goes on from the new one.
- **Two machines** pass over each other's leases all the time. Each soon names a lease that the other one has passed over.
- The server remembers the last 32 passed-over leases, so up to 33 machines that renew in turn are found. With more, a lease is forgotten before its machine names it, and they are found only when the order changes.
- So the rule is: when leases that were passed over are named twice within the time of eight renewals (two minutes, unless the server is set otherwise), two machines use this identity. Once alone can be an old request that arrived late.
- A renewal, and the request that opens a command stream, is taken once, as either. The server remembers the request IDs of the last 128 of an agent; a message that is sent again neither extends the lease, counts nor opens a stream (161.10).
- One statement in the database decides it, so it also holds with several servers. The agent and its protocol do not change.

### 2. From then on neither of them gets work

| What | What happens |
|---|---|
| Commands, configurations, signed catalogs, secrets | Neither machine gets any. The server cannot know which one is right |
| Something new is asked for this host | It is refused at once and says why |
| Results of work that was already sent | Taken as always |
| Renewals | Go on, so that it stays visible whether both machines are there |
| The host | `needs attention`, `AgentOnTwoMachines`: "Two machines say that they are this host", since when, and the addresses they come from |
| Audit trail | `agent.shared_identity`, once |

Runs from the seconds before stay as they were reported. The event has the time, so a person knows which ones to look at. A signed catalog that is on a machine already goes on until it ends, at most four hours (ADR-095).

### 3. An owner settles it

- **Join the right machine again.** `machinarchy hosts enroll web-01` gives a command for it. The machine gets a new key, and the old identity is revoked (§5). The agent on the other machine then stops by itself.
- **Or the other machine is gone already.** `machinarchy hosts trust web-01` lets the host go on, and nothing has to be done on it. That works only when a single machine has renewed for ten minutes. The CLI shows its name and its address, and the owner types the name of the host. The request names that agent and address, and is refused when another machine reports by then.

It never settles by itself, because the copy may only be switched off for the night. If it comes back after `hosts trust`, it is found again.

### 4. A server that was copied on purpose

Some teams make an image from a server that runs. When an agent has a join token (ADR-129) and finds that `/etc/machine-id` is not the one it joined with, it makes a new key and joins as a host of its own. This comes with the agent part of ADR-129.

Without a token it goes on as before, and §1 decides. A changed ID alone proves nothing, and stopping would cost a host that works.

### 5. An identity ends with its host

- These revoke it, in the same transaction and with an audit event: `hosts remove`, a new machine in the place of a host, and `--forget-after` (ADR-129). The agent stops within about 15 seconds, and its log says why. The program stays on the machine, and the answer says how to take it away.
- `hosts revoke-agent --agent-id ID` works without a host. `hosts revoke-agent --unused` revokes all identities that have no host, after showing them. There may be some from before. The upgrade itself revokes nothing.
- A replaced agent is no longer asked to put away its catalog. It stops, and with it everything it does.

### 6. Whoever joins gets a new key

- With a new one-time token the installer puts the old state aside and brings it back when the join is refused. So a wrong token never costs a host that worked.
- An agent whose identity is refused, and that has a token it has not used, makes a new key and joins with it.
- A revoked key is never let in again, as today. Joining again with the old key, as installers up to now do, does not settle §2.

## Consequences

- Without this, a copy goes on doing the work of the real server for as long as it runs. With it, that ends after about 20 seconds.
- **A copy stops the work on the real server too.** That is on purpose: no change is better than one on the wrong machine. But then a person has to act, so this reason counts as "needs attention" for the bell and the metrics.
- Where two machines share an identity today and nobody knows it, both stop getting work after the update. The upgrade notes say so.
- Whoever steals a state file can now stop the work on that host by using it. Today they get its commands and its secrets, and nobody sees it.
- Not noticed: a copy that runs only while the original is off. For the server that looks like a restart.
- Hosts over SSH are not covered. A copy has the same host keys, but Machinarchy connects to an address, so the work goes to the machine that has it.
- One migration with a few columns in `agents`. One new reason for a host, one new error for a run, and one audit event.
- Tried on 2026-12-27 in a throwaway copy of `main`, with real servers and agents in containers:
  - A copy was found after 16 to 22 seconds, in three tries, and after 65 seconds on a server where agents renew once a minute. Both agents stayed up without work.
  - One command on the right machine: it was in again after 2 seconds, and the agent of the copy stopped 14 seconds after the command.
  - When the copy was gone and the host was let go on, its agent took work again by itself within half a minute.
  - After `hosts remove` the agent stopped after 7 seconds.
  - 500 agents on a very bad network, with about 1,500 cut connections and the server and agents killed in between: no false alarm. Five copies among them were all found, nobody else.
  - The store tests pass on SQLite and on PostgreSQL 16. One gateway test holds today's rule for replaced agents and has to change (`TestReplacedAgentGetsNoCatalogButItsRemoval`).
  - A run that was asked for meanwhile waited five minutes and then named the wrong reason. That is why §2 refuses it at once.
- Not tried: several servers at once, a real cloud, `hosts trust` as a command.

## Alternatives considered

- **Only warn, and go on:** no server stops getting its changes. But the warning comes after a change went to the wrong machine, and nobody can say which reports are true.
- **Keep the one that was there first:** the server knows only addresses. They change, or are the same behind one router. And after a move to a new machine the old one would win.
- **Stop at the first lease that does not fit,** as [Teleport does for its bots](https://goteleport.com/docs/enroll-resources/machine-id/troubleshooting) with a counter in each certificate: stricter, and the same idea. But a lost answer would then stop a server too, and an agent on a bad network loses answers.
- **Tie the identity to the machine:** the ID in `/etc/machine-id` is copied along with the disk. A key in a security chip (TPM) would be real proof, but many virtual machines have none. It can be added later.

## Open questions

None. Answered by the owner on 2026-12-27, each as recommended:

1. When two machines are seen, do both stop getting work? **Yes.** Only a warning would let changes go to the wrong machine.
2. May an owner let the host go on without doing anything on it, when the other machine has been gone for ten minutes? **Yes,** with the name of the host typed. Without it, somebody has to log in to a server that was right all the time.
