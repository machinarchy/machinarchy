# ADR-104: The UI hides workspaces until there are several

**Status:** Accepted 2026-12-16 (owner)
**Date:** 2026-12-16
**Decides:** stage K D28 (workspaces in the UI)
**Builds on:** ADR-0002, ADR-0003, ADR-097

## Context

- Data is workspace-scoped (ADR-0002) and every server today has one shared workspace with a bootstrap owner (ADR-0003); secrets are bound to one workspace (ADR-097).
- Several workspaces per server are not built and raise open questions: server admin versus workspace owner, whether hosts and agents belong to exactly one workspace, sharing templates and secrets, people in several workspaces.

## Decision

### 1. No workspace picker while there is one workspace

The top bar shows `logo / environment ▾`. It reserves a slot so that with two or more workspaces it becomes `logo / workspace ▾ / environment ▾`, and page links carry the workspace.

### 2. Several workspaces need their own ADR first

Building multiple workspaces is out of stage K and starts with an ADR that answers the questions in the context above.

## Consequences

- One-workspace servers (all of them today) see nothing they cannot use.
- Adding workspaces later does not move any existing control.

## Alternatives considered

- **Show the workspace picker now:** a control with one choice confuses new users and suggests a feature that does not exist.
