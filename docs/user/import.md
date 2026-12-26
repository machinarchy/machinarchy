# Import a file

One file holds your servers and what should be on them. The same command brings it in the first time and every time after that:

```sh
machinarchy import shop.yaml
```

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

`machinarchy imports` lists the imports, and `machinarchy imports show shop` shows its numbers and what belongs to it. A thing belongs to one import only. The server keeps the last 10 files of an import, encrypted.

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

The list shows the changed lines of your files, so they stand in the log of the job. A token can import what it may change today; only a signed-in owner can name an access entry or an SSH key for a host.
