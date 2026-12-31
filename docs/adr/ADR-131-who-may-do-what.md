# ADR-131: The three roles stay, a role in one environment covers all the work there, and everybody can see who may do what

**Status:** Accepted 2026-12-26 (owner), as proposed that day. §2 was tried on two real servers. Nothing is built yet.
**Date:** 2026-12-26
**Decides:** how rights go on after ADR-111 and ADR-112
**Amends:** ADR-076 (§7: who may publish), ADR-078 (§3: planning and applying with a role in one environment), ADR-106 (§3: who reads a template in full), ADR-111 (§4: the same rule for plans, applies and output), ADR-112 (§3: plans, applies and rollouts follow the environments)
**Amended by:** [ADR-139](ADR-139-a-reader-asks-an-owner-starts.md) (2026-12-31, proposed, not accepted yet): §2, people read the command of what they asked for
**Builds on:** ADR-066, ADR-079, ADR-094, ADR-102, ADR-115, ADR-122, ADR-128, ADR-130, ADR-132

## Context

- There are three roles: owner, operator and reader. On top, a person can have a role in one environment, and the higher one counts there (ADR-111). The owner asked whether that is enough, or whether Machinarchy needs free roles as Kubernetes has them.
- On 2026-12-26 a person who is a reader, and operator in staging, was tried on 0.60.0 with two real servers, one in staging and one in production:

| In staging, this person | Today |
|---|---|
| runs a command | Yes, but does not see what it printed |
| runs a template from the terminal | No. The CLI reads it first, and that is refused |
| makes a configuration, or publishes a new version of one | No |
| puts an existing configuration on the servers (an assignment) | Yes |
| plans it, sees what would change, applies it, pauses it, goes back | No |
| switches it to `enforce` | Yes. A minute later the file on the server had changed, and the person never saw a plan |
| asks what they may do | `whoami` says "reader" |
| opens the web UI | The buttons are off: "Your role can look but not run" |

- So the careful way is closed and the automatic one is open. ADR-112 §3 left plans and applies at the workspace role, and the user guide calls that "not covered yet". That output needs the workspace role too is only in the code (`mayShowOutput` in `internal/service/operation_scope.go`).
- Who may do what can be looked up nowhere. `machinarchy members` shows owners the roles, and the page Members (ADR-130) has one short line for each. What a role means in full is spread over the threat model, several ADRs and tests.

## Decision

### 1. The three roles stay

- Owner, operator and reader keep their meaning. There are no free roles, no rights on a single configuration or template, and nothing that takes a right away.
- A small fixed role is added only where a right has to stand alone. It needs one sentence that explains it, and an ADR. Two are planned: a person who approves and runs nothing (stage M4 of the product vision), and a token that can only import (ADR-128 §7).

### 2. Operator in one environment means operator there

| What | Where the operator role is needed |
|---|---|
| Save, change, pause and delete an assignment, promote to it, go back, plan, apply, roll out | In every environment its hosts are in (ADR-112 §2 stays for whoever saved it last, except for pausing and resuming: there they need the role too, unless the rule matches no host; a rule that cannot be resolved takes the role in the workspace) |
| See what a plan would change. Read the command and the output of a run, and export it | In every environment of its hosts. When a host is gone: in the workspace |
| Make a configuration, check it, publish a new version | In one environment at least |
| Read the text of a configuration (ADR-132 §4), and a template or a workflow in full | In one environment at least |
| Delete a configuration. Make, change and delete templates, workflows, groups and relationships between hosts | In the workspace |

- **Publishing is open because it changes no server.** An assignment uses a version by its number. It moves only when somebody with rights there moves it (ADR-076, rule 3), so production stays on its version.
- **Templates and workflows are different.** A run without a number takes the newest version. A new one would reach production with the next run of a colleague, so they stay with people who are operators everywhere.
- When a right is missing in one environment, the whole action is refused and the answer names it, as for runs (ADR-111 §4).
- Nothing changes for secrets, also in a configuration that refers to one (ADR-079 §2), access entries, approvals, members, policies and settings: they stay with owners. An API token that is limited to some environments gets nothing new (ADR-112).

### 3. People see their own rights

- `GET /api/v1/me` also has the roles in single environments. `whoami` says "reader, and operator in staging".
- In the web UI a button is on when the person may do it in one environment at least. The server decides for the hosts that are chosen, as today.
- A refusal says what is missing and who can help: "This needs the operator role. You are a reader, and operator in staging. An owner can change that." Today it is "permission denied", with a hint about API tokens.

### 4. Who may do what, in one place

On the page **Members**, and in the terminal:

```sh
machinarchy rights                    # what may I do, and where
machinarchy rights --env production   # who may do what in production (for owners)
machinarchy rights dev                # one person or token (for owners)
```

- Owners see all people and API tokens, and for each environment the role that counts and where it comes from. Everybody else sees their own line.
- Below it stands what each role may do, in about 15 plain lines.
- These lines come from the server, from one list in the code. Each line names the routes it stands for, and the authorization test fails when a line says something else than the server does. So the page cannot be wrong for long.
- It only shows. Roles are given where they are given today.

### 5. Teams come later, with the company sign-in

- A team will be a group that the sign-in of the company sends (ADR-115 ignores groups until then). It gets roles as a person does, the highest one counts, and the page says which team it comes from. Machinarchy keeps no second list of teams.
- It is built after the company sign-in, and when somebody needs it. Until then an owner gives the roles one by one.

## Consequences

- A developer can bring a change to staging from the first line to the server, and sees every step. This was tried on the same two servers with a throwaway change. Publishing, assigning, planning, seeing the difference, applying and going back worked in staging. In production, assigning, planning, applying and going back were refused, each with the name of the environment, and a new version of the configuration that production uses moved nothing there.
- **People with a role in one environment can do more after the upgrade.** They also see what commands printed there, and that can hold secrets. The upgrade notes say so and name `machinarchy members`, which shows who that is.
- Somebody with rights in staging can publish a bad version of a configuration that production uses too. Nothing moves by itself, and whoever moves production sees who published it and what changed (`configs diff`).
- A template for staging alone still needs somebody who is an operator everywhere.
- The tests that state today's rule change with it: `internal/bootstrap/environment_matrix_test.go`, and three in `internal/service`.
- Not covered: rights on a single configuration, group or template, and a role that takes something away.

## Alternatives considered

- **Free roles, as in Kubernetes:** they fit every case. But somebody has to write and check them, and when several overlap, nobody can quickly say who may do something. ADR-111 rejected them for teams of 2 to 20 people, and that has not changed.
- **Changes by a pull request that CI imports, and nothing else:** nothing to build, and it stays possible (ADR-128). But it leaves out everybody without Git and CI.
- **Templates too:** possible as soon as a run always names the version it uses.
- **Output only for operators of the whole workspace, as today:** fewer people see it. But whoever may run a command there can print the same.
- **Teams inside Machinarchy now:** a second list of people beside the one of the company, which gets old.

## Open questions

None. Answered by the owner on 2026-12-26, as recommended:

1. May a person with rights in staging also read what the commands of others printed there? **Yes.** They can run the same command, and without it they could not help when the run of a colleague fails.
