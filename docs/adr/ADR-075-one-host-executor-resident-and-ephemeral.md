# ADR-075: One host executor, run by the resident agent or once over SSH

**Status:** Proposed (roadmap 36.2; amended 2026-12-03 after review: §2 signature, §3 SSH addressing, §4 privilege gate, ADR-030). Nothing here is implemented.
**Date:** 2026-12-03
**Decides:** `docs/product-vision.md` D2 (how items run on SSH hosts without a shell)
**Amends:** ADR-028 (connector capabilities), ADR-030 (bounded Operations: argv no longer quoted for a shell), ADR-031 (agent as a capability adapter)
**Background:** `docs/architecture-review-cm.md` Option B, §6.6, §8–§10; ADR-074

## Context

- SSH and agent hosts can do different things: the agent runs capabilities, SSH hosts run commands, and detached runs depend on an embedded POSIX script (`internal/hostaccess/runner/runner.sh`).
- Configuration items need one implementation that behaves the same on both.
- ADR-029 pins host keys, applies the destination policy at every dial and forbids an external SSH binary.
- Signed agent commands are addressed to an enrolled agent ID. An SSH host has no agent identity.
- The released agent service runs unprivileged (`User=machagent`, `NoNewPrivileges=true`).

## Decision

### 1. One program, two modes

The `machinarchy-agent` binary is the only executor. **Resident** mode is today's agent. **Ephemeral** mode (`machinarchy-agent exec --stdio`) reads one signed task envelope on stdin, writes results to stdout and exits. Both modes use the same capability registry, providers, limits and task allow list. No shell scripts are generated, and no provider has an SSH-only variant.

User commands reach `execve` as argv. SSH still hands its command line to the login user's shell, so the dispatcher sends only fixed commands whose arguments are validated identifiers, paths and checksums; user input travels on stdin.

### 2. Upload and verification

- The controller ships executor builds for each supported platform inside its own image, with checksums from the agent release, and refuses a build that does not match. The image is signed (Cosign, `.github/workflows/template-docker.yml`), so verifying the image covers the builds; this is the signature check D2 asks for. Agent releases publish only `checksums.txt`, so a controller that fetches builds from a release instead is unsupported until those are signed too.
- Over the pinned-host-key channel (ADR-029), the SSH dispatcher: finds the platform; if the wanted version is missing, writes it to a temporary name in a `0700` state directory under the login user's home (or a configured root), checks its SHA-256 on the host and renames it atomically; then starts it.
- File names include version and checksum. The checksum is checked before every start, not only after upload. A mismatch fails the target and is reported; the file is replaced, never run.
- The host keeps two versions; older ones are removed. The controller records each host's executor version and supports N and N-1.
- Concurrent uploads use distinct temporary names, so a retried or doubled upload is harmless.

### 3. Task integrity and replay

- Every task is signed by the controller key and addressed to one target. Resident mode: the agent ID, with the binding epoch of ADR-069. SSH: the host ID, Operation ID, target ID and attempt number; SSH hosts have no agent binding, so no epoch. Every task carries an expiry within the current maximum command lifetime.
- The executor refuses a wrong signature, target or expiry, and a command ID already in its ledger. A restart during execution reports `unknown`, never a retry (ADR-030).
- Results return on the SSH channel that carried the task. The pinned channel authenticates them; SSH hosts hold no signing key.
- In unprivileged ephemeral mode the controller supplies its public key over the same session, so the signature guards against mix-ups and replay, not against whoever controls the login account.

### 4. Privilege and the sudoers trust model

- **Default: unprivileged.** The executor runs as the SSH login user and can do only what that user can. No `sudo` is added by Machinarchy.
- **Privileged tasks** need a root-owned executor that the login user cannot write, replace or rename: a fixed path in a root-owned directory, with a root-owned trusted-keys file, allow list and replay ledger. The operator installs and upgrades it (install script or package). **The controller never uploads or modifies a privileged binary**, and a privileged executor never takes a key, allow list or state path from its caller.
- The sudoers rule names exactly that path with the fixed arguments `exec --stdio`. A rule for a binary in a user-writable directory would give that user root and is unsupported.
- Granting this rule means trusting the controller's signing key with root on that host, for every task the host's allow list permits. If the list permits `exec.run`, that is full root. This is the trust model of agent-based tools such as Puppet and Salt, and `docs/SECURITY.md` must say so when it ships.
- Logging in over SSH as root runs the uploaded executor as root, with the same consequence and without the host-side key pin.
- Whether the resident agent gains privileged execution is not decided here. The released agent runs as `machagent` with `NoNewPrivileges=true`, so today neither transport can run a privileged task.
- **Gate:** no item type or task that needs root is implemented until a separate ADR decides privileged execution for both transports (roadmap C2). Until then, privileged tasks are refused on both, with an explicit reason, and parity holds only for unprivileged tasks.

### 5. Detached runs

The ephemeral executor detaches itself (`systemd-run --user`, otherwise `setsid`) and keeps one owner-only state directory per target, as the runner does now. `runner.sh` is retired (R6) once the same results are shown over both transports. The executor writes an owner-only log line per task: task name, Operation ID, outcome.

### 6. Platforms

Linux amd64 and arm64. Other platforms, hosts with a `noexec` state directory and devices that cannot run the binary stay **inventory-only**, with a Host condition reason that says why. A "limited host" profile that allows only `exec.run` over plain SSH is possible later; it needs its own decision.

### 7. What the amended ADRs now mean

| ADR | Change |
|---|---|
| ADR-028 | Application code still asks for narrow capabilities through connector adapters. The SSH and agent adapters now reach the same executor instead of separate implementations |
| ADR-031 | The agent protocol is also the task format over SSH. A host's connector kind is still explicit, with no silent fallback from agent to SSH |

### 8. Delivery

R6 in stage R, after R4 (ADR-074). It needs agent-repository work first: `exec --stdio`, host-addressed tasks and a tagged protocol version (ADR-068). Exit check: the same results over SSH and the agent for the existing run tests, and detached restart tests pass. Privileged mode is not needed for R6; it lands with the first item type that needs root.

## Alternatives considered

- **Generated shell scripts:** rejected. They break the no-shell rule and need a second implementation of every item.
- **Argv-only steps from allow-listed programs:** rejected. Compare-then-change logic on the controller is fragile and needs many round trips.
- **Require the resident agent for configuration:** rejected. SSH hosts would get no configuration management.
- **Let the controller upload the privileged binary with a checksum-based sudoers rule:** rejected. It would make controller compromise or a user-writable path equal to arbitrary root code, and checksum rules change on every upgrade.
- **Pack or strip gRPC from a separate one-shot build:** not now; only if upload cost is measured to be a problem.

## Consequences

- Upload cost on first use and each upgrade: about 5 MB gzip per host (measured 2026-12-01 on a macOS x86_64 build; Linux not measured). Uploads use SSH dispatcher slots and are compressed on the wire.
- The release pipeline and the controller image must carry agent builds, and the two repositories move together.
- Privileged configuration needs an operator step on every host; there is no zero-install path to root. On SSH hosts that step is close to installing the agent, which weakens the agentless case for root items.
- Unprivileged SSH tasks gain little from the signature (the controller sends its own key); it guards against mix-ups and replay only.
- Host logs show the executor, not the command; the executor's task log covers that.
