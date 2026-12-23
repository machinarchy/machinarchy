# Web UI design (exported copy)

A snapshot of the [Machinarchy web UI design file](https://claude.ai/artifact/6Ri8aQroe6pYaAfRWGbVJ9), so that the web UI can be built and checked against it without opening the design file.

- **Exported:** 2026-12-23, design version `1798020321-a8db`, 100 screens. New: the 17 of the new Run window (125). The pictures of screens older than the new sidebar still show the older settings icon. The export before was `1798015441-47e2` of the same day.
- **Source of truth:** the design file. This folder is a copy of it.

## Rules

- **Never edit files here by hand.** Change the design file, then export it again. A new export replaces the whole folder, so the Git diff shows what changed in the design.
- **Never import anything from here into `web/`.** The sources are a reference to read, not code to run. Colours, type and spacing come from [`docs/brand/tokens.css`](../brand/tokens.css); Rivet, the empty state, the spinner and lamps come from [`docs/brand/components/`](../brand/components/README.md).
- The data in the screens (hosts, people, runs) is sample data. Build the layout and the words around it, not the numbers.
- If the app has to differ from a screen (the API cannot do something, a screen is wrong), say so in the plan and the changelog, and ask the owner whether to change the design.

## What is here

- `screens/`: a picture of each screen. Pictures are scaled: a 1280 px screen is 916 px wide here (about 0.72); a tall one is scaled to fit. Read sizes from the source, not from the picture.
- `source/`: each screen's source (`.dc.html`): exact texts, sizes, spacing, token names and which states a screen shows. `TopBar.dc.html` and `Sidebar.dc.html` are the shared top bar and section sidebar; other screens include them with `<dc-import name="TopBar" …>` and `<dc-import name="Sidebar" section="…" active="…">`, and the props say which tab, item, counts and footer state are shown. `<x-import component-from-global-scope="Machinarchy.X">` is a component from `docs/brand/components/`. `canvas.json` lists every screen with its title and page.
- `assets/`: the logo marks and Rivet pictures the sources use (the same drawings as `docs/brand/assets/`). The top bar, sign-in, invite and phone screens use the small mark (32 px and below); the loading screen uses the full mark.

## How to check a screen

1. Open the screen's picture and source below.
2. Run the app with data that matches the screen's state (empty, loading, error, a few hosts…), at 1280 px wide, in the same theme.
3. Take a screenshot and put it beside the picture. List every difference: layout, words, which buttons exist and which is the main (orange) one, colours used for the wrong job, missing states, icons.
4. Fix them, or write down why one stays different. A screen is done when the list is empty or every item has a reason.

## Which screen is for which stage

- Screens marked **(K6)** or **(K7)** are the read-only Configuration and Automation pages of the first release: every action that writes is shown as a dashed chip with its CLI command to copy, never as a button. Build those.
- The older Configuration and Automation screens without a mark (Configurations, Assignments and drift, Plan, Rollout, Policies and compliance, Workflow run, Schedules, Groups) show the editing buttons of a later stage (K8). Use them for layout and words, not for which buttons exist, until the plan says K8.
- **Add a host has two forms.** The step page (`AddHostSteps`, `AddHostStepsNewKey`, `AddHostStepsAgent`) is for the first host, for the agent, and when no access profile exists yet (100.4, ADR-108): the first-visit guide, "No hosts yet" and "Install an agent" open it. The short dialog (`AddHost`) is for adding more SSH hosts once a sign-in exists: the Hosts page's "Add host" opens it.
- **The page "Next" holds planned screens; the app has none of them yet.** Build each with its step in `.plan/PLAN.md`:
  - `HostProblem`: 112.1 and 107.3. The row of five connection steps is 107.4; leave it out until that step.
  - `RunPicker`: replaced by `RunPanelHosts` (125.2). Use it only for the (i) beside a locked host (107.3c): the same reason and next step as its host page.
  - `HostsSelectAll`: 119.9. The box in the table head selects every host the filter matches, also those not shown, and has a third look for "some". The Run button counts only the hosts that can run.
  - `Home`, `HomeCalm`, `SidebarHome`: 119.5, after the ADR of 119.3 is accepted. Until then they are drafts, and `Sidebar` stays as it is.
- **The new sidebar** (`SidebarNew` and the eight around it: 124). It replaces `Sidebar` in the app; the older screens keep the old one until they are drawn again.
  - `SidebarNew` is one component: `section`, `collapsed` and `calm` give the other pictures. `IconSet` shows each icon large, at 20 px, at 16 px, and beside the one it replaces.
  - Leave out **Home** until 119.5 builds that page. `SidebarNew` with Home replaces `SidebarHome`.
  - "Running now" names the program once the list sends it (119.1); until then it names the kind of run and the number of hosts, as the bell does.
  - The yellow number on Assignments is sample data: show it only when the server gives the count.
- **The new Run window** (`RunPanel` and the 16 around it: 125). It replaces `Run`, `RunProgram` and `RunStarting` in the app.
  - `RunPanel` is one component; its `view` gives the other pictures. `RunNew` and `RunNewLight` show it on the Hosts page.
  - "You used lately" waits for 119.1, because the list of runs does not send commands yet. Leave it out until then.
  - `RunPanelReader`, `RunPanelReaderInfo` and `RunPanelReaderWait` wait for the ADR of 125.5. Until it is accepted a reader gets no button, as today.
  - "1 hour" is sample data: show the time the server gives. Not drawn: the typed name of a protected environment (it stays in the foot, above the approval box) and a run with failures (follow `Live` and `RunRetry`).
- **The account menu and the bell** (`AccountMenu`: 122.1; `Inbox`, `InboxEmpty`: 122.2).
  - The controls come from [`docs/brand/components/`](../brand/components/README.md): `Menu`, `Segmented` for the theme, `Switch` for Quiet mode.
  - Leave out "Your account" in the menu until that page exists.
  - The command and the person's name in the approval rows wait for 119.1, because the list does not send them yet; until then a row names the kind of run and the number of hosts. A row opens the place where the thing is fixed; nothing is approved from the bell, because the exact command is not in sight there.
- Settings pages wait for decision 98.2 in the plan; they may change.

## Screens

### Operate

| Screen | Picture | Source | Size |
|---|---|---|---|
| First visit: Start here | [FirstRun.png](screens/FirstRun.png) | [FirstRun.dc.html](source/FirstRun.dc.html) | 1280×1040 |
| Hosts | [Main.png](screens/Main.png) | [Main.dc.html](source/Main.dc.html) | 1280×1040 |
| Hosts, sidebar collapsed | [MainCollapsed.png](screens/MainCollapsed.png) | [MainCollapsed.dc.html](source/MainCollapsed.dc.html) | 1280×1040 |
| Check a host key | [TrustKey.png](screens/TrustKey.png) | [TrustKey.dc.html](source/TrustKey.dc.html) | 1280×1040 |
| Run on hosts (drawer) | [Run.png](screens/Run.png) | [Run.dc.html](source/Run.dc.html) | 1280×1040 |
| Runs | [Runs.png](screens/Runs.png) | [Runs.dc.html](source/Runs.dc.html) | 1280×1040 |
| A run, one host failed | [Live.png](screens/Live.png) | [Live.dc.html](source/Live.dc.html) | 1280×1040 |
| Approvals (light theme) | [Approvals.png](screens/Approvals.png) | [Approvals.dc.html](source/Approvals.dc.html) | 1280×1040 |
| Host detail | [HostDetail.png](screens/HostDetail.png) | [HostDetail.dc.html](source/HostDetail.dc.html) | 1280×1040 |
| Sign in | [SignIn.png](screens/SignIn.png) | [SignIn.dc.html](source/SignIn.dc.html) | 1280×1040 |
| Top bar and tabs (shared) | [TopBar.png](screens/TopBar.png) | [TopBar.dc.html](source/TopBar.dc.html) | 1280×104 |
| Section sidebar (shared) | [Sidebar.png](screens/Sidebar.png) | [Sidebar.dc.html](source/Sidebar.dc.html) | 240×936 |

### Flows and states

| Screen | Picture | Source | Size |
|---|---|---|---|
| Add a host, connection tested | [AddHost.png](screens/AddHost.png) | [AddHost.dc.html](source/AddHost.dc.html) | 1280×1040 |
| Run drawer, Program tab | [RunProgram.png](screens/RunProgram.png) | [RunProgram.dc.html](source/RunProgram.dc.html) | 1280×1040 |
| Search or jump (⌘K) | [Palette.png](screens/Palette.png) | [Palette.dc.html](source/Palette.dc.html) | 1280×1040 |
| Needs you (bell) | [Inbox.png](screens/Inbox.png) | [Inbox.dc.html](source/Inbox.dc.html) | 1280×1040 |
| Needs you, nothing waiting | [InboxEmpty.png](screens/InboxEmpty.png) | [InboxEmpty.dc.html](source/InboxEmpty.dc.html) | 488×176 |
| Account menu (avatar) | [AccountMenu.png](screens/AccountMenu.png) | [AccountMenu.dc.html](source/AccountMenu.dc.html) | 1280×1040 |
| Approve on a phone | [PhoneApprove.png](screens/PhoneApprove.png) | [PhoneApprove.dc.html](source/PhoneApprove.dc.html) | 390×844 |
| Database unreachable | [ServerProblem.png](screens/ServerProblem.png) | [ServerProblem.dc.html](source/ServerProblem.dc.html) | 1280×1040 |
| Page not found | [NotFound.png](screens/NotFound.png) | [NotFound.dc.html](source/NotFound.dc.html) | 1280×1040 |
| No permission (Reader) | [NoAccess.png](screens/NoAccess.png) | [NoAccess.dc.html](source/NoAccess.dc.html) | 1280×1040 |
| Hosts, Day shift | [MainLight.png](screens/MainLight.png) | [MainLight.dc.html](source/MainLight.dc.html) | 1280×1040 |
| A failed run, Day shift | [LiveLight.png](screens/LiveLight.png) | [LiveLight.dc.html](source/LiveLight.dc.html) | 1280×1040 |
| Add a host as steps, SSH (first host, agent, no sign-in) | [AddHostSteps.png](screens/AddHostSteps.png) | [AddHostSteps.dc.html](source/AddHostSteps.dc.html) | 1280×1040 |
| Add a host as steps, agent | [AddHostStepsAgent.png](screens/AddHostStepsAgent.png) | [AddHostStepsAgent.dc.html](source/AddHostStepsAgent.dc.html) | 1280×1040 |
| Add a host as steps, no sign-in yet: new key (100.4) | [AddHostStepsNewKey.png](screens/AddHostStepsNewKey.png) | [AddHostStepsNewKey.dc.html](source/AddHostStepsNewKey.dc.html) | 1280×1040 |

### Loading and empty

| Screen | Picture | Source | Size |
|---|---|---|---|
| Starting up (first load) | [AppLoading.png](screens/AppLoading.png) | [AppLoading.dc.html](source/AppLoading.dc.html) | 1280×1040 |
| Server not reachable | [ServerDown.png](screens/ServerDown.png) | [ServerDown.dc.html](source/ServerDown.dc.html) | 1280×1040 |
| Hosts loading | [HostsLoading.png](screens/HostsLoading.png) | [HostsLoading.dc.html](source/HostsLoading.dc.html) | 1280×1040 |
| Host detail loading | [HostLoading.png](screens/HostLoading.png) | [HostLoading.dc.html](source/HostLoading.dc.html) | 1280×1040 |
| No hosts, guide skipped | [HostsEmpty.png](screens/HostsEmpty.png) | [HostsEmpty.dc.html](source/HostsEmpty.dc.html) | 1280×1040 |
| Filter matches nothing | [HostsNoMatch.png](screens/HostsNoMatch.png) | [HostsNoMatch.dc.html](source/HostsNoMatch.dc.html) | 1280×1040 |
| Host failed to load | [HostError.png](screens/HostError.png) | [HostError.dc.html](source/HostError.dc.html) | 1280×1040 |
| Run drawer, starting | [RunStarting.png](screens/RunStarting.png) | [RunStarting.dc.html](source/RunStarting.dc.html) | 1280×1040 |

### Runs and approvals, more

| Screen | Picture | Source | Size |
|---|---|---|---|
| Retry failed hosts | [RetryFailed.png](screens/RetryFailed.png) | [RetryFailed.dc.html](source/RetryFailed.dc.html) | 1280×1040 |
| Run waiting for approval | [RunWaiting.png](screens/RunWaiting.png) | [RunWaiting.dc.html](source/RunWaiting.dc.html) | 1280×1040 |
| Run rejected or expired | [RunRejected.png](screens/RunRejected.png) | [RunRejected.dc.html](source/RunRejected.dc.html) | 1280×1040 |
| A retry run, output limits | [RunRetry.png](screens/RunRetry.png) | [RunRetry.dc.html](source/RunRetry.dc.html) | 1280×1040 |
| Approvals, every kind | [ApprovalsAll.png](screens/ApprovalsAll.png) | [ApprovalsAll.dc.html](source/ApprovalsAll.dc.html) | 1280×1780 |

### Configuration

| Screen | Picture | Source | Size |
|---|---|---|---|
| Configurations | [Configs.png](screens/Configs.png) | [Configs.dc.html](source/Configs.dc.html) | 1280×1040 |
| Assignments and drift | [Assignments.png](screens/Assignments.png) | [Assignments.dc.html](source/Assignments.dc.html) | 1280×1040 |
| Plan and apply | [Plan.png](screens/Plan.png) | [Plan.dc.html](source/Plan.dc.html) | 1280×1040 |
| Rollout with canary batches | [Rollout.png](screens/Rollout.png) | [Rollout.dc.html](source/Rollout.dc.html) | 1280×1040 |
| Policies and compliance | [Compliance.png](screens/Compliance.png) | [Compliance.dc.html](source/Compliance.dc.html) | 1280×1040 |
| Configurations, read-only (K6) | [ConfigsRO.png](screens/ConfigsRO.png) | [ConfigsRO.dc.html](source/ConfigsRO.dc.html) | 1280×1040 |
| Revisions and compare (K6) | [ConfigRevisions.png](screens/ConfigRevisions.png) | [ConfigRevisions.dc.html](source/ConfigRevisions.dc.html) | 1280×1040 |
| Assignment: drift, explain, pauses (K6) | [AssignmentRO.png](screens/AssignmentRO.png) | [AssignmentRO.dc.html](source/AssignmentRO.dc.html) | 1280×1040 |
| Plans and applies (K6) | [PlansApplies.png](screens/PlansApplies.png) | [PlansApplies.dc.html](source/PlansApplies.dc.html) | 1280×1040 |
| Apply result, one host failed (K6) | [ApplyResult.png](screens/ApplyResult.png) | [ApplyResult.dc.html](source/ApplyResult.dc.html) | 1280×1040 |
| Rollouts list (K6) | [RolloutsList.png](screens/RolloutsList.png) | [RolloutsList.dc.html](source/RolloutsList.dc.html) | 1280×1040 |

### Automation

| Screen | Picture | Source | Size |
|---|---|---|---|
| Workflow run | [Workflows.png](screens/Workflows.png) | [Workflows.dc.html](source/Workflows.dc.html) | 1280×1040 |
| Schedules | [Schedules.png](screens/Schedules.png) | [Schedules.dc.html](source/Schedules.dc.html) | 1280×1040 |
| Host groups and relationships | [Groups.png](screens/Groups.png) | [Groups.dc.html](source/Groups.dc.html) | 1280×1040 |
| Workflows and runs (K7) | [WorkflowsList.png](screens/WorkflowsList.png) | [WorkflowsList.dc.html](source/WorkflowsList.dc.html) | 1280×1040 |
| Templates (K7) | [Templates.png](screens/Templates.png) | [Templates.dc.html](source/Templates.dc.html) | 1280×1040 |
| Schedules, read-only (K7) | [SchedulesRO.png](screens/SchedulesRO.png) | [SchedulesRO.dc.html](source/SchedulesRO.dc.html) | 1280×1040 |

### Settings and account

| Screen | Picture | Source | Size |
|---|---|---|---|
| Audit log (Settings › Workspace) | [Audit.png](screens/Audit.png) | [Audit.dc.html](source/Audit.dc.html) | 1280×1040 |
| Your account (avatar menu) | [Account.png](screens/Account.png) | [Account.dc.html](source/Account.dc.html) | 1280×1040 |
| Accept an email invitation | [Invite.png](screens/Invite.png) | [Invite.dc.html](source/Invite.dc.html) | 1280×1040 |
| Members and invitations | [Members.png](screens/Members.png) | [Members.dc.html](source/Members.dc.html) | 1280×1040 |
| SSH access and secrets | [Access.png](screens/Access.png) | [Access.dc.html](source/Access.dc.html) | 1280×1040 |
| Agents and enrolment | [Agents.png](screens/Agents.png) | [Agents.dc.html](source/Agents.dc.html) | 1280×1040 |
| Server settings | [Settings.png](screens/Settings.png) | [Settings.dc.html](source/Settings.dc.html) | 1280×1040 |

### Calm moments

| Screen | Picture | Source | Size |
|---|---|---|---|
| First check passed | [FirstSuccess.png](screens/FirstSuccess.png) | [FirstSuccess.dc.html](source/FirstSuccess.dc.html) | 1280×1040 |
| Runs, nothing yet | [RunsEmpty.png](screens/RunsEmpty.png) | [RunsEmpty.dc.html](source/RunsEmpty.dc.html) | 1280×1040 |
| Approvals, nothing waiting | [ApprovalsEmpty.png](screens/ApprovalsEmpty.png) | [ApprovalsEmpty.dc.html](source/ApprovalsEmpty.dc.html) | 1280×1040 |
| Configurations, nothing yet | [ConfigsEmpty.png](screens/ConfigsEmpty.png) | [ConfigsEmpty.dc.html](source/ConfigsEmpty.dc.html) | 1280×1040 |

### Next

Planned screens, not built yet.

| Screen | Picture | Source | Size |
|---|---|---|---|
| A host that needs help (112.1, 107.3) | [HostProblem.png](screens/HostProblem.png) | [HostProblem.dc.html](source/HostProblem.dc.html) | 1280×1240 |
| Run drawer, picking hosts (107.3c) | [RunPicker.png](screens/RunPicker.png) | [RunPicker.dc.html](source/RunPicker.dc.html) | 1280×1080 |
| Hosts, select all | [HostsSelectAll.png](screens/HostsSelectAll.png) | [HostsSelectAll.dc.html](source/HostsSelectAll.dc.html) | 1280×1080 |
| Home (119.5) | [Home.png](screens/Home.png) | [Home.dc.html](source/Home.dc.html) | 1280×1120 |
| Home on a good day (119.5) | [HomeCalm.png](screens/HomeCalm.png) | [HomeCalm.dc.html](source/HomeCalm.dc.html) | 1280×1040 |
| Sidebar with Home (119.5) | [SidebarHome.png](screens/SidebarHome.png) | [SidebarHome.dc.html](source/SidebarHome.dc.html) | 240×936 |

### Sidebar and icons

Planned (124), not built yet.

| Screen | Picture | Source | Size |
|---|---|---|---|
| The new sidebar, Operate | [SidebarNew.png](screens/SidebarNew.png) | [SidebarNew.dc.html](source/SidebarNew.dc.html) | 248×936 |
| The new sidebar on a good day | [SidebarNewCalm.png](screens/SidebarNewCalm.png) | [SidebarNewCalm.dc.html](source/SidebarNewCalm.dc.html) | 248×936 |
| The new sidebar, Configuration | [SidebarNewConfig.png](screens/SidebarNewConfig.png) | [SidebarNewConfig.dc.html](source/SidebarNewConfig.dc.html) | 248×936 |
| The new sidebar, Settings | [SidebarNewSettings.png](screens/SidebarNewSettings.png) | [SidebarNewSettings.dc.html](source/SidebarNewSettings.dc.html) | 248×936 |
| The new sidebar, collapsed | [SidebarNewNarrow.png](screens/SidebarNewNarrow.png) | [SidebarNewNarrow.dc.html](source/SidebarNewNarrow.dc.html) | 64×936 |
| Hosts with the new sidebar | [HostsNewSidebar.png](screens/HostsNewSidebar.png) | [HostsNewSidebar.dc.html](source/HostsNewSidebar.dc.html) | 1280×1040 |
| Hosts with the new sidebar, Day shift | [HostsNewSidebarLight.png](screens/HostsNewSidebarLight.png) | [HostsNewSidebarLight.dc.html](source/HostsNewSidebarLight.dc.html) | 1280×1040 |
| Hosts, the new sidebar collapsed | [HostsNewSidebarNarrow.png](screens/HostsNewSidebarNarrow.png) | [HostsNewSidebarNarrow.dc.html](source/HostsNewSidebarNarrow.dc.html) | 1280×1040 |
| The icon set | [IconSet.png](screens/IconSet.png) | [IconSet.dc.html](source/IconSet.dc.html) | 1120×588 |

### The Run window

Planned (125), not built yet.

| Screen | Picture | Source | Size |
|---|---|---|---|
| The Run window on the Hosts page | [RunNew.png](screens/RunNew.png) | [RunNew.dc.html](source/RunNew.dc.html) | 1280×1040 |
| The Run window on the Hosts page, Day shift | [RunNewLight.png](screens/RunNewLight.png) | [RunNewLight.dc.html](source/RunNewLight.dc.html) | 1280×1040 |
| Just opened | [RunPanel.png](screens/RunPanel.png) | [RunPanel.dc.html](source/RunPanel.dc.html) | 640×1040 |
| A command typed, a rule asks for approval | [RunPanelReady.png](screens/RunPanelReady.png) | [RunPanelReady.dc.html](source/RunPanelReady.dc.html) | 640×1040 |
| Choosing the hosts | [RunPanelHosts.png](screens/RunPanelHosts.png) | [RunPanelHosts.dc.html](source/RunPanelHosts.dc.html) | 640×1040 |
| From a template, the options open | [RunPanelTemplate.png](screens/RunPanelTemplate.png) | [RunPanelTemplate.dc.html](source/RunPanelTemplate.dc.html) | 640×1040 |
| Waiting for approval | [RunPanelWaiting.png](screens/RunPanelWaiting.png) | [RunPanelWaiting.dc.html](source/RunPanelWaiting.dc.html) | 640×1040 |
| Running | [RunPanelLive.png](screens/RunPanelLive.png) | [RunPanelLive.dc.html](source/RunPanelLive.dc.html) | 640×1040 |
| Done | [RunPanelDone.png](screens/RunPanelDone.png) | [RunPanelDone.dc.html](source/RunPanelDone.dc.html) | 640×1040 |
| You may run: asking is your choice | [RunPanelFree.png](screens/RunPanelFree.png) | [RunPanelFree.dc.html](source/RunPanelFree.dc.html) | 640×1040 |
| The full message behind the (i) | [RunPanelInfo.png](screens/RunPanelInfo.png) | [RunPanelInfo.dc.html](source/RunPanelInfo.dc.html) | 640×1040 |
| You choose to ask | [RunPanelAsk.png](screens/RunPanelAsk.png) | [RunPanelAsk.dc.html](source/RunPanelAsk.dc.html) | 640×1040 |
| Waiting, because you asked | [RunPanelAsked.png](screens/RunPanelAsked.png) | [RunPanelAsked.dc.html](source/RunPanelAsked.dc.html) | 640×1040 |
| A reader: the button asks (125.5) | [RunPanelReader.png](screens/RunPanelReader.png) | [RunPanelReader.dc.html](source/RunPanelReader.dc.html) | 640×1040 |
| A reader: why you have to ask (125.5) | [RunPanelReaderInfo.png](screens/RunPanelReaderInfo.png) | [RunPanelReaderInfo.dc.html](source/RunPanelReaderInfo.dc.html) | 640×1040 |
| A reader waits for an owner (125.5) | [RunPanelReaderWait.png](screens/RunPanelReaderWait.png) | [RunPanelReaderWait.dc.html](source/RunPanelReaderWait.dc.html) | 640×1040 |
| A rule asks, but you are the only owner | [RunPanelAlone.png](screens/RunPanelAlone.png) | [RunPanelAlone.dc.html](source/RunPanelAlone.dc.html) | 640×1040 |
