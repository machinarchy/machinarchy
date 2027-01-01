# ADR-075: One host executor, run by the resident agent or once over SSH

**Status:** Accepted 2026-12-03 (owner, as amended; roadmap 36.3). Proposed in roadmap 36.2, amended 2026-12-03 after review: §2 signature, §3 SSH addressing, §4 privileged executor, ADR-030). See the implementation notes for what exists.
**Date:** 2026-12-03
**Amended by:** [ADR-135](ADR-135-agents-join-with-one-paste.md) (2026-12-27, not built yet): §2, SSH hosts and agents get the same release
**Amended by:** [ADR-142](ADR-142-agents-are-updated-from-machinarchy.md) (2027-01-01, proposed, not decided): §4.4, `agent.update` takes the place of `executor.upgrade`, and a release signature has to vouch for the program
**Amended by:** [ADR-078](ADR-078-detect-and-enforce-modes.md) (2026-12-03): host allow list by task name only
**Amended by:** [ADR-133](ADR-133-hosts-are-prepared-from-machinarchy.md) (2026-12-26, not built yet): §4.4, `hosts prepare` adds to the allow list instead of replacing it
**Amended by:** [ADR-143](ADR-143-programs-over-the-agent-as-a-named-user.md) (2027-01-01, proposed, not decided): implementation notes of 2026-12-04, programs also run over the agent, as a normal user that the host names
**Decides:** `docs/product/product-vision.md` D2 (how items run on SSH hosts without a shell)
**Amends:** ADR-028 (connector capabilities), ADR-030 (bounded Operations: argv no longer quoted for a shell), ADR-031 (agent as a capability adapter)
**Background:** `docs/history/architecture-review-cm.md` Option B, §6.6, §8–§10; ADR-074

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

### 4. Privilege: one root executor service for both transports

Configuration items such as root-owned files and packages need root. Neither transport has it today: SSH tasks run as the login user, and the agent runs as `machagent` with `NoNewPrivileges=true`, which also blocks `sudo`. The decision is one privileged path that both transports use, so the agent keeps its sandbox and SSH hosts need no broad `sudo`.

**4.1 The privileged executor.** A root-owned copy of the same executor, started by a systemd socket unit:

- Files, all root-owned and not writable by any other user: the binary at a fixed path (`/usr/local/libexec/machinarchy/executor`), `/etc/machinarchy/executor/trusted-keys` (controller public keys), `/etc/machinarchy/executor/allow` (task names this host permits), and a replay ledger under `/var/lib/machinarchy-executor`.
- `machinarchy-executor.socket` listens on `/run/machinarchy/executor.sock`, mode `0660`, group `machinarchy-exec`. `Accept=yes` starts one `machinarchy-executor@.service` instance per connection, as root, with its own systemd hardening (`ProtectHome`, `PrivateTmp`, a bounded runtime).
- Each connection carries exactly one signed task envelope and gets its results back. The service checks, in order: the caller's peer credentials (`SO_PEERCRED`) are in the group; the signature verifies against **its own** trusted-keys file; target, expiry and command ID pass (§3) and the ID is not in its ledger; the task name is in its allow list. It never takes a key, allow list or state path from the caller.

**4.2 How each transport reaches it.**

- **Resident agent:** `machagent` is a member of `machinarchy-exec`. For a task marked privileged, the agent forwards the signed envelope to the socket instead of running it. The agent unit keeps `NoNewPrivileges=true`, because no setuid program is involved.
- **SSH:** the login user is a member of `machinarchy-exec`. The ephemeral executor (§1) forwards privileged tasks to the socket the same way. No sudoers rule is needed.
- The task protocol marks each task privileged or not; a privileged task never falls back to running unprivileged, and an unprivileged one never goes to the socket.
- A host without the service refuses privileged tasks with reason `privileged_executor_missing`. A host whose allow list lacks the task refuses with `task_not_allowed_on_host`.

**4.3 What this protects.** Because the root service verifies with its own key file, whoever controls `machagent` or the SSH login account can submit tasks but cannot forge or replay them. The host's allow list is a local veto the controller cannot override: `exec.run` as root is off unless the host owner adds it. The remaining trust is in the controller's signing key, for the tasks that host allows. This is the trust model of agent-based tools such as Puppet and Salt, and `docs/operator/threat-model.md` must say so when it ships.

**4.4 Installing it, with or without the agent.**

- **Agent hosts:** the agent's `install.sh` (already run as root) installs the service, files and group when asked (`--privileged`), with an empty allow list until the operator chooses tasks.
- **SSH hosts, operator-installed:** the same files from a package or the operator's own tooling.
- **SSH hosts, from Machinarchy (the agentless path):** an owner-only `hosts prepare` Operation. It needs a login that already has `sudo` on the host, which the operator provides once, ideally as a separate Access Profile used only for this. It uploads the build and verifies its checksum (§2), then runs fixed `sudo` commands that install the files, unit, group and the allow list the request names. It always requires approval (ADR-066), it is audited with the allow list it wrote, and it can be re-run to change the list. After it, the normal profile needs no `sudo`.
- **Upgrades:** a signed `executor.upgrade` task, which the root service runs only if its allow list permits it. It takes the new build over the socket, checks its SHA-256 against the value in the signed task, replaces the binary atomically and keeps the previous version for rollback. Otherwise the operator, `install.sh` or `hosts prepare` upgrades it.

**4.5 Root login.** Logging in over SSH as root runs the uploaded executor as root, without the host-side key and allow list. It is allowed but documented as weaker. `docs/operator/threat-model.md` recommends the root executor service instead.

**4.6 Platforms.** systemd Linux amd64 and arm64, the platforms of §6. Hosts without systemd refuse privileged tasks; a `sudo`-based variant can be added later if needed.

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

R6 in stage R, after R4 (ADR-074). It needs agent-repository work first: `exec --stdio`, host-addressed tasks and a tagged protocol version (ADR-068). Exit check: the same results over SSH and the agent for the existing run tests, and detached restart tests pass. Privileged mode (§4) is not needed for R6. It must land before vision D2 (the `file` provider), the first item that needs root: agent-repository work for the root service, install and upgrade, then the controller side (privileged flag, `hosts prepare`, refusal reasons). Exit check: a root-owned file is written through the service on an agent host and an SSH host, a forged or replayed task and a task outside the host allow list are refused, and the agent unit keeps `NoNewPrivileges=true`.

## Alternatives considered

- **Generated shell scripts:** rejected. They break the no-shell rule and need a second implementation of every item.
- **Argv-only steps from allow-listed programs:** rejected. Compare-then-change logic on the controller is fragile and needs many round trips.
- **Require the resident agent for configuration:** rejected. SSH hosts would get no configuration management.
- **Let the controller upload the privileged binary with a checksum-based sudoers rule:** rejected. It would make controller compromise or a user-writable path equal to arbitrary root code, and checksum rules change on every upgrade.
- **A sudoers rule for a root-owned executor:** works on SSH hosts, but `NoNewPrivileges=true` blocks `sudo` for the agent, so the agent would need a second mechanism. Kept as a possible fallback for hosts without systemd (§4.6).
- **Run the agent as root:** rejected. It drops the agent's sandbox for every task, including unprivileged ones, and leaves SSH hosts unsolved.
- **No agentless path to root (operator install only):** rejected as the only option, because it would make configuration management on SSH hosts need an install step anyway. `hosts prepare` keeps it optional.
- **Pack or strip gRPC from a separate one-shot build:** not now; only if upload cost is measured to be a problem.

## Consequences

- Upload cost on first use and each executor upgrade: about 5 MB gzip per host (12.7 MB unpacked; measured 2026-12-01 on a macOS x86_64 build; Linux not measured). For 500 hosts that is about 2.5 GB per executor version, sent once and cached. Uploads use SSH dispatcher slots, are compressed on the wire, and happen only when the executor version changes, which is versioned apart from the controller and bumped only when tasks or providers change.
- The controller image carries the Linux amd64 and arm64 executor builds, about 10 MB compressed (25 MB unpacked). A controller release pins an executor version, so a feature that needs a new task is released in the agent first (build and protocol tag), then in the controller, which embeds that build and checks its checksum at build time.
- Privileged configuration needs the root service on every host: from `hosts prepare` (one approved run with a `sudo` login), `install.sh --privileged`, or the operator's tooling. There is still no path to root without some root access once.
- The service, its units, the group and the upgrade task are new agent-repository work, and a new root-running component to secure.
- Unprivileged SSH tasks gain little from the signature (the controller sends its own key); it guards against mix-ups and replay only.
- Host logs show the executor, not the command; the executor's task log covers that.

## Implementation notes (2026-12-04, roadmap 44.3)

- **Command runs stay SSH-only.** `exec.run` exists only in ephemeral mode (agent ADR-0006 §1); the resident agent refuses it. Where §1 and §8 say both modes offer the same results, that means the shared capabilities (`system.facts`); command runs over SSH give the same results as the old runner.
- §1: argv no longer passes through a shell. The dispatcher sends fixed commands; the request, with the argv, travels on stdin.
- §5: `runner.sh` is removed. Unlike agent ADR-0006 §6, the controller does not keep it to follow runs the runner launched: baseline schema 16 already requires a new database, so there are none to follow.
- §3: replies are bounded and framed but unsigned.
- §4 (privileged executor) is not implemented. *(As of 44.3; see below.)*

## Implementation notes (2026-12-07, roadmap 46.2)

- Agent 0.4.0 provides the root service (agent ADR-0007). The controller marks `executor.probe`, the only privileged task it offers, and routes it over both transports. `executor.upgrade` and privileged `exec.run` have no submit path: names under `executor.` are reserved like those of ADR-081 §2.
- A third refusal, `privileged_executor_denied`, exists besides the two of §4.2.
- The Host's `RootExecutor` condition comes from the outcomes of privileged tasks, not from a check of its own: probes send nothing privileged. It is stored in `managed_host_root_executors` (migration 000018).
- §4.4 `hosts prepare` is not implemented. *(As of 46.2; see below.)*

## Implementation notes (2026-12-07, roadmap 46.3)

- §4.4 is the `executor.prepare` task (`machinarchy hosts prepare`). The `sudo` login is an Access Profile named in the task input; the target snapshot captures its revision.
- "Fixed `sudo` commands" are one fixed script run by `sudo -n sh -c`, so the login needs `sudo` rights for `sh`. The build travels on its standard input, never through a file the login can change.
- This amends ADR-054: besides the Host's own profile, the Operation worker may resolve the profile an approved `executor.prepare` names for that Host.
- A Host with the agent unit is refused; the agent's installer owns the service there.
- The unit files are copies of the pinned agent release's; they must be updated with the pin.
