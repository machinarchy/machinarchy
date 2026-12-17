# Design parity

How far the web UI (`web/`) matches the exported design in [`docs/design/`](../design/README.md). This file is ours: a re-export of the design replaces `docs/design/` but not this page.

**Status:** `matches`, `differs`, `not built`, `no design yet`, or `not checked` (not yet compared in a browser; 101.3 does it).
**Checked:** 2026-12-17, dark theme, 1280×1040, `npm --prefix web run dev` against a mock API (4 sample hosts, 2 runs). The mock has one environment and no approvals, so states that need other data are `not checked`.

A new or changed page is done only when its row here says `matches` or gives a written reason (rule from 101.4). Add the row in the same change as the page; a page with no design screen gets `no design yet` and is listed for the owner. The pull request template carries this as a checkbox.

## Screens the app has

| Design screen | App route | Status | Differences found |
|---|---|---|---|
| Sign in (`SignIn`) | signed out, any route | not checked | Rebuilt in 92.5 and compared then; not re-compared here |
| First visit: Start here (`FirstRun`) | `/start` | not checked | |
| Add a host (`AddHost`, `AddHostSteps*`) | dialog from Add host; `/start` | not checked | Two forms by ADR-108; the new-key step page (100.4) is not built |
| Check a host key (`TrustKey`) | dialog from a host | not checked | |
| First check passed (`FirstSuccess`) | after a first check | not checked | |
| Hosts (`Main`) | `/hosts` | differs | Compared in the browser before 101.3 and fixed since: "Needs you" panel (Check the key, Test connection, Not now), VIA column, subtitle with last check, Agent and SSH chips, sort hint. Still differs: "What can cause this?" link, "Add to group" in the selection bar, row menu (⋯), "Showing 8 of 14 · Show all" footer, wider card. VIA is read from the address (the API has no field): a host with no address counts as Agent. Not compared again in a browser or in light theme |
| Hosts, collapsed / light / loading / empty / no match | `/hosts` | not checked | Empty state was rebuilt in 92.4 and 92.6 |
| Host detail (`HostDetail`) | `/hosts/:id` | differs | Fixed in 101.3: Agent/SSH badge, label chips, tiles (System, Kernel, CPU, Memory, Disk /, Address, Reached, Last seen), "Check now" beside "Run a template". Still differs: tabs (Overview, Packages, Changes over time, Runs), "Configurations on this host" (needs K6), "What changed lately" (no API), second disk tile, agent version. The app keeps a "Conditions" list and the CLI line, which the design lacks. Not compared in a browser or in light theme |
| Run drawer, both tabs and starting | drawer | differs | Fixed in 101.3: title "Run on hosts", tabs read Template and Program as a segmented control, a pinned footer with Copy CLI command, Cancel and the main button (the CLI line is no longer shown in the body), a "Will run on N hosts" table with state lamp and Agent/SSH, template cards with a "Pick a template" label, on the Program tab a "More options" fold (time limit, show output) and an "Exactly what will run" label over the command (101.3). Still differs, with reasons (101.3 closed): the READ-ONLY / CHANGES HOSTS badge on each card (the template list has no such field; needs an API, not planned), skipped hosts ("N of M", "Skipped: key not checked", Check the key; decided: the server stays fail-closed and fails a host with an unchecked key at run time, so there is no Skipped state to show), a main button that says "Ask for approval" when approval is needed, Program tab's allowed-program picker (the app has a free text box; the API has no allowed-program list), policy notice. Not compared in a browser or in light theme |
| Runs (`Runs`) | `/runs` | differs | Fixed in 101.3: subtitle, filter chips with counts (All, Running, Waiting, Failed), "Run on hosts", Result column, amber edge on runs waiting for approval. Still differs: "Started by me" chip, Who and Took columns and plain-words titles (the list API has no starter, duration or title: the run id is the title and the task is below), "Older runs" footer (the button reads "Show older runs"). Chips count only the runs loaded. Not compared in a browser or in light theme |
| A run (`Live`) | `/runs/:id` | differs | Fixed in 101.3: "Runs / id" breadcrumb, title from the command, result bar, "What failed" banner with Jump to error, Copy CLI, Run again (same hosts, command not prefilled), orange "Retry failed hosts". Still differs: host list beside the output (the app stacks one card per host), "What ran" panel with timeline and "Approved by", Copy output, "asked by / approved by / took" line, the design's "Retry web-03" naming and the banner's plain-words cause (the API has only exit code and error class). Not compared in a browser or in light theme |
| Run waiting / rejected / retry / retry failed | `/runs/:id`, dialog | not checked | |
| Approvals, every kind, empty, phone | `/approvals` | differs | Fixed in 101.3: subtitle with the waiting count, "You can't approve your own requests." note, "Waiting for you" label on each card, "View details" link on run cards, main button named for the kind ("Approve run", "Approve canary", "Approve step"), "Targets" label and "Asked by you" on run cards, each card's label names its kind ("Run · waiting for you"), the design's subtitle. Fixed in 101.3b: Waiting for you / Your requests chips with counts; runs (`createdBy`) and rollouts (list `actor`) you started wait under Your requests with no Approve button. Still differs: the Decided chip and "Decided today" list (there is no list of decided approvals; deferred 2026-12-17: the proposed design is run approvals only, read through a `state=decided` filter on the existing approvals route with the same permission, last 24 h, no new table; build it when a stage needs it), workflow runs and enforcement always stay under Waiting for you (their lists name no requester), card title in plain words ("Restart nginx on 3 web hosts"), "Asked by / Targets" line, "View details" on the other kinds, Approvals at 390 px (PhoneApprove), light theme; not compared in a browser |
| Needs you (bell) | bell menu | differs | Fixed in 101.3: the bell opens a menu (waiting runs, other approvals, key-check hosts, "See all approvals"). Still differs: Approve/Reject buttons in the menu, "Mark all seen", the "Earlier" list (no API), card text in plain words; not compared in a browser or in light theme |
| Search or jump (⌘K) | palette | differs | Fixed in 101.3: Hosts and Pages groups, host labels and state lamp, key hints footer; pages list no longer offers hidden pages. Still differs: Groups and Actions sections, Tab to act, Esc badge, `role=web` search; not compared in a browser or in light theme |
| Server problem / not reachable / starting up | splash, `ServerDown` | not checked | Starting up and Server not reachable were rebuilt in 92.4 |
| Page not found (`NotFound`) | `*` | matches | Rivet, "This page rusted away.", the two buttons and the Operate sidebar (101.2b). Rivet's rest pose is not ported; the wrench pose stands in |
| No permission (Reader) (`NoAccess`) | none | not built | Buttons are disabled with a note instead of a page; confirm with the owner whether the page is needed |
| Light theme (Day shift) | theme setting | matches | Checked 2026-12-17 (101.3d), 1280 px, Hosts list beside `MainLight.png`: ground, cards, lines, lamps, chips, buttons and the sidebar use the light tokens from `docs/brand/tokens.css` and no colour is written in `web/src/` (rg found none). The setting exists (Account menu: System, Light, Dark; System follows `prefers-color-scheme`). Other screens in light and `LiveLight.png` were not compared: the mock had no runs or approvals |
| Top bar and tabs (shared) | `Frame` | matches | Compared 2026-12-17 (101.2), dark, 1280 px. Environment pill: lamp and name (the one environment is named; with several and none picked it says "All environments", which the design has no screen for). Bell count is solid yellow. Configuration tab has no count: the design counts assignments that need a look, and the app has no Configuration page until K6 |
| Section sidebar (shared) | `Frame` | matches | Icons, counts, sub-views, footer with server lamp and version, Collapse; counts at 0 are hidden. Approvals shows its yellow count (a yellow number on the icon when collapsed). Active item is filled with the bar, as the design's `lit` style. Settings, Configuration and Automation sidebars wait for K6–K7 |

## Pages the app has that the design has no screen for

For the owner: decide whether each gets a design screen first.

| Page or part | Where | Note |
|---|---|---|
| Run templates in the Run drawer (parameters, revision shown) | `web/src/run/TemplateRun.tsx` | Confirm against `Run` and `RunProgram` in 101.3; the design may show only part of it |
| "Retried by" and "Retry of" links between runs | `/runs/:id` | `RunRetry` shows the limits; the links themselves are not in any screen |
| Enforcement, rollout and workflow approval cards | `web/src/run/*Approval.tsx` | `ApprovalsAll` shows every kind; confirm each card against it in 101.3 |
| Host detail "Conditions" card and the CLI line | `/hosts/:id` | Not in `HostDetail` |

## Not checked here

Everything marked `not checked` still needs a browser run against data that fits the state. The light theme and Approvals at 390 px were not looked at.
