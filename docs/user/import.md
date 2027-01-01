# Import a file

One file holds your servers and what should be on them. The same command brings it in the first time and every time after that:

```sh
machinarchy import shop.yaml
```

In the web UI the same is under **Configuration**, **Imports** ([how](web-ui.md#import-a-file)).

It adds what is missing, changes what differs and leaves the rest alone. Before it saves, it shows a list and asks. An import changes no server: it says what is left to do.

## Four ways to a first file

**Start from an example.** It has comments, and works after you put in your own addresses:

```sh
machinarchy import --example > shop.yaml
machinarchy import shop.yaml --dry-run     # shows what it would do, and saves nothing
```

**You have an SSH configuration or an Ansible inventory.** Bring the servers in from there first, and write a file for the rest:

```sh
machinarchy hosts import ~/.ssh/config
```

**You have servers in Machinarchy already.** Write down what is there:

```sh
machinarchy export --dir everything        # everything/everything.yaml, and your configurations as normal files
```

**Write it yourself.** Every section may be missing: a name and one host make a whole file.

```yaml
name: shop

hosts:
  - name: web-01
    address: 203.0.113.11
    env: staging
```

## What stands in the file

```yaml
name: shop                  # the name of this import; keep it

envs:
  - name: staging           # also: description, protected

hosts:
  - name: web-01
    address: 203.0.113.11   # with a port: "203.0.113.11:2222"
    env: staging
    access: deploy          # the name of an access entry, never a key; none: without one
    tags: {tier: web}
    # hostKey: "SHA256:…"   # when you know its SSH key already; otherwise you approve it later

templates:                  # as in  templates create
  - name: disk-space
    program: df
    args: [-h]

configs:
  - name: nginx
    items:                  # as in  configs create
      - id: conf
        type: file
        spec:
          path: /etc/nginx/nginx.conf
          contentFile: nginx.conf
          mode: "0644"

assignments:                # which servers get a configuration
  - name: web-nginx
    config: nginx
    env: staging
    targets: tier=web       # as after --on
    maxTargets: 10          # never more servers than this
    # mode: enforce         # default: detect
    # revision: 3           # default: the version that this file brings
```

- A host and an assignment name their environment. Your active one plays no part, so the file means the same for everybody.
- A new host whose line has no `access` gets the entry that an owner gave its environment with `machinarchy envs update staging --access deploy`, if there is one. `access: none` leaves it out. The list shows it, and hosts that exist stay as they are.
- An environment must exist or stand under `envs`. A typing mistake makes no new one.
- At most 1 MiB, 100 hosts and 100 other things. There are no variables, loops or conditions.
- No secret stands in the file. A text that holds a private key is refused.

## Normal files beside it

```text
shop/
  shop.yaml
  nginx.conf
```

`contentFile: nginx.conf` takes the text of a normal file, byte for byte. `file: nginx.yaml` in place of `items:` takes the items of a configuration from a file of their own.

- The file must be in the folder of the import, or below it. A link that leads out of it is refused.
- Text in UTF-8, at most 32 KiB for one file and 48 KiB for one configuration.
- Only the files that the import names are read and sent.
- From standard input (`machinarchy import -`) there is no folder, so no other file can be named.

## The list

```text
Import shop, number 4

  new      host        web-03     203.0.113.13:22
  changed  host        web-01     tag zone=a
  changed  config      nginx      item conf
             - worker_processes 2;
             + worker_processes 4;
  changed  assignment  web-nginx  version 4 instead of 3
  same     4 others
  left     host        web-02     not in the file any more, stays: machinarchy hosts remove web-02 --env staging

Afterwards, by itself: the schedule nightly-check also runs on web-03
No server is changed now.
Save? [y/N]:
```

| Word | Meaning |
| --- | --- |
| `new` | is added |
| `changed` | exists and differs; the file wins over a change made by hand |
| `same` | is as the file says |
| `taken` | is as the file says already, and belongs to this import from now on |
| `left` | was in the file before and is not any more. It stays; the line shows how to remove it |

All of it is saved or nothing. When somebody changes one of these things while you look at the list, nothing is saved and you see the new list. When the import touches a protected environment, you type its name.

Without `--diff` the first 10 changed lines of each thing are shown.

## After saving

The answer says what is left to do, with the commands: SSH keys to approve, servers that are not prepared for configurations, the plan to look at. With `--plan` the plans follow at once.

```
  Prepare web-01, web-02 for configurations. ENTRY is an access entry whose login can use sudo:
    web-01 lacked lines in its list of 2026-12-20 14:00
      machinarchy hosts prepare --for web-nginx --access ENTRY
```

Only servers that lack a line are named, or ones of which Machinarchy knows nothing: it remembers the [allow list](../operator/execution.md#preparing-an-ssh-host) of each server from the last `hosts prepare` look or run. It does not see what is changed by hand on the server, so the date stands beside it, and the server itself decides what it allows. For a server with the agent the same command prints one to paste there; it needs `--access` only when servers over SSH are among them. Saving never prepares a server.

`machinarchy imports` lists the imports, and `machinarchy imports show shop` shows its numbers and what belongs to it. A thing belongs to one import only. The server keeps the last 10 files of an import, encrypted.

## Go back

```sh
machinarchy imports show shop                    # the numbers: when, by whom, from which commit
machinarchy imports rollback shop --to 3         # shows what changes, then asks
```

This brings the file of number 3 in again, as a new number, with the same list, question and rules as an import. What was added since then stays, and the list names it. What the old file does not say stays as it is now. No server is changed: plan and apply as always. The server keeps the last 10 files; an older one comes from your Git repository.

## Take an import back

```sh
machinarchy imports remove shop --dry-run      # what goes, what stays, and why
machinarchy imports remove shop                # asks for the name; in a script: --confirm shop
```

This removes from Machinarchy what the import brought, for example after trying things out, and the import with its numbers and files. All of it goes, or nothing.

These things stay, and the list says why, with the command that removes them:

- what was there before the import; what the import changed on it stays changed
- a host that an assignment, a schedule or a workflow names, or that another host depends on
- a configuration that another assignment uses, and an assignment that a workflow uses
- an environment that still has hosts, that a rule or a group names, that somebody has a role in, or that an API token is limited to

You need the right to delete each thing. A run that has not ended on one of the hosts stops the removal. No server is changed: files and programs stay on it. A token that can only import cannot do this.

## Get the file back

```sh
machinarchy export shop > shop.yaml        # one file
machinarchy export shop --dir shop         # a folder: shop/shop.yaml, and each file of a configuration as a normal file
machinarchy export > everything.yaml       # without a name: everything
```

The file says what the server has now, also when somebody changed it by hand. Bringing it in again changes nothing.

- With `--dir`, files that are there already and differ stay as they are, unless you add `--force`. Files that the export does not name are never touched.
- No secret and no SSH key stands in it. A configuration that needs a secret names it by an ID.
- What a file cannot say is named, with the reason: an assignment whose configuration needs a secret, one with targets in several environments, a server that joined with an agent and has no address.
- Write a big server down import by import: one file takes 100 hosts and 100 other things.
- It holds the texts of your configurations and the programs of your templates, so you need the role operator.

## From Git

```sh
machinarchy import shop.yaml --git                         # the files as the commit holds them, not as they lie in the folder
machinarchy import shop.yaml --git --git-rev v1.4          # another commit, tag or branch
```

The import and the configurations that it changes record the commit, so `machinarchy imports show shop` says where each number came from. The address of the repository comes from the `origin` remote, without a name or token in it; `--git-repository` names another one. Only your computer or your CI job runs Git. The server never contacts it, and keeps the commit as you say it.

## In a script

```sh
machinarchy import shop.yaml --dry-run                              # for a pull request
machinarchy import shop.yaml --yes --confirm-env production         # after the merge
machinarchy import shop.yaml --dry-run --fail-on-changes            # every night
```

| Exit code | Meaning |
| --- | --- |
| 0 | done, or nothing to do |
| 2 | the file has mistakes; all of them are shown |
| 7 | something changed meanwhile, so nothing was saved |
| 8 | with `--fail-on-changes`: something would change |

The list shows the changed lines of your files, so they stand in the log of the job. A job needs no more than a token that can only import: `machinarchy tokens create ci --only import`, or with `--env staging` for the hosts and assignments of one environment ([what it may do](commands.md#api-tokens-owner)). A token without `--env` can also read every configuration and template of the workspace, because the list compares them with your files. Any other token can import what it may change today; only a signed-in owner can name an access entry or an SSH key for a host. For new hosts from a script, an owner gives the environment an access entry once: `machinarchy envs update staging --access deploy`.

## With GitHub Actions

This workflow shows the list for a pull request, imports after the merge, and looks every night whether somebody changed something by hand. Put your import file into the folder `machinarchy/` of the repository, and this file into `.github/workflows/import.yml`:

```yaml
name: Import
on:
  pull_request:
    paths: ["machinarchy/**"]
  push:
    branches: [main]
    paths: ["machinarchy/**"]
  schedule:
    - cron: "17 3 * * *"
permissions:
  contents: read
concurrency:
  group: import-${{ github.ref }}
jobs:
  import:
    # A pull request from a fork gets no secrets, so it has nothing to ask with.
    if: github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    timeout-minutes: 10
    env:
      MACHINARCHY_SERVER: https://machinarchy.example.com
      MACHINARCHY_NO_INPUT: "1"
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Install the CLI
        working-directory: ${{ runner.temp }}
        run: |
          file=machinarchy-linux-amd64
          url=https://github.com/machinarchy/machinarchy/releases/latest/download
          curl -fsSLO "$url/$file"
          curl -fsSLO "$url/checksums.txt"
          grep "  $file\$" checksums.txt | sha256sum -c -
          sudo install -m 0755 "$file" /usr/local/bin/machinarchy
      - name: Show what the pull request would change
        if: github.event_name == 'pull_request'
        run: machinarchy import machinarchy/shop.yaml --dry-run
        env:
          MACHINARCHY_TOKEN: ${{ secrets.MACHINARCHY_IMPORT_TOKEN }}
      - name: Import
        if: github.event_name == 'push'
        run: machinarchy import machinarchy/shop.yaml --git --yes
        env:
          MACHINARCHY_TOKEN: ${{ secrets.MACHINARCHY_IMPORT_TOKEN }}
      - name: Is everything as the file says?
        if: github.event_name == 'schedule'
        run: machinarchy import machinarchy/shop.yaml --dry-run --fail-on-changes
        env:
          MACHINARCHY_TOKEN: ${{ secrets.MACHINARCHY_IMPORT_TOKEN }}
```

1. Make the token, signed in as an owner: `machinarchy tokens create github --only import --expires 90d`.
2. Save it in the repository as the secret `MACHINARCHY_IMPORT_TOKEN`: Settings, Secrets and variables, Actions.
3. Put in the address of your server. GitHub must reach it; for a server in your own network, use a runner of your own there.
4. When the import touches a protected environment, add `--confirm-env production` to the step `Import`.

Before you use it, know this:

- **The changed lines of your files stand in the log of the job.** In a public repository everybody can read that log.
- Whoever can push a branch to the repository can change this workflow and import with the token. The token can only import, but `mode: enforce` in a file changes servers by itself. For a token that is only for `main`, use a GitHub environment with a rule for that branch, and leave the step for pull requests out.
- An import changes no server otherwise. After the merge somebody looks at the plans and applies them, as the end of the list says.
