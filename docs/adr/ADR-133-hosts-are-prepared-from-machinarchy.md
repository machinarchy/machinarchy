# ADR-133: `hosts prepare` adds the exact lines an assignment needs, shows each host's list before and after, and an owner alone may confirm it with a fresh code

**Status:** Accepted 2026-12-26 (owner), as proposed that day. Built in part: see "Implementation notes".
**Date:** 2026-12-26
**Decides:** phase M6 of the [product vision](../product/product-vision.md); how a server with one owner prepares hosts, which ADR-123 §6 left open
**Amends:** ADR-075 (§4.4: prepare adds to the allow list instead of replacing it), ADR-078 (§2: scope lines may also come from an approved prepare), ADR-123 (§5 and §6: the only owner may confirm a prepare)
**Amended by:** [ADR-135](ADR-135-agents-join-with-one-paste.md) (2026-12-27, §5; built 2026-12-31): §8, hosts with the agent get a command with the lines to paste, without a second owner
**Builds on:** ADR-066, ADR-083, ADR-121, ADR-122, ADR-124, ADR-128, ADR-131

## Context

- A configuration reaches a host only through its root executor service, and only for what `/etc/machinarchy/executor/allow` names. The service (agent v0.12.0, `internal/rootexec`) reads that file again for every task:
  - for `config.observe` and `config.apply` it needs a line with task, type and target, such as `config.apply file /etc/motd`. The bare task name allows nothing;
  - a path that ends in `/` covers everything below it. Any other path, and each package, service, user and group, is one exact name;
  - a file that is missing, larger than 64 KiB, not owned by root, or writable by others allows nothing at all.
- `machinarchy assignments allow-list NAME` prints these lines (`internal/domain/resource/config_allow_list.go`): exact ones, from the version that the assignment uses. Somebody then adds them by hand as root on each host.
- `machinarchy hosts prepare` installs the service over SSH with a second access entry whose login has `sudo`. Today it
  - refuses every `config.*` line and takes bare task names only, at most 32 (`internal/domain/resource/prepare.go`);
  - **replaces** the list on every run. So a run after a key rotation or an update also deletes the lines that were added by hand;
  - writes the new list before the new program and the unit files (`rootScript` in `internal/hostaccess/executor/prepare.go`). On a host that is prepared already, the service runs meanwhile, so a failure in between leaves the new list active;
  - always waits for another owner. The submission, the store, the credential authorizer and the dispatcher each check it, so a server with one owner cannot use it at all;
  - shows the approver the raw input of the task, and not what the host allows already.
- So a configuration does not get onto a fresh server without editing a file there, and for one owner alone nothing in the product helps. The trial for ADR-128 ran into the same wall.
- The allow list is the host's own limit. Whoever holds the controller's signing key is root for what the list names, and for nothing else. Writing it from Machinarchy moves that limit.

## Decision

### 1. One command, from an assignment to a prepared host

```sh
machinarchy hosts prepare --for web-nginx --access sudo-admin           # every host of the assignment
machinarchy hosts prepare web-03 --for web-nginx --access sudo-admin    # only this one of them
machinarchy hosts prepare web-01 --access sudo-admin                    # new program and key, the list stays
machinarchy hosts prepare web-01 --access sudo-admin --allow executor.probe
machinarchy hosts prepare web-01 --access sudo-admin --drop-unused      # takes lines back (§7)
machinarchy hosts prepare web-01 --access sudo-admin --remove           # takes the service away
```

- `--for` takes the lines of `assignments allow-list`, from the version the assignment uses now. The server works them out, not the CLI. It may be given more than once.
- `--allow` **adds** a line. It takes a bare task name as today, or a line for one exact target. That is needed for the groups that `allow-list` cannot know (`config.apply group NAME`).
- `--dry-run` looks at the hosts (§2), shows the lists and stops.
- `--access` stays a second entry, not the host's own (ADR-075 §4.4).
- At most 256 lines a run.

### 2. First a look, then the list

```text
Prepare 2 hosts for web-nginx, version 4

  web-01   prepared, 3 lines
      keep   executor.probe                                by hand
      keep   config.observe file /etc/motd                 by hand
      keep   config.apply file /etc/motd                   by hand
      add    config.observe file /etc/nginx/nginx.conf
      add    config.observe service nginx.service
      add    config.apply file /etc/nginx/nginx.conf
      add    config.apply service nginx.service

  web-02   not prepared yet: installs the root service v0.12.0, key SHA256:4f0c…, for the login deploy
      add    the same 4 lines

These lines stay. From then on Machinarchy can change these files and services as root,
also with other content than today.
```

- Before anything is asked, a **look** reads the list of each host. It is a run of its own that only reads. It logs in with the host's own access entry, needs no `sudo` and no approval, and only an owner can start it. `hosts prepare` writes the file readable for everybody on the host, so this login can read it. Where somebody has closed it, the look says so and nothing goes on.
- It has to be a run, because the API is not to open SSH credentials (ADR-124).
- The server compares, not the CLI and not a script on the host. The run that then waits holds the exact lines, the number of the look, and for each host the SHA-256 of the list that was seen and of the one that will be written. A client cannot send a "before" of its own.
- Every line that is added stands there in full, in the CLI, in the web UI and in the API. None is shortened or only counted. Hosts whose lists are the same are shown together.
- Known lines that amount to root are marked, for example the groups `sudo`, `wheel` and `docker`, and files below `/etc/sudoers.d`, `/etc/systemd` and `/etc/cron.d`. **This is a help and not a guarantee:** other files can lead to root too.
- What an assignment needs later is not added by itself. A new version with one more file is refused by the host (`not_allowed`) until somebody prepares it again. The lines of the waiting run are fixed too: changing the assignment does not change them.

### 3. What it never adds

- A path that ends in `/`. A folder is a decision for the host, so such a line is written there by hand.
- `exec.run` and `executor.upgrade`. `hosts prepare` accepts them today. The controller has no way to use either as root, so allowing them helps only somebody who stole its key. Preparing again updates the service.
- Anything that the service itself would not read as one line: control characters, a space at the end, a wrong name. The server checks this with the rules of the protocol module, before anybody is asked.

### 4. How the file is written

```text
config.observe file /etc/motd
config.apply file /etc/motd

# machinarchy: begin. hosts prepare changes only what stands between these two lines.
# from assignments
config.apply file /etc/nginx/nginx.conf
# added with --allow
executor.probe
# machinarchy: end
```

- Lines outside the block are never changed, moved or removed, comments included. A line that stands there already is not added a second time.
- A file of today's `hosts prepare` counts as written by hand, because nobody can tell which lines were added later. Only its first line, "the next run replaces it", is taken out, because it is no longer true.
- If the marks are damaged, everything counts as written by hand and a new block is added.
- The script on the host does not merge. It compares the file with the SHA-256 of the look and puts the finished one in its place in one step. If somebody changed the file meanwhile, it writes nothing and the host ends with `allow_list_changed`; then look again. If the finished list is there already, that counts as done. This also catches a login that lied in the look.
- A list that would grow over 64 KiB is refused, because the service would then allow nothing.

### 5. Who may do it, and who says yes

| | Several owners | Exactly one owner |
|---|---|---|
| Asks | An owner in a login session. Never an operator, a role in one environment (ADR-131) or an API token, also not the one for imports | The same |
| Says yes | Another owner, by the rule of ADR-122 | The same owner **confirms** with a fresh code (`Machinarchy-Code`, ADR-123 §5) |
| Types | What a run asks for today | The name of the host, or for several hosts the name of the assignment; without one, their number |
| Hosts in one run | 50 | 10 |

- The limits of ADR-123 §6 hold: no confirming while a second owner exists, nor within 7 days after an owner was removed or lost the role. An owner without a second factor is refused and told how to set one up.
- **Several owners need no code.** Two people are the stronger check, and nothing changes for them.
- What is approved is the run as it is stored: these hosts, this access entry, these lines, these lists. One code covers one run. It expires as every waiting run does, after an hour unless the server is set otherwise.
- The record says "confirmed by the only owner, who also asked for it", never "approved". The credential authorizer and the dispatcher accept exactly two things for this task: an approval by a second person, or this confirmation. The store writes the confirmation only after it has checked the number of owners in the same transaction. No other rule that asks for a second person accepts it.
- `--drop-unused`, `--drop` and `--remove` need the same yes, because they too use the login with `sudo`.

### 6. When it fails

| What happens | What is on the host |
|---|---|
| The look, the login, `sudo` or the platform check fails | Nothing changed |
| The list is not the one that was seen | Nothing changed (`allow_list_changed`), because this is checked first |
| The list changes while the host is being prepared | The list as somebody left it. The program, the key and the units may be new already, or the service gone (`allow_list_changed_late`) |
| A step as root fails | Perhaps a new program, key or unit file. **The list is written last**, before the socket is switched on, so the old one still holds |
| The connection breaks after the start | Not known (`outcome_unknown`). The run is never repeated by itself; a new look shows what is there |
| One of several hosts fails | The others are not undone. Each host has its own result |

Preparing again completes a half-finished host. There is no automatic way back.

**Audit.** Before a host is changed, `executor.prepare` records what it records today, and also the lines added and taken away, both SHA-256 values, the assignment with its version, and "approved" or "confirmed". Without this record nothing is sent, as today. New is a second event with the outcome. When the lines are too long for the event, it holds their number and SHA-256, and the run holds the lines. When mail is set up, a confirmation by the only owner is also mailed to that owner.

### 7. Taking it back

- `--drop-unused` removes the lines "from assignments" that no assignment of this host needs any more. `--drop 'LINE'` removes one line of the block. Both show the list before and after, as in §2.
- A line that was written by hand can only be removed by hand. The answer says so.
- `--remove` takes the service away, as today. New: when the list has lines written by hand, the file stays. Without the service it allows nothing.
- Removing an assignment, an import or a host in Machinarchy changes no list. The answer names the command.
- Taking a line back undoes no change that was already made. To stop changes at once, suspend the assignment; on the host, `systemctl disable --now machinarchy-executor.socket` does it without Machinarchy.

### 8. Where people are led here

- After a look and after a prepare the server keeps the last list it saw for each host, with the time. It only helps to show things: the host decides.
- What an import says is left to do (ADR-128 §5) compares it with what the changed assignments need. It names the hosts that lack something, or of which nothing is known, with the finished command `machinarchy hosts prepare --for NAME --access …`. An import never prepares a host.
- `assignments plan`, `assignments apply` and the errors `privileged_executor_missing`, `task_not_allowed_on_host` and `not_allowed` name the same command instead of "add these lines on the host". `assignments allow-list` stays for people who write the file themselves.
- Hosts with the agent are refused as today (`agent_installed`). There the lines are still added by hand, and the answer prints them.

## The trust boundary

- **What becomes wider.** The list says which files, packages, services and accounts may be changed as root, and not with what content. After a prepare, everybody who may apply there can use those lines: operators, a role in one environment once ADR-131 is built, and an assignment in `enforce`. An approval for applies is off by default. So the yes for a prepare is the yes for all later changes to these targets, and the text of §2 says so.
- **The veto of the host.** The signing key alone still cannot change the list. Whoever controls the server can, for as long as an access entry with `sudo` is stored: they can log in with it. That is so today for every host that such an entry reaches. After a prepare the CLI therefore says how to remove the entry (`machinarchy access remove`), and the threat model names it.
- **A stolen session** of the only owner can look, and can leave a run waiting. Without a code it changes nothing on a host. A code that was phished covers one run, so at most 10 hosts.
- **A stolen session where there are several owners** needs a second owner, as today.
- **A dishonest login on the host** can lie in the look. Then the SHA-256 does not match and nothing is written.

## What the implementation has to show (151.3)

1. From an assignment to a compliant host without editing a file on that host: once with one owner and a code, once with two owners.
2. The approver sees every line that is added, in the CLI, the web UI and the API.
3. Lines and comments written by hand are the same bytes afterwards: after a first prepare, a second one, a prepare after a key rotation, `--drop-unused` and `--remove`.
4. The command that an import prints works as printed.
5. Refused, each with a test: an API token, an operator, one owner without a code, with a used code, while a second owner exists, within the 7 days; a folder line, `exec.run`, `executor.upgrade`; a list that changed after the look; a run without a valid decision, in the store, the authorizer and the dispatcher each.
6. A break at every step of the root script leaves the old list or the finished one, never a part.

A security review by somebody who did not write the code comes before the merge.

## Implementation notes

2026-12-26 (151.3, first part). Built: the look, the marked block, `--for`, `--allow`, `--drop`, `--drop-unused`, `--remove`, `--dry-run`, the lists in the CLI, the web UI and the API, both audit events, and the approval by a second owner. **Not built:** the confirmation by the only owner (it needs phase 104), so also its limits of 10 hosts, the typed name and the mail; the last list seen for each host (§8); the command after an import (it needs phase 157).

2026-12-29 (151.3d). Built: the last list seen for each host (§8, migration 62), the finished command after an import and in the explanations, and for hosts with the agent the printed lines. Narrower than §8 says: the stored lines have no comments; the import compares with all assignments of the file that reach a host, not only the changed ones; `ENTRY` stays a placeholder, because Machinarchy does not know which login has `sudo`; `not_allowed` has no entry of its own in the explanation catalogue, so `plan` and `apply` name the command for it.

Different from the text above:

- A list may be at most 48 KiB, not 64: a look has to fit into the result of a run.
- `POST /api/v1/managed/host-preparations` makes the run from a look. `executor.prepare` can no longer be submitted as a task.
- The text of a host that is not prepared yet does not name the version and the key; the audit event does.
- With `--for` a named host that no assignment matches refuses the whole request.
- `executor.probe` and `system.facts` are the only bare task names that can be added.
- The approval also holds the host's own login and the revision of its access entry. When either is another one by the time of the run, the host ends with `login_user_changed` and nothing is written. New credentials for the same login need a new approval too.
- The list is checked twice: before anything is written, and right before it is replaced. The second check has an answer of its own, `allow_list_changed_late`, because other parts are written by then (§4 and §6 knew only the first).
- A line with characters that cannot be seen is never added. In lines that a host has already, such characters are shown spelled out.
- The audit event always holds the SHA-256 of the lines, not only when they are too long. An event keeps 256 characters of a text, so longer lines are left out of it and not cut.

2026-12-29, after a review of the first part:

- A comment written by hand keeps the file with `--remove` too, not only a line (§7).
- One prepare at a time on a host: the script holds a lock (`flock`) from its first comparison to its end.
- The run holds the name, login and revision of the access entry with `sudo`, and whoever approves sees them. When the entry changed since, nothing is sent.
- The CLI compares what was stored with what it had shown, and says so when they differ.
- A run whose lists a newer version would work out differently can be read, but does not start.
- A login of before stays in `machinarchy-exec`. The script does not take it out, because nobody approved that; the run's result names every other member.
- More groups, files and folders are marked as leading to root, and more characters that cannot be seen are refused. It is still a help and not a guarantee.

2026-12-29 (151.3b). The confirmation by the only owner is built (§5): 10 hosts, the typed name, the audit event and the mail.

- The typed name is asked by the CLI and the web UI, as the typed names elsewhere are; the server asks for the fresh code. With one assignment and several hosts it is the assignment's name, otherwise the host's name or the number of hosts.
- The 10-host limit is refused when the run is asked for, when it is confirmed, and by the store, the authorizer and the dispatcher.

## Consequences

- One person with one server gets a configuration onto it with written commands only. They need a second factor and an access entry with `sudo`. The entry may use the same login and key as the host's own.
- **`--allow` changes its meaning** from "this is the list" to "add this". Scripts that used it to take tasks away stop doing that. `--allow ''` is refused, and the answer names `--drop`. The upgrade notes say so.
- An older CLI sends the old form of the task. The server refuses it and names the version that is needed, instead of replacing a list.
- Preparing takes two runs, and the first one costs a login on each host.
- A person who edits the file in the same instant in which the script replaces it can lose that edit. The time between the comparison and the replacement is very short, but not zero.
- Lists grow. Nothing removes unused lines by itself.
- New: one task that reads, a new form of the input of `executor.prepare`, the last list seen for each host in both databases, one error code, one audit event. The agent and its protocol do not change.
- Depends on phase 104 (ADR-123) for the server with one owner. Not tried yet: this ADR rests on reading the code.
- Not in the first version: hosts with the agent, `su` and `doas`, hosts without systemd, a line that only allows checking, and a start script that prepares a new server (ADR-129).

## Alternatives considered

- **Keep replacing the list, with `config.*` lines allowed:** the smallest change, and one source of truth. But every run deletes what the owner of the host wrote there, without showing it.
- **No look: merge on the host and show before and after in the result:** one run instead of two. But the approver agrees without knowing what is there already, and the merging would be shell code that runs as root.
- **Write the lines when the assignment is saved or applied:** no extra step. But then whoever may assign decides what may run as root, and the list limits nothing.
- **Allow folders or everything (`config.apply file /etc/`):** prepare once and never again. It is enough to take over the host.
- **A signed task that lets the root service change its own list:** no `sudo` login after the first time. But then the signing key alone is root everywhere, which the list is there to prevent.
- **One owner confirms without a code, by typing the name:** nothing to set up. But then a stolen session is root on every host that the access entry reaches.
- **One owner may never prepare, as today:** the host stays safest, and people edit the file by hand on each server or give the login full `sudo`.
- **A fresh code with several owners too:** stronger against two stolen sessions, but ADR-123 leaves approvals of other people's changes without one. It can be added there, for all of them.
- **Use the host's own access entry when its login has `sudo`:** one step less. But then the authorizer could no longer tell a prepare from an ordinary run by the entry it asks for, and it would invite people to keep `sudo` on the everyday login.
- **Remember in the database which lines are ours, instead of marking them in the file:** a cleaner file. But after a restore, or an edit on the host, the two would disagree, and somebody who reads the file would not see where a line comes from.

## Open questions

None. Answered by the owner on 2026-12-26, each as recommended:

1. May the only owner confirm a prepare with a fresh code and the typed name, for at most 10 hosts at once? **Yes.**
2. Is each host looked at first, and is nothing written when its list changed since? **Yes,** at the cost of a second run.
3. Does `--allow` add from now on, and are folder lines, `exec.run` and `executor.upgrade` left to the host? **Yes.**
4. Does taking lines back need the same yes as adding them? **Yes,** because it uses the same `sudo` login.
5. Does `--remove` leave the list on the host when it has lines written by hand? **Yes.**
6. Does the `sudo` login stay a second access entry, with advice to remove it afterwards? **Yes.**
