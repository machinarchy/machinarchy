# ADR-124: Only the Control Manager can open stored SSH credentials; the API can only seal new ones

**Status:** Accepted 2026-12-25 (owner), as proposed; not built yet (roadmap 145.5). Proposed the same day (roadmap 145.3).
**Date:** 2026-12-25
**Decides:** which process may open SSH credentials when the API and the Control Manager run apart
**Amends:** ADR-026 (data keys of some secrets are wrapped with a public key), ADR-038 (which workload may resolve, and how that is enforced), ADR-039 (the first credential the two processes do not share)
**Builds on:** ADR-056, ADR-074, ADR-101, ADR-108

## Context

- ADR-038 rejects "any API/worker with database access resolves any secret", and ADR-039 asks for separate identities. Today both processes start with the same `MACHINARCHY_ENCRYPTION_SECRET` and derive the same root key (`open` in `internal/bootstrap/runtime.go`).
- The API opens an SSH credential in one case: `POST /managed/hosts/{id}/check`, which `hosts check` and `access rotate` use. `NewAPIServer` builds its own SSH checker for it. `internal/secrets` knows two workloads, the Control Manager and the dispatcher, so the API's checker uses the Control Manager's name. That check protects against mistakes in our code, not against somebody who controls the process and has the key.
- When a host has no trusted key yet, the same check reads its host keys. That needs an SSH connection but no credential.
- The API also **stores** credentials: `access add`, a new secret version, a generated key (ADR-108). With one symmetric key, whoever can seal can open. So moving the check alone changes little.
- Other values under the same root key:

| Value | Who needs to open it |
|---|---|
| SSH credentials | Control Manager; the API for the check above |
| Secrets for configurations | Control Manager only |
| The key that signs commands to agents | Control Manager only; an API without the agent gateway loads the public half |
| Run arguments and output, run templates, schedules, workflow versions | both: the API shows them |

- Key rotation (`POST /secrets/rewrap`) runs in the API and opens and wraps every data key again.
- The key that signs sessions is not in the database; the API has it from its settings and needs it.
- `machinarchy server init` and the production compose file start the monolith, which is one process.

### What somebody who controls the API process can read

| | Today, and option (c) | (a) Check moves, one key | (b) Check moves, own key pair |
|---|---|---|---|
| Stored SSH credentials | all | all | **none** |
| Credentials entered while they are there | yes | yes | yes |
| Configuration secrets, agent signing key | all | all | **none** |
| Run arguments and output, templates, schedules, workflows | all | all | all |
| Password hashes and the session signing key | yes | yes | yes |
| Credentials in a database backup from before the change | yes | yes | yes |

In every option they can also write to the database, and so ask the Control Manager for work. What (b) takes away is carrying off the credentials and using them elsewhere, after the server is clean again and unseen by its audit trail.

## Decision

Option (b), in two steps that are each useful alone.

### 1. The check moves to the Control Manager

- The API writes a request for one host; a Control Manager takes it, checks, and writes the answer; the API waits and returns it. Route, answer and the limit of 30 seconds stay the same.
- The Control Manager looks for work every 250 ms already (`OutboxPollInterval`), so an answer takes about as long as today.
- If nobody takes the request within 5 seconds, the API answers 503 `unavailable`: "no Control Manager took the check; is one running?" It never shows an older result as if it were new.
- One check for each host at a time then holds for all API replicas, not for each one. A request is deleted when it is answered or old. It holds no credential.
- The monolith uses the same path, so there is one to test.
- Afterwards the API opens no SSH connection at all, and a firewall can forbid it.

### 2. A key pair of its own

- `MACHINARCHY_CREDENTIAL_KEY_FILE` holds a private key and is given to the Control Manager only. Its public half wraps the data keys of SSH credentials, configuration secrets and the agent signing key. The rest of the envelope of ADR-026 stays. HPKE from Go's standard library does this, so there is no new dependency.
- The Control Manager writes its public key to the database, authenticated with a key derived from the shared secret, so that write access to the database alone cannot replace it. The API reads it from there. Before a Control Manager has done this once, storing a credential is refused with 503.
- Without the setting nothing changes, in the monolith and elsewhere. In production an API that runs apart logs a warning at each start while the key pair is missing.
- `POST /secrets/rewrap` keeps run data and hands these three kinds to the Control Manager.

### 3. How stored credentials move, and the way back

1. Upgrade every process. Only then set the key: an older process cannot read what is sealed with it.
2. The Control Manager wraps all existing versions again in the background and shows how many are left. It works in batches and goes on after a restart. Only data keys change, not values.
3. The old root key stays, for run data and older backups. It still opens the credentials in those backups. Owners who need the full effect rotate the credentials afterwards.

Way back: a setting makes the Control Manager wrap with the shared key again, while it still has the private key. An older release needs the backup from before step 2, as for any upgrade (ADR-101). The private key must be backed up apart from the database: without it the credentials are lost, and entering them again is the only repair.

## Consequences

- **The monolith gains nothing:** one process has both keys. The decision matters only where the API and the Control Manager run apart, such as with several replicas or on Kubernetes.
- Where they run apart, a hole in the part that faces the network no longer hands out the credentials of every host.
- `hosts check` needs a running Control Manager. Today it works without one, which can mislead: runs would not start.
- One more key to create, back up and rotate, for those who run the roles apart.
- Not covered: separate database permissions for the two processes (ADR-039), and external key services (ADR-056), which could later hold the private key.
- The upgrade needs tests for old and new values side by side, an interrupted move, a missing key, and the API failing to open what it has just stored.

## Alternatives considered

- **(a) Move the check and keep one key:** the cheapest, and step 1 of this decision. Alone it closes the network path from the API to the hosts, but the credentials stay readable.
- **(c) Leave it and write the risk down:** no work, and honest for the monolith. It would mean withdrawing part of ADR-038 and ADR-039 for servers that run the roles apart.
- **The API asks the Control Manager to seal:** the API would still see each new credential, storing one would need a running Control Manager every time, and the two would need a channel they do not have.
- **A second symmetric key that only the Control Manager has:** the API could then not store a credential at all.
- **Run the check through the ordinary recheck of a host:** it exists (`RequestHostRecheck`), but it changes the stored state of the host and gives no answer to the person who asked. A check promises to write nothing about the host.

## Open questions

None. Answered by the owner on 2026-12-25, each as recommended:

1. Should an API that runs apart be unable to open stored SSH credentials (option b), and not only stop doing so (a), or stay as it is (c)? **(b).**
2. Do configuration secrets and the agent signing key get the same protection in the same step? **Yes.** The API never needs to open them, and the signing key gives commands to every agent.
3. Is the key pair optional, with a warning in production where the API runs apart, or required there? **Optional.** Required would stop existing servers at the upgrade.
4. When is it built? **Step 1** with the work for production, and step 2 before Machinarchy is offered on Kubernetes, where the roles usually run apart.
