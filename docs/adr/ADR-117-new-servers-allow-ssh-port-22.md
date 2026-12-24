# ADR-117: A new server allows SSH to port 22

**Status:** Accepted 2026-12-23 (owner).
**Date:** 2026-12-23
**Decides:** the default of `MACHINARCHY_SSH_ALLOWED_PORTS`
**Amends:** ADR-037 (Decision: production no longer begins with no permitted destination ports), ADR-099 (Decision 4: the port allowlist has a default)
**Builds on:** ADR-099, ADR-116

## Context

- `MACHINARCHY_SSH_ALLOWED_PORTS` was empty by default, so a new server reached no Host, not even on port 22, until an operator listed a port (`internal/platform/bootconfig/sshpolicy.go`).
- Since `ssh.allowedCIDRs` limits where Hosts may be reached and production requires it (ADR-099), the networks are stated even when no port is.

## Decision

When `MACHINARCHY_SSH_ALLOWED_PORTS` is unset or blank, a new database allows port 22. A list replaces the default; it does not add to it. Address rules are unchanged: private and loopback ranges still need their own setting or a listed range.

## Consequences

- One setup step less for a new server.
- A server with `0.0.0.0/0,::/0`, or a development server with no list, can open SSH to any public address on port 22 without anyone listing a port.
- A new database can no longer be started with no allowed port through the variable. An owner publishes an empty `ssh.allowedPorts` for that.
- An existing database keeps its stored list.

## Alternatives considered

- **Keep no port by default:** closed until asked, but every installation has to take the step, and the address list already says where connections may go.
- **Default port 22 in production only when the list names no public range:** harder to explain than what it protects.
