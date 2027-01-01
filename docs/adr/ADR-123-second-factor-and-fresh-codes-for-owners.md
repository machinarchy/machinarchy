# ADR-123: Owners can add a second factor, and widening what the server may do needs a fresh code

**Status:** Implemented. Accepted 2026-12-25 (owner), as proposed. Built on 2026-12-26: §1 and §2 (roadmap 104.3): setting up, replacing and removing a second factor, recovery codes, the server command, audit and mail; §3 and §4 (104.5): the code at sign-in, its limits, the setting that requires one, and the pages of the web UI (104.6); §5 (104.7): the fresh code, in the server, the CLI and the member dialogs. §6 (104.3b): the only owner confirms, in all four places; since 2026-12-29 the store counts the owners again in the transaction that writes the confirmation. Proposed the same day (roadmap 104.1).
**Date:** 2026-12-25
**Decides:** phase M5 of the [product vision](../product/product-vision.md); the fresh sign-in that ADR-116 and ADR-118 left to this ADR; how a server with one owner gets past an approval
**Amends:** ADR-041 (step-up is a fresh code, for the actions of §5 only; no second person for unrestricted execution), ADR-066 (§3: the only owner may confirm a held change), ADR-122 (§1: the only owner may confirm the change of an account they set up)
**Builds on:** ADR 0003, ADR-060, ADR-115, ADR-116, ADR-118
**Amended by:** [ADR-127](ADR-127-one-switch-stops-new-runs.md) (2026-12-25, proposed): §5, allowing new runs again needs a fresh code too
**Amended by:** [ADR-133](ADR-133-hosts-are-prepared-from-machinarchy.md) (2026-12-26, not built yet): §5 and §6, the only owner may confirm a `hosts prepare` with a fresh code
**Amended by:** [ADR-140](ADR-140-one-webhook-tells-the-team.md) (2027-01-01, not built yet): §5, turning on an address for messages needs a fresh code

## Context

- People sign in with a password and nothing else (`internal/service/auth_service.go`). A session lasts 24 hours by default, counted from the sign-in, used or not. The [threat model](../operator/threat-model.md) says that a stolen owner password is enough to control every host.
- Failed sign-ins are counted for each account and network: after 5 the wait grows, and after 100 on one account within 15 minutes the account waits.
- An owner's session can enable execution, allow every program and widen the SSH network rules at once (`Publish` and `Rollback` in `internal/platform/runtimeconfig/service.go`). ADR-041 asked for a fresh sign-in, and in production for a second person. Neither is built. ADR-116 dropped the second person for the network rules; ADR-118 left the one for execution open.
- API tokens are never owners, and the routes for the runtime configuration, members, secrets and agents refuse them.
- Whoever asked for a change cannot approve it (`ErrSelfApproval`). With one owner nobody else can, so the change expires. ADR-122 adds a second case: that owner cannot approve the changes of an operator they added in the last 7 days.
- Recovery today is another owner. A server whose only owner loses the password has no supported way back (ADR-115).

## Decision

### 1. The second factor is a time-based code (TOTP)

- RFC 6238 as every authenticator app knows it: SHA-1, 6 digits, 30 seconds. The code before and after the current one is accepted too. A code works once for each account; the last used time step is stored.
- Only owners are asked for it. An operator may set one up in advance.
- Setting it up needs the current password and one right code. It ends the account's other sessions. The key is shown once, as text and as a QR code drawn in the browser, and is stored sealed like run output.
- Replacing or removing it needs the password and a code or a recovery code.

### 2. Recovery

- Setting it up shows 10 recovery codes once. Each is random with at least 80 bits, works once, and is stored as a hash. A recovery code signs in and allows a new device. It does not confirm an action of §5.
- Another owner may remove an owner's second factor, with a fresh code of their own. That ends the account's sessions.
- The only owner who lost device and codes uses a command of the server program, run on the server: `machinarchy-monolith reset-second-factor USERNAME` (and the same for `machinarchy-api`). It needs the database and its keys, so whoever can run it controls the server already. There is no route for it.
- Every one of these is audited, and mailed to the owner when mail is set up.

### 3. Who must have one

Nobody is forced by default, so an upgrade locks nobody out. The actions of §5 need a code, so an owner without a second factor cannot do them; the refusal says how to set one up. `MACHINARCHY_OWNER_SECOND_FACTOR=required` asks for more: an owner without one gets a session that can only set it up. Members show who has none, and a new server asks at the first sign-in.

### 4. Signing in

- The code is a field of the same sign-in request. A right password without a code answers 401 with the code `second_factor_required`; the web UI and the CLI then ask and send the request again.
- A wrong code counts as a failed sign-in. On its own the limit of 100 in 15 minutes would be too weak for 6 digits: an attacker who has the password and many addresses would get in with a chance of about 3 % a day. So 10 wrong codes on one account within 24 hours stop codes for that account until the 24 hours are over. Recovery codes still work. Only somebody who has the password or a session can cause this, so it is audited and mailed as "somebody knows your password or uses your session".
- API tokens do not change: no code, never an owner, none of the actions of §5. An owner's script that signs in with a password stops working once that owner has a second factor.
- An owner who signs in through a provider (ADR-115) is not asked at sign-in: that is the provider's part. For §5 they set up a code here as well. Without a local password, setting it up needs a sign-in at the provider in the last 5 minutes.

### 5. A fresh code for one action

The code travels with the request itself, in the header `Machinarchy-Code`. Without it the answer is 403 with the code `fresh_code_required` and nothing has happened, so the client asks and repeats. A code covers one request; there is no period in which a session counts as fresh. Wrong codes count as in §4.

It is needed to:

| Action | Why |
|---|---|
| Enable execution, or allow a program or argument template that was not allowed before | ADR-118 asks for it |
| Widen the SSH network rules | ADR-116 left it open; the same request changes both, and M5 names both |
| Go back to an earlier configuration that does either | It is the same change |
| Give somebody the owner role | Otherwise a stolen session makes itself a second account |
| Remove another owner's second factor | §2 |
| Confirm a held change as the only owner | §6 |

A change of the network rules or the allowed programs counts as narrower only when that is certain: an entry less in an allow list that does not become empty, one more in the deny list, a switch turned off. Everything else needs the code.

The second person that ADR-041 wants before every program is allowed in production is dropped. A server with one owner could never do it. The cost: with several owners, one of them with their device is enough to allow every program.

Not covered in the first version: approving somebody else's change, creating an API token, and three actions ADR-041 names, which are trusting host keys and rotating the encryption or signing key. They are audited, and none of them lifts a limit for everybody.

### 6. A server with one owner

When the workspace has exactly one owner, that owner may **confirm** a held change with a fresh code:

- their own change, in all four places of ADR-122: runs and configuration applies, rollouts, workflow runs, and enforcement. The binding to hosts, arguments, stage or version is the one an approval has today;
- the change of an account they set up in the last 7 days. The only owner could start the same change and confirm it, so refusing this protects nothing.

Limits:

- Never while a second owner exists, and not within 7 days after an owner was removed or lost the role. Otherwise removing the other owner would be a quick way around them. The server stores when that last happened.
- The record says **confirmed**, not approved: "confirmed by the only owner, who also asked for it" or "who added the person who asked on 2 January". History, audit and API show it as a decision of its own, and no rule that asks for a second person accepts it. `ApprovedBySecondPerson` compares user IDs only, so it must learn the difference.
- `hosts prepare` is not covered: it gives root on a host. The ADR for preparing hosts decides that, and may use the same code.

### 7. A session does not end for lack of use

The age limit stays the only one (`MACHINARCHY_SESSION_TTL`). The actions that matter most need a fresh code anyway, and a limit on idle time would write to the database for each session that is in use.

## Consequences

- A stolen password of an owner with a second factor does not sign in. A stolen session cannot widen execution or the network, make an owner, or confirm a change. It can still do everything else an owner may, such as run what is already allowed.
- **Until an owner sets it up, whoever has the password can do that first.** The protection starts with the setup, not with the upgrade.
- A code can be phished: a false page can pass it on within 30 seconds. Security keys resist that and can be added beside codes.
- A server or phone whose clock is wrong by more than about a minute refuses right codes. The refusal of a wrong code names the clock.
- A person who is the only owner can approve their own work after all, with a code. This stops a stolen session and a slip, not the person, and the record says so.
- **A gap for up to 7 days:** when the only owner makes somebody a second owner, confirming ends at once, and ADR-122 lets the new owner approve for the first one only after 7 days. In between nobody can approve changes between these two. Adding the second owner on the first day of a server avoids it.
- Allowing the first program on a new server takes setting up a code first, unless the deployment's settings allow it at the first start.
- New: a table for keys, used steps and recovery codes on both databases, a time on the workspace, one setting, one command, and no new dependency for the codes. Drawing the QR code in the browser may need one.

## Alternatives considered

- **Security keys and passkeys instead of codes:** stronger against phishing, but they need HTTPS with a stable name and a browser, and the CLI has none. Left for later, beside codes.
- **A code by mail:** mail is optional here, and a stolen mailbox often comes with the stolen password.
- **Only a proxy with the company login:** documented today. It protects the page, not the action, and small servers do not have one.
- **A period of 5 or 10 minutes after a code:** fewer prompts, but a stolen session gets the same minutes.
- **A second factor for every owner, forced at the upgrade:** clearer, but it breaks owners' scripts and still lets whoever has the password set it up first.
- **The only owner turns approval off instead of confirming:** possible today with a restart, and worse, because it also stops holding the operators' changes.
- **No confirming, as today:** honest about "a second person", but then approval is useless on every server with one owner.

## Open questions

None. Answered by the owner on 2026-12-25, each as recommended:

1. Is a second factor optional by default, with a setting that requires it, and needed for the actions of §5 in any case? **Yes.**
2. Does widening the SSH network rules need a fresh code too, like widening execution? **Yes.**
3. Is ADR-041's second person before every program is allowed in production dropped, with the fresh code in its place? **Yes.**
4. May the only owner confirm their own held change with a fresh code, in all four places, recorded as "confirmed" and never as "approved"? **Yes.**
5. May the only owner also confirm the changes of an account they added or raised in the last 7 days? **Yes.**
6. Does confirming end as soon as a second owner exists, although the two may then have to wait up to 7 days? **Yes.** The exception would be one more rule to explain, and the wait happens once.
7. Do sessions keep only the age limit, with no end for lack of use? **Yes.**
