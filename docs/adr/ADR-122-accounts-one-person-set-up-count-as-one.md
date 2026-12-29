# ADR-122: For an approval, accounts that one person set up in the last 7 days count as one person

**Status:** Accepted 2026-12-25 (owner), as proposed. Built: the server keeps who set up whom and refuses in all four places (roadmap 148.6, 148.7), and the web UI and the CLI show the reason (148.8). Proposed 2026-12-24, after the owner decided D30.
**Date:** 2026-12-24
**Decides:** who may approve while accounts are new (D30, phase M1 of the [product vision](../product/product-vision.md)). The separate approver role of D30 is phase M4 and not part of this ADR
**Amends:** ADR-066 (§3: a different account is not enough while one of the two is new)
**Builds on:** ADR-060, ADR-066, ADR-078, ADR-085, ADR-088, ADR-121
**Amended by:** [ADR-123](ADR-123-second-factor-and-fresh-codes-for-owners.md) (2026-12-25, built 2026-12-26): §1: the only owner may confirm the change of an account they set up

## Context

- A change that waits must be approved by an account other than the one that asked for it. Four places check this: runs and configuration applies (`decideApproval`), rollouts (`decideRollout`), workflow runs (`decideWorkflowRun`) and enforcement (`ApproveConfigEnforcement`). All compare user IDs and nothing else.
- An owner adds an account and gets its activation link. An owner can also make any account an owner. So one person can hold two accounts within minutes, and approve with the second.
- D30 says that an account the requester added or promoted waits 7 days before it may approve that person's changes, except on the first day of a new server. Taken word for word, this leaves three ways around it, each as quick as the first. Anna is the only real person here:

| Way | What Anna does | D30 as worded |
|---|---|---|
| The one D30 names | Adds Ben, makes him an owner, asks as Anna, approves as Ben | refused |
| Turned round | Adds Ben as an operator, asks as Ben, approves as Anna | allowed |
| Two new accounts | Adds Ben and Cleo, makes Cleo an owner, asks as Ben, approves as Cleo | allowed |
| One step further | Makes Ben an owner; Ben adds Cleo and makes her an owner; asks as Anna, approves as Cleo | allowed |

- A membership stores its role and when it began, but not who gave it. The audit trail has that, but it can be pruned and its details are text for people, so it is not a base for a permission.
- `workspaces.created_at` is a constant from the first migration, so it does not say when a server was set up. Account rows are never deleted, so the oldest one does.
- An owner cannot set another person's password, so an older account cannot be taken over that way. The exception is an account that was never activated: an owner can give out a new activation link for it, and use the link themselves (found while building 148.7).

## Decision

### 1. One rule for all four places

A **grant** is written when an account is added or invited, when its workspace role is raised, and when an owner gives out a new activation link for an account that is not activated yet. It holds the account, who did it and when. An invited account gets it when the invitation is accepted, not when it is sent.

For each of the two accounts, follow the grants of the last 7 days back: who added or raised it, who added or raised that person, and so on. If both trails, each starting with the account itself, share an account, the two count as one person and the approval is refused. This refuses all four rows of the table.

The requester is the one each place uses today: who started the run or apply (for a schedule, its owner), who started or last resumed the rollout or workflow run, and who last changed the assignment.

### 2. What stays allowed

- Any owner outside the trail may approve at once.
- Rejecting never waits. It starts nothing.
- An approval that was given stays valid when somebody's role changes later, under the rules that exist today.

### 3. The wait is 7 days and not a setting

A setting could be put to zero by the person it should stop. The refusal is a 403 that says who set up which account, and from which day this owner may approve.

### 4. The first day of a new server does not count

A grant made within 24 hours after the oldest account of the server was created is ignored for good, so the people set up on the first day never wait for each other.

### 5. Storage

A new table, `member_grants`, keeps for each account and granter the latest time. It is written in the same transaction as the change. Rows stay when a member is removed; otherwise removing the account in the middle would cut the trail.

### 6. Upgrade

Accounts that exist at the upgrade have no grants and do not wait. The rule starts with the first account added or raised after it.

## Consequences

- One person needs a week, and leaves an account in the member list for all of it, to approve their own change. This makes the way around slow and visible, not impossible.
- **The cost:** an owner cannot approve the changes of an operator they added in the last 7 days. With a second, unconnected owner nothing stops. On a server with one owner nobody can approve that operator's changes until the week is over. The server's administrator can switch approval off with a restart.
- Two real people whom the same owner added in one week also wait before one approves the other's changes. An owner outside the trail can approve for them.
- Raising an operator to owner starts the wait again, for changes by the person who raised them.
- Not covered: two real people who agree with each other, two accounts set up on the first day, and an account older than a week. Not covered either is the author of a configuration revision or run template when somebody else starts it.
- Roles in one environment give no right to approve today, so they write no grant. M4 adds that right and must write one.
- The rule needs tests for the four rows above in all four places, on SQLite and PostgreSQL.

## Alternatives considered

- **D30 word for word:** stops only the first row. The second row is easier than the first, because it needs no new owner.
- **D30 and the last row, but not the second and third:** an owner could approve the changes of an operator they added today, which helps a server with one owner. That is the same act as the second row, and the server cannot tell the two apart.
- **A new account may approve nothing for 7 days:** simpler and needs no trail, but it also stops approvals for unrelated people, and does not stop the second row.
- **Read the audit trail:** no new table, but a prune would silently end the wait.
- **Two approvers for every change:** one person can make three accounts as fast as two.

## Open questions

None. Answered on 2026-12-25:

1. Is the wider rule in §1 right, with the cost for a server with one owner? **Yes.** Without it, "one person cannot be both" is not true.
2. Does a new activation link count as setting up the account? **Yes** (added to §1). Otherwise an owner could take over an account that somebody else added over a week ago and that was never activated, and approve with no wait.
