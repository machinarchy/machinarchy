# Web UI design (exported copy)

A snapshot of the [Machinarchy web UI design file](https://claude.ai/artifact/6Ri8aQroe6pYaAfRWGbVJ9), so that the web UI can be built and checked against it without opening the design file.

- **Exported:** 2026-12-31, design version `1798726012-24aa`, 248 screens. New are the 22 on the page "Imports and files" (importing a file, one import, files), `RightsRoles`, `RightsOwn`, `PhoneRightsOwn`, `SettingsWorkspace`, `SettingsServer`, `PhoneAccount`, `FactorOff`, `FactorOn`, `LastSignIn`, `LastSignInFailed`, `RunPanelCode`, `RunPanelRefused` and `ApprovalPrepare`. Drawn again from the app: the Run window as far as it is built, two-factor sign-in, signing in, `Account`, `Members`, the page of a host, and a run that waits. The export before was `1798249529-02b5` of 2026-12-26.
- **Source of truth:** the design file. This folder is a copy of it.

## Rules

- **Never edit files here by hand.** Change the design file, then export it again. A new export replaces the whole folder, so the Git diff shows what changed in the design.
- **Never import anything from here into `web/`.** The sources are a reference to read, not code to run. Colours, type and spacing come from [`docs/brand/tokens.css`](../brand/tokens.css); Rivet, the empty state, the spinner and lamps come from [`docs/brand/components/`](../brand/components/README.md).
- The data in the screens (hosts, people, runs) is sample data. Build the layout and the words around it, not the numbers.
- If the app has to differ from a screen (the API cannot do something, a screen is wrong), say so in the plan and the changelog, and ask the owner whether to change the design.

## What is here

- `screens/`: a picture of each screen. Pictures are scaled: a 1280 px screen is 916 px wide here (about 0.72); a tall one is scaled to fit. Read sizes from the source, not from the picture.
- `source/`: each screen's source (`.dc.html`): exact texts, sizes, spacing, token names and which states a screen shows. `TopBar.dc.html` and `SidebarNew.dc.html` are the shared top bar and section sidebar; other screens include them with `<dc-import name="TopBar" …>` and `<dc-import name="SidebarNew" active="…">`, and the props say which item, counts, environment and footer state are shown. `<x-import component-from-global-scope="Machinarchy.X">` is a component from `docs/brand/components/`. `canvas.json` lists every screen with its title and page.
- `assets/`: the logo marks and Rivet pictures the sources use (the same drawings as `docs/brand/assets/`). The top bar, sign-in, invite and phone screens use the small mark (32 px and below); the loading screen uses the full mark.

## How to check a screen

1. Open the screen's picture and source below.
2. Run the app with data that matches the screen's state (empty, loading, error, a few hosts…), at 1280 px wide, in the same theme.
3. Take a screenshot and put it beside the picture. List every difference: layout, words, which buttons exist and which is the main (orange) one, colours used for the wrong job, missing states, icons.
4. Fix them, or write down why one stays different. A screen is done when the list is empty or every item has a reason.

## Which screen is for which stage

- **A dashed chip with a CLI command** (`ConfigRevisions`, `AssignmentRO`, `PlansApplies`, `ApplyResult`, `RolloutsList`, `WorkflowsList`, `Templates`, `SchedulesRO`) stands where the app had no button when the screen was drawn. Where the app has a button now (configurations, assignments and plans: 99.4 to 99.6), keep the button.
- `Rollout`, `Compliance`, `Workflows` and `Groups` show some buttons that the app does not have. Use them for layout and words; build a button only when a step in the plan says so.
- **Drawn from the app.** Since 2026-12-25 the screens of the first visit (`FirstRun` and the ones beside it, `Words`), of adding a host, `NotFound`, `PageBroken`, what is new after an update (`WhatsNew`, `PhoneWhatsNew`: 138.2), `ReportProblem` (138.5), the phone (`PhoneRuns`, `PhoneRunPage`, `PhoneApprove`, `PhonePlan`, `PhoneList`), a plan on 50 hosts (`PlanMany`), the empty pages (`RunsEmpty` and the others) the page of a run (`Live` and the nine beside it, `RunRetry` included), the page of a host (`HostDetail`, `HostCollect`, `HostProblem`, `PhoneHost`, `PhoneHostProblem`: 112), `Members` and the four beside it, and the page a link opens (`Invite`, `InviteUsed`, `PhoneInvite`) are taken from the running app, so they match it. To change one, change the app, then draw it again. Since 2026-12-31 also everything named under **Exported** above, from 0.65.0 with the imports, files and rights of phase 156.
- **Where a screen is right and the app is not yet** (156.10): `PhoneMembers` shows the whole role in its list, which the app cuts after three letters; `FactorConfirm` and `OnlyOwner` leave room between the field of the code and the line under it.
- **Imports and files** (157.10, 159.5): `Imports` and the 21 beside it. The import, its mistakes and the numbers are sample data; the words come from the app. The other canvas, "Machinarchy: imports, rights and files", holds the ideas they were chosen from, option B for the rights among them; it is not exported.
- **Add a host has two forms.** The page (`AddHostSteps` and the five beside it) is for the first host and for the agent (100.4, ADR-108): the first-visit guide, "No hosts yet" and "Install an agent" open it. The short dialog (`AddHost`, `AddHostNewKey`) is for more SSH hosts: the Hosts page's "Add host" opens it. In both, a key that is there is picked and a new one is made in the same place.
- **Two-factor sign-in** (ADR-123): built (104.3b, 104.6, 104.7) and drawn from the app: `FactorOff`, `FactorSetup`, `FactorCodes`, `FactorOn`, `SignInCode`, `SignInCodeWrong`, `SignInRecovery`, `PhoneSignInCode`, `FactorConfirm`, `FactorNeeded` and `OnlyOwner`. The picture to scan, the key and the codes are samples. The app asks for the password before it shows the picture, because the server gives the key only for the right password.
- **The frame of every screen is partly ahead of the app.** The app has the one menu and the one-row top bar without tabs (126.3, ADR-113: `SidebarNew` with its four small pictures, `TopBar`), and the environment menu (126.4: `EnvMenu`, without "Add an environment" until 127.4). The search window before anything is typed (126.5) and the phone form (126.6) are built too.
  - `SidebarNew` is one component: `active`, `open`, `collapsed`, `calm`, `server` and `rivet` give every form. `built` shows the menu as the app has it today (no Home, nothing that is running, only the settings pages that exist); the screens drawn on 2026-12-31 use it. `active="fresh"` is a new server with nothing to count.
  - The group of the page is open; without one, Automation is. Settings is the gear in the top bar (`settings` lights it); on its pages the menu lists only them, with a way back. List only pages that exist: until they are built, Workspace and Server instead of the six in the picture.
  - "Recently opened" (124.3) is in the search window now, not in the menu: `PaletteEmpty`, 126.5.
  - Leave out **Home** until 119.5 builds that page.
  - "Running now" names the program once the list sends it (119.1); until then it names the kind of run and the number of hosts, as the bell does.
  - The yellow numbers on Assignments and Configuration are sample data: show one only when the server gives the count.
- **On a phone** (126.6): `PhoneBar` is the top bar, and its `open` gives the menu, Settings, the environments and the search; `PhoneHosts` has the page under it. The menu is `SidebarNew` with `phone`: the same list, rows of 44 px, and at the bottom the account and the gear. `PhoneApprove` has the new bar too. The pages under it (119.9, built 2026-12-25): each row of a table is a card (`PhoneList`), the long lists of runs and plans are shorter ones (`PhoneRuns`), the output of a run opens under its host (`PhoneRunPage`), and the decision on a run stays at the bottom of the screen (`PhoneApprove`).
- **Environments.** `EnvMenu` and `EnvMenuLight`: 126.4. `Environments` and the seven around it: 127.4, after the ADR of 127.1; one component, its `view` gives the others. The lock means that the server's "protected" is on. `Workspaces` shows where the workspace picker goes (ADR-104); nothing of it is planned.
- **A plan** (119.9, built 2026-12-25): `PlanMany` and `PhonePlan` show what would change as one row for each change with the hosts it is for. `Plan` shows what is still to come around it: the counts, the lines of a file, the choice of a rollout.
- **The Run window** (125).
  - Built (125.2, 125.1, 156.5) and drawn from the app: `RunNew`, `RunNewLight`, `RunPanelHosts`, `RunPanelTemplate`, `RunPanelCareful`, `RunPanelReady`, `RunPanelAsk`, `RunPanelInfo`, `RunPanelCode`, `RunPanelAlone`, `RunPanelRefused`, `PhoneRun`, `PhoneRunHosts` and `PhoneRunReady`.
  - Built (125.3), drawn before it was built: `RunPanelWaiting`, `RunPanelLive`, `RunPanelDone`, `RunPanelFailed`, `RunPanelFailedLight`, `RunPanelMixed`, `RunPanelNoStart`, `RunPanelRetry`, `PhoneRunLive` and `PhoneRunFailed`. They come from one component, `RunPanel`: its `view` gives them, and five more forms without a picture: `free`, `asked`, `reader`, `reader-wait` and `told`. Take only what happens after the button from it; for the rest the pictures above count.
  - `RunPanelCareful`: 136.1. The list of commands and the texts are in `internal/cli/commands/shared/caution.json`. It blocks nothing and never says that other commands are safe.
  - `RunPanelReaderInfo` and the view `reader-wait` wait for the ADR of 125.5. Until it is accepted a reader gets no button, as today.
  - Not drawn: the typed name of a protected environment (it stays in the foot, above the approval box).
- **Other planned screens.** Build each with its step in `.plan/PLAN.md`:
  - `Catalog` and the five around it: 116.5, after the ADR of 116.1. The pictures show all 20 commands of the plan; 116.3 builds 5. `Catalog` is one component, its `view` gives `CatalogMine`, `CatalogAdd` and `TemplatesEmpty` (nothing of your own yet); `PhoneCatalog` and `PhoneCatalogAdd` are the same for a phone. That a built-in command can be run without a copy is a proposal for the ADR.
  - `GetCli` and the eight around it: built 2026-12-26 (130.2). `GetCliPanel` is the window, its `view` gives the others, also two that have no picture (`nocopy`, `noversion`). The links to it on `AccountMenu`, `SignIn` and `SchedulesRO` belong to the same step.
    - **Download** comes first (owner, 2026-12-26). The button is a plain link to the file on GitHub, so the page itself asks GitHub for nothing. A browser cannot tell every processor: the usual one is offered, the other is one press away. The switch beside it gives one command for `curl`, or for PowerShell on Windows (`GetCliCurl`).
    - The command after a download takes the newest file in Downloads, also `name (1)` and the `name.dms` of Safari, compares it with the checksums of the release, and only then puts it in place. The commands were run on Linux, the ones for PowerShell with PowerShell 7 on Linux; macOS and Windows have not been tried yet.
    - 0.55.0 is sample data: the window shows the version of the server.
  - `HostEdit` and the eight around it: 106.6, after the ADR of 106.4. `HostEditPanel` is the window, its `view` gives the others; its button **Edit** on the page of a host belongs to the same step.
  - `HostsSelectAll`: 119.9, built 2026-12-25. The box in the table head selects every host the filter matches, also those not shown, and has a third look for "some". The Run button counts only the hosts that can run.
  - `Rules` and the eleven around it: 149.6, after the ADR of 149.1 is accepted. Until then they are a proposal. `Rules` is one component, its `view` gives the others. The page is in the settings (the gear), below Members.
    - "What would happen?" asks the same function as the submission (149.4), so both always give the same answer. A change on the page counts only after **Check and publish**; until then the server uses the old revision.
    - Proposed for the ADR: a rule has a name, so that a waiting change can say which one holds it; commands are written like in the allow list (`{unit}`, `{any}`); the first rules come from three ready sets; before publishing, the page says how many changes of the last 30 days would have waited; it warns when a rule needs more owners than can say yes. One finding from trying it out: when a shell counts as every command, a rule that refuses `mkfs` would refuse every `sh -c`; on the page such a script waits for one owner, who sees all of it.
    - Not drawn, because the ADR has to decide it first: rules about who asks, rules for tasks that only look, approvers who are no owners (150), and a fresh code for looser rules (`FactorConfirm` would open after **Publish**). Who may read the rules is open too; `RulesOperator` shows an operator.
  - `StopRuns`, `StopRunsOn`, `StopRunsApprovals`, `StopRunsAllow`, `PhoneStopRuns` and `PhoneStopRunsOn`: 134.9, after ADR-127 is accepted. Until then they are a proposal. The line stands above every page, and `stopped` on `TopBar`, `PhoneBar` and `SidebarNew` dims **Run** and hides what is running. Stopping asks one question; allowing again says first what starts by itself. The field for the code waits for 104.3b.
  - `Messages`, `MessagesFirst`, `MessagesSetup`, `MessagesTested`, `MessagesRefused`, `MessagesFailing`, `MessagesLight`, `PhoneMessages`, `PhoneMessage` and `RunPanelTold`: 109, once its decision is written and accepted. Until then they are a proposal.
    - One address for the whole workspace, kept secret after it is saved. It can be turned on when a test has arrived.
    - The message names who asks, the program, how many hosts, the environment and until when. Arguments, output and the reason are not in it: they stay on the server, behind the link.
    - Its body is JSON with `text`. By their documentation Slack, Mattermost and Google Chat take that as it is, and Discord at the same address with `/slack` at the end (read on 2026-12-26, not tried). A program of your own checks the signature.
  - `Home`, `HomeCalm`: 119.5, after the ADR of 119.3 is accepted. Until then they are drafts.
- **The account menu and the bell** (`AccountMenu`: 122.1; `Inbox`, `InboxEmpty`: 122.2).
  - The controls come from [`docs/brand/components/`](../brand/components/README.md): `Menu`, `Segmented` for the theme, `Switch` for Quiet mode.
  - The command and the person's name in the approval rows wait for 119.1, because the list does not send them yet; until then a row names the kind of run and the number of hosts. A row opens the place where the thing is fixed; nothing is approved from the bell, because the exact command is not in sight there.
- **Settings:** the app has three pages: `SettingsWorkspace`, `Members` and `SettingsServer`, drawn from the app. `Settings`, `Agents`, `Access`, `Audit` and `Environments` are plans; use them for layout and words.

## Screens

"Planned" means that the app does not have it yet.

### Start

| Screen | Picture | Source | Size |
|---|---|---|---|
| Starting up | [AppLoading.png](screens/AppLoading.png) | [AppLoading.dc.html](source/AppLoading.dc.html) | 1280×1040 |
| Server not reachable | [ServerDown.png](screens/ServerDown.png) | [ServerDown.dc.html](source/ServerDown.dc.html) | 1280×1040 |
| Signing in | [SignIn.png](screens/SignIn.png) | [SignIn.dc.html](source/SignIn.dc.html) | 1280×1040 |
| After signing in: the time before this one | [LastSignIn.png](screens/LastSignIn.png) | [LastSignIn.dc.html](source/LastSignIn.dc.html) | 1280×1156 |
| Somebody tried to sign in to your account | [LastSignInFailed.png](screens/LastSignInFailed.png) | [LastSignInFailed.dc.html](source/LastSignInFailed.dc.html) | 1280×1156 |
| The page a link opens | [Invite.png](screens/Invite.png) | [Invite.dc.html](source/Invite.dc.html) | 1280×1040 |
| A link that was used or is too old | [InviteUsed.png](screens/InviteUsed.png) | [InviteUsed.dc.html](source/InviteUsed.dc.html) | 1280×1040 |
| On a phone | [PhoneInvite.png](screens/PhoneInvite.png) | [PhoneInvite.dc.html](source/PhoneInvite.dc.html) | 390×844 |
| Get the CLI: a click on macOS | [GetCli.png](screens/GetCli.png) | [GetCli.dc.html](source/GetCli.dc.html) | 1280×1040 |
| Get the CLI, Day shift | [GetCliLight.png](screens/GetCliLight.png) | [GetCliLight.dc.html](source/GetCliLight.dc.html) | 1280×1040 |
| Linux | [GetCliLinux.png](screens/GetCliLinux.png) | [GetCliLinux.dc.html](source/GetCliLinux.dc.html) | 664×865 |
| Windows | [GetCliWindows.png](screens/GetCliWindows.png) | [GetCliWindows.dc.html](source/GetCliWindows.dc.html) | 664×902 |
| The other way: curl | [GetCliCurl.png](screens/GetCliCurl.png) | [GetCliCurl.dc.html](source/GetCliCurl.dc.html) | 664×846 |
| The download has started, the command is copied | [GetCliCopied.png](screens/GetCliCopied.png) | [GetCliCopied.dc.html](source/GetCliCopied.dc.html) | 664×886 |
| A development server has no release | [GetCliDev.png](screens/GetCliDev.png) | [GetCliDev.dc.html](source/GetCliDev.dc.html) | 664×556 |
| On a phone: open it on a computer | [PhoneGetCli.png](screens/PhoneGetCli.png) | [PhoneGetCli.dc.html](source/PhoneGetCli.dc.html) | 390×844 |
| The window | [GetCliPanel.png](screens/GetCliPanel.png) | [GetCliPanel.dc.html](source/GetCliPanel.dc.html) | 600×822 |
| Welcome | [FirstRun.png](screens/FirstRun.png) | [FirstRun.dc.html](source/FirstRun.dc.html) | 1280×1040 |
| Half way | [FirstRunGoing.png](screens/FirstRunGoing.png) | [FirstRunGoing.dc.html](source/FirstRunGoing.dc.html) | 1280×1040 |
| The first check passed | [FirstSuccess.png](screens/FirstSuccess.png) | [FirstSuccess.dc.html](source/FirstSuccess.dc.html) | 1280×1083 |
| Welcome, Day shift | [FirstRunLight.png](screens/FirstRunLight.png) | [FirstRunLight.dc.html](source/FirstRunLight.dc.html) | 1280×1040 |
| The words used here | [Words.png](screens/Words.png) | [Words.dc.html](source/Words.dc.html) | 1280×1369 |
| On a phone, the whole page | [PhoneStart.png](screens/PhoneStart.png) | [PhoneStart.dc.html](source/PhoneStart.dc.html) | 390×1345 |
| No key yet: Machinarchy makes one | [AddHostStepsNewKey.png](screens/AddHostStepsNewKey.png) | [AddHostStepsNewKey.dc.html](source/AddHostStepsNewKey.dc.html) | 1280×1040 |
| Or a key you already have | [AddHostKeyOwn.png](screens/AddHostKeyOwn.png) | [AddHostKeyOwn.dc.html](source/AddHostKeyOwn.dc.html) | 1280×1040 |
| The key is made: put it on the machine | [AddHostKeyMade.png](screens/AddHostKeyMade.png) | [AddHostKeyMade.dc.html](source/AddHostKeyMade.dc.html) | 1280×1040 |
| A key is picked: ready to add | [AddHostSteps.png](screens/AddHostSteps.png) | [AddHostSteps.dc.html](source/AddHostSteps.dc.html) | 1280×1040 |
| Added: compare its own key once | [AddHostCheck.png](screens/AddHostCheck.png) | [AddHostCheck.dc.html](source/AddHostCheck.dc.html) | 1280×1040 |
| With an agent | [AddHostStepsAgent.png](screens/AddHostStepsAgent.png) | [AddHostStepsAgent.dc.html](source/AddHostStepsAgent.dc.html) | 1280×1040 |
| On a phone, the whole page | [PhoneAddHost.png](screens/PhoneAddHost.png) | [PhoneAddHost.dc.html](source/PhoneAddHost.dc.html) | 390×1858 |

### Hosts

| Screen | Picture | Source | Size |
|---|---|---|---|
| Hosts | [Main.png](screens/Main.png) | [Main.dc.html](source/Main.dc.html) | 1280×1040 |
| Hosts, Day shift | [MainLight.png](screens/MainLight.png) | [MainLight.dc.html](source/MainLight.dc.html) | 1280×1040 |
| Hosts, sidebar collapsed | [MainCollapsed.png](screens/MainCollapsed.png) | [MainCollapsed.dc.html](source/MainCollapsed.dc.html) | 1280×1040 |
| Hosts, all selected | [HostsSelectAll.png](screens/HostsSelectAll.png) | [HostsSelectAll.dc.html](source/HostsSelectAll.dc.html) | 1280×1080 |
| Hosts, loading | [HostsLoading.png](screens/HostsLoading.png) | [HostsLoading.dc.html](source/HostsLoading.dc.html) | 1280×1040 |
| Hosts, none yet | [HostsEmpty.png](screens/HostsEmpty.png) | [HostsEmpty.dc.html](source/HostsEmpty.dc.html) | 1280×1040 |
| Hosts, the filter matches nothing | [HostsNoMatch.png](screens/HostsNoMatch.png) | [HostsNoMatch.dc.html](source/HostsNoMatch.dc.html) | 1280×1040 |
| A host, loading | [HostLoading.png](screens/HostLoading.png) | [HostLoading.dc.html](source/HostLoading.dc.html) | 1280×1040 |
| A host, failed to load | [HostError.png](screens/HostError.png) | [HostError.dc.html](source/HostError.dc.html) | 1280×1040 |
| Edit a host: a wrong address | [HostEdit.png](screens/HostEdit.png) | [HostEdit.dc.html](source/HostEdit.dc.html) | 1280×1240 |
| Just opened | [HostEditStart.png](screens/HostEditStart.png) | [HostEditStart.dc.html](source/HostEditStart.dc.html) | 624×600 |
| Saved, and checking the new address | [HostEditCheck.png](screens/HostEditCheck.png) | [HostEditCheck.dc.html](source/HostEditCheck.dc.html) | 624×450 |
| Another environment, one more tag | [HostEditMove.png](screens/HostEditMove.png) | [HostEditMove.dc.html](source/HostEditMove.dc.html) | 624×936 |
| An operator: address and access are locked | [HostEditOperator.png](screens/HostEditOperator.png) | [HostEditOperator.dc.html](source/HostEditOperator.dc.html) | 624×640 |
| Somebody was faster | [HostEditStale.png](screens/HostEditStale.png) | [HostEditStale.dc.html](source/HostEditStale.dc.html) | 624×712 |
| A host with an agent | [HostEditAgent.png](screens/HostEditAgent.png) | [HostEditAgent.dc.html](source/HostEditAgent.dc.html) | 624×520 |
| On a phone | [HostEditPhone.png](screens/HostEditPhone.png) | [HostEditPhone.dc.html](source/HostEditPhone.dc.html) | 390×844 |
| The window | [HostEditPanel.png](screens/HostEditPanel.png) | [HostEditPanel.dc.html](source/HostEditPanel.dc.html) | 560×530 |
| Add another host, with a key that is there | [AddHost.png](screens/AddHost.png) | [AddHost.dc.html](source/AddHost.dc.html) | 1280×1040 |
| A new key, from the same window | [AddHostNewKey.png](screens/AddHostNewKey.png) | [AddHostNewKey.dc.html](source/AddHostNewKey.dc.html) | 1280×1040 |
| Check a host key | [TrustKey.png](screens/TrustKey.png) | [TrustKey.dc.html](source/TrustKey.dc.html) | 1280×1040 |
| A host | [HostDetail.png](screens/HostDetail.png) | [HostDetail.dc.html](source/HostDetail.dc.html) | 1280×1117 |
| A host that needs help | [HostProblem.png](screens/HostProblem.png) | [HostProblem.dc.html](source/HostProblem.dc.html) | 1280×1040 |
| Its details, asked again | [HostCollect.png](screens/HostCollect.png) | [HostCollect.dc.html](source/HostCollect.dc.html) | 1280×1117 |

### Run window

| Screen | Picture | Source | Size |
|---|---|---|---|
| The Run window: your last commands, templates, and a few that only look | [RunNew.png](screens/RunNew.png) | [RunNew.dc.html](source/RunNew.dc.html) | 1280×1132 |
| Day shift | [RunNewLight.png](screens/RunNewLight.png) | [RunNewLight.dc.html](source/RunNewLight.dc.html) | 1280×1132 |
| Where: search, tags, and who can't run now | [RunPanelHosts.png](screens/RunPanelHosts.png) | [RunPanelHosts.dc.html](source/RunPanelHosts.dc.html) | 640×1040 |
| A template, and how it runs | [RunPanelTemplate.png](screens/RunPanelTemplate.png) | [RunPanelTemplate.dc.html](source/RunPanelTemplate.dc.html) | 640×1040 |
| A command that needs care | [RunPanelCareful.png](screens/RunPanelCareful.png) | [RunPanelCareful.dc.html](source/RunPanelCareful.dc.html) | 640×1040 |
| A rule asks for a second person | [RunPanelReady.png](screens/RunPanelReady.png) | [RunPanelReady.dc.html](source/RunPanelReady.dc.html) | 640×1040 |
| You ask for approval yourself | [RunPanelAsk.png](screens/RunPanelAsk.png) | [RunPanelAsk.dc.html](source/RunPanelAsk.dc.html) | 640×1040 |
| What the (i) says | [RunPanelInfo.png](screens/RunPanelInfo.png) | [RunPanelInfo.dc.html](source/RunPanelInfo.dc.html) | 640×1040 |
| The only owner, with a code | [RunPanelCode.png](screens/RunPanelCode.png) | [RunPanelCode.dc.html](source/RunPanelCode.dc.html) | 640×1040 |
| Nobody else can say yes | [RunPanelAlone.png](screens/RunPanelAlone.png) | [RunPanelAlone.dc.html](source/RunPanelAlone.dc.html) | 640×1040 |
| This server does not allow the program | [RunPanelRefused.png](screens/RunPanelRefused.png) | [RunPanelRefused.dc.html](source/RunPanelRefused.dc.html) | 640×1040 |
| The same window, for what is planned | [RunPanel.png](screens/RunPanel.png) | [RunPanel.dc.html](source/RunPanel.dc.html) | 640×1040 |
| Waiting for approval | [RunPanelWaiting.png](screens/RunPanelWaiting.png) | [RunPanelWaiting.dc.html](source/RunPanelWaiting.dc.html) | 640×1040 |
| Running | [RunPanelLive.png](screens/RunPanelLive.png) | [RunPanelLive.dc.html](source/RunPanelLive.dc.html) | 640×1040 |
| Done | [RunPanelDone.png](screens/RunPanelDone.png) | [RunPanelDone.dc.html](source/RunPanelDone.dc.html) | 640×1040 |
| One host failed | [RunPanelFailed.png](screens/RunPanelFailed.png) | [RunPanelFailed.dc.html](source/RunPanelFailed.dc.html) | 640×1040 |
| Different problems at once | [RunPanelMixed.png](screens/RunPanelMixed.png) | [RunPanelMixed.dc.html](source/RunPanelMixed.dc.html) | 640×1040 |
| Nothing started | [RunPanelNoStart.png](screens/RunPanelNoStart.png) | [RunPanelNoStart.dc.html](source/RunPanelNoStart.dc.html) | 640×1040 |
| One host failed, Day shift | [RunPanelFailedLight.png](screens/RunPanelFailedLight.png) | [RunPanelFailedLight.dc.html](source/RunPanelFailedLight.dc.html) | 640×1040 |
| Retry: the same window, filled in | [RunPanelRetry.png](screens/RunPanelRetry.png) | [RunPanelRetry.dc.html](source/RunPanelRetry.dc.html) | 640×1040 |
| You may only look. The button asks | [RunPanelReaderInfo.png](screens/RunPanelReaderInfo.png) | [RunPanelReaderInfo.dc.html](source/RunPanelReaderInfo.dc.html) | 640×1040 |

### Runs and approvals

| Screen | Picture | Source | Size |
|---|---|---|---|
| Runs | [Runs.png](screens/Runs.png) | [Runs.dc.html](source/Runs.dc.html) | 1280×1040 |
| Runs, nothing yet | [RunsEmpty.png](screens/RunsEmpty.png) | [RunsEmpty.dc.html](source/RunsEmpty.dc.html) | 1280×1040 |
| Approvals, every kind | [ApprovalsAll.png](screens/ApprovalsAll.png) | [ApprovalsAll.dc.html](source/ApprovalsAll.dc.html) | 1280×1780 |
| A run waits for you | [Approvals.png](screens/Approvals.png) | [Approvals.dc.html](source/Approvals.dc.html) | 1280×1040 |
| Approvals, nothing waiting | [ApprovalsEmpty.png](screens/ApprovalsEmpty.png) | [ApprovalsEmpty.dc.html](source/ApprovalsEmpty.dc.html) | 1280×1040 |
| Preparing hosts: every line that would be allowed | [ApprovalPrepare.png](screens/ApprovalPrepare.png) | [ApprovalPrepare.dc.html](source/ApprovalPrepare.dc.html) | 1280×1040 |
| Approving | [PhoneApprove.png](screens/PhoneApprove.png) | [PhoneApprove.dc.html](source/PhoneApprove.dc.html) | 390×844 |
| Stop new runs | [StopRuns.png](screens/StopRuns.png) | [StopRuns.dc.html](source/StopRuns.dc.html) | 1280×1040 |
| While they are stopped | [StopRunsOn.png](screens/StopRunsOn.png) | [StopRunsOn.dc.html](source/StopRunsOn.dc.html) | 1280×1040 |
| Approvals meanwhile | [StopRunsApprovals.png](screens/StopRunsApprovals.png) | [StopRunsApprovals.dc.html](source/StopRunsApprovals.dc.html) | 1280×1040 |
| Allow new runs again | [StopRunsAllow.png](screens/StopRunsAllow.png) | [StopRunsAllow.dc.html](source/StopRunsAllow.dc.html) | 1280×1040 |
| Stop, on a phone | [PhoneStopRuns.png](screens/PhoneStopRuns.png) | [PhoneStopRuns.dc.html](source/PhoneStopRuns.dc.html) | 390×887 |
| What an operator sees | [PhoneStopRunsOn.png](screens/PhoneStopRunsOn.png) | [PhoneStopRunsOn.dc.html](source/PhoneStopRunsOn.dc.html) | 390×975 |
| One host failed: it opens on it | [Live.png](screens/Live.png) | [Live.dc.html](source/Live.dc.html) | 1280×1040 |
| 50 hosts: the same results are one row | [LiveMany.png](screens/LiveMany.png) | [LiveMany.dc.html](source/LiveMany.dc.html) | 1280×1040 |
| Still running | [LiveGoing.png](screens/LiveGoing.png) | [LiveGoing.dc.html](source/LiveGoing.dc.html) | 1280×1040 |
| The details of a host | [LiveFacts.png](screens/LiveFacts.png) | [LiveFacts.dc.html](source/LiveFacts.dc.html) | 1280×1040 |
| One host failed, Day shift | [LiveLight.png](screens/LiveLight.png) | [LiveLight.dc.html](source/LiveLight.dc.html) | 1280×1040 |
| On a phone | [PhoneRunPage.png](screens/PhoneRunPage.png) | [PhoneRunPage.dc.html](source/PhoneRunPage.dc.html) | 390×987 |
| A run that waits | [RunWaiting.png](screens/RunWaiting.png) | [RunWaiting.dc.html](source/RunWaiting.dc.html) | 1280×1040 |
| Rejected, or nobody decided | [RunRejected.png](screens/RunRejected.png) | [RunRejected.dc.html](source/RunRejected.dc.html) | 1280×1040 |
| Retry failed hosts | [RetryFailed.png](screens/RetryFailed.png) | [RetryFailed.dc.html](source/RetryFailed.dc.html) | 1280×1040 |
| A retry, and output that was cut | [RunRetry.png](screens/RunRetry.png) | [RunRetry.dc.html](source/RunRetry.dc.html) | 1280×1040 |

### Automation

| Screen | Picture | Source | Size |
|---|---|---|---|
| Templates | [Templates.png](screens/Templates.png) | [Templates.dc.html](source/Templates.dc.html) | 1280×1040 |
| Workflows | [WorkflowsList.png](screens/WorkflowsList.png) | [WorkflowsList.dc.html](source/WorkflowsList.dc.html) | 1280×1040 |
| A workflow run | [Workflows.png](screens/Workflows.png) | [Workflows.dc.html](source/Workflows.dc.html) | 1280×1040 |
| Schedules | [SchedulesRO.png](screens/SchedulesRO.png) | [SchedulesRO.dc.html](source/SchedulesRO.dc.html) | 1280×1040 |
| Groups and relationships | [Groups.png](screens/Groups.png) | [Groups.dc.html](source/Groups.dc.html) | 1280×1040 |
| Built-in | [Catalog.png](screens/Catalog.png) | [Catalog.dc.html](source/Catalog.dc.html) | 1280×1840 |
| Copy one and edit it | [CatalogAdd.png](screens/CatalogAdd.png) | [CatalogAdd.dc.html](source/CatalogAdd.dc.html) | 1280×1840 |
| Mine | [CatalogMine.png](screens/CatalogMine.png) | [CatalogMine.dc.html](source/CatalogMine.dc.html) | 1280×1040 |
| Mine, nothing yet | [TemplatesEmpty.png](screens/TemplatesEmpty.png) | [TemplatesEmpty.dc.html](source/TemplatesEmpty.dc.html) | 1280×1040 |
| On a phone | [PhoneCatalog.png](screens/PhoneCatalog.png) | [PhoneCatalog.dc.html](source/PhoneCatalog.dc.html) | 390×844 |
| On a phone, copy and edit | [PhoneCatalogAdd.png](screens/PhoneCatalogAdd.png) | [PhoneCatalogAdd.dc.html](source/PhoneCatalogAdd.dc.html) | 390×844 |
| Workflows, nothing yet | [WorkflowsEmpty.png](screens/WorkflowsEmpty.png) | [WorkflowsEmpty.dc.html](source/WorkflowsEmpty.dc.html) | 1280×1040 |
| Schedules, nothing yet | [SchedulesEmpty.png](screens/SchedulesEmpty.png) | [SchedulesEmpty.dc.html](source/SchedulesEmpty.dc.html) | 1280×1040 |
| Groups, nothing yet | [GroupsEmpty.png](screens/GroupsEmpty.png) | [GroupsEmpty.dc.html](source/GroupsEmpty.dc.html) | 1280×1040 |

### Configuration

| Screen | Picture | Source | Size |
|---|---|---|---|
| Configurations | [Configs.png](screens/Configs.png) | [Configs.dc.html](source/Configs.dc.html) | 1280×1040 |
| Configurations, nothing yet | [ConfigsEmpty.png](screens/ConfigsEmpty.png) | [ConfigsEmpty.dc.html](source/ConfigsEmpty.dc.html) | 1280×1040 |
| Revisions and compare | [ConfigRevisions.png](screens/ConfigRevisions.png) | [ConfigRevisions.dc.html](source/ConfigRevisions.dc.html) | 1280×1040 |
| Assignments and drift | [Assignments.png](screens/Assignments.png) | [Assignments.dc.html](source/Assignments.dc.html) | 1280×1040 |
| One assignment | [AssignmentRO.png](screens/AssignmentRO.png) | [AssignmentRO.dc.html](source/AssignmentRO.dc.html) | 1280×1040 |
| Plans and applies | [PlansApplies.png](screens/PlansApplies.png) | [PlansApplies.dc.html](source/PlansApplies.dc.html) | 1280×1040 |
| A plan | [Plan.png](screens/Plan.png) | [Plan.dc.html](source/Plan.dc.html) | 1280×1040 |
| An apply, one host failed | [ApplyResult.png](screens/ApplyResult.png) | [ApplyResult.dc.html](source/ApplyResult.dc.html) | 1280×1040 |
| Rollouts | [RolloutsList.png](screens/RolloutsList.png) | [RolloutsList.dc.html](source/RolloutsList.dc.html) | 1280×1040 |
| A rollout in batches | [Rollout.png](screens/Rollout.png) | [Rollout.dc.html](source/Rollout.dc.html) | 1280×1040 |
| Policies and compliance | [Compliance.png](screens/Compliance.png) | [Compliance.dc.html](source/Compliance.dc.html) | 1280×1040 |
| A plan on 50 hosts, built | [PlanMany.png](screens/PlanMany.png) | [PlanMany.dc.html](source/PlanMany.dc.html) | 1280×1040 |
| Assignments, nothing yet | [AssignmentsEmpty.png](screens/AssignmentsEmpty.png) | [AssignmentsEmpty.dc.html](source/AssignmentsEmpty.dc.html) | 1280×1040 |
| Plans, nothing yet | [PlansEmpty.png](screens/PlansEmpty.png) | [PlansEmpty.dc.html](source/PlansEmpty.dc.html) | 1280×1040 |
| Rollouts, nothing yet | [RolloutsEmpty.png](screens/RolloutsEmpty.png) | [RolloutsEmpty.dc.html](source/RolloutsEmpty.dc.html) | 1280×1040 |
| Policies, nothing yet | [PoliciesEmpty.png](screens/PoliciesEmpty.png) | [PoliciesEmpty.dc.html](source/PoliciesEmpty.dc.html) | 1280×1040 |

### Imports and files

| Screen | Picture | Source | Size |
|---|---|---|---|
| Imports | [Imports.png](screens/Imports.png) | [Imports.dc.html](source/Imports.dc.html) | 1280×1040 |
| No imports yet | [ImportsEmpty.png](screens/ImportsEmpty.png) | [ImportsEmpty.dc.html](source/ImportsEmpty.dc.html) | 1280×1040 |
| Choose a file: one that it names is missing | [ImportFile.png](screens/ImportFile.png) | [ImportFile.dc.html](source/ImportFile.dc.html) | 1280×1040 |
| Something is wrong in the file | [ImportMistakes.png](screens/ImportMistakes.png) | [ImportMistakes.dc.html](source/ImportMistakes.dc.html) | 1280×1045 |
| The list, before anything is saved | [ImportList.png](screens/ImportList.png) | [ImportList.dc.html](source/ImportList.dc.html) | 1280×1040 |
| The list, day shift | [ImportListLight.png](screens/ImportListLight.png) | [ImportListLight.dc.html](source/ImportListLight.dc.html) | 1280×1040 |
| Saved, and what is left to do | [ImportSaved.png](screens/ImportSaved.png) | [ImportSaved.dc.html](source/ImportSaved.dc.html) | 1280×1040 |
| One import: its numbers and its things | [ImportPage.png](screens/ImportPage.png) | [ImportPage.dc.html](source/ImportPage.dc.html) | 1280×1040 |
| One number, with its file | [ImportNumber.png](screens/ImportNumber.png) | [ImportNumber.dc.html](source/ImportNumber.dc.html) | 1280×1040 |
| Going back to an earlier number | [ImportBack.png](screens/ImportBack.png) | [ImportBack.dc.html](source/ImportBack.dc.html) | 1280×1040 |
| Taking an import back | [ImportRemove.png](screens/ImportRemove.png) | [ImportRemove.dc.html](source/ImportRemove.dc.html) | 1280×1040 |
| A configuration says which import it is from | [ConfigImport.png](screens/ConfigImport.png) | [ConfigImport.dc.html](source/ConfigImport.dc.html) | 1280×1040 |
| Files: every file a configuration names | [Files.png](screens/Files.png) | [Files.dc.html](source/Files.dc.html) | 1280×1040 |
| One file | [FilePage.png](screens/FilePage.png) | [FilePage.dc.html](source/FilePage.dc.html) | 1280×1040 |
| One file, day shift | [FilePageLight.png](screens/FilePageLight.png) | [FilePageLight.dc.html](source/FilePageLight.dc.html) | 1280×1040 |
| One file, for a reader | [FileReader.png](screens/FileReader.png) | [FileReader.dc.html](source/FileReader.dc.html) | 1280×1040 |
| Imports | [PhoneImports.png](screens/PhoneImports.png) | [PhoneImports.dc.html](source/PhoneImports.dc.html) | 390×844 |
| Choose a file | [PhoneImportFile.png](screens/PhoneImportFile.png) | [PhoneImportFile.dc.html](source/PhoneImportFile.dc.html) | 390×1116 |
| The list | [PhoneImportList.png](screens/PhoneImportList.png) | [PhoneImportList.dc.html](source/PhoneImportList.dc.html) | 390×855 |
| One import | [PhoneImportPage.png](screens/PhoneImportPage.png) | [PhoneImportPage.dc.html](source/PhoneImportPage.dc.html) | 390×949 |
| Files | [PhoneFiles.png](screens/PhoneFiles.png) | [PhoneFiles.dc.html](source/PhoneFiles.dc.html) | 390×844 |
| One file | [PhoneFilePage.png](screens/PhoneFilePage.png) | [PhoneFilePage.dc.html](source/PhoneFilePage.dc.html) | 390×1034 |

### Environments (planned)

| Screen | Picture | Source | Size |
|---|---|---|---|
| The environment menu | [EnvMenu.png](screens/EnvMenu.png) | [EnvMenu.dc.html](source/EnvMenu.dc.html) | 1280×1040 |
| The environment menu, Day shift | [EnvMenuLight.png](screens/EnvMenuLight.png) | [EnvMenuLight.dc.html](source/EnvMenuLight.dc.html) | 1280×1040 |
| Later: several workspaces | [Workspaces.png](screens/Workspaces.png) | [Workspaces.dc.html](source/Workspaces.dc.html) | 1280×1040 |
| Environments | [Environments.png](screens/Environments.png) | [Environments.dc.html](source/Environments.dc.html) | 1280×1040 |
| Add an environment | [EnvironmentsAdd.png](screens/EnvironmentsAdd.png) | [EnvironmentsAdd.dc.html](source/EnvironmentsAdd.dc.html) | 1280×1040 |
| Edit: rename one | [EnvironmentsEdit.png](screens/EnvironmentsEdit.png) | [EnvironmentsEdit.dc.html](source/EnvironmentsEdit.dc.html) | 1280×1040 |
| Edit: turn the protection off | [EnvironmentsOff.png](screens/EnvironmentsOff.png) | [EnvironmentsOff.dc.html](source/EnvironmentsOff.dc.html) | 1280×1040 |
| Edit: the default one keeps its name | [EnvironmentsDefault.png](screens/EnvironmentsDefault.png) | [EnvironmentsDefault.dc.html](source/EnvironmentsDefault.dc.html) | 1280×1040 |
| Delete an empty one | [EnvironmentsDelete.png](screens/EnvironmentsDelete.png) | [EnvironmentsDelete.dc.html](source/EnvironmentsDelete.dc.html) | 1280×1040 |
| It still has hosts, so it stays | [EnvironmentsInUse.png](screens/EnvironmentsInUse.png) | [EnvironmentsInUse.dc.html](source/EnvironmentsInUse.dc.html) | 1280×1040 |
| A reader can only look | [EnvironmentsReader.png](screens/EnvironmentsReader.png) | [EnvironmentsReader.dc.html](source/EnvironmentsReader.dc.html) | 1280×1040 |

### Approval rules (planned)

| Screen | Picture | Source | Size |
|---|---|---|---|
| The rules, and what would happen | [Rules.png](screens/Rules.png) | [Rules.dc.html](source/Rules.dc.html) | 1280×1040 |
| The same, Day shift | [RulesLight.png](screens/RulesLight.png) | [RulesLight.dc.html](source/RulesLight.dc.html) | 1280×1040 |
| No rules yet: three ways to start | [RulesFirst.png](screens/RulesFirst.png) | [RulesFirst.dc.html](source/RulesFirst.dc.html) | 1280×1040 |
| An operator can only look | [RulesOperator.png](screens/RulesOperator.png) | [RulesOperator.dc.html](source/RulesOperator.dc.html) | 1280×1040 |
| On a phone | [PhoneRules.png](screens/PhoneRules.png) | [PhoneRules.dc.html](source/PhoneRules.dc.html) | 390×1450 |
| Add a rule | [RulesAdd.png](screens/RulesAdd.png) | [RulesAdd.dc.html](source/RulesAdd.dc.html) | 1280×1040 |
| Change a rule | [RulesEdit.png](screens/RulesEdit.png) | [RulesEdit.dc.html](source/RulesEdit.dc.html) | 1280×1040 |
| More people than there are | [RulesFew.png](screens/RulesFew.png) | [RulesFew.dc.html](source/RulesFew.dc.html) | 1280×1040 |
| Changed, but not published yet | [RulesDraft.png](screens/RulesDraft.png) | [RulesDraft.dc.html](source/RulesDraft.dc.html) | 1280×1040 |
| What it means, before it counts | [RulesReview.png](screens/RulesReview.png) | [RulesReview.dc.html](source/RulesReview.dc.html) | 1280×1040 |
| Older rules | [RulesHistory.png](screens/RulesHistory.png) | [RulesHistory.dc.html](source/RulesHistory.dc.html) | 1280×1040 |
| The rules cannot be read | [RulesBroken.png](screens/RulesBroken.png) | [RulesBroken.dc.html](source/RulesBroken.dc.html) | 1280×1040 |

### Settings and account

| Screen | Picture | Source | Size |
|---|---|---|---|
| Members, and who may do what | [Members.png](screens/Members.png) | [Members.dc.html](source/Members.dc.html) | 1280×1040 |
| What each role may do, unfolded | [RightsRoles.png](screens/RightsRoles.png) | [RightsRoles.dc.html](source/RightsRoles.dc.html) | 1280×1421 |
| The link, shown once | [MembersLink.png](screens/MembersLink.png) | [MembersLink.dc.html](source/MembersLink.dc.html) | 1280×1040 |
| A new role is asked back first | [MembersRole.png](screens/MembersRole.png) | [MembersRole.dc.html](source/MembersRole.dc.html) | 1280×1040 |
| Removing somebody | [MembersRemove.png](screens/MembersRemove.png) | [MembersRemove.dc.html](source/MembersRemove.dc.html) | 1280×1040 |
| Everybody else: their own rights | [RightsOwn.png](screens/RightsOwn.png) | [RightsOwn.dc.html](source/RightsOwn.dc.html) | 1280×1040 |
| Not an owner | [NoAccess.png](screens/NoAccess.png) | [NoAccess.dc.html](source/NoAccess.dc.html) | 1280×1040 |
| On a phone, the whole page | [PhoneMembers.png](screens/PhoneMembers.png) | [PhoneMembers.dc.html](source/PhoneMembers.dc.html) | 390×1968 |
| Everybody else: their own rights | [PhoneRightsOwn.png](screens/PhoneRightsOwn.png) | [PhoneRightsOwn.dc.html](source/PhoneRightsOwn.dc.html) | 390×896 |
| Workspace | [SettingsWorkspace.png](screens/SettingsWorkspace.png) | [SettingsWorkspace.dc.html](source/SettingsWorkspace.dc.html) | 1280×1040 |
| Server | [SettingsServer.png](screens/SettingsServer.png) | [SettingsServer.dc.html](source/SettingsServer.dc.html) | 1280×1040 |
| Your account | [Account.png](screens/Account.png) | [Account.dc.html](source/Account.dc.html) | 1280×1040 |
| Your account | [PhoneAccount.png](screens/PhoneAccount.png) | [PhoneAccount.dc.html](source/PhoneAccount.dc.html) | 390×1502 |
| Turning it on: your password first | [FactorOff.png](screens/FactorOff.png) | [FactorOff.dc.html](source/FactorOff.dc.html) | 1280×1040 |
| Scan it, and check that it works | [FactorSetup.png](screens/FactorSetup.png) | [FactorSetup.dc.html](source/FactorSetup.dc.html) | 1280×1040 |
| The recovery codes, shown once | [FactorCodes.png](screens/FactorCodes.png) | [FactorCodes.dc.html](source/FactorCodes.dc.html) | 1280×1040 |
| Two-factor sign-in is on | [FactorOn.png](screens/FactorOn.png) | [FactorOn.dc.html](source/FactorOn.dc.html) | 1280×1040 |
| The code from the phone | [SignInCode.png](screens/SignInCode.png) | [SignInCode.dc.html](source/SignInCode.dc.html) | 1280×1040 |
| A wrong code | [SignInCodeWrong.png](screens/SignInCodeWrong.png) | [SignInCodeWrong.dc.html](source/SignInCodeWrong.dc.html) | 1280×1040 |
| Without the phone | [SignInRecovery.png](screens/SignInRecovery.png) | [SignInRecovery.dc.html](source/SignInRecovery.dc.html) | 1280×1040 |
| The code from the phone | [PhoneSignInCode.png](screens/PhoneSignInCode.png) | [PhoneSignInCode.dc.html](source/PhoneSignInCode.dc.html) | 390×844 |
| A new owner: with a fresh code | [FactorConfirm.png](screens/FactorConfirm.png) | [FactorConfirm.dc.html](source/FactorConfirm.dc.html) | 1280×1040 |
| No second factor yet | [FactorNeeded.png](screens/FactorNeeded.png) | [FactorNeeded.dc.html](source/FactorNeeded.dc.html) | 1280×1040 |
| The only owner confirms with a fresh code | [OnlyOwner.png](screens/OnlyOwner.png) | [OnlyOwner.dc.html](source/OnlyOwner.dc.html) | 1280×1040 |
| Nobody is told yet | [MessagesFirst.png](screens/MessagesFirst.png) | [MessagesFirst.dc.html](source/MessagesFirst.dc.html) | 1280×1040 |
| Where to, and when | [MessagesSetup.png](screens/MessagesSetup.png) | [MessagesSetup.dc.html](source/MessagesSetup.dc.html) | 1280×1040 |
| The test arrived | [MessagesTested.png](screens/MessagesTested.png) | [MessagesTested.dc.html](source/MessagesTested.dc.html) | 1280×1040 |
| The test did not arrive | [MessagesRefused.png](screens/MessagesRefused.png) | [MessagesRefused.dc.html](source/MessagesRefused.dc.html) | 1280×1040 |
| On | [Messages.png](screens/Messages.png) | [Messages.dc.html](source/Messages.dc.html) | 1280×1040 |
| It stopped working | [MessagesFailing.png](screens/MessagesFailing.png) | [MessagesFailing.dc.html](source/MessagesFailing.dc.html) | 1280×1040 |
| On, Day shift | [MessagesLight.png](screens/MessagesLight.png) | [MessagesLight.dc.html](source/MessagesLight.dc.html) | 1280×1040 |
| On a phone, the whole page | [PhoneMessages.png](screens/PhoneMessages.png) | [PhoneMessages.dc.html](source/PhoneMessages.dc.html) | 390×1280 |
| The message, on the phone of an owner | [PhoneMessage.png](screens/PhoneMessage.png) | [PhoneMessage.dc.html](source/PhoneMessage.dc.html) | 390×844 |
| The Run window says who was told | [RunPanelTold.png](screens/RunPanelTold.png) | [RunPanelTold.dc.html](source/RunPanelTold.dc.html) | 640×1040 |
| Settings of the server | [Settings.png](screens/Settings.png) | [Settings.dc.html](source/Settings.dc.html) | 1280×1040 |
| Agents | [Agents.png](screens/Agents.png) | [Agents.dc.html](source/Agents.dc.html) | 1280×1040 |
| SSH access and secrets | [Access.png](screens/Access.png) | [Access.dc.html](source/Access.dc.html) | 1280×1040 |
| Audit log | [Audit.png](screens/Audit.png) | [Audit.dc.html](source/Audit.dc.html) | 1280×1040 |

### Home (planned)

| Screen | Picture | Source | Size |
|---|---|---|---|
| Home | [Home.png](screens/Home.png) | [Home.dc.html](source/Home.dc.html) | 1280×1120 |
| Home on a good day | [HomeCalm.png](screens/HomeCalm.png) | [HomeCalm.dc.html](source/HomeCalm.dc.html) | 1280×1040 |

### On a phone

| Screen | Picture | Source | Size |
|---|---|---|---|
| Hosts | [PhoneHosts.png](screens/PhoneHosts.png) | [PhoneHosts.dc.html](source/PhoneHosts.dc.html) | 390×844 |
| The menu, open | [PhoneMenu.png](screens/PhoneMenu.png) | [PhoneMenu.dc.html](source/PhoneMenu.dc.html) | 390×844 |
| Settings, from the gear | [PhoneSettings.png](screens/PhoneSettings.png) | [PhoneSettings.dc.html](source/PhoneSettings.dc.html) | 390×844 |
| The environments | [PhoneEnv.png](screens/PhoneEnv.png) | [PhoneEnv.dc.html](source/PhoneEnv.dc.html) | 390×844 |
| Search, just opened | [PhoneSearch.png](screens/PhoneSearch.png) | [PhoneSearch.dc.html](source/PhoneSearch.dc.html) | 390×844 |
| The menu, Day shift | [PhoneMenuLight.png](screens/PhoneMenuLight.png) | [PhoneMenuLight.dc.html](source/PhoneMenuLight.dc.html) | 390×844 |
| Top bar on a phone | [PhoneBar.png](screens/PhoneBar.png) | [PhoneBar.dc.html](source/PhoneBar.dc.html) | 390×56 |
| The Run window | [PhoneRun.png](screens/PhoneRun.png) | [PhoneRun.dc.html](source/PhoneRun.dc.html) | 390×844 |
| Where: search, and pick | [PhoneRunHosts.png](screens/PhoneRunHosts.png) | [PhoneRunHosts.dc.html](source/PhoneRunHosts.dc.html) | 390×844 |
| Ready to ask | [PhoneRunReady.png](screens/PhoneRunReady.png) | [PhoneRunReady.dc.html](source/PhoneRunReady.dc.html) | 390×844 |
| Running | [PhoneRunLive.png](screens/PhoneRunLive.png) | [PhoneRunLive.dc.html](source/PhoneRunLive.dc.html) | 390×844 |
| One host failed | [PhoneRunFailed.png](screens/PhoneRunFailed.png) | [PhoneRunFailed.dc.html](source/PhoneRunFailed.dc.html) | 390×844 |
| A host | [PhoneHost.png](screens/PhoneHost.png) | [PhoneHost.dc.html](source/PhoneHost.dc.html) | 390×1689 |
| A host that needs help | [PhoneHostProblem.png](screens/PhoneHostProblem.png) | [PhoneHostProblem.dc.html](source/PhoneHostProblem.dc.html) | 390×1163 |
| Runs | [PhoneRuns.png](screens/PhoneRuns.png) | [PhoneRuns.dc.html](source/PhoneRuns.dc.html) | 390×844 |
| A plan | [PhonePlan.png](screens/PhonePlan.png) | [PhonePlan.dc.html](source/PhonePlan.dc.html) | 390×869 |
| Any other list | [PhoneList.png](screens/PhoneList.png) | [PhoneList.dc.html](source/PhoneList.dc.html) | 390×844 |

### Shared parts

| Screen | Picture | Source | Size |
|---|---|---|---|
| Top bar | [TopBar.png](screens/TopBar.png) | [TopBar.dc.html](source/TopBar.dc.html) | 1280×56 |
| The menu | [SidebarNew.png](screens/SidebarNew.png) | [SidebarNew.dc.html](source/SidebarNew.dc.html) | 248×984 |
| On a good day | [SidebarNewCalm.png](screens/SidebarNewCalm.png) | [SidebarNewCalm.dc.html](source/SidebarNewCalm.dc.html) | 248×984 |
| In Configuration | [SidebarNewConfig.png](screens/SidebarNewConfig.png) | [SidebarNewConfig.dc.html](source/SidebarNewConfig.dc.html) | 248×984 |
| In Settings | [SidebarNewSettings.png](screens/SidebarNewSettings.png) | [SidebarNewSettings.dc.html](source/SidebarNewSettings.dc.html) | 248×984 |
| Collapsed | [SidebarNewNarrow.png](screens/SidebarNewNarrow.png) | [SidebarNewNarrow.dc.html](source/SidebarNewNarrow.dc.html) | 64×984 |
| The icon set | [IconSet.png](screens/IconSet.png) | [IconSet.dc.html](source/IconSet.dc.html) | 1120×588 |
| Search, just opened | [PaletteEmpty.png](screens/PaletteEmpty.png) | [PaletteEmpty.dc.html](source/PaletteEmpty.dc.html) | 1280×1040 |
| Search, while typing | [Palette.png](screens/Palette.png) | [Palette.dc.html](source/Palette.dc.html) | 1280×1040 |
| The bell | [Inbox.png](screens/Inbox.png) | [Inbox.dc.html](source/Inbox.dc.html) | 1280×1040 |
| Account menu | [AccountMenu.png](screens/AccountMenu.png) | [AccountMenu.dc.html](source/AccountMenu.dc.html) | 1280×1040 |
| The bell, nothing waiting | [InboxEmpty.png](screens/InboxEmpty.png) | [InboxEmpty.dc.html](source/InboxEmpty.dc.html) | 488×176 |
| What’s new, after an update | [WhatsNew.png](screens/WhatsNew.png) | [WhatsNew.dc.html](source/WhatsNew.dc.html) | 1280×1040 |
| The same on a phone | [PhoneWhatsNew.png](screens/PhoneWhatsNew.png) | [PhoneWhatsNew.dc.html](source/PhoneWhatsNew.dc.html) | 390×844 |
| Report a problem | [ReportProblem.png](screens/ReportProblem.png) | [ReportProblem.dc.html](source/ReportProblem.dc.html) | 1280×1040 |
| Database unreachable | [ServerProblem.png](screens/ServerProblem.png) | [ServerProblem.dc.html](source/ServerProblem.dc.html) | 1280×1040 |
| Page not found | [NotFound.png](screens/NotFound.png) | [NotFound.dc.html](source/NotFound.dc.html) | 1280×1040 |
| A page that stopped working | [PageBroken.png](screens/PageBroken.png) | [PageBroken.dc.html](source/PageBroken.dc.html) | 1280×1040 |
