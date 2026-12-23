# ADR-113: The web UI has one menu on the left and a top bar of one row, and "protected" is shown by a lock

**Status:** Proposed 2026-12-23 (drafted by AI for the owner, who chose the direction the same day).
**Date:** 2026-12-23
**Decides:** the app frame of the web UI, again
**Amends:** ADR-103 (§1: the tabs and the sidebar per tab give way to one menu; §2: a protected environment is not a "needs you" state)
**Builds on:** ADR-103, ADR-104

## Context

- The frame has two menus: tabs under the top bar (`web/src/components/Frame.tsx`) and a sidebar for each tab (`web/src/components/Sidebar.tsx`). Together the bar and the tabs take about 104 px on every page.
- The row of tabs has no room to grow: every further area would add a tab, and a workspace picker (ADR-104) needs the top row too.
- Yellow means "waits on a person" (ADR-103 §2). The design also used a yellow dot for a protected environment, which waits on nobody.
- ADR-103 rejected one grouped menu as "long, and mixes everyday pages with settings".
- Rundeck, Vercel and Terraform Enterprise have each moved from tabs or several bars towards one menu on the left.

## Decision

### 1. Top bar

One row of 56 px: logo, environment, search (⌘K), **Run**, the "Needs you" bell, a gear for **Settings**, the account. There are no tabs. A workspace picker, when there are several workspaces (ADR-104), sits between the logo and the environment.

### 2. One menu

- The menu lists **Home**, **Hosts**, **Runs** and **Approvals**, then the groups **Automation** and **Configuration**. It lists only pages that exist, so Home appears when the page does.
- A group opens and closes. The group of the current page is open; on a page outside every group, Automation is. What a person opened is remembered in this browser. A closed group shows the number that waits inside it.
- A new area is a new group, never a tab.
- **Settings** is not in the menu. The gear leads to it and is lit there. On its pages the menu lists only the pages of Settings, with "Back to Hosts" at the top. Who may see and change Settings does not change (ADR-103 §1).
- Collapsed, the menu shows icons. A group's icon opens the group's first page; its other pages are in ⌘K and in a small menu on the icon.
- Addresses of pages do not change.

### 3. Phone

Up to 720 px wide the same menu opens from a button at the top left, with the account and the gear at its bottom. There is no bar at the bottom of the screen.

### 4. Protected environments

A protected environment has a lock, not a yellow dot. The other colour roles of ADR-103 §2 stand.

## Consequences

- One place to look for a page, and pages gain the height of the row of tabs.
- With its groups closed the menu is short, and Settings is not mixed with everyday pages. This answers the reason ADR-103 gave.
- A page in a closed group takes two clicks instead of one.
- On a phone every page takes one more tap than from a column of icons, and the page gets the full width.
- Until the frame is built, the app keeps the tabs and sidebars of ADR-103.

## Alternatives considered

- **Keep the tabs and the sidebars:** two menus, and the row of tabs fills up as areas are added.
- **Settings at the bottom of the menu:** the owner found that it looks wrong there and gets lost.
- **A bar at the bottom on a phone:** a second menu to keep in step, and it would lie on the buttons at the bottom of a page, such as "Approve run".
