# Design parity

How far the web UI (`web/`) matches the exported design in [`docs/design/`](../design/README.md). This file is ours: a re-export of the design replaces `docs/design/` but not this page.

**Status:** `matches`, `differs`, `not built`, `no design yet`, or `not checked` (not yet compared in a browser; 101.3 does it).
**Checked:** 2026-12-17, dark theme, 1280×1040, `npm --prefix web run dev` against a mock API (4 sample hosts, 2 runs). The mock has one environment and no approvals, so states that need other data are `not checked`.

A new page is done only when its row here says `matches` or gives a written reason (rule from 101.4).

## Screens the app has

| Design screen | App route | Status | Differences found |
|---|---|---|---|
| Sign in (`SignIn`) | signed out, any route | not checked | Rebuilt in 92.5 and compared then; not re-compared here |
| First visit: Start here (`FirstRun`) | `/start` | not checked | |
| Add a host (`AddHost`, `AddHostSteps*`) | dialog from Add host; `/start` | not checked | Two forms by ADR-108; the new-key step page (100.4) is not built |
| Check a host key (`TrustKey`) | dialog from a host | not checked | |
| First check passed (`FirstSuccess`) | after a first check | not checked | |
| Hosts (`Main`) | `/hosts` | differs | No "Needs you" panel above the list (design: one row per host that needs a fix, with its button). No VIA column (SSH or agent). No subtitle ("14 hosts in production · checked 1 min ago"). No "Agent" and "SSH" filter chips. Rows not sorted "needs you first". Selected rows are not tinted. Row menu (⋯) missing. Content sits left-aligned; the design's page is the same width but its card is wider. Configuration tab has no count |
| Hosts, collapsed / light / loading / empty / no match | `/hosts` | not checked | Empty state was rebuilt in 92.4 and 92.6 |
| Host detail (`HostDetail`) | `/hosts/:id` | differs | Design has an Agent/SSH badge, label chips under the name, tabs (Overview, Packages, Changes over time, Runs), "Check now" beside the primary button, tiles (System, Kernel, CPU, Memory, Disks, Address, Agent), "Configurations on this host" and "What changed lately". App has one "About" card and a "Conditions" list, "Run on this host" as the only button, and the CLI command under them. "Run a template" is the design's primary label |
| Run drawer, both tabs and starting | drawer | not checked | |
| Runs (`Runs`) | `/runs` | differs | No subtitle, no filter chips (All, Running, Waiting, Failed, Started by me), no "Run on hosts" button. Columns differ: app has Run, State, Hosts, Started; design has Run, Result, Hosts, Who, Started, Took. Rows show the run id as title and the task name below; the design shows a plain-words title ("Restart nginx on role=web") with the id below. No "Older runs" footer. Rows waiting for approval have no amber edge |
| A run (`Live`) | `/runs/:id` | differs | No breadcrumb "Runs / id", no title in plain words, no Copy CLI / Run again buttons (the app has "Retry failed hosts" as a secondary button; the design's orange "Retry web-03"), no result bar, no failure summary banner with "Jump to error", no host list beside the output, no "What ran" panel with timeline. App lists hosts in rows and shows output below |
| Run waiting / rejected / retry / retry failed | `/runs/:id`, dialog | not checked | |
| Approvals, every kind, empty, phone | `/approvals` | not checked | Approvals also at 390 px not checked |
| Needs you (bell) | bell menu | not checked | |
| Search or jump (⌘K) | palette | not checked | |
| Server problem / not reachable / starting up | splash, `ServerDown` | not checked | Starting up and Server not reachable were rebuilt in 92.4 |
| Page not found (`NotFound`) | `*` | differs | App shows the "Coming soon" placeholder with "Page not found". Fixed by 101.2b |
| No permission (Reader) (`NoAccess`) | none | not built | Buttons are disabled with a note instead of a page; confirm with the owner whether the page is needed |
| Light theme (Day shift) | theme setting | not checked | |
| Top bar and tabs (shared) | `Frame` | matches | Compared 2026-12-17 (101.2), dark, 1280 px. Environment pill: lamp and name (the one environment is named; with several and none picked it says "All environments", which the design has no screen for). Bell count is solid yellow. Configuration tab has no count: the design counts assignments that need a look, and the app has no Configuration page until K6 |
| Section sidebar (shared) | `Frame` | matches | Icons, counts, sub-views, footer with server lamp and version, Collapse; counts at 0 are hidden. Approvals shows its yellow count (a yellow number on the icon when collapsed). Active item is filled with the bar, as the design's `lit` style. Settings, Configuration and Automation sidebars wait for K6–K7 |

## Pages the app has that the design has no screen for

For the owner: decide whether each gets a design screen first.

| Page or part | Where | Note |
|---|---|---|
| "Coming soon" placeholder | `/configuration`, `/automation`, `/settings` | To be removed in 101.2b, not designed |
| Run templates in the Run drawer (parameters, revision shown) | `web/src/run/TemplateRun.tsx` | Confirm against `Run` and `RunProgram` in 101.3; the design may show only part of it |
| "Retried by" and "Retry of" links between runs | `/runs/:id` | `RunRetry` shows the limits; the links themselves are not in any screen |
| Enforcement, rollout and workflow approval cards | `web/src/run/*Approval.tsx` | `ApprovalsAll` shows every kind; confirm each card against it in 101.3 |
| Host detail "Conditions" card and the CLI line | `/hosts/:id` | Not in `HostDetail` |

## Not checked here

Everything marked `not checked` still needs a browser run against data that fits the state. The light theme and Approvals at 390 px were not looked at.
