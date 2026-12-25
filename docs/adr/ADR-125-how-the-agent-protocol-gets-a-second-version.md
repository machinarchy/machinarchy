# ADR-125: Server and agent each speak a range of protocol versions, and the server names its range first

**Status:** Accepted 2026-12-25 (owner), as proposed; not built yet (roadmap 147.15). Proposed the same day (roadmap 147.13).
**Date:** 2026-12-25
**Decides:** how the protocol between the server and its agents moves from version 1 to version 2 without updating every host at once
**Amends:** ADR-068 (§4: the order of steps for a new protocol version; the module holds one package for each version)
**Builds on:** ADR-059, ADR-075, ADR-082, ADR-101

## Context

- Every message is a signed envelope with a version, and its body repeats it. Both sides take exactly version 1 (`ProtocolVersion` and `validVersion` in `protocol/agentv1` of the agent repository). A version 2 today would need the server and all agents replaced at the same moment.
- Decoding is strict on both sides: an unknown field is refused. So neither side can add a field, not even "I also speak version 2", to a message the other may not know.
- The protocol has grown without a new version all the same. The server compares the release an agent reports with the one a task needs (`forwardsPrivileged` in `internal/dispatch/agent/privileged.go`) and answers `agent_version_unsupported`. That covers new optional fields **towards** the agent. It cannot change what a field means, how messages are signed, or the first messages.
- An agent of another version is not told why it is refused. `Register` and `Renew` answer "invalid request", a command stream and a result "not authorized", and the agent tries again for ever. A command the agent cannot read is logged there, acknowledged and dropped.
- The order of an upgrade is documented: the server first, then the agents.
- Commands are signed when they are sent, not when they are stored, and an agent signs a stored result each time it sends it. A signed catalog lives longer: up to 4 hours on the host.
- SSH hosts are easier. The server uploads the one executor build it was made with. ADR-075 promises versions N and N-1 there, but the protocol module cannot read two versions yet.

## Decision

### 1. When a new version is needed

Only for a change the other side cannot be protected from: a field that goes away or means something else, another envelope or signature, or a change of the first messages. A new optional field or a new task stays in the current version and is gated by the agent's release, as today.

### 2. The server names its range, the agent chooses

- A new call, `Versions`, returns the lowest and highest version the server speaks. The agent asks at every start and again after a refusal or a lost connection, picks the highest version both know, and uses it for everything it sends.
- The server answers in the version it was asked in. Commands on a stream use the version that opened the stream. Nothing is remembered from an earlier connection, so replicas of two releases can serve side by side during an upgrade.
- The answer is signed with the key the agent pins, in a form that never changes with the version, and its reader ignores unknown fields. It is the same for everybody, so the server signs it once and a caller cannot make it work.
- A server that does not know the call speaks version 1: gRPC answers `Unimplemented`. An agent that never asks speaks version 1 too.
- Each version has its own signing domain (`machinarchy-agent/v2`), so a message of one version cannot pass as another.
- An old signed answer sent again can at worst lead an agent to a version the server still accepts.

### 3. How long the old version is served

- Server and agent each speak the newest version and the one before it.
- The older version is served for **at least 6 months** after the first agent release that speaks the new one. Dropping it is a breaking change under ADR-101: `feat!` and a row in the upgrade notes. A security problem in the old version may shorten this, and the notes then say so.
- Meanwhile `GET /api/v1/agents` shows the version each agent speaks, and the host shows that its agent should be updated and from which date it must be.

### 4. What the side that is too old is told

- **Agent too old:** the server goes on reading version 1 `Register` and `Renew`, for good, only to refuse them: a signed version 1 answer with the error `protocol_unsupported`, marked as worth trying again. Agents released today can read it. They log it, keep their identity and try again at most a minute later, so an updated agent goes on by itself. No lease is given and no command is sent. The host is not ready, and the reason names the lowest release that works.
- **Server too old:** the agent sees that the ranges do not meet, logs both, says that the server must be updated, and tries again.
- Results an agent has not delivered stay on the host and are sent after its update.

### 5. The order of steps (amends ADR-068 §4)

1. The protocol module gets a package `agentv2` beside `agentv1`, and a tag.
2. A server release speaks 1 and 2.
3. An agent release speaks 1 and 2. The 6 months start.
4. A server release drops 1, except for the refusal in §4. A later agent release drops it too.

The owner sets the tags, as today. `Versions` itself comes first, in one server and one agent release, long before there is a version 2: every agent installed without it can only speak version 1.

### 6. Hosts reached over SSH, and the root executor

- The uploaded executor always matches the server. The rule N and N-1 of ADR-075 stays and becomes true once the module holds two versions.
- The root executor service on an agent host reads the server's signed message itself. It comes from the same release as the agent and is updated with it; one that was left behind refuses with `unsupported_version`, as today. A catalog signed before an update stays readable, because both know the version before.

## Consequences

- A new version can be rolled out host by host, with half a year to do it.
- For that time the server holds two versions of the message code, and the tests run old agent with new server and the reverse.
- One more call that anybody can make before the server knows who they are. It falls under the limits of the calls without identity.
- Agents already installed gain only the clear refusal. They cannot use version 2 without an update.
- The agent repository needs the matching change and its own record of it. This ADR changes nothing there.
- Skipping a version is not supported: an agent two versions behind has to be updated by hand, as any agent is today.

## Alternatives considered

- **Stay at version 1 and only add optional fields:** what happens today, free, and right for most changes. It has no answer for a change of the signature or of the first messages, and the need for one may come with a security problem and little time.
- **The agent names its range in `Register` and `Renew`:** no extra call, but a server that does not know the new field refuses the whole message, so every agent would need the newer server first and could not go back.
- **The server derives the range from the agent's release:** the server learns enough, but the agent does not learn what the server speaks. Builds without a release number tell nothing.
- **An unsigned gRPC header:** simple, but outside the signed message, and nothing else in this protocol trusts the transport.
- **Update all agents on one day:** nothing to build, and every host that was missed is out of reach.
- **Machinarchy updates the agents itself:** would shorten the window. It is a feature with risks of its own and does not remove the need for two versions during the update.

## Open questions

None. Answered by the owner on 2026-12-25, each as recommended:

1. Does the server name its range first, in a call of its own (§2)? **Yes.**
2. Is the old version served for at least 6 months after the first agent that speaks the new one, and only the version before the newest? **Yes.** Releases come too often to count in releases.
3. After that time, is an agent that is too old refused with a clear reason, and its host not ready, rather than served for longer? **Yes.**
4. Is `Versions` with the clear refusal built now, although no version 2 is planned? **Yes.** It is small, and each agent installed without it makes the first change harder. Version 2 itself waits for a need.
