# ADR-132: Configuration files stay normal files beside the import, are encrypted on the server, and have a page of their own

**Status:** Accepted 2026-12-26 (owner), as proposed that day. The encryption was tried. Nothing is built yet.
**Date:** 2026-12-26
**Decides:** where the text of a configuration file comes from, how it is stored, who reads it, and where a file can be looked up
**Amends:** ADR-076 (§7: who reads the text), ADR-077 (§2: `contentFile` in what is sent; §4: the document is stored encrypted), ADR-090 (§1: `--git` also takes the files that are named), ADR-128 (§2: the files beside the import are sent with it; §6: `export` can write them)
**Builds on:** ADR-055, ADR-078, ADR-079, ADR-094, ADR-096, ADR-106, ADR-110, ADR-126, ADR-128, ADR-131

## Context

- The owner asked how Machinarchy should store config files. It stores them already: as items of the type `file`, in numbered versions that never change. Tried on 2026-12-26 with 0.60.0 and two real servers:

| What | Today |
|---|---|
| Write a file | Its text stands inside a YAML file, with every line moved to the right |
| Who reads the text | Everybody with an account: in the configuration, and with `explain` for a host or an item. What a plan would change and what a template runs are hidden from readers |
| In the database | Readable. After plans and applies on both servers the text stood in one column, the document of the version. Runs and their output are encrypted. For an agent that corrects its host by itself, the signed catalog holds the text too, and so does the queue to the agent for a moment (read in the code) |
| Find a file | Host by host, with `explain`. There is no list of files, and nobody can ask for a path |
| Size | 32 KiB for a file, 48 KiB for a configuration. From the packages of Ubuntu, `sshd_config` (3 KiB) and `postgresql.conf` (29 KiB) fit, `php.ini` (72 KiB) and `redis.conf` (104 KiB) do not |

## Decision

### 1. A file stays a normal file

```text
shop/
  shop.yaml
  nginx.conf
```

```yaml
configs:
  - name: nginx
    items:
      - id: conf
        type: file
        spec:
          path: /etc/nginx/nginx.conf
          contentFile: nginx.conf    # in place of content
          mode: "0644"
```

- The files live in Git or in a folder, where editors and pull requests see them as they are. Machinarchy keeps every version it was given.
- The CLI sends the files that an import names together with it. The server puts each text in its place and stores what it stores today: one document with the text in it. Digests, plans and agents notice no difference. The web UI can send them the same way later, and a mistake names the right file and line.
- A name counts from the file it stands in. The file must be in the folder of the import or below it, also when a link leads there. Otherwise a pull request could make a CI job send its own SSH key.
- Text in UTF-8 only, taken byte for byte. The list says when a file has the line ends of Windows.
- A text that holds a private key is refused, with the way to make a secret of it (ADR-079). When normal files are this easy, the key beside a certificate is only one line away.
- It works in `import` and in `configs create`, `publish` and `validate`. With `--git` the files come from the same commit. A link that is stored in Git is refused, because Git keeps only the name it leads to.
- `export` writes the text in place. `export shop --dir shop` writes a folder with normal files.

### 2. Files have a page, but they are no new kind of thing

```sh
machinarchy files                               # path, configuration, version, hosts, state
machinarchy files --host web-01                 # what Machinarchy keeps on this host
machinarchy files show /etc/nginx/nginx.conf    # its text, who changed it when, and where it is
```

- The web UI shows the same: a page **Files** beside Configurations, a page for one file, and the files of a host on its page.
- There is one line for each path and configuration: which version is in which environment, on how many hosts, and whether they were the same at the last check (ADR-096).
- The page of a file lists the versions in which this file changed, with who, when and the commit, and shows what differs between two of them.
- All of it is read from configurations, assignments and checks. A file has no name, versions or rights of its own. It belongs to its configuration.
- Only files that a configuration names are there. Machinarchy reads no others, and the text that is on a server never comes back (ADR-078).

### 3. The text is encrypted in the database

- As for run templates: every version has a key of its own, is bound to its row, and takes part in a change of the root key. The same holds for the signed catalogs of agents and what waits for an agent.
- The upgrade encrypts what is there, in one step with the change of the table: all of it or nothing. After that a text that is not encrypted, or that was moved from another row, is refused, as for runs.
- On SQLite the database file is then written new, once. Without that, old text stays in its free space. It needs as much free disk space as the database has. When there is no room, the server starts and says so in its log.
- Backups from before hold readable text until they are deleted.

### 4. Who reads the text

| Who | Sees |
|---|---|
| Owners, operators, and operators of a single environment (ADR-131) | The whole text |
| Readers | For each item its name, its type and what it is about (for a file the path), and versions, who, when, the commit, hosts and state |

- "Who" is the user name of the publisher. A reader gets it too, also with an API token: the question a file has to answer is who changed it. User names are also sign-in names.
- That is the rule of templates (ADR-106 §3): who may run commands may read. It holds everywhere: the configuration, `explain`, the changed lines in the list of an import, `files` and `export`.
- Whoever approves a change has to see it. When approving becomes a role of its own (stage M4 of the product vision), that role reads the texts it decides on.
- **A token with the role `reader` cannot read texts any more.** That can break a script, so the upgrade notes say it.
- This is for the password that somebody typed by mistake, and no reason to type one. Passwords and keys belong in secrets (ADR-079).

### 5. What stays, and what is not in the first version

- The limits stay, because a configuration travels to a host in one signed message (ADR-077 §2). A file that is too big is refused with its size and the way out: own lines in a file of their own, such as `/etc/php/8.3/fpm/conf.d/90-shop.ini`, and not the whole `php.ini`.
- Not in the first version: binary files · changing one file in the browser without its YAML · a short form for plain files · files that several configurations share · other values for each host (ADR-077).

## Consequences

- A pull request shows the change of the real file. A team without Git imports from a folder, or uses the editor of the web UI (ADR-110).
- "Where does this file come from, and who changed it?" has one command and one page.
- All servers of an installation are upgraded together, as for secrets. An older one can neither read nor write configurations afterwards.
- Whoever loses the encryption secret now loses the texts too. The files in Git, or an `export`, bring them back.
- The digest of a version stays readable for everybody. Somebody who guesses a short text exactly can check the guess with it.
- A file that two configurations use is stored twice.
- The encryption was tried in a throwaway copy of `main`. 5,000 versions of 8 KB took one to two seconds, on SQLite and on PostgreSQL 16. When the keys stopped answering in the middle, the database stayed as it was, and the next start did it. The end-to-end test with real servers and agents passed with it.
- The same trial found three things to get right. SQLite kept a third of the old texts in its file until that was written new. The temporary folder of the container in `docker-compose.yml` is too small for that (16 MB), so the copy goes beside the database. And a text in the queue to the agents that does not open would hold up the commands behind it, so the queue is encrypted in the same step.

## Alternatives considered

- **Text inside YAML only, as today:** one file and nothing to build. But long files are hard to read, to edit and to compare.
- **Files as things of their own, like ConfigMaps:** configurations could share a file, and it could be bigger. But it would be one more kind with names, versions and rights, and one change would reach every configuration that uses it, which nobody sees in the configuration itself.
- **The server reads the files from Git:** ADR-090 decided against a stored credential and new outgoing connections.
- **Leave the text open to readers:** no script breaks. But everybody with any account sees each password that was typed by mistake, for production too.
- **Each person sees only the files of their environments:** what only production uses would stay hidden from somebody with rights in staging. But somebody with rights in production only could not read a version from staging before moving it. And whoever uses a configuration in staging gets its text, so using one would need a rule of its own.
- **Encrypt the disk instead:** that helps against a stolen disk, not against a stolen backup or somebody with access to the database.
- **Accept old and encrypted texts side by side:** servers could be upgraded one after the other. But a plain text would be accepted for ever.

## Open questions

None. Answered by the owner on 2026-12-26, as recommended:

1. May a person with rights in staging only read files that only production uses? **Yes.** The rule stays one sentence, the same as for templates, and in most teams the files are in one Git repository that everybody reads anyway.
