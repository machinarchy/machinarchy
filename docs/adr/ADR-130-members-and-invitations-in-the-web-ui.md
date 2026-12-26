# ADR-130: Owners invite people and change their roles in the web UI, and an invited person joins in the browser

**Status:** Accepted 2026-12-26 (owner, who asked for it to be built; drafted by Claude).
**Date:** 2026-12-26
**Decides:** the forms D20 names next: members and invitations
**Amends:** ADR-102 (§2: members may be written from the web UI), ADR-110 (§1: the same, by the rules of its §2 to §5), ADR-060 (§5: the page that opens a link exists now)
**Builds on:** ADR-041, ADR-060, ADR-102, ADR-110, ADR-111, ADR-122, ADR-123

## Context

- ADR-110 §1 wants a decision of its own before the forms of another kind are built. D20 puts members and invitations after Configurations.
- An approval needs a second person (ADR-041, ADR-122). On a new server that person could only be added in the terminal, and could only join there, with `machinarchy login SERVER --invite`. The first approval, which is what the product is for, needed the CLI on two computers.
- The routes exist since ADR-060, with their role checks, one-time tokens and audit events. ADR-060 §5 describes a link with the token behind `#`. It waited for a page to open it.

## Decision

### 1. What an owner does on the page Members

- See who may sign in, with their role, their roles in single environments, and who has not joined yet.
- Add a person as `operator` or `reader` and get a link to hand over. It is shown once.
- Make a new link for somebody who has not joined; the old one stops working.
- Change a role, after a question that says what the new role may do.
- Remove a person, after typing their name, as the CLI asks.
- Take back an invitation that was sent by email, when there is one.

Sending an invitation by email and giving a role in one environment stay in the CLI, and the page names both commands. Email needs a mail server, which most small installations do not have, and roles per environment are for larger ones.

### 2. The rules of ADR-110 hold

The page sends what `machinarchy members` sends, adds no rule, and shows what the server answers. A test per form keeps it that way. The CLI command stays beside it. Only an owner with a login session can use the routes; for everybody else the page says so and asks the server for nothing.

A new person is never invited as `owner` (ADR-060 §3). The page says that this role comes later, in the list, and from which day a new owner may approve (ADR-122).

### 3. The link

`https://SERVER/join#name=NAME&token=TOKEN`, with the address at which the owner has the page open.

- What stands behind `#` is not sent by a browser, so no server, proxy or log gets the token. The page takes it out of the address bar as soon as it has read it. The browser may keep the first address in its history, where it is worth nothing once the link was used.
- The page asks for a password, twice, and for a username when the invitation came by email and has none. It sends the token in a request body to the route the CLI uses, and signs the person in.
- A link that was used, replaced or is too old gets one answer, which does not say which of these it was (ADR-060 §2).
- Somebody who is signed in already is told so, and no second account is made.

The email of `members invite` has the same link on its button. The token and the CLI command stay in the email.

### 4. One new field

A member in `GET /api/v1/members` has `pending: true` until the person has chosen a password. Nothing else in the API changes.

## Consequences

- A team gets from a new server to its first approval without a terminal.
- A link is worth an account until it is used or 24 hours are over: whoever opens it first has it. That was so with the token. The page says it beside the link, and the list shows who has joined.
- A stolen owner session can invite and change roles with fewer steps than before. It could do so through the API already. Every change is in the audit trail, and accounts one person set up do not approve for each other for 7 days (ADR-122). When ADR-123 is built, giving somebody the owner role asks for a fresh code, here as in the CLI.
- The link leads where the owner's browser is. An owner who works on `localhost` makes a link that works only there; the CLI prints the token for that case.

## Alternatives considered

- **The token as a part of the address (`?token=`):** servers and proxies write addresses to their logs.
- **The owner types a first password:** ADR-060 rejected it, because two people then know it.
- **Email only:** it leaves out every installation without a mail server.
- **Owner as a role to invite with:** one form would then make a second owner. The step in between is kept: the person joins first.
- **Everything of `machinarchy members` at once:** roles per environment need the list of environments beside each person, and few servers have more than one.
