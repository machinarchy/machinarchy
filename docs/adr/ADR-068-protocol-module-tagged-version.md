# ADR-068: The agent protocol module is a tagged version; `go.work` is for local work only

**Status:** Accepted 2026-12-02 (product-vision decision D7; implemented in roadmap 22.1)
**Date:** 2026-12-02
**Amended by:** [ADR-125](ADR-125-how-the-agent-protocol-gets-a-second-version.md) (proposed 2026-12-25, not in force): §4: the order of steps for a new protocol version
**Extends:** ADR-059 (agent gateway transport), ADR-057 (capability operations)

## Context

The controller imports the agent wire contract, `github.com/machinarchy/machinarchy-agent/protocol`. `go.mod` replaced it with `../machinarchy-agent/protocol`, so every build (CI jobs, release binaries, Docker images) needed the agent repository checked out beside this one, a named Docker build context, and an optional `AGENT_REPO_TOKEN`. The controller could not build alone.

The protocol module is a separate Go module in the agent repository (`protocol/go.mod`, standard library only). That repository already publishes it as `protocol/vX.Y.Z` tags; `protocol/v0.1.0` exists.

## Decision

1. Keep `protocol/` in the agent repository and consume it as a tagged module version. `go.mod` requires `github.com/machinarchy/machinarchy-agent/protocol v0.1.0`; the `replace` directive is removed.
2. Local cross-repo work uses an untracked `go.work` (already in `.gitignore`), for example `go work init . ../machinarchy-agent/protocol`. Nothing committed depends on it.
3. The controller builds, vets, lints, tests, releases and builds images without the agent repository. Only the jobs that run or build the real agent still check it out: the end-to-end test (`test/e2e`, `test/ha`) and the agent image.
4. A protocol change is a two-step change: tag the protocol module in the agent repository, then bump the `require` line here. The tag is an owner action.
5. A separate `machinarchy-protocol` repository was considered and rejected for now: more release overhead for a module that changes with the agent. D8 (what the protocol carries) is out of scope.

## Consequences

- The Docker build needs network access to the Go module proxy (`go mod download`), as it already does for other dependencies.
- `go.sum` pins the tag's checksum; a retagged version fails verification.
- Protocol changes need a tag before the controller can use them, unless a local `go.work` is in use.
