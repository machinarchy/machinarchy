# ADR-128: One file brings hosts, templates and configurations in, and the same command updates them

**Status:** Accepted 2026-12-26 (owner), as proposed that day, with two additions: `--plan` (§5) and ready-made files in the same form (§10). A check from the side of its users led to `imports remove` (§6) and to what a CI job needs (§7), accepted the same day. Nothing is built yet.
**Date:** 2026-12-26
**Decides:** what `machinarchy import` does, how its file looks, and what the server remembers of it
**Amends:** ADR-102 (§2: one more action in the web UI), ADR-111 (§5: an API token that can only import)
**Amended by:** [ADR-132](ADR-132-configuration-files.md) (2026-12-26, not built yet): §2, the files that an import names are sent with it; §6, `export` can write them
**Builds on:** ADR-035, ADR-054, ADR-055, ADR-076, ADR-077, ADR-078, ADR-079, ADR-083, ADR-090, ADR-094, ADR-106, ADR-111, ADR-112, ADR-126

## Context

- The owner wants to write hosts, templates and configurations in a file, bring them in with one command, and do it again after a change, as easily as with Helm. Machinarchy stays its own app: it creates no servers and runs no containers. Terraform and Kubernetes do that.
- Today each kind has its own commands. Tried with 0.59.0:

| Kind | From a file | The same file a second time |
|---|---|---|
| Hosts | `hosts import` | Refused, nothing is written. A changed tag has no effect |
| Configurations, templates | `create`, later `publish` | `create` is refused. `publish` adds a revision even without a change; only `configs publish --git` notices |
| Environments, assignments | No, only flags | Refused |

- A script that calls these commands one after the other stops at the first error and leaves half of its work behind. About ten calls in a few seconds reach the request limit.
- The parts for something better exist. The server can check hosts, configurations and templates without saving them. All writes for hosts, templates, configurations and assignments go through one function (`Run` in `internal/store/txn`).

## Decision

### 1. One command, the first time and every time

```sh
machinarchy import --example > shop.yaml   # a small file with comments to start from
machinarchy import shop.yaml               # shows what is new and what changes, then asks
machinarchy import shop.yaml --dry-run     # only shows it
machinarchy import shop.yaml --plan        # saves it, then shows what would change on the servers
machinarchy imports                        # every import: name, number, when, by whom
machinarchy imports show shop              # its numbers, and what belongs to it
machinarchy imports rollback shop --to 3   # back to number 3
machinarchy imports remove shop            # takes the whole import back
machinarchy export shop                    # writes the file from what the server has now; without a name, everything
```

What is missing is added, what differs is changed, the rest is left alone. Nobody has to know whether something exists already, and no CI job either.

What comes from Helm, and what does not:

| Helm | Here |
|---|---|
| `helm upgrade --install shop ./chart` | `machinarchy import shop.yaml` |
| `helm list`, `helm history shop` | `machinarchy imports`, `machinarchy imports show shop` |
| `helm rollback shop 3` | `machinarchy imports rollback shop --to 3` |
| Charts, values, templating, hooks | Not taken (ADR-077) |
| `helm uninstall shop` | `machinarchy imports remove shop` |

### 2. The file uses the words of the app

```yaml
name: shop

envs:
  - name: staging

hosts:
  - name: web-01
    address: 10.0.1.11
    env: staging
    access: deploy          # the name of an access entry, never a key
    tags: {tier: web}

templates:
  - name: disk-space
    program: df
    args: [-h]

configs:
  - name: nginx
    file: nginx.yaml        # or its items right here

assignments:
  - name: web-nginx
    config: nginx
    env: staging
    targets: tier=web
    maxTargets: 10
```

- A section is called like its command, and a line names another thing by the same word without the s: `envs` and `env`, `configs` and `config`. Every section may be missing: a name and one host make a whole file.
- An entry is the format of today plus a name: a host as in `hosts import`, a template as in `templates create`, a configuration as in `configs create`. `targets` takes what `--on` takes. A fixed argument of a template may be written as plain text, `args: [-h]`, here and in a template file.
- A host may have a `hostKey`, the fingerprint of its SSH key, for people who know it already, from Terraform or the console of a cloud. Without it the key waits for approval, as today: with 50 new servers that is 50 questions.
- The items of a configuration stand in place (`items:`), or in a file beside this one (`file:`, in the same folder or below it). The CLI reads that file. The server always gets one document.
- YAML or JSON, read as strictly as ADR-077 §2 says. No variables, loops or conditions. A section or field that the server does not know is refused by name, so an older server never does half of a newer file.
- Hosts and assignments name their `env`. The active env of the CLI plays no part, so the file means the same for everybody. An environment has to exist or stand under `envs`: a typing mistake makes no new one.
- At most 1 MiB, 100 hosts and 100 other things.

### 3. What it changes, and what it leaves alone

- What a line says is set. What it does not say stays as it is on the server.
- A tag that somebody else added stays. A tag goes away only when an earlier import of this name brought it and the file no longer has it.
- A configuration or template gets a new revision only when its content differs. The order of the fields, quotes and comments do not count.
- An assignment gets the revision of its configuration that this import stores, as a fixed number (ADR-076, rule 3). With `revision: 3` it stays on 3. An assignment that is not in the file does not move.
- An assignment may match no host yet, so the file can come before its servers (ADR-129). The list says so. The rights of whoever imports, and the name of a protected environment, are then checked for its `env`. Outside an import this stays refused, as today, unless somebody asks for it.
- **Nothing is deleted.** What the file no longer names stays on the server and leaves the import. The list names it, with the command that removes it.
- Something made by hand is taken into the import, and the list says so. Something that belongs to another import is refused, and the answer names that import.

### 4. First the list, then everything in one step

```text
Import shop, number 4

  new      host        web-03      10.0.1.13
  changed  host        web-01      tag zone=a
  changed  config      nginx       item conf
             - worker_processes 2;
             + worker_processes 4;
  changed  assignment  web-nginx   revision 4 instead of 3
  same     4 others
  left     host        web-02      not in the file any more, stays: machinarchy hosts remove web-02

Afterwards, by itself: the schedule nightly-check also runs on web-03.
No server is changed now. Save? [y/N]
```

- The server makes the list, so the CLI and the web UI show the same one. It shows the first changed lines, and all of them with `--diff`. `--yes` skips the question.
- Lines that are refused are shown together, each with its reason. One of them refuses the whole import. The rights of the person or token are checked here too, so a pull request turns red, and not the job after the merge.
- With `--dry-run --fail-on-changes` the exit code is 8 when something would change, for a job that checks every night whether the app still equals the file.
- Saving is one transaction: all of it or nothing. Every change carries the revision that the list was made from. If somebody changed one of these things meanwhile, nothing is saved and the new list is shown.
- When a line touches a protected environment, its name is asked once, also for a new host or a tag, where the server asks for nothing today. Tags decide what reaches a host.

### 5. An import changes no server

- It starts no command, plan or apply. What reaches the servers goes the way of today: plan, approval, apply (ADR-078).
- With `--plan` it then makes the plans of the assignments it changed and shows them, as `assignments plan` does. That only looks at the servers.
- After saving, the answer says what is left to do, with the commands: SSH keys to approve, servers that are not prepared for configurations, the plan to look at.
- Two things act by themselves, as after a change by hand: an assignment in `enforce` mode, and a schedule whose rule matches a new host. The list names them under "Afterwards, by itself".
- The approvals of today hold. Where enforcement needs one, a changed assignment waits for it again (ADR-078 §3).

### 6. The server remembers, not the file

- An import has a name and a number that goes up by one. For each number the server keeps who, when, the file, what changed and, with `--git`, the commit (ADR-090). It keeps the files of the last 10 numbers, encrypted as template revisions are. The audit trail keeps the rest.
- So nobody has to keep an inventory or a state file, or even the file itself. A second file with one host in it changes nothing else. `export` writes the file again and names what it leaves out: secrets, keys, and hosts that joined by themselves (ADR-129).
- `imports rollback` brings an old file in as a new number, with the same list, question and rules. What was added since then stays.
- `imports remove` takes a whole import back, for example after trying things out. It lists what goes and what stays, and asks for the name (`--confirm shop` in a script). What was there before the import stays, and so does what something else still uses. It is one step like an import, and each thing needs the right to delete it. Things leave Machinarchy only: no file and no program is taken off a server.
- The page of a host, template, configuration or assignment shows the import it belongs to. It can still be changed by hand. The next import shows the difference and sets what the file says.

### 7. Rights and secrets

- Each line needs the right that its own command needs today, in its environment. Only an owner may name an access entry for a host. An API token can import what it may change today, and no more.
- A member or token that is limited to some environments sees only imports that hold nothing outside them (ADR-112).
- No secret stands in the file. An assignment whose configuration refers to a secret cannot come from a file, because an owner accepts its exact hosts (ADR-079 §2).
- Every changed thing has its audit event as today, now with the import and its number. The import has one of its own.
- The stored file is shown to people who may run commands, because it holds the programs of templates (ADR-106 §3). Others see the name, the number, who and when.

**A CI job** can do all of it when an owner has set up two things, in a login session:

- **A default access entry for an environment:** `machinarchy envs update staging --access deploy`. A new host gets it when its line names none; `access: none` leaves it out. The list shows it, and hosts that are there already do not change. This is the grant that ADR-054 leaves room for. An entry with a password cannot be a default, because the password would go to whatever answers at the address in a file.
- **A token that can only import:** `machinarchy tokens create ci --only import`. It makes the list, saves it and reads its imports. For each line it has the rights of an operator. It runs, plans, approves and removes nothing. With `--env` it is limited to these environments as well, and then it cannot save what belongs to no environment: environments, templates and configurations (ADR-111).

### 8. The API, and the web UI later

- `/api/v1/managed/imports` lists imports, shows one, saves one (`validateOnly` makes the list) and goes back to one. `/api/v1/managed/export` writes the file. Both have the form of ADR-126. The CLI only reads files and asks (ADR-035).
- The web UI follows: choose a file, see the list, press **Save**. It needs a design first.

### 9. Mistakes are answered in plain words

All mistakes come at once, each with the file, the line, the thing it is about and the right word, or the words that are allowed:

```text
Error: 3 things to fix. Nothing was saved.

  shop.yaml:8   hosts, web-01
      there is no "adress" here. Did you mean "address"?
  shop.yaml:25  configs, nginx, item run
      state cannot be "started". Allowed: running, stopped
  shop.yaml:32  assignments, web-nginx
      say how many servers it may reach at most, for example  maxTargets: 10
```

- No word comes from the program code. Today `adress` in a file prints a Go type, and a wrong value of an item says only `invalid_value`. The allowed fields and values are in the schemas of the items (ADR-077 §3), so the answers do not have to be written one by one.
- Whoever types `apply -f`, `install` or `upgrade` is told about `import`.

### 10. Ready-made files have the same form

The catalog of commands and the install packs that are planned become import files that come with the server. So there is one form to learn, and a file from a colleague is read and checked in the same way: the list comes first. The server downloads nothing from the internet. What such a file may hold, and how it is kept up to date, is decided with the catalog.

### 11. Not in the first version

Schedules, workflows, policies, groups and access entries in the file · deleting what a file no longer names · other values for each environment · a server that reads Git by itself (ADR-090). Each can be added later without changing files that exist.

## Consequences

- A team can keep its setup in a Git repository. CI runs `import --dry-run` for a pull request and `import --yes` after the merge.
- Two new tables in both databases, for imports and for what belongs to them, and new routes, each with a row in the authorization test.
- One transaction was tried on 2026-12-26 in a throwaway copy of `main`. When `Run` joins a transaction that is already open, the functions of today write together. 100 hosts and 30 other things took less than 0.2 seconds on SQLite and on PostgreSQL 16, and an error at the end left nothing behind.
- The same trial found two exceptions. Creating or changing an environment opens a transaction of its own (`internal/store/accounts/environments.go`). Changing a host first reads it over a second connection (`internal/store/resources/hosts/hosts.go`), and on SQLite, which has one, that waits forever. Both have to change first.
- The file wins over a change made by hand. The list shows it before, but whoever made that change is not asked.
- A rollback does not undo everything: what came later stays.
- The same file in two versions, imported by two people, goes back and forth. Keep it in one repository, or import only from CI.
- With a default access entry and a `hostKey` in the file, a CI job brings a server in without anybody. Whoever steals its token can do the same with a machine of their own, as with a stolen join token (ADR-129), and can change what servers should be. In `detect` mode that reaches no server until somebody applies. In `enforce` mode it does, except where an approval is needed, as in a protected environment.
- `hosts import` stays, for files of other tools: CSV, an ssh configuration, an Ansible inventory. So two commands have "import" in their name.

## Alternatives considered

- **Two commands, `install` and `upgrade`, as in Helm:** clear words. But somebody has to know which of them is right today, and here "install" is about software on a server. Helm has `upgrade --install`, which does both.
- **`apply`, as in kubectl:** here `apply` changes servers (`assignments apply`). An import never does.
- **`kind`, `metadata` and `spec` for each thing:** known to people who use Kubernetes, but more to type, and this app has words of its own.
- **The CLI compares and sends one command after the other:** needs no change of the server, and was tried first. It stopped half-way at an error, and it could not tell a removed line from something a colleague had made.
- **A state file, as in Terraform:** the server knows its own things already. A second record gets lost or old.
- **Delete what the file no longer names:** the app would always equal the file, but one wrong file could remove hosts. It can come later, with a question of its own.
- **The server reads a Git repository by itself:** ADR-090 decided against it: a stored credential and new outgoing connections.

## What a check from the side of its users showed

On 2026-12-26 a throwaway version was used the way four kinds of users would: an admin who never wrote such a file, a CI job, a developer with rights in staging only, and an owner. It was a role play on a real server, not a test with real people. That test still has to come.

- The same small job took 5 commands today and 4 more after each change. It took one import each time.
- **A CI token cannot add a server with an access entry.** Only an owner may bind one, so an import from CI would be refused as soon as the file has a new server. Hence the default entry in §7.
- **A CI token that is limited to some environments can save nothing of a file.** One for all environments can, and can also run commands in all of them. Hence the token in §7 that can only import.
- **For one owner alone, a configuration does not reach a fresh server today.** The server has to be prepared first (`hosts prepare`), with a second access entry, another owner who approves, and lines copied to each server by hand. The import cannot repair that; stage M6 does, and the owner moved it up, right behind the import. Commands and templates work as soon as the SSH keys are approved.
- A developer with rights in staging only cannot bring in a template or a configuration, because these belong to no environment (ADR-111). The way for them is a pull request that CI imports.
- To undo a first import took one command for each thing. Hence `imports remove` (§6).

## Open questions

None. Answered by the owner on 2026-12-26, each as recommended:

1. Somebody changes a host in the app that came from a file. Does the next import set it back to what the file says? **Yes,** and the list shows it first.
2. A configuration changes, and the file also holds its assignment in production. Does that assignment take the new revision at once? **Yes.** In `detect` mode no server changes until somebody applies, and `revision: 3` holds it where somebody wants to wait.
3. How does a CI job add servers? **With a default access entry of the environment** (§7).
4. What may a CI token do? **Only import** (§7). A token for operators still works.
5. Is there a command that takes a whole import back? **Yes,** `imports remove` (§6).
