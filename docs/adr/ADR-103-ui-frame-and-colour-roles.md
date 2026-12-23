# ADR-103: The web UI uses top tabs with a section sidebar, and each colour has one job

**Status:** Accepted 2026-12-16 (owner)
**Date:** 2026-12-16
**Decides:** stage K D27 (app frame and colour roles)
**Builds on:** ADR-102
**Amended by:** [ADR-113](ADR-113-one-menu-and-one-row-top-bar.md) (proposed: one menu instead of tabs, a lock for protected environments)

## Context

- The product has four areas people work in: running things on hosts, describing how hosts should look, automating, and settings. Each has several pages.
- Early design drafts used one grouped left menu and orange for buttons, status and notifications alike; status, actions and alerts were hard to tell apart, and the result looked like a cloud console.
- The brand book (`docs/brand/README.md`) and its tokens (`docs/brand/tokens.json`) record the colours.

## Decision

### 1. Frame

- **Top bar:** logo, environment switcher, search (⌘K), a **Run** button, the "Needs you" bell, the avatar.
- **Tabs under it:** Operate · Configuration · Automation · Settings.
- **One left sidebar per tab** with that tab's pages and live counts; it collapses to icons (56 px) and remembers the choice per person.
- **Settings** is visible to everyone, read-only for non-owners, grouped into **Workspace** and **Server**.

### 2. Colour roles

| Role | Tokens | Used for |
|---|---|---|
| Brand | `ember` | The logo and the one main button per page. The top bar's Run is a normal button with an orange ▶. |
| Selection | `select`, `select-soft` (purple) | What you picked: active tab and sidebar item, checked boxes, selected rows, chosen cards and chips. |
| Accent | `accent`, `accent-text` (blue) | Links, the focus ring, "working". |
| Needs you | `attention` (yellow) | Things waiting on a person; rows get a 3 px left bar, never a tinted background. |
| Health | `ok`, `danger` | Healthy and failed, always with a word. |
| Done | `done` (grey-green) | Approved, finished. |

Greys are warm iron, not navy. Counters are grey unless they count things waiting for you.

### 3. Charm only in calm moments

Rivet (the mascot) and friendly lines appear only on empty pages, the first visit, a first success, sign-in, 404 and `machinarchy version`; errors, approvals and danger confirmations stay plain. A Quiet mode turns them off; "reduce motion" stops all animation.

## Consequences

- A glance tells what something is: orange acts, purple is picked, blue is a link, yellow needs you.
- The colour roles are tokens, so the CLI and docs can use the same meanings.
- Supersedes the D27 wording in the stage K plan (blue selection, purple done, orange Run), which was decided before the warm-iron comparison.

## Alternatives considered

- **One grouped left menu:** long, and mixes everyday pages with settings.
- **Blue for selection and links together:** works, but blue on navy with orange read as a cloud console; purple selection on warm iron reads as Machinarchy.
