# CLI commands and output

Run `machinarchy --help` or `machinarchy COMMAND --help` for the built-in Cobra help. The examples below use `go run ./cmd/machinarchy`; substitute `./bin/machinarchy` after building.

## Help and typos

`machinarchy --help` lists the commands in four groups (Get started, Everyday, Account, Advanced) and points at tab completion. Every help screen ends with `Examples:` that parse with the command's own flags. A mistyped command, at any depth, names the closest command and prints the whole corrected command line; `hosts list` names `hosts`, and `hosts web-01` names `hosts show web-01`:

```
$ machinarchy host add web-01
Error: unknown command "host" for "machinarchy"
Why:   "hosts" is the closest command.
Next:  machinarchy hosts add web-01
```

Nothing is run for you; with nothing close, `Next:` points at `--help`.

## Home screen (`machinarchy` with no command)

Bare `machinarchy` prints where you stand and the one next step. It never prompts. It asks the server for who you are, your hosts (in the active env, else in all, first 500 counted) and your last two runs, all at the same time, each limited to 3 seconds; a request that fails or is slow turns into one `not available` line and the rest of the screen still prints. When no environment is chosen it also reads the names of the environments, for the suggested command. An owner signed in with a password costs one more request: the runs that wait for approval. Those that somebody else started are listed under the last runs, each with the `machinarchy run ID` that shows it. Nothing else is sent, and the saved credential only goes to its own server.

```text
machinarchy · company · production                          maxim (owner)
Session ends in 21 h

Hosts      12 ready · 1 waiting for key approval · 1 cannot connect
           web-14  waiting for key approval
           web-09  cannot connect
Last runs  r-4k2p9x1a  ✔ 14 ok            2 min ago  systemctl restart nginx
           r-8d1q0b7c  ⚠ 11 ok, 3 failed  1 h ago  df -h /var

  Next:  machinarchy hosts trust web-14
```

The next step is the most urgent one: `hosts show NAME` for a changed host key, then `hosts trust NAME`, then `hosts show NAME` for a host that cannot connect, then `hosts add` when there are no hosts, otherwise an example `run --on TAG -- uptime` using a real tag of your hosts (or `--on all`). Not signed in, an expired or refused credential, and an unreachable server each get their own short screen. With `--plain` or a non-UTF-8 terminal the symbols become words (`OK`, `WARN`) and the flavour line is dropped.

`machinarchy -o json` prints the same facts as one document with a `state` of `not_signed_in`, `expired`, `unreachable`, `no_hosts`, `attention` or `ok`, plus `hosts`, `runs` and `next`. The role is the one the server reports, as in `whoami` (an older server says none, and then a saved token's role is shown); a run that waits for approval says so; the session end comes from the saved credential, not the server. Exit code: 0 when signed in, 3 when not signed in or the credential is expired or refused, 4 when the server cannot be reached. "Last runs" ends each line with what ran, as `machinarchy run` shows it; an older server does not say it.

## Listing hosts: selectors, env filter, output

`machinarchy hosts` lists the managed hosts (`GET /api/v1/managed/hosts`; the CLI follows every page). `hosts show NAME` shows one host by name or ID (see [Hosts](#hosts)); if a name is ambiguous, use the ID or narrow it with `--env`.

`-l` / `--tagged` filters by tags, for example `-l tier=web`, `-l 'role in (web,db),!canary'` or `-l name=web-*`. Built-in fields are `id`, `name`, `environment`, `phase`, `presence` and `profile`; keys starting with `facts.` test host facts; any other key is a tag.

Facts are what a host last reported (SSH hosts report them through `run --do system.facts`): `facts.os` (platform, for example `linux`), `facts.os_name`, `facts.os_version`, `facts.kernel`, `facts.arch`, `facts.cpus`, `facts.custom.<key>` for [custom facts](../operator/observability.md#custom-facts) and `facts.package.<name>` ([below](#package-selectors)). They work in `-l` and in `run --on` (`--on 'facts.os=linux,tier=web'`), ignore case and compare as text. A host whose value is unknown matches neither `=`/`in` nor `!=`/`notin`; only `!facts.os` selects it. An unknown `facts.` key is an error, but any well-formed custom key is accepted, so a misspelled one matches nothing (with `!`, every host): preview before a run. Custom keys are matched exactly, and a value with spaces needs `?` or `*`. New tags cannot start with `facts.`. Facts may be as old as the last collection (see [host fact refresh](../operator/observability.md#host-fact-refresh)).

### Package selectors

`facts.package.<name>` tests the [package inventory](../operator/observability.md#package-inventory) of agent hosts, in `-l` and `run --on`:

| Selector | Selects hosts where |
|---|---|
| `facts.package.nginx` | the package is installed |
| `facts.package.nginx=1.24*` | some installed version matches (`in (…)` too) |
| `facts.package.nginx!=1.24*` | it is installed and no installed version matches (`notin (…)` too) |
| `!facts.package.nginx` | the inventory is complete and does not list it |

Unknown stays unknown: a host without an inventory (every SSH host) matches none of these. A truncated inventory matches the packages it lists, but never `!`, `!=` or `notin`. Names are exact; versions ignore case and compare as text, with no ordering (`<`, `>`). A name with `+` or longer than 49 characters cannot be selected. A misspelled name is not an error: with `!` it selects every host with a complete inventory, so preview before a run. Quote selectors so the shell keeps `!` and `*`.

`--env` / `-n` accepts a case-insensitive environment name or its numeric ID. The active server may also define a default environment.

```sh
go run ./cmd/machinarchy hosts --env production
go run ./cmd/machinarchy hosts -n 3
go run ./cmd/machinarchy --server staging hosts -n production
```

The default output is a human-readable table. JSON and YAML keep the API field names and are meant for scripts:

```sh
go run ./cmd/machinarchy hosts -o json | jq '.[].metadata.name'
go run ./cmd/machinarchy hosts show web-01 -o yaml
```

`--group NAME` lists the hosts of one [host group](#host-groups), narrowed by `-l`, `--env` and `--status`. The CLI reads the group first, so a server that predates groups answers "no group" instead of listing every host.

## Tab completion

The first interactive `login` on a computer prints one line on stderr pointing at `machinarchy completion install`; it is remembered in the config (`hints:`) and never printed again, and not with `--plain` or `-q`.

`machinarchy completion install` turns Tab on for bash, zsh or fish. It takes the shell from `$SHELL` (or `--shell`), shows the file and asks; `--yes` answers, and `--dry-run` writes nothing. bash: `${XDG_DATA_HOME:-~/.local/share}/bash-completion/completions/machinarchy`. fish: `${XDG_CONFIG_HOME:-~/.config}/fish/completions/machinarchy.fish`. zsh: `~/.zsh/completions`, with the two lines to add to `~/.zshrc`; when your shell exports `FPATH`, a folder on it that is in your home folder and that only you can change is used instead, and no line is needed. It never changes a startup file. To undo it, delete the file. Run it again after an upgrade: it replaces an older script.

`machinarchy completion bash|zsh|fish|powershell` prints the script instead (listed under Advanced in `--help`); any other word is an error. Completion offers:

- commands, flags, and the fixed values of a flag: `-o`, `hosts --status`, `run --state`, `--how`, `--mode`, `--role`, `--host-key-policy` and others;
- host names with their status (`hosts show|tag|move|check|enroll|revoke-agent|remove`, `explain host`); `hosts trust` offers only hosts with a key to check;
- `key=value` tags for `hosts --tagged` and the other `--tagged`;
- for `run --on`, hosts and tags the run can reach (those of the chosen environment, or of every one when none is chosen), `all`, and after a comma what is not in the list yet; the hosts for `--except`; the hosts of a run for `--host`; the known capabilities for `--do` (marked "known, the server decides");
- the 20 most recent runs with their result (`run`, `trace run`) and plans with their assignment and time (`assignments apply`, `trace plan`);
- saved servers, without asking one (`switch`, `login`, `--server`);
- the names of access entries, environments, groups, configurations, assignments and schedules.

It asks the selected server with your saved credential. File names are offered only where a file is wanted. Where there is nothing to offer, as for a name you make up, Tab stays silent; that is also so for policies, templates, workflows, members and secrets, and for `--on` outside `run`. It never prompts and prints no errors: with no server, no login or a slow server (3 s limit) it offers nothing. A name with a space, a control character or one that means something to a shell (`$`, `;`, `*` and so on) is never offered.

## Setting up a server

```sh
machinarchy server init                                  # one question, then it starts
machinarchy server init --dry-run --address localhost    # show the files, write nothing
machinarchy server init --address 192.168.1.20 --yes     # no questions
machinarchy server init --advanced                       # asks for everything people often choose
machinarchy server init --file server.yaml               # every answer from a file
```

`server init` sets up a server **on this computer** with Docker (Linux and macOS). It is the only command that starts `docker`; everything else talks to the server's API. `--address` is `localhost` for this computer only, or the name or IP address that other computers use, and then the server has HTTPS on 443. `--port` changes the port with `localhost`, `--dir` the folder (default `machinarchy-server`), `--no-start` writes the files only.

`--advanced` asks group by group, from HTTPS and the database to mail and secrets; Enter keeps what the server does by itself, `back` starts a group again, and a secret is typed without showing it or given as the path of a file. It can save the answers as `server.yaml`, without secrets. `--file` reads such a file, asks nothing and starts the server; every setting of the server can stand in it, an unknown name is refused, and after a wrong value the corrected file goes on in the same folder with the same random secrets. Its names: [Choose everything yourself](../operator/install.md#choose-everything-yourself).

The password of the owner `admin` is shown once, on stdout; `-o json` prints `url`, `username`, `password` (left out when you chose it), `directory`, `caFile`, `caFingerprint` (for a server with a certificate authority of its own) and `reached` (`false` when the server runs but this computer cannot open its address). Nothing is replaced: a folder with a server or other files in it, or the data of an earlier server, ends the command with exit code 7. After a failure the same command goes on with the files that are there. A development build of the CLI has no server image and says so. What it writes, and how to back up, update and remove the server: [Install the server](../operator/install.md).

## Signing in

```sh
machinarchy login https://machinarchy.example.com          # asks what it needs
machinarchy login                                          # sign in to the active server again
printf '%s' "$PASSWORD" | machinarchy login https://machinarchy.example.com --email admin@example.com --password-stdin
printf '%s' "$TOKEN"    | machinarchy login https://machinarchy.example.com --with-token
machinarchy login https://machinarchy.example.com --invite  # accept an emailed invitation
machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:…:C2  # a server with its own certificate
printf '%s\n%s\n' "$TOKEN" "$PASSWORD" | machinarchy login https://machinarchy.example.com --invite --username alice
```

`login [SERVER]` signs in with an email address (or username) and password, or with an API token (`--with-token`). On a terminal it asks for the server address, a name to save it under, the method, and the credentials; the password and the token are typed without echo. An owner with a second factor is then asked for a code from the authenticator app or a recovery code, up to three times; without a terminal such a sign-in fails, so a script uses an API token. Without a terminal, or with `--no-input`, it asks nothing: the address is an argument, the password comes from stdin (`--email` and `--password-stdin`) and a token from stdin (`--with-token`), and a missing piece is named in the error. A password or a token is never a flag value.

`login --invite` accepts an emailed invitation (ADR-060): it asks for the one-time token (hidden), the username you want and a password (twice, hidden), creates the account with the invited role, and signs you in. Without a terminal, `--username` names the account and stdin carries the token on its first line and the password on its second. A token that is invalid, expired, used, replaced or revoked gets one message (ask for a new invitation); a taken username leaves the token usable, so run it again with another `--username`. `--invite` cannot be combined with `--with-token`, `--email` or `--password-stdin`.

- A **token is checked with the server before it is saved**; a token the server rejects is not saved.
- After a password sign-in on a terminal it asks "Stay signed in on this computer?" (default yes): that saves a **90-day operator device token** next to the session, named `device-<computer>-<date>`. In a script it is off unless you pass `--stay-signed-in`. Owner actions still use the password session while it lasts, because an API token can never act as the owner.
- After a password sign-in it says on stderr when and from where you signed in the time before, and how many tries failed since then. The first sign-in says nothing, and with `-q` only failed tries are told.
- A session lasts the server's `MACHINARCHY_SESSION_TTL` (24 hours by default); the expiry comes from the server.
- `GET /api/v1/me` reports the role, how you signed in (`authMethod`: `session` or `api_token`) and, for an API token, its name, ID and expiry; `whoami` and `login --with-token` show them. A server that predates this returns only the account, and the CLI then prints "not reported by this server" instead of guessing. A session's expiry still comes from the saved credential or the session list. A role in a single environment is part of the answer (`environmentRoles`), and `whoami` says it: "reader, and operator in staging". A refusal because of your role says what is missing and who can help: "This needs the operator role. You are a reader. An owner can change that."
- `--name NAME` chooses the name the server is saved under. `--insecure-http` allows plain `http://` to a host that is not on this computer (saved for that server). `--ca-file ca.pem` trusts a private CA for that server. There is no way to skip certificate verification.
- A server with an IP address or an inner name has a certificate authority of its own, which your computer does not know. `--ca-fingerprint` names it by the SHA-256 fingerprint of its certificate, so no file has to be copied (ADR-136). Colons and upper case are optional; a part of a fingerprint is refused. The CLI fetches the certificate from the server, and only the authority with exactly this fingerprint counts. Nothing secret is sent before that. After the sign-in it is saved for this server, as with `--ca-file`; the two flags cannot be used together. From then on only this authority counts for this server, not what your computer trusts by itself, so a company proxy that opens the encryption is noticed. If the computer trusts the server's certificate anyway, the flag never passes: it says that the certificate comes from another authority, or, only for a name that should have a public certificate and has no saved authority, that the flag is not needed. For a server saved with a fingerprint, the flag's errors do not advise `--ca-file`, because that would end this protection: ask the person who runs the server. When a saved server has a public certificate now, `login NAME --forget-ca` lets go of the saved authority; ask the person who runs the server first. It works with `--password-stdin`, `--with-token` and `--invite`. It does not work through an `https://` proxy; give `--ca-file` there. See the fingerprint on the server's machine, in the folder of the server:

  ```sh
  docker compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt | openssl x509 -noout -fingerprint -sha256
  ```

```sh
machinarchy whoami            # server, user, how you are signed in, role and expiry where known
machinarchy whoami -o json
machinarchy switch            # list your servers; choose the active one
machinarchy switch staging
machinarchy logout            # end the session on the server, revoke the device token, forget both here
machinarchy logout --everywhere   # end every login session of your account (asks first; --yes answers)
machinarchy sessions          # where you are signed in; "sessions end ID" ends one
machinarchy password          # change your password (--revoke-tokens also ends your API tokens)
```

`logout` tells the server to end the session and revokes the device token this CLI created, then removes the credentials from this computer. If the server cannot be reached the credentials are still removed and the command exits 4, saying the session may still be active. An API token you supplied yourself is only removed from this computer; it keeps working until it expires or is revoked.

`sessions` lists where your account is signed in with its password: browser or CLI, address and since when. `sessions end ID` ends one of them at once; the beginning of the ID is enough. Ending the one the CLI uses signs you out, as `logout` does. It needs a login session. API tokens, device tokens included, are not in the list: see `machinarchy tokens`.

`password` changes the password of your account on the active server. It needs a login session (an API token is refused before anything is asked) and your current password; the new one is 12 to 72 bytes. Both are typed without echo, or read with `--password-stdin` (current on the first line, new on the second); neither is ever a flag. Every login session of your account then ends, on every computer, so sign in again with `machinarchy login NAME`. API tokens, device tokens included, keep working: the answer says how many, and `--revoke-tokens` ends them all (on a terminal it asks, default no). If the password may be known to someone else, end them. Schedules made with a login session keep running after the change, also with `--revoke-tokens`: look through `machinarchy schedules` and stop what should not run with `machinarchy schedules disable NAME`.

```sh
printf '%s\n%s\n' "$OLD" "$NEW" | machinarchy password --password-stdin --revoke-tokens
```

## Who may do what

```sh
machinarchy rights                    # what may I do, and where
machinarchy rights --env production   # the roles in one environment
machinarchy rights dev                # one person or token (owners)
```

The table has one line for each member or API token: the role in the workspace and, for every environment, the role that counts there. `(set there)` marks a role given for that environment, `(token)` one from a token's allow-list. A signed-in owner sees everybody and every token that still works, with `only import` where a token is limited to that; everybody else, and any API token, sees their own line. A token limited to some environments or to imports cannot ask. Below the table stands what each role may do; where readers may ask for a run, it says that too. The server writes these lines from one list, which a test holds against what every route answers. It only shows: roles are given with `machinarchy members`. `-o json` prints `items` and `may`; `-q` prints the names.

## Agent enrolment tokens (owner)

```sh
go run ./cmd/machinarchy hosts agent-tokens
```

Lists the agent enrolment tokens (never their values): host, expiry and state, where a used token shows `used by AGENT-ID`. `hosts revoke-agent NAME` finds the agent itself; this list is where to read an ID for `--agent-id` when an older server does not say which agent serves the host. A token is deleted 90 days after it expired.

```sh
go run ./cmd/machinarchy hosts agent-tokens revoke ID --confirm ID
```

Ends an unused token by its ID, for example when its secret was lost or went to the wrong place.

New tokens are issued by `hosts add --agent` and `hosts enroll`. The command needs an owner's login session; API tokens are refused locally, before anything is sent.

## API tokens (owner)

```sh
machinarchy tokens                                              # list: name, role, created, expires, last used, environments, state, and a mark on those unused for 90 days or never, or ending within 14
machinarchy tokens create ci-deploy --role operator --expires 90d
machinarchy tokens create ci-read --role reader -q > ci-read.token   # the token alone, for a pipe
machinarchy tokens create ci-read --role reader --out ci-read.token  # or into a private file
machinarchy tokens create ci-staging --role operator --env staging --env production=reader  # limited to environments
machinarchy tokens create ci-import --only import               # can do nothing but import; with --env too
machinarchy tokens revoke ci-deploy
machinarchy tokens revoke ci-deploy --confirm ci-deploy         # in a script
```

A token has a role, `reader` or `operator` (never owner), and an expiry: `--expires` takes days or hours (`90d`, `720h`), 90 days by default and 365 at most. **The token is shown once**, when it is created, and is never listed; `-o json` and `-o yaml` print the whole response including it. `--out FILE` writes it to a new file with mode 0600 and never overwrites an existing file; it cannot be combined with `-o json` or `-o yaml`. Use a token in a script as `MACHINARCHY_TOKEN` with `MACHINARCHY_SERVER`; it is not written to disk.

**Limit a token to environments** with `--env NAME` (repeatable) or `--env NAME=operator|reader` for a lower role in one of them ([ADR-111](../adr/ADR-111-roles-per-environment.md) §5). A limited token sees only the listed environments: `environments` and `hosts` leave the others out, and a host in another environment answers "not found". A target rule (`--all`, `--group`, a selector, `--include`) resolves over the listed environments only, in the preview, the targets hash and the run: hosts of other environments are in no list or count, a name that points at one is reported as unknown, and `run --all` runs on the listed environments instead of being refused. A repeated request with the same `Idempotency-Key` shows the run as a read of it would: a run the token cannot see answers "not found", and one it may only read has no arguments or output. A role listed with `--env` cannot be above `--role`, and is capped at what the creator holds there, so lowering the creator lowers the token. The environments are kept by ID, so renaming one changes nothing, and the scope cannot be changed: create a new token. If every listed environment is deleted the token sees nothing, never everything. `tokens` shows the scope in the `ENVIRONMENTS` column (`all` without `--env`), and the `api_token.created` audit event records it. **Until more routes respect environments, a limited token can use only these:** `GET /me`, list environments, list and read hosts, submit or preview a run, and read runs and their output (below); every other route answers 403 ("this token is limited to some environments"). This is deliberate: a route that does not filter by environment would leak the others. A limited token reads a run (the run list, one run and its output) only when every host of the run is in a listed environment now; any other run, or one whose host was deleted, is missing from the list and answers "not found" by ID, naming no environment. Arguments and output show only where the token's role may run commands in all of those environments; with the reader role in one of them it sees states and exit codes only. So `machinarchy run --on HOST -- uptime` with `staging=operator` waits and prints the result. Cancel, approve, export, events and the rest stay closed.

**Make a token that can only import** with `--only import` ([ADR-128](../adr/ADR-128-one-file-brings-everything-in.md) §7), for a CI job. It makes the list of an [import](import.md), saves it and reads imports, and has the rights of an operator for each line. Every other route answers 403: it runs, plans, approves, goes back and removes nothing. With `--env` as well it saves hosts and assignments of those environments, but no environments, templates and configurations, because they belong to none. A token that is limited to environments, with or without `--only import`, sees only the imports that hold nothing outside of them; what acts by itself afterwards, such as a schedule, is told without its name.

The `LAST USED` column shows when a token last authenticated a request (`never` if it has not); it is updated at most once a minute, so it is accurate to about a minute. A token that shows `never` or an old date is a candidate for `tokens revoke`. `tokens revoke` stops a token at once. It is confirmed by typing the token's name on a terminal or with `--confirm NAME`; `--yes` is deliberately not enough. When several active tokens share a name it lists their IDs and asks for `--id`. Managing tokens needs an owner's login session; an API token is refused locally before anything is sent.

## Members (owner)

```sh
machinarchy members                          # list: id, user, email, role, environments, since
machinarchy members role alice operator      # reader, operator or owner
machinarchy members env alice staging operator   # a role in one environment; `none` removes it
machinarchy members remove alice             # type the name; in a script: --confirm alice
machinarchy members invite bob@example.com --role operator   # emails a link and a one-time token (reader or operator)
machinarchy members invites                  # pending invitations (never their tokens)
machinarchy members revoke 4                 # cancel invitation 4
machinarchy members add carol --role operator   # no email: prints a one-time token (shown once)
machinarchy members link carol               # a new token if the first was lost
```

In the browser, an owner does most of this under **Settings**, **Members** ([invite people](web-ui.md#invite-people)); the link made there, and the one in the email, opens a page where the person chooses a password.

`members role USER owner` asks for a code from your authenticator app ([why](../operator/settings.md#a-fresh-code-for-dangerous-changes)); so do `runtime-config allow`, `publish` and `rollback` when they allow more than before. There is no flag for the code: without a terminal they stop, and nothing has changed.

When the mail server does not confirm an invitation email, `members invite` fails and says that the mail may have been sent: the invitation stays valid. Send it again to replace it, or revoke it.

`USER` is a username or an ID. `members env USER ENVIRONMENT operator|reader|none` gives a person a role in one environment on top of their workspace role ([ADR-111](../adr/ADR-111-roles-per-environment.md)): the higher of the two applies there, so a reader can be an operator in `staging`, and an environment role never lowers the workspace role. Owners hold every role everywhere and take none. The list shows these as `staging=operator`. The change is audited (`member.environment_role_changed`) and applies on the next request. With an operator role in `staging` a member can create, change, label, move into and out of, and delete hosts there, run commands on them, and save schedules and Configuration assignments whose hosts are all in `staging`. A run, schedule or assignment that reaches a host in another environment is refused as a whole, and the answer names each environment the member lacks (`permission denied in environment: production`); hosts are never skipped. Moving a host needs the role in both environments. A `reader` environment role never raises anything. The role also covers the rest of the work there ([ADR-131](../adr/ADR-131-who-may-do-what.md)): plan an assignment, see what would change, apply, roll out, pause enforcement, promote and go back, and read the arguments and output of runs, also of runs that others started. Each of these needs the role in every environment of the hosts concerned, as those hosts are now; a host that is gone leaves them to the workspace role. With the role in one environment at least a member can also make, check and publish configurations, which changes no server because an assignment keeps its version, and read configurations, run templates and workflows in full. Still for the workspace role: deleting a configuration; making, changing and deleting templates, workflows, host groups and relationships. Still for owners: secrets, access entries, approvals, members, policies and settings. An API token that is limited to some environments gets none of this. Work a member saved keeps running without them, so it is judged again each time it acts, by the member's roles as they are then: schedules, configuration enforcement and catalogs, rollouts and workflow runs pause (a schedule is suspended, a rollout or run is paused; `schedules` and the run show the reason, for example `permission_lost: runs:execute is missing in production`) as soon as the member's workspace or environment role no longer covers every environment of their hosts, or when the member is removed. A suspended schedule stays suspended until an owner, or a member with the rights, saves it again; enforcement and catalogs act again on their own once the roles cover the hosts, and a paused rollout or run is resumed by someone who holds them. `members remove` takes a person's access away at once: the membership, the person's API tokens and their unused invitations are deleted, and they can no longer sign in. The account is kept for the records that refer to it. `members add` can use the same username and email again, and `members invite` the same email: the person gets a new account, and nothing of the old one comes back. An invited person can take the old username only with the old email. It is confirmed by typing the name on a terminal or with `--confirm NAME`; `--yes` is deliberately not enough. A workspace always keeps one owner: the server refuses to demote or remove the last owner, and an owner may remove themselves while another owner remains. Role changes and removals are recorded in the audit trail. Managing members needs an owner's login session; an API token is refused locally before anything is sent. `members invite EMAIL` emails a single-use token that expires after 8 hours; the person chooses their own username and password with it, and gets exactly the invited role (`reader`, the default, or `operator`; owners are promoted afterwards with `members role`). The server must have mail configured (`MACHINARCHY_SMTP_*`, see [settings](../operator/settings.md#configuration)); otherwise the command says so. If the address already has an account nothing is sent and the answer looks the same, so the command does not reveal which addresses are registered. The person invited accepts with `machinarchy login SERVER --invite` (see Sign in) or, without the tool, `POST /api/auth/invitations/accept` (the email shows both). `members add USERNAME [--role reader|operator] [--email ADDRESS]` is for people who cannot be invited by email, or when the server has no mail: it creates the account with no password and prints a one-time token once (valid 24 hours). Give the person the username and the token over a channel you trust; they run `machinarchy login SERVER --invite` and choose their own password (the username must be the one you added). The account cannot sign in before that. If the token is lost, `members link USER` replaces it (the old one stops working); the server refuses this for an account that already has a password, so it can never reset a working account. No password is ever chosen, shown or stored for someone else.

### Audit trail

```sh
machinarchy audit                           # newest events: id, time, actor, action, target, outcome
machinarchy audit --action member.role_changed --limit 100
machinarchy audit verify                    # checks the hash chain; prints the head hash
machinarchy audit verify --anchors FILE     # also checks the external anchor records (ADR-063)
machinarchy audit export --output audit.jsonl   # JSON lines plus a final summary line
machinarchy audit prune --before-id 1200 --archive audit.jsonl --confirm 1200   # remove old events after an export
```

The trail is append-only and hash-chained; it never holds credentials. `audit verify` exits non-zero when the chain is broken. A valid chain cannot show that the newest events were removed, so keep the printed head hash outside the server and compare it next time. `audit export` writes every event, newest first, one JSON object per line, then a last `{"summary":...}` line with the event count, the `headHash` (the newest event's hash), `chainLinked` (whether each event's `prevHash` matched the one before it) and `truncated`. It stops after `--max` events (default 100000) and says so; `--output` creates a new file readable only by you and refuses to overwrite one. With `--action` the chain check is skipped because a filtered export has gaps by design. `audit prune` is how old events are removed, and nothing is ever removed unless an owner runs it (ADR-061). Make an unfiltered `audit export --output FILE` first and keep the file: pruned events cannot be restored. `--archive FILE` reads the export, checks that its events link to each other, and sends only the cutoff, the hash of the newest archived event and their count. The server recomputes both from its own copy and refuses (HTTP 409) when they differ, when the chain is broken, or when the newest event to remove is younger than 30 days. It then writes a checkpoint holding that hash, deletes the range and records an `audit.pruned` event, all in one transaction; `audit verify` continues from the checkpoint and prints it. Confirm by typing the `--before-id` value or passing `--confirm ID`; `--yes` is not enough. `--dry-run` prints what would be removed. Record the checkpoint hash outside the server with your archive: unless the external anchor is on (ADR-063, `audit verify --anchors`), someone who can write to the database can still replace a checkpoint. All of it needs an owner's login session; an API token is refused locally.

## Access (how Machinarchy reaches machines)

```sh
machinarchy access                            # list: name, how (ssh-key, ssh-password, agent), user, hosts using it
machinarchy access show deploy-key            # how it works, which hosts use it, and the public key when the server made it
machinarchy access add deploy-key --how ssh-key --user deploy --key-file ~/.ssh/id_ed25519
printf '%s' "$PW" | machinarchy access add lab --how ssh-password --user ops --password-stdin
machinarchy access add agents --how agent
machinarchy access add deploy-key --how ssh-key --user deploy --generate-key   # the server makes the key; you install the public half
machinarchy access rotate deploy-key          # owner: use the newest secret version, then check one host (--check-all, --version N)
machinarchy access remove deploy-key          # type the name; in a script: --confirm deploy-key
```

`access add` (owner) asks what it needs when run on a terminal. The key or password comes from a hidden prompt, `--key-file` or `--password-stdin`, never from a flag. It is stored as an encrypted secret on the server and is never shown again (`access show` and `-o json` hold no secret reference or value); a file that is not a private key (for example a `.pub` file) is refused. Host keys (`--host-key-policy`): `approve` (default: you approve each key), `pinned` (only keys you pin) or `tofu` (the first key seen is trusted; a lab setting, allowed only with a key). If the entry cannot be created after the secret was stored, the secret is retired again. `access rotate` (owner, ADR-064) pins the entry to another version of its secret (default: newest not retired), then runs a host check and exits 7 if a check fails; the change is kept and `--version OLD` rolls back. `machinarchy secret retire-version ID VERSION` (owner) retires an old version once no current entry or unfinished run pins it. `access add --generate-key` (owner, ADR-108) has the server make an ed25519 key with no passphrase and keep the private half sealed in the secret store: it is never returned, logged, audited or sent to a browser, so it cannot be exported. The command prints the public key, its fingerprint and one command to run on each machine as the login user (`umask 077 && mkdir -p ~/.ssh && echo 'KEY' >> ~/.ssh/authorized_keys`); Machinarchy does not run it. It goes with `--how ssh-key` only, not with `--key-file` or `--password-stdin`. `access rotate NAME --generate-key` adds a new generated key as a new secret version and prints its public half, but the entry keeps its old key: install the new key, then pin it with `access rotate NAME --version N`. The old line in `authorized_keys` and the old version stay until you remove and retire them. Losing the database or the root key loses these keys. `access remove` (owner) is confirmed by typing the name (`--yes` is not enough), is refused by the server while hosts use the entry, and does **not** retire the stored key or password: remove it with `machinarchy secret delete`.

## Environments

```sh
machinarchy envs                              # list: env, host count, protected, active, access of new hosts
machinarchy envs add staging --description "pre-production"
machinarchy envs add production --protected   # the server then enforces the env's name
machinarchy envs update staging --access deploy   # owner: what new hosts of an import get; --no-access: nothing
machinarchy envs use staging                  # the active env for this server (local only)
machinarchy envs use any                      # clear it
machinarchy envs remove old-lab               # type the name; in a script: --confirm old-lab
```

`--access ENTRY` of `envs add` and `envs update` names the access entry that a new host gets when an [import](import.md) names none for it, also when an API token imports. Only the workspace owner chooses it, in a login session, and never an entry with a password, because that would go to whatever answers at the address in a file. Hosts that exist stay as they are. An entry that is chosen somewhere cannot be removed, nor get a password; take it away first with `envs update NAME --no-access`.

`envs use` only changes the CLI config; the env must exist on the server. `--protected` is held by the **server**: it refuses host changes (`hosts remove`, `move`, `trust`, a spec update) and runs in a protected env unless the call carries `confirmEnvironment` with the env's name (HTTP 409 `protected_environment_confirmation_required` otherwise), for every client including `curl`. A run that touches several protected envs needs every name. Only the workspace owner can unprotect an env (`PUT /api/v1/environments/{id}` with `"protected": false`; the change is audited). `envs` shows it as `yes`. Against a server that predates this the old **local guard** remains: it lives in the CLI config of this computer, protects you from your own typing mistakes only, asks for a yes first and is shown as `yes (local)`. `envs remove` is confirmed by typing the env's name (`--confirm NAME` in a script, `--yes` is not enough); a protected env also needs `--confirm-env NAME` in a script (the flag repeats, one name for each protected env a call touches). Removing an env clears it as the active env and drops its local guard; this command deletes no host. Every host is in exactly one env: a new server has an env called `default` (it cannot be deleted or renamed), and a host added without `--env` or an active env joins it. The server refuses to delete an env that still has hosts (move or remove them first); `hosts move` moves a host.

## Hosts

```sh
machinarchy hosts                             # NAME ENV ADDRESS HOW STATUS CHECKED TAGS
machinarchy hosts --status attention          # everything that is not ready (or: ready, all)
machinarchy hosts show web-01                 # status, env, address, access, conditions, host keys, facts, recent runs
machinarchy hosts tag web-01 tier=web canary- # KEY=VALUE sets, KEY- removes
machinarchy hosts remove web-01               # type the name; in a script: --confirm web-01
machinarchy hosts import fleet.yaml --dry-run # check a YAML/CSV file of up to 100 SSH hosts; add --yes to register them (owner)
machinarchy hosts import ~/.ssh/config        # the hosts you already have for ssh
machinarchy hosts import inventory.ini        # the hosts of an Ansible inventory
machinarchy hosts add web-01 --agent          # register an agent host and print the command that installs the agent (owner); --for ASSIGNMENT adds what the root service may do
machinarchy hosts packages web-01             # installed packages an agent host last reported
machinarchy hosts join-tokens                 # tokens with which new servers add themselves (owner)
machinarchy hosts join-tokens create web --access deploy --max 20 --tag tier=web > join.sh   # --forget-after 7d removes servers that are gone
machinarchy hosts enroll web-01               # that command again, with a new one-time token; also --ttl, --revoke-old
machinarchy hosts enroll web-01 --token-out web-01.blob   # an install blob for the installer from GitHub; also --show-controller-key
machinarchy hosts revoke-agent web-01                 # type the name; --yes is not enough
machinarchy hosts revoke-agent web-01 --agent-id ID   # when the host has several agents
machinarchy hosts revoke-agent --agent-id ID          # an identity without a host; type the ID
machinarchy hosts revoke-agent --unused               # every identity without a host, after showing them
```

`STATUS` is one of `ready`, `waiting for key approval`, `key changed`, `checking`, `cannot connect` or `needs attention`, worked out from the host's conditions (`hosts show` shows the reasons too, each with why and the next step; `-o json` has them as `reason` and `explanation`). `HOW` is `ssh` or `agent` (from the access entry). `CHECKED` (`Last check` in `hosts show`) is when the server last checked the host, in local time, or `-`; a ready SSH host is checked every 10 minutes by default, and `hosts check` does not change this time. Tags follow the controller's rules (letters, digits, `.`, `_`, `-`; keys may also hold `/`; at most 63 characters; `name`, `id`, `status`, `environment` and a few more are reserved); the CLI checks them before sending, and a host that changed meanwhile is reported as "the host changed", not overwritten. `hosts remove` takes the host out of the inventory and revokes the identity of its agent, which stops within about 15 seconds; the agent program, the access entry and the credentials are kept, and the machine is not touched; the output says so. A host in a locally protected env (`envs add --protected`) also needs the env's name (typed, or `--confirm-env ENV` in a script) for `tag` and `remove`. `hosts move NAME --env ENV` moves a host to another env (it keeps its name, tags and access); a locally protected source or target env needs its name typed (or `--confirm-env` in a script), and against a server that predates envs on hosts it reports that the host did not move. `hosts trust NAME` (owner) is the only way to approve SSH host keys (the old `trust host` is gone). First trust: the CLI shows the keys the controller saw and you are asked about each key: compare it with the machine and type `yes`, press Enter to leave it out, or type `no` to trust nothing. In a script use `--fingerprint SHA256:...` (repeatable), which must be a key the controller saw; exactly the keys given are trusted, and one is enough to connect. `--yes` never approves a key, and without a terminal and without `--fingerprint` nothing is trusted. A host that already trusts keys is changed only with `--replace`: the old and new keys are shown, you type the first 8 characters of each new key (keys already trusted and still shown stay; with `--fingerprint` only the given keys do) and then the host's name (`--confirm NAME` in a script); a locally protected env also needs its name. `hosts trust --all-pending [-l TAGS]` asks about each waiting host in turn, needs a terminal and is refused with `--no-input`. `hosts check NAME` (operator or owner) asks the server to connect to the host now and checks the address policy, the trusted SSH host key and the sign-in. It shows each step (address, port, host key, sign-in, executor) and stops at the first that fails; the executor step is not tested but shows what the last run found and when. It runs no command, trusts no key and changes nothing: a changed or unknown key fails closed with the reason (`HostKeyChanged`, `HostKeyPendingApproval`, `HostKeyNotTrusted`) and the next step (`hosts trust`, with `--replace` for a changed key). The exit code is 0 when the host is ready and 1 when it is not; `-o json|yaml` prints the server's answer; a check already running for the host is refused (exit 7). Agent hosts report their connection state. `hosts check web-01 web-02`, `hosts check --tagged tier=web` (`-l`) and `hosts check --all` answer "can I reach everything?": four hosts are checked at once, and each gets one line (`ready`, `not ready` or `not checked`, the reason in words with its name, and the next step), those that are not ready first, then a count. A host that could not be checked, for example because a check of it is already running, is `not checked` with the server's answer and does not stop the others; a check refused by the server's rate limit is sent again. The exit code is 1 when any of them is not ready, and `-o json|yaml` prints a list. Every name must exist, or nothing is checked; tags that match no host exit 6. `--all` and `--tagged` follow the active env, like `hosts`. `hosts add [NAME [ADDRESS]]` (owner) brings a machine reached over SSH under management. Without arguments it asks (name, address, how to sign in: a new key, a new password or an existing access entry, then the host-key policy for a new entry); `back` returns to the previous question and nothing is sent to the server until every answer is in. Then it registers the host, waits (`--wait`, default 90 s, `0` = do not wait) for the server to see the host's SSH key, shows the keys **the server saw** and asks you to type `yes` for each; Enter leaves a key out, and with none confirmed it leaves the host `waiting for key approval`. With the `tofu` policy (lab only) nothing is asked and the server trusts the first key. `--yes` never approves a key. Scripted form: `hosts add NAME ADDRESS --access ENTRY --no-input` registers the host and trusts nothing (it prints the exact `hosts trust` command); `--trust-fingerprint SHA256:...` trusts exactly that key if the server saw it, otherwise it refuses and lists the seen keys. `--user` with `--key-file` or `--password-stdin` creates the access entry on the way (`--access-name`, `--host-key-policy`); `--tag K=V` is repeatable; `ADDRESS` is `HOST` or `HOST:PORT` (default 22) and is checked before any request. A duplicate name exits 7; a host the server cannot reach is registered and reported as `cannot connect` with the server's reason (exit 0). The host is placed in the active env (`--env ENV` or `envs use`); without one the server uses `default`. There is no env question in the wizard: the active env is used. A server that predates envs on hosts is reported ("this server ignored the env"). `-o json` prints the host. The wizard ends by printing the command that repeats it without questions.

**Facts.** `hosts show` prints what the host last reported through a `system.facts` run (OS, kernel, architecture, CPUs, memory, root disk, mounted disks, network interfaces and custom facts, noting when some custom input was left out) and when it was collected, in local time, or `none reported`. In `-o json|yaml` it is the `facts` key, `null` when none are stored. Facts are observations: nothing refreshes them automatically, so check the collection time, and the host list does not include them. Disks and interfaces show `not reported` when the agent runs in a container, on a system other than Linux, or predates protocol v0.1.1; an agent lists at most 16 of each (8 addresses per interface).

**Bulk import.** `hosts import FILE` (`-` reads standard input; `--format yaml|csv|ssh-config|ansible` when the name does not tell) registers up to 100 SSH hosts. YAML is a `hosts:` list of `name`, `address` and optionally `env`, `access` (an access entry name) and `tags` (a map); CSV has a header with `name`, `address` and optionally `env`, `access`, `tags` (`k=v;k2=v2`). Unknown keys or columns are refused, the file is limited to 1 MiB, and every entry is checked locally (name, `HOST[:PORT]`, tags, repeated names) and its env and access names are looked up before anything is written. The server then validates the whole file (`validateOnly`) and the per-host result is shown; only after you confirm (or `--yes`) are the hosts registered. `--dry-run` stops after that check. The import only adds: an existing name is reported as `conflict` and left alone, and hosts are independent, so a failure never rolls back another host (exit 8 when some failed, 9 when all did). If the check finds a problem the import stops with nothing written, unless `--skip-invalid` registers the hosts that passed. Binding an access entry needs the owner. It runs no command and trusts no SSH key: use `hosts trust --all-pending` afterwards. Agent hosts are not imported (`hosts add --agent`). `-o json|yaml` prints the server's result. `--access NAME` is the access entry of every host that names none.

**Import from ssh or Ansible.** `hosts import` also takes the files you already have. It shows what it leaves out and why, then the same check and question as above. It only reads files: no script is run, nothing is connected to, no private key or password is read, sent or shown. A key that the file names is printed as a hint; store it with `access add --key-file`.

| | `ssh-config` | `ansible` |
|---|---|---|
| Chosen for | `~/.ssh/config`, a file called `ssh_config` | `.ini`; give `--format ansible` for a YAML inventory or a file without an ending |
| Read | `Host` names, `HostName` (with `%h`), `Port`, `User`, and `Include` in the same folder or below it; as in ssh, the settings of `Host *` and other patterns count for the hosts that match | INI and YAML: host names, ranges such as `web[01:10]`, `ansible_host`, `ansible_port`, `ansible_user` of a host or its groups; a host of the group `web` gets the tag `group-web=true`, also for the groups above it |
| Left out | patterns, `Match` blocks, hosts behind `ProxyJump` or `ProxyCommand`, second names of a host, Git services such as `github.com` | other variables, templates (`{{ }}`), values of Ansible Vault, connections other than SSH, hosts behind a jump host, `group_vars` and `host_vars`, dynamic inventories |

Without `--access` it asks for an access entry once for each login that the file names; in a script the hosts get none. A host that is registered already is skipped, so you can import the same file again after it grew: with nothing new it says so and ends with exit code 0. Damage in the file ends the command with the number of the line. A file with more than 100 hosts has to be split.

**Packages.** `hosts packages NAME` prints the installed packages an agent host last reported through `system.packages` (name, version, architecture), the package manager, the collection time in local time and, when some packages were left out, that the list is incomplete. It reads the stored inventory and asks nothing of the host. In `-o json|yaml` it is the `inventory` key, `null` when none is stored (SSH hosts have none). See [package inventory](../operator/observability.md#package-inventory).

**Agent hosts.** `hosts add NAME --agent` (no address) reuses or creates the access entry `agents`, registers the host and issues a one-time token; `hosts enroll NAME` issues a new one later. The command to run on the machine goes to standard output only; it fetches the installer from the server and holds the token (shown once, valid `--ttl` 1m-24h). What to know about it goes to standard error and never repeats the token. It is one line, or three with a checksum where a machine may not know the server's certificate; without the token it asks for it, and on a machine that has joined it updates the agent ([installing the agent](../operator/agents.md#enrolling-a-host)). `-o json` has it as `installCommand`. `--token-out FILE` writes an install blob instead, for the installer from GitHub: one base64 line with the server URL, the controller public key and the token, in a new file (mode 0600, never overwrites). `hosts add NAME --agent --for ASSIGNMENT` (repeatable) adds `--allow 'LINE'` for each line that the assignment needs, readable and checked, so that a configuration can be applied at once; the assignment has to match the new host, so give its tags with `--tag`. `--agent-url URL` puts another address for agents in such a blob and prints it; a server that hands out no installer gives the blob too. `--revoke-old` revokes this host's earlier unused tokens. Agents reach the controller only through its gateway (ADR-059), so there is no broker address or credential to give. The old `--nats-url`, `--nats-creds-file` and `--remember` are removed: using one is refused (exit 2, nothing sent) and names `machinarchy hosts enroll NAME`. `hosts revoke-agent` revokes the agent identity only (the host stays, the machine is untouched); the server says which agent serves the host (an older one does not: there the agent is found from the host's used enrolment token), and with none, or more than one to choose from, it refuses and asks for `--agent-id ID`. `hosts agent-tokens revoke ID` ends an unused token by its ID, for example when its secret was lost. A server without an agent gateway answers "this server has no agent gateway".

**Root executor.** `hosts prepare [NAME... | -l TAGS] [--access ENTRY] [--for ASSIGNMENT] [--allow LINE] [--drop LINE | --drop-unused | --remove]` (owner) installs, updates or removes the [root executor service](../operator/execution.md#preparing-an-ssh-host) on SSH hosts with a login that can use `sudo`, and adds the exact lines to [what the host allows](#what-a-host-must-allow). `ENTRY` must not be the host's own access entry. Without names it takes the hosts of the assignment. It first looks at each host's list, which changes nothing, and shows what stays, what is added and what is taken out, and which access entry signs in with `sudo`; `--dry-run` stops there. Lines and comments written by hand always stay. It then asks to confirm and waits: the exit code is the one for "waiting for approval", and `run ID --approve` starts it, by another owner. That command shows the same lists before it asks, also with `--quiet`. In a workspace with one owner the same command [confirms it](../operator/execution.md#a-workspace-with-one-owner): it asks for the name of what gets root (`--confirm NAME` in a script; `--yes` is not enough) and then for a code from your authenticator app, which only a terminal can give. Such a run holds at most 10 hosts.

**Root executor on a host with the agent.** `hosts prepare NAME --for ASSIGNMENT` (owner, in a login session) prints a command for it instead, with one `--allow 'LINE'` for each line and no token, on standard output. Whoever is root there runs it. The server cannot write that list, so it needs no `--access` and no approval, and nothing says whether somebody ran it. The audit trail has an event `executor.lines_issued` for each host, with the lines and who asked. `--allow LINE` adds one more line; `--dry-run` shows the lines and records nothing; `-o json` gives `hosts`, `lines` and `installCommand`. Without names it takes every host of the assignment: those over SSH need `--access` and get their run, and the command for the others then goes to standard error. Lines are taken out by hand there. The API is `POST /api/v1/managed/host-permissions`.

**Join tokens.** `hosts join-tokens create` prints the start script of new servers, which then add themselves as hosts; see [new servers that add themselves](join.md).

Binding a host to an access entry needs the workspace owner. Hosts on an `agent` entry are reached through their enrolled agent (see [enrolling a host](../operator/agents.md#enrolling-a-host)). The older `hosts|profiles`, `create host|profile|agent-token`, `delete host|profile|agent-token`, `label host` and `trust host` commands are removed, without aliases: use `hosts`, `hosts show`, `hosts add`, `hosts remove`, `hosts tag`, `hosts trust`, `hosts enroll` and `access`.

## Host groups

A group is a saved selection of hosts ([ADR-071](../adr/ADR-071-named-host-groups.md)): tags (the same grammar as `-l`), other groups, or both. Its members are the union of the two and are worked out every time it is used; there is no list of hosts (use a tag for that).

```sh
machinarchy hosts groups                                   # NAME TAGS INCLUDES DESCRIPTION (-q: names)
machinarchy hosts groups create web --tagged tier=web      # --include GROUP is repeatable; --description TEXT
machinarchy hosts groups create front --include web --include lb
machinarchy hosts groups show front                        # -o json|yaml: the server's document (includes are IDs)
machinarchy hosts groups update web --tagged 'tier=web,!canary'   # also --no-tags, --include, --no-include
machinarchy hosts groups delete web                        # asks first (--yes in a script); no host changes
machinarchy hosts --group front
machinarchy run --group front -- uptime
```

A name is 1 to 63 characters of `a-z`, `0-9`, `_`, `.` and `-` and cannot change. `update` keeps what it does not name; `--include` replaces the whole list. It is refused (exit 7) if the group changed while it was being edited. The server refuses a cycle, deleting a group that another includes, and anything over its bounds. Readers can list and show; operators and owners can change groups, which changes what others' `--group` runs reach. An empty value (`--tagged ""`, `--include ""`, `--group ""`) is refused, so an unset shell variable never widens anything. Upgrade every server replica before using groups.

## Host relationships

A relationship declares that one host depends on another, optionally naming a service at either end ([ADR-091](../adr/ADR-091-host-relationships.md)). Nothing derives them: only what you declare exists. A plan lists them (see [plan impact](#plan-impact)); they change nothing about runs or applies.

```sh
machinarchy hosts relationships                            # ID FROM "DEPENDS ON" (-q: IDs)
machinarchy hosts relationships --host db-1                # those naming db-1 at either end
machinarchy hosts relationships create web-1 db-1          # web-1 depends on db-1
machinarchy hosts relationships create web-1 db-1 --service shop.service --on-service postgresql.service
machinarchy hosts relationships delete ID                  # asks first (--yes in a script); no host changes
```

Hosts are given by name or ID; a name used in more than one env is refused, so use the ID. A service is a label: nothing checks that it exists. A relationship cannot be edited: delete it and create another. Deleting a host deletes its relationships. A workspace holds at most 1000, and at most 100 may name one host. Readers can list; operators and owners can create and delete.

## Running programs

`run` is the one command for running, listing, following, retrying and cancelling runs. A program is an argument list, never a shell string. Before anything is sent it shows the hosts, the command and the limits on stderr and asks (`[y/N]`); the run is bound to the hosts you saw, so if the set changed meanwhile the server refuses it (exit 7, "Nothing ran") and you run it again.

```sh
machinarchy run --on tier=web -- systemctl is-active nginx
machinarchy run --on 'web-*' --except web-02 -- uptime
machinarchy run --on db-01 --do service.status service=postgresql.service
machinarchy run --on all --detach -- /opt/backup/run.sh
machinarchy run --group web --group lb -- uptime
machinarchy run                                  # the recent runs
machinarchy run r-4k2p9x1a                       # the grouped result of one run
machinarchy run r-4k2p9x1a --host web-01         # the full output of one host
machinarchy run r-4k2p9x1a --follow              # watch a run that is going
machinarchy run r-4k2p9x1a --retry-failed        # a new run on the hosts that failed
machinarchy run r-4k2p9x1a --export run.json     # save a finished run and its output
machinarchy run r-4k2p9x1a --approve             # owner: let a held run start
machinarchy run r-4k2p9x1a --cancel              # ask for the run to be cancelled
```

**Where to run (`--on`, `--except`).** Host names (`web-01,web-02`), a name pattern (`web-*`, expanded by the CLI over the hosts in scope so the preview shows the real hosts), tags (`tier=web` or `tier=web,region in (eu,us)`), or `all`. Names and tags are not mixed in one `--on`. `--except` takes names or patterns. The active env limits the hosts (`environment=ENV` is added to a tag selector; a name outside the env is refused). With no env chosen (`--env`, `MACHINARCHY_ENV` or `envs use`), see [the table below](#where-a-run-goes-when-no-environment-is-chosen). `--env any` lifts the limit and reaches every host. A tag called `env` is just a tag: use `--env` to pick an env, and `--on environment=X` is refused when the active env is not X. One run targets at most 200 hosts; more is refused before the preview (the limit is final; the server refuses a 201st target too).

<a id="where-a-run-goes-when-no-environment-is-chosen"></a>**Where a run goes when no environment is chosen:**

| `--on` | On a terminal | In a script, or with `--no-input` |
|---|---|---|
| Host names | Found in any environment | The same |
| Tags, a pattern, `--group` or `all`, and every match is in `default` | Runs there | Runs there |
| The same, and every match is in one other environment | Uses it; the preview names it | Refused with exit code 2; the error gives the command with `--env` |
| The same, and the matches are in several environments | Asks which one; "all of them" is a choice, never the default | Refused with exit code 2; the error gives the command with `--env` |

`--yes` answers the run, never the environment. A protected environment still needs its name typed, or `--confirm-env`. What is saved or started from a definition (`schedules`, `assignments`, `workflows`) does not follow the table: with no environment chosen it uses `default`, and a stored rule names it. When nothing matches in the environment, the error says where the matching hosts are, if you may see them.

**Groups (`--group`).** `--group NAME` (repeatable, at most 10) runs on the union of those [groups](#host-groups). `--on` may then be left out or hold only tags, which narrow the groups; host names, patterns and `all` are refused. `--except` works as usual, and the active env still narrows the result. The preview lists the groups. If the server does not confirm that it applied them (a server or replica that predates groups), nothing is sent. A submission handled by an older replica selects other hosts and fails with "the set of hosts changed" (exit 7).

<a id="hosts-that-cannot-run-programs"></a>**Hosts that cannot run programs.** A host reached through an agent runs capabilities (`--do`), not programs. When a program's target has such hosts, the preview names them under **Left out** with the reason and asks whether to run on the others. In a script, with `--yes` or with `--no-input` nothing runs (exit 2) unless you add `--skip-unsupported`; if no matched host can run a program, nothing runs either way. A run leaves out at most 1,000 hosts; the limit of 200 hosts counts only those that run. The result of the run, `run ID`, `-o json` (`leftOut`) and the run's page in the web UI name the left-out hosts again. This holds for `run --template` too. A host without an access entry, or a removed or disabled one, still refuses the whole run. A schedule and a workflow never leave a host out: they refuse such a target. `schedules run` asks on a terminal and refuses in a script.

**The preview and the confirmation.** The first line is `[SERVER · ENV]`, then the number of hosts and their names (compressed: `web-[01-14]`), the command, which env the hosts are in and the limits. `--yes` answers the `[y/N]`. In a protected env (held by the server, or by the local guard on an older server), you type the env name instead (`--confirm-env ENV` in a script, plus `--yes`; `--yes` alone is refused); a run whose hosts reach a guarded env is guarded wherever it was started. `--on all` outside any env asks you to type the number of hosts (or `--yes`). `--dry-run` shows the preview and sends nothing. A command that can cut the connection or cannot be undone (`reboot`, `shutdown`, `rm -r`, `mkfs`, stopping `ssh` or the network; also behind `sudo` and in `sh -c`) has a **Careful** line that says so, and an owner sees it again with `--approve`. `schedules create` and `update` show it too, and `workflows create` and `publish` name the step. It is a hint: it asks nothing more, and a command without it is not safe because of that. What may run is decided by the server's allow list and by approval.

**Waiting.** A run is watched by default: a progress line on stderr (redrawn on a terminal, a plain line every 10 seconds otherwise), then the grouped result on stdout: hosts that printed the same are one line, failures first, `web-[01-12,14]` host lists, a sample of each group's output, a legend for hosts that timed out or whose outcome is unknown ("may still have run"), and a note when succeeded hosts printed different output. `--no-groups` shows one block per host, `--groups N|all` the number of groups, `-o json|yaml` the same result as data, `-q` only the run ID. The exit code is 0 when every host succeeded, 8 when some did not, 9 when none did; `--fail-on-drift` makes a clean run that printed different output exit 8. `--timeout` (default 60s, at most 24h) is per host and `--concurrency` (1-20, default 5; detached runs take 1-200 and default to all hosts) is how many hosts work at once, counted until each is finished.

**Detaching.** `--detach`, or a `--timeout` above 15 minutes, runs the command detached on the hosts (a supervisor keeps it running) and `run` returns as soon as the run is accepted; follow it with `run ID --follow`. `--wait-timeout 10m` stops watching after that long and exits 5; the run keeps going.

**Ctrl+C.** Pressing it while watching only stops the watching: "Stopped watching. The run keeps going on the hosts." with the `--follow` and `--cancel` commands, exit 130; a second Ctrl+C ends the process at once. Pressing it while the run is being sent prints that the run "may or may not have been created" with `Next: machinarchy run`; the CLI never sends it again by itself. The same message appears when the connection drops at that moment (exit 4). A watch that loses the server (several failed polls in a row) prints "Lost contact with the server; the run keeps going." with the resume command (exit 4).

**The web address.** After a run is accepted, and in `machinarchy run ID`, the CLI prints `Web:  SERVER/runs/ID` on standard error when the server serves the web UI. It prints nothing with `--quiet`, `-o json` or `-o yaml`, and for a server built without the UI or too old to say.

**Saying why.** `--reason "disk full, ticket 42"` records why the run was started: one line of at most 200 characters, also with `--template`. Whoever approves or reads the run sees it, in the preview, in `run ID` and in the web UI; who may not see the arguments does not see it either. It cannot be changed afterwards, and `--retry-failed` does not copy it but takes its own. It is stored like the arguments and is not masked, so do not write passwords in it. The audit event records only that a reason was given. A server that predates it may refuse the run or ignore the reason; the CLI warns about the latter.

**Asking for a second pair of eyes.** `--ask-approval` holds the run until another owner approves it, also when no rule of the server asks for that, and also with `--template` and `--do`. It then waits like any [held run](../operator/execution.md#run-approval): the same time limit, the same `run ID --approve`, and whoever started it cannot say yes. When nobody else could approve it, for example in a workspace where you are the only owner, it is refused at once and nothing runs. `run ID` and the approver see why a run waits. A server that predates the flag refuses the run.

**Asking without the right to run.** Where an owner of the server turned it on ([`MACHINARCHY_RUN_REQUESTS_ENABLED`](../operator/execution.md#asking-without-the-right-to-run), off by default), somebody who may only look can ask for a program with the same flag: `machinarchy run --on web-01 --ask-approval -- systemctl restart nginx`. Without the flag the server refuses it and names the flag. It starts when an owner says yes. This is for people who signed in, not for API tokens, and for programs, not for `--template` or `--do`. One host where you may not run makes the whole run wait. At most 5 of yours can wait at once, and 20 in 24 hours. Afterwards you see the command and whether it worked, not what it printed. `run ID --cancel` takes it back, and `run ID --retry-failed --ask-approval` asks again for the hosts that failed.

**Who ran what.** `machinarchy run ID` prints the command, who asked and, for a run that needed a second person, who approved, rejected or confirmed it and when. `-o json` has the same as `command`, `createdBy`, `createdByName` and `approval`. Who may not see the arguments does not see the command; names are shown to who may list the members (an owner who signed in) and for your own account, others see `user N`.

**Sending again safely.** The CLI never sends a run twice by itself. Every run is sent under a key; when no answer came, the CLI shows it as `--idempotency-key KEY`. Run the same command with that key and you get the run already created instead of a second one. Scripts can choose the key themselves (1 to 128 characters of `A-Z a-z 0-9 . _ : -`), also for `run ID --retry-failed`. The same key with a different command, targets or reason is refused (exit 7, "Nothing ran"). A server that predates keys ignores it; the CLI then warns that sending again would run it again. Keys are yours alone and last as long as the run.

**Retrying a host (`--retry`).** `--retry N` (2 to 5, the first try included) says the program is safe to run again, also if a try may already have started or finished; without it a host is tried once. A host is tried again after a refused or failed connection, a busy connector, a timeout or a non-zero exit, never after a host key or authentication failure, a changed host, a disabled access profile or a cancel. `--retry-backoff DURATION` is the wait before the second try (default 5s, at most 5m); it doubles after that, up to 5m. The wait keeps the host's `--concurrency` slot, `--timeout` applies to each try, and the output kept is the last try's; `run ID --host NAME` ends with the number of tries. It does not work with `--detach`, a `--timeout` above 15 minutes or `--do`, and a restart of the controller ends the run without further tries. A server that predates it runs the program once, and the CLI warns. `--retry-failed` does not carry it over: it is a new run, and each of its hosts is tried once.

**Export.** `run ID --export FILE` saves a finished run with the output the server still holds as indented JSON (`-` prints it instead). The file is new and readable only by you; an existing file is kept unless you add `--force`. Only people who may execute runs can export, because output can contain secrets; each export is an audit event (`operation.exported`, no output in it). A run that has not finished answers with a conflict. Output cleared by retention (`MACHINARCHY_RUN_OUTPUT_RETENTION`, ADR-066) is exported as expired (`outputExpired`), so export before it expires. The run itself is deleted after a year by default, see [how long finished work is kept](../operator/execution.md#how-long-finished-work-is-kept).

**Approval.** A server can hold broad or destructive runs for a second person (`MACHINARCHY_RUN_APPROVAL_MIN_TARGETS`, `MACHINARCHY_RUN_APPROVAL_PROGRAMS`; off by default, see [run approval](../operator/execution.md#run-approval)). This covers programs and capabilities (`--do`); the approver also sees a capability's input. `run` then prints that the run waits, prints only its ID with `-q`, does not watch it, and exits 10. An **owner other than the person who started it** decides with `run ID --approve` or `run ID --reject`: the command and the hosts are shown and you confirm (`--yes` in a script). When whoever asked may not run commands in some of the environments, the first line says so and where, also with `-q`; the CLI sends back what it showed, and if that changed in between, nothing starts and you look again. Characters in the command that nobody sees are pointed out. Approving queues the run as submitted; rejecting cancels it and nothing runs. An owner who added, invited or raised that person in the last 7 days cannot approve either, and accounts that one person set up cannot approve for each other: the error says who set up which account and from when it works, and rejecting still works ([details](../operator/execution.md#run-approval)). The same holds for rollouts, workflow runs and `assignments approve`. **The only owner** of a workspace uses the same commands to confirm such a change, also their own: they ask for a code from the authenticator app, and the history says `confirmed`, not `approved` ([details](../operator/execution.md#a-workspace-with-one-owner)). A run nobody decides is cancelled when its window closes. The person who started a run can still cancel it with `--cancel`.

**Retry and cancel.** `--retry-failed` starts a **new** run (new ID) of the same command on the hosts of run ID that failed or timed out. Hosts whose outcome is unknown (`Lost`, `Interrupted`) and hosts that were cancelled are skipped and listed, because the command may already have run there; `--include-unknown` and `--include-cancelled` add them with a warning. The preview, confirmation and protected-env rules apply as for any run, and the old run is not changed. The new run records the run it retries: `retryOf` in its JSON and `retry_of` in its audit event. The server accepts that link only for hosts of a finished run that did not succeed there, with the same program or capability input, and only from someone who may see that run's arguments; an older server starts the run without it, and the CLI warns. The command is read from the old run, which operators, owners and whoever asked for it can see. `--cancel` asks the controller to cancel and then follows the run to its end (or returns at once with `--no-wait`). Who may cancel: the person who started the run, while they hold the right to run commands in some environment or when they asked for it without that right, or anyone with that right in the environment of every host the run has now; so a member who is operator in staging only can cancel their own staging run but not a run that also covers production. A member without that right in the workspace role sees the run without its arguments and output. The same holds for pausing and aborting a workflow run; resuming one needs the right in the environment of every host with steps left, and having started it is not enough. A cancel is a request: the CLI never says a run "stopped" before the controller reports the final state; a host that finished first keeps its result, and a host that could not be reached while cancelling is flagged ("the command may still be running there").

**Capabilities.** On agent hosts, `--do NAME [KEY=VALUE...]` calls one of the agent's capabilities instead of a program (`system.facts` and the privileged [`executor.probe`](../operator/execution.md#privileged-tasks), both without inputs, also work on SSH hosts). The inputs are text and are sent unchanged as one JSON object; `--input-json '{...}'` is for values that are not text (not together with `KEY=VALUE`). The known capabilities are `runtime.info`, `system.facts`, `service.status`, `service.control` and `system.packages`; the server decides what it accepts and the CLI changes no name or value. A program on an agent host is refused by the server, and the CLI points at `--do`.

**The list of runs.** `machinarchy run` shows what ran, who asked, when, how long it took (`so far` for a run that goes on) and the result. A run that did not start because an owner rejected it says `rejected`, and one that nobody decided says `not decided in time`; both have the state `Cancelled`, and `-o json` has `approvalDecision` (`approved`, `rejected` or `expired`). What ran is the template's name, or the command, cut at 60 characters; `-o json` has `title` with up to 200, and `template`. Control characters are spelled out as `\u{1b}`. A caller who may not see the arguments of a run gets `(hidden)` and `titleHidden` instead of the command, but still a template's name. The person's name is sent only to an owner's login session, and to the person who asked; others see `user ID`. With a server that predates this the CLI reads each listed run on its own.

**IDs.** A run is shown as `r-` and the first 8 characters of its ID. Any unique prefix of at least 6 characters works, with or without `r-`; it is looked up among the 500 most recent runs. Readers can list runs and see states and exit codes but not the output, nor the command (`(hidden)`) of a run they did not ask for.

The old `run -l|--host|--all|--exclude|--wait|--capability|--input`, `get operations`, `cancel operation` and `logs operation` are removed, without aliases.

Errors and verbose structured logs go to stderr. Resource output goes to stdout, so it can be piped without log lines mixed into the data.

## Run templates

A run template saves a program, its arguments and a default target under a name, as numbered revisions that never change (ADR-106). A template allows nothing by itself: the execution setting and allow list, approval and protected environments apply to every run from it. Do not put secrets in one.

```yaml
# restart.yaml
description: Restart a systemd unit
program: systemctl
args:
  - value: restart
  - param: {name: unit, type: unit, default: nginx}
targets: {selector: tier=web}
timeoutSeconds: 120
```

A fixed argument may also stand alone: `args: [-h]` means the same as `args: [{value: -h}]`.

```sh
machinarchy templates create restart --file restart.yaml
machinarchy run --template restart --param unit=sshd --on tier=web
```

A run that worked can be saved without writing a file:

```sh
machinarchy templates create restart-nginx --from-run r-4k2p9x1a
```

It shows the template and asks (`--yes` skips the question). The time limit, hosts at once and retry of the run are kept. Every argument becomes a fixed `value`, saved as it is, so do not save a run whose arguments hold a secret. The run's hosts are saved as the default target only with `--with-hosts`. It refuses a run that is not a program, one whose command is hidden from you, one with an argument that looks masked (`***`), and one that came from a template, which it names. A detached run is saved without `--detach`: add it when you run the template.

Each entry of `args` is exactly one argument: a fixed `value` or a `param` of type `unit`, `word`, `int`, `path` or `any`, which never accepts a value starting with `-`. `concurrency` and `retry` (`maxAttempts`, `backoffSeconds`) are optional. A detached run takes no retry, so the template's is left out.

A `param` can list the only values it takes, up to 100. The web UI then shows a list to pick from, and the CLI names the values when one is missing or wrong:

```yaml
  - param: {name: stage, type: word, allowed: [test, live], default: test}
```

Each value, and the default, must fit the type, and the default must be in the list. Values are compared exactly, with upper and lower case. The server refuses any other value, whoever sends it. **This is no permission:** it keeps a person from a mistake in this template, and whoever may run programs can still run the same command with another value without the template. To limit what may run at all, use the [execution policy](../operator/settings.md#execution-policy). Revisions without a list work as before. A server that predates lists refuses the file and stores nothing.

| Command | Does | Needs |
|---|---|---|
| `templates` | Lists names, latest revisions and descriptions | `operations:read` |
| `templates show NAME` | The program, arguments and target of a revision (`--revision`) | `runs:execute` |
| `templates validate FILE` | Checks a file as `create` does and stores nothing; exit codes as for [`configs validate`](#configurations-and-assignments). It does not say whether the program may run | `runs:execute` |
| `templates diff NAME [FROM [TO]]` | Which lines changed between two revisions, by default the last two | `runs:execute` |
| `templates create NAME --file FILE`, `publish NAME --file FILE` | Stores a first or a new revision (`--expected-revision`); nothing runs | `runs:execute` |
| `templates create NAME --from-run ID` | Saves the program of a run as a template (asks first; `--with-hosts`, `--yes`); nothing runs | `runs:execute` |
| `templates delete NAME` | Deletes it with all revisions (asks first; `--yes`). Past runs keep the name and revision | `runs:execute` |
| `run --template NAME [--param K=V]...` | Shows the command and hosts, asks, and runs it (`--revision`, `--timeout`, `--concurrency`, `--retry`, `--detach`) | `runs:execute` |

Without `--on` or `--group`, `run --template` uses the template's default target as saved, in every environment; if you have chosen an environment, it refuses until you give `--on` or `--env any`. `run ID --retry-failed` repeats the stored command as an ordinary run that does not name the template.

The API is `/api/v1/managed/run-templates` (list, create), `.../{id}` (read, `DELETE`), `.../{id}/revisions` (publish), `.../{id}/revisions/{number}` and `.../validate` (check a `spec`, store nothing). `POST /api/v1/managed/operations` takes `"template": {"ref", "revision", "values", "detach", "timeoutSeconds"}` in place of `task`; without `hostIds` and `targets` it uses the default target.

## Schedules

A schedule starts a run on a timetable with nobody watching ([ADR-073](../adr/ADR-073-scheduled-runs.md); what happens at each time is in [execution](../operator/execution.md#scheduled-runs)).

```sh
machinarchy schedules                                      # NAME CRON ZONE STATE NEXT LAST (-q: names)
machinarchy schedules create backup --cron '0 3 * * *' --on db-01 -- /opt/backup/run.sh
machinarchy schedules create check --cron '*/15 * * * *' --on tier=web --max-targets 10 -- systemctl is-active nginx
machinarchy schedules show check                           # next run, last outcome, suspension reason
machinarchy schedules run check                            # try it now, as an ordinary run by you
machinarchy schedules update check --max-targets 20        # what you do not name stays
machinarchy schedules disable check
machinarchy schedules enable check                         # shows the hosts and asks again
machinarchy schedules delete check                         # past runs stay
```

**What and where.** The flags of `run`: `--on`, `--except`, `--group`, `--do`, `--input-json`, `--timeout`, `--concurrency` (not capped by today's number of hosts), `--detach`, `--retry`, `--retry-backoff` (`update` also has `--no-retry`). Timetable: `--cron` (five fields: numbers, `*`, lists, ranges, `/step`; weekday 0 is Sunday; at most every 5 minutes), `--time-zone` (IANA, default UTC; the times the CLI shows are in the time zone of your computer), `--starting-deadline` (1m to 24h, default 5m).

**Rule or kept hosts.** Tags, groups and `all` are stored as a rule that is worked out every time, and need `--max-targets` (1 to 200): a time that reaches more is refused, never cut short. The active env stays part of the rule. Anyone who can change tags or groups changes what the rule reaches. Host names and patterns are matched once and those hosts are kept; `--pin` does the same for tags, groups and `all`. Kept hosts are not narrowed by an env later.

**Preview and confirmation.** `create`, `update` and `enable` show the hosts, the command and the timetable and ask, like `run` (`--yes`, `--confirm-env`, `--dry-run`). The confirmation of a protected env is stored and used at every time. On `create` and `update` a rule is bound to the hosts shown: if they changed meanwhile, nothing is saved. `enable` cannot bind it; the rule is worked out at each time anyway. `--env` applies to `create` and to `update` with `--on` or `--group`.

**Run it now.** `run NAME` runs what the schedule runs on the hosts it would reach now, to try it without waiting. It is an ordinary run by you, not by the schedule's owner: your permissions, the preview, `--yes` and `--confirm-env` (the confirmation stored with the schedule does not count), approval and `--dry-run` are those of `run`, and `maxTargets` still holds. The timetable, the next time and the last outcome do not change, so a failure in "Needs you" stays until a scheduled run works. A disabled or suspended schedule says so before it asks. If you chose an env and the schedule reaches outside it, add `--env any`.

**Whom it runs as.** Whoever last created, changed or enabled it. With an API token (for example the device token that `login` saves to stay signed in) the schedule is suspended when the token expires or is revoked; `enable` lifts a suspension. Readers can list and show, without the arguments. A server older than schedules answers "this server has no scheduled runs" (exit 6).

## Importing a file

One file with environments, hosts, templates, configurations and assignments; the same command brings it in and updates it ([ADR-128](../adr/ADR-128-one-file-brings-everything-in.md)). [Import a file](import.md) starts from the beginning.

```sh
machinarchy import --example > shop.yaml     # a small file with comments to start from
machinarchy import shop.yaml                 # shows what is new and what changes, then asks
machinarchy import shop.yaml --dry-run       # only shows it; --diff shows all changed lines
machinarchy import shop.yaml --yes --confirm-env production   # in a script
machinarchy import shop.yaml --dry-run --fail-on-changes      # exit code 8 when something would change
machinarchy import shop.yaml --plan          # saves it, then plans the changed assignments
machinarchy imports                          # NAME NUMBER WHEN BY
machinarchy imports show shop                # its numbers, and what belongs to it
machinarchy imports remove shop              # takes the whole import back; asks for the name (in a script: --confirm shop)
machinarchy imports rollback shop --to 3     # brings the file of number 3 in again, as a new number, with the same question
machinarchy import shop.yaml --git           # reads the files from a commit (HEAD, or --git-rev) and records it
machinarchy export shop > shop.yaml          # writes the file from what the server has now; without a name, everything
machinarchy export shop --dir shop           # a folder, with the files of configurations as normal files; --force replaces
```

All of it is saved or nothing, and no server is changed. A mistake in the file is exit code 2; when something changed between the list and the save, nothing is saved, the new list is shown, and the exit code is 7. With `-q` a save prints only its number. Lines that only an owner may write (`access`, `hostKey`, a secret) are sent with your saved login session when you have one; `MACHINARCHY_TOKEN` is used as it is.

## Configurations and assignments

A configuration is a named list of immutable revisions of a desired state document ([ADR-076](../adr/ADR-076-configurations-items-and-assignments.md), [ADR-077](../adr/ADR-077-yaml-configuration-with-versioned-schema.md)). An assignment pins one revision to hosts. Nothing changes a host from them. A [plan](#planning-an-assignment) observes the hosts and shows how they differ.

```sh
machinarchy configs                                        # NAME REVISION CREATED (-q: names)
machinarchy configs validate motd.yaml                     # check a file; stores nothing
machinarchy configs create motd --file motd.yaml           # YAML or JSON; --file - reads standard input
machinarchy configs publish motd --file motd.yaml          # a new revision; assignments do not move
machinarchy configs publish motd --file motd.yaml --git    # from the HEAD commit, which is recorded
machinarchy configs revisions motd
machinarchy configs show motd --revision 1                 # default the latest; also sha256:DIGEST
machinarchy configs diff motd                              # which lines the latest revision changed
machinarchy configs diff motd 2 5                          # between two revisions
machinarchy configs delete motd                            # refused while an assignment uses it
machinarchy assignments                                    # NAME CONFIG REVISION MODE TARGETS MAX
machinarchy assignments create web-motd --configuration motd --on tier=web --max-targets 10
machinarchy assignments create new-motd --configuration motd --on tier=new --max-targets 10 --env staging --wait-for-hosts   # no such host yet
machinarchy assignments show web-motd
machinarchy assignments update web-motd --revision 2       # what you do not name stays
machinarchy assignments update web-motd --accept           # owner: accept changed hosts again
machinarchy assignments delete web-motd
machinarchy assignments allow-list web-motd                # the lines each host must allow first
machinarchy assignments plan web-motd                      # observe the hosts; changes none
machinarchy assignments plan --id PLAN-ID                  # read it again
machinarchy assignments plans web-motd                     # list its plans
machinarchy assignments apply PLAN-ID                      # change the hosts as the plan showed
machinarchy assignments apply PLAN-ID --status             # read the latest apply of the plan
machinarchy assignments apply PLAN-ID --batch-size 10      # roll it out 10 hosts at a time
machinarchy assignments rollout show ROLLOUT-ID            # state of each batch
machinarchy assignments rollout resume ROLLOUT-ID          # also: pause, abort, approve, reject
machinarchy assignments drift web-motd                     # what the periodic drift check found
machinarchy assignments approve web-motd                   # owner: let an enforce assignment act where applying needs approval
machinarchy assignments pause web-motd --until 2027-01-15T06:00:00Z --reason "kernel upgrade"   # stop enforcing for a while
machinarchy assignments resume web-motd PAUSE-ID           # end a pause early
machinarchy hosts drift web-01                             # the same, per host
```

**Before the first host.** An assignment whose rule matches no host is refused, because that is mostly a typing mistake. `--wait-for-hosts` on `assignments create` and `update` accepts it: the assignment then waits, and the first drift check after a matching host joins works as for any other. The rule must name one environment (`--env staging`), and you need the same rights there as if a host matched; a protected environment asks for its name. Until a host matches, only whoever saved it, or somebody with the rights in every environment, can change or delete it. A revision with secret references cannot wait, because an owner accepts the exact hosts. `assignments show` says while no host matches, and nothing is written to its drift history until then. When its hosts disappear later, the check is recorded as refused, as before. The API takes `waitForHosts` when you create or update a config assignment; it is asked for in each request and not stored, so an update while no host matches yet needs it again.

A complete example to start from: [configuration.yaml](examples/configuration.yaml).

**Checking a file.** `configs validate FILE` sends the file to the server, which checks it as `configs create` does and answers with the same refusals, with the lines of the file where they can be found. Nothing is stored and no host is contacted, so it cannot say whether a host would accept the change; a plan does. It needs the same rights as `create`, and a file with secret references the owner's login session. For CI: exit code 0 means that `create` would accept the file, 2 that it would not; any other code means that nothing was checked, for example 3 for missing rights, 4 for a server that cannot be reached and 6 for one that predates the command. The name is not part of the file and is not checked. The API is `POST /api/v1/managed/configurations/validate` with `{"document"}`.

**Normal files.** An item can name a file beside the document in place of its text ([ADR-132](../adr/ADR-132-configuration-files.md)): `contentFile: nginx.conf` instead of `content:`. `configs create`, `publish` and `validate` read it and send it along; with `--git` it comes from the same commit. The revision is the same, with the same digest, as if the text stood in the document. The rules are those of an [import](import.md#normal-files-beside-it): in the folder of the document or below it, text in UTF-8, at most 32 KiB; a link that leads out and a link in a commit are refused, and from standard input no file can be named. All mistakes come at once, with file and line. The API takes them as `files`, each with `name` and `text`; the server must be at least as new as this feature.

**Who reads the text.** Owners and operators, also operators of a single environment. A `reader` sees with `configs show` and `explain` what each item is about (its name, type, and the path or name it manages), and who published which version when, but not the text; `configs diff` answers with exit code 3. In the API, `textHidden` is then `true` and `itemNames` holds the names ([ADR-132](../adr/ADR-132-configuration-files.md)).

**What changed.** `configs diff NAME [FROM [TO]]` compares the documents of two revisions as YAML, line by line, also inside the content of a file: `-` is only in the first, `+` only in the second. Without `TO` it takes the latest, without `FROM` the one before it. When they hold the same it says "No difference". It shows only what `configs show` shows of each: a secret is a reference, never its value, and who published or reviewed a revision is not compared. The exit code is 0 either way; a script reads `same` and `changes` from `-o json`.

**By digest.** Every revision has the SHA-256 of its document, shown by `configs show` and `configs revisions`. Where `configs show` and `assignments create` or `update` take `--revision N`, they also take `--revision sha256:` and all 64 characters ([ADR-094](../adr/ADR-094-review-and-promotion.md)). The same document has the same digest on every installation. It names the newest revision of that configuration with the document; an assignment pins that revision's number, so publishing the document again moves nothing. The API takes the same text as `revision` of a config assignment and in `GET /api/v1/managed/configurations/{id}/revisions/sha256:…`, and refuses with 409 a stored document that no longer has its digest. The server must be at least as new as this feature.

**From Git.** With `--git`, `configs create` and `configs publish` read `--file` as the commit `HEAD` (or `--git-rev REV`) holds it, not from the working tree, and record the commit ID, the file's path and the repository on the revision ([ADR-090](../adr/ADR-090-git-source.md)). The repository is the `origin` remote, or `--git-repository`; user names, passwords, queries and fragments are removed from it. `publish --git` publishes nothing, and succeeds, when the latest revision already holds the same document, so a pipeline can run it on every merge. `configs show`, `configs revisions` and `trace` show what was recorded, also after the configuration is deleted (`trace`). The server never contacts Git and **does not verify** the commit: it is what the publisher reported. `git` must be installed where the CLI runs, the server must be at least as new as this feature, and a document with secret references still needs the owner's login session, so a pipeline with an API token cannot publish it.

```sh
# In a pipeline, from the repository's checkout.
machinarchy configs publish motd --file web/motd.yaml --git
```

**Review.** With `--git`, `--review-url URL` and `--reviewed-by NAME` (repeat it for each approver) record who reviewed the change on the revision ([ADR-094](../adr/ADR-094-review-and-promotion.md)). Give both: an `https` URL without user name, query or fragment, and 1 to 16 different names. The pipeline passes them; neither the CLI nor the server reads them from the Git host, and the server **does not verify** them: whoever may publish can invent a review, and the audit trail says who published. `publish` with a review adds a revision even if the latest one holds the same document, unless that one already has a review. `configs show`, `configs revisions` and `trace` show it. The command fails if the server is too old to store it, saying that a revision may have been published without it. A [config policy](#config-policies) can require a review.

```sh
machinarchy configs publish motd --file web/motd.yaml --git --review-url https://git.example.com/ops/config/pull/42 --reviewed-by alice --reviewed-by bob
```

**Hosts.** `--on`, `--except` and `--group` work as in `run`. The rule is stored, with the active env as part of it, and `--max-targets` (1 to 200) is required: a larger match is refused, never cut short. `--max-batch-size N` (`detect` only; `0` removes it) [limits how many hosts change at once](../operator/execution.md#batch-limit): a larger apply must be a rollout with batches no bigger than N. `create` and `update` show the hosts and ask, like `run` (`--yes`, `--confirm-env`, `--dry-run`); if the hosts change meanwhile, nothing is saved. `--mode detect` (the default) only records drift; `--mode enforce` also lets the server apply drifted items on its own, at most 3 times per item and host, with growing waits ([details](../operator/observability.md#enforce-mode)). Where applying needs approval, or a host is in a protected environment, an `enforce` assignment only records drift until an owner other than its last editor runs `machinarchy assignments approve NAME` (owner login session; the approval ends with any change to the assignment; `show` says whether it acts). `--local-convergence` (enforce only; `--local-interval` 5m to 2h, default 15m; `--local-window` at least twice the interval and at most 4h, default 1h) has the controller sign a short-lived catalog for each host served by an agent, which the agent may re-apply on its own until it expires. The server sends the catalog to the agent and takes it back when the host may no longer hold it: a pause or suppression, an item whose enforcement was suspended, a lost approval, or a changed assignment or host match. A host that is offline keeps running its catalog until it expires, as does a host of a deleted assignment. An agent that has local convergence turned off, or is too old for it, keeps getting the server's own applies. The agent reports its local runs when it is connected again; `assignments drift` shows each host's catalog, its last local run, and whether the agent stopped re-applying it after repeated failure or change. Local runs do not count as the server's enforce attempts. Items that use secrets are never part of a catalog.

**Secret content.** Create the secret with `machinarchy secret create NAME --value-stdin --purpose configuration-item` and refer to it from the document. Publishing such a document, and writing an assignment that pins or replaces one, sends the owner's login session, never an API token; `assignments` then accepts the exact hosts shown. When a host's connector, endpoint, trust or agent changes, `assignments show` lists it under `Re-accept`.

**Permissions.** Reading configurations needs `inventory:read` (assignments also `operations:read`); publishing needs `inventory:write`; writing an assignment also `runs:execute`.

### Files

```sh
machinarchy files                               # path, configuration, versions, hosts, last check
machinarchy files --host web-01                 # what Machinarchy keeps on this host
machinarchy files show /etc/nginx/nginx.conf    # who changed it when, where it is, and its text
```

A file is here when a configuration names it, in its newest version or in one that is assigned; Machinarchy reads no other files on a server. There is one line for each path and configuration. `IN USE` says which version of the configuration the assignments in each environment use, `HOSTS` how many hosts those assignments match now, and `LAST CHECK` what the latest checks found: `same` only when every one of those hosts was checked and matched, `differs` when one did not, `check failed` when one could not be checked, else `not checked`.

`files show` lists, for each configuration, the versions in which this file changed, with who published them and the commit, and prints the newest text without the characters that would steer a terminal. Readers see all of it but the text. It reads the newest 100 versions of each configuration and says when older ones were left out (`olderVersionsLeftOut` with `-o json`). What differs between two versions is shown by `machinarchy configs diff`.

### What a host must allow

A host checks and changes nothing that its own list, `/etc/machinarchy/executor/allow`, does not name. On SSH hosts an owner adds what an assignment needs with `machinarchy hosts prepare --for NAME --access ENTRY`, and another owner approves it. For a host with the agent the same command without `--access` prints one to paste there. To do it yourself, add the lines as root; `machinarchy assignments allow-list NAME` prints them:

```console
$ machinarchy assignments allow-list web-motd
Assignment web-motd, revision 1, matches 2 hosts: web-01, web-02.
An owner adds them to SSH hosts with: machinarchy hosts prepare --for web-motd --access ENTRY
Or add these lines as root to /etc/machinarchy/executor/allow on each host:

config.observe file /etc/motd
config.apply file /etc/motd
```

- Every host of an assignment needs the same lines: one per item to check it (`config.observe`) and one to change it (`config.apply`). Leave the `config.apply` lines out on a host that may be checked only.
- Only the lines go to standard output, so they can be piped to a host. `-o json` adds the hosts by ID.
- The command names each item exactly. A line for a whole directory, such as `config.apply file /etc/myapp/`, also works and allows more.
- A `user` item with `group` or `groups`, or one that removes the account, may also take groups away that only the host knows. The command says so; each of those groups needs its own `config.apply group NAME`.
- Run it again when the assignment moves to a revision with other items. A plan or apply that a host refuses names the command. `hosts prepare` keeps the lines you added by hand.
- It sends nothing to a host and needs `inventory:read` and `operations:read`. The API is `GET /api/v1/managed/config-assignments/{id}/allow-list`.

### Planning an assignment

`machinarchy assignments plan NAME` runs `config.observe` on the hosts the assignment matches now, changes none of them, waits and shows each item on each host. It needs `inventory:write` and `runs:execute`. The first line sums the plan up, the same as in the web UI: `3 to change · 12 already right · 1 failed · 2 not checked, on 5 hosts. No result from 1 host.` It counts items. An item that conflicts with another assignment, was skipped, or has an unknown outcome is "not checked"; a host that could not be checked has no items to count, so it is named at the end. `--id PLAN-ID` reads a plan again (`inventory:read` and `operations:read`). `--wait-timeout 2m` stops waiting; `-o json|yaml` prints the plan, `-q` its ID. The API is `POST /api/v1/managed/config-assignments/{id or name}/plans` and `GET /api/v1/managed/config-plans/{id}`. `machinarchy assignments plans [NAME]` lists plans, newest first, with how many items and hosts each covers and whether it was applied (`inventory:read`, `operations:read`); the API is `GET /api/v1/managed/config-plans` (`assignmentId`, `cursor`, `limit`; counts only, no hosts, items or changes). The applies of a plan, older ones included, are in its provenance (`machinarchy trace plan PLAN-ID`).

### Plan impact

`assignments plan` also lists the declared [host relationships](#host-relationships) that lead to a host the plan may change (`impact` in the API): what depends on it, then what depends on that, each with its distance. A host is left out only when every one of its items was observed compliant. The list follows hosts, not services, shows the relationships as they are when you read the plan, and goes at most 5 steps and 100 entries; beyond that it says it is incomplete. Only declared relationships appear, so an empty list does not mean that nothing depends on a host. It changes neither the plan hash, the exit code, nor whether the plan can be applied.

`machinarchy assignments drift NAME` and `machinarchy hosts drift NAME` show what the Control Manager's periodic checks found (compliant, drift, error, acknowledged, checking, unknown; see [drift checks](../operator/observability.md#drift-checks)), with the recent checks. For an `enforce` assignment, `assignments drift` also lists items whose enforcement was suspended after repeated drift, with the reason. `assignments pause NAME --until TIME --reason TEXT` stops the server from applying drift of an assignment for a while (a suppression: starts now, at most 30 days, `--host` for one host); with `--from TIME` it is a maintenance window for the whole assignment (at most 7 days, starting within a year). Times are RFC 3339. Drift is still checked and shown, and `assignments drift` lists the pauses; `assignments resume NAME PAUSE-ID` ends one early. Needs what editing an assignment needs; each is audited with its reason. They read stored results and ask nothing of the hosts, need `inventory:read` and `operations:read`, and exit 0 whatever the state: read the state, or `-o json`. An unknown class from a newer server is shown as `unknown`.

| Exit code | The plan |
| ---: | --- |
| 0 | Every item was observed; drifted items are not a failure |
| 1 | Expired: results were cleared, request a new one |
| 5 | Still pending after `--wait-timeout` |
| 7 | Items in conflict with another assignment, nothing failed (also: another plan of the assignment is still running) |
| 8 | Some hosts failed, or have a failed or not-run item |
| 9 | Every host did |
| 10 | Waits for approval; the command names the runs to approve |


| Field | Meaning |
|---|---|
| `state` | `pending`, `complete`, or `expired` once output retention has cleared a result |
| `hash` | Digest of the whole result, set on a complete plan; an apply names it |
| `hosts[].state` | `pending`, `observed`, or `failed` with `errorClass` (for example `task_not_allowed_on_host`) |
| `hosts[].items[].status` | `compliant`, `drifted`, `failed` or `not_run` |

- Each host needs the [root executor service](../operator/execution.md) and the lines of [its allow list](#what-a-host-must-allow), such as `config.observe file /etc/myapp/`.
- Items are `file`, `directory`, [`package`](#package-items), [`service`](#service-items), [`user` or `group`](#user-and-group-items). `file` and `directory` name an absolute `path`, so one configuration cannot manage a path with two items. A `directory` item takes `path`, `state` (`present` or `absent`), `owner`, `group` and `mode` (defaults `root`, `root`, `0755`). It never creates parents or touches content, and removes only an empty directory.
- `directory` items need allow-list lines of their own, such as `config.observe directory /srv/app` (a prefix ending in `/` does not cover the directory itself), and a root executor service of 0.8.0 or later; an older one fails the item.
- Items are not ordered: a `file` item inside a directory that the same configuration creates fails with `precondition_failed` until the directory exists, so it takes a second plan and apply.
- An item whose target another assignment also manages on that host is `not_run` with error `conflict`, names that assignment and is not sent to the host.
- `changes`, error messages, fingerprints and `hash` also need `runs:execute`. File content never leaves the host.
- A protected environment that the assignment has not confirmed refuses the plan. An approval list naming `config.observe` holds it until another owner approves.
- One plan per assignment runs at a time. Deleting an assignment deletes its plans; the Operations stay.
- For a revision with secret references, a matched host that no owner accepted, or that changed since, is `failed` with `acceptance_required` and is sent nothing: replace the assignment to accept it. The root executor service on the host, and the agent on an agent host, must be 0.7.0 or later. An agent host also needs TLS to the gateway: see [secret values](../operator/agents.md#secret-values-for-configuration-tasks).
- Secret-backed items show that something differs, never the content, and carry no error message.

### Package items

A `package` item takes `name` and `state` (`present`, the default, or `absent`), for apt and dnf hosts. There is no version, "latest" or repository: `present` is met by any installed version and never upgrades. One configuration cannot name a package in two items.

- **Allow list.** One line per task and exact package name, with no wildcard or prefix: `config.observe package NAME` and `config.apply package NAME`. Installing runs the package's scripts as root, so a line trusts the host's configured repositories for that name.
- **Minimum version.** The root executor service must be 0.9.0 or later; an older one fails the item with `unsupported_item`.
- **Metadata.** The item never refreshes repository metadata (dnf may, by its own settings). With no package of exactly that name it fails with `precondition_failed`.
- **Other packages.** Installing may add new dependencies. A change that would remove, upgrade or downgrade another package fails with `precondition_failed`. `absent` keeps configuration files and never removes essential or protected packages, the package manager, `systemd`, the C library, `openssh-server`, `sudo` or `machinarchy-agent`.
- **Time limit.** An apply with a package item gets 15 minutes per host instead of 60 seconds. A plan keeps 60 seconds.
- **Cancel and timeout.** They stop an item before its change starts. A package change that has started is left to finish, so a cancelled or timed-out apply can still change the host, and its results may be missing: plan again to see it.

### Service items

A `service` item takes `name` and at least one of `state` (`running` or `stopped`) and `enabled` (`true` or `false`), for systemd hosts; what is left out is not managed. `name` is an exact `.service` unit name; an instance such as `getty@tty1.service` is accepted, a template is not. One configuration cannot name a unit in two items.

- **Allow list.** One line per task and exact unit name, with no wildcard or prefix: `config.observe service NAME` and `config.apply service NAME`. Allowing a unit to be started trusts what that unit runs, often as root.
- **Minimum version.** The root executor service must be 0.10.0 or later; an older one fails the item with `unsupported_item`.
- **Actions.** Only start, stop, enable and disable: no restart, reload, mask or unmask. Enabling and disabling reload systemd and also act on what the unit's `[Install]` section names, which the plan does not show.
- **Refusals.** A unit that is missing, masked, an alias or changed on disk since systemd read it fails with `precondition_failed`, as does an `enabled` setting on a static or generated unit, and a start or stop that would stop another active unit.
- **Protected units.** `stopped` and `enabled: false` are `not_allowed`, whatever the allow list says, for `machinarchy-*`, `ssh`, `sshd`, `dbus`, `dbus-broker`, `NetworkManager` and every `systemd-*` service.
- **Time limit.** An apply with a service item gets 5 minutes per host instead of 60 seconds, or 15 with a package item. A plan keeps 60 seconds.
- **Cancel and timeout.** They stop an item before its first change. A started systemd job is left to finish, so a cancelled or timed-out apply can still change the host: plan again to see it.

### User and group items

A `user` item takes `name`, `state` (`present`, the default, or `absent`) and, for a present user, `uid`, `system`, `group` (primary), `groups` (supplementary), `home`, `shell` and `comment`. A `group` item takes `name`, `state`, `gid` and `system`. An absent account takes `name` and `state` only. Names match `[a-z_][a-z0-9_-]{0,31}`. What is left out is not managed. A user and a group may share a name; two users or two groups with one name conflict.

- **Allow list.** One line per task and exact name, with no wildcard: `config.observe|apply user NAME` and `config.observe|apply group NAME`. A `user` item also needs `config.apply group G` for every group it would add, remove or set as primary, so a host decides who may join `sudo` or `docker`.
- **Minimum version.** The root executor service must be 0.12.0 or later; an older one fails the item with `unsupported_item`.
- **Set at creation only.** `uid`, `gid` and `home` apply when the account is created; a different value on an existing account fails with `precondition_failed`. `groups`, when given, is the exact list of supplementary groups; an empty list removes all.
- **Not managed.** Passwords (a new account has a locked one), SSH keys, sudo rules and home directories: the home is never created, moved or removed, so a person's account needs its home made by other means before key login works.
- **Order.** Items are not ordered: a `user` whose `group` does not exist yet fails with `precondition_failed` until the group exists, so it takes a second apply.
- **Protected accounts.** `not_allowed`, whatever the allow list says: any change to UID 0, `nobody`, `machagent` or a member of `machinarchy-exec`; adding, removing or setting as primary `root`, `shadow`, `disk`, `machagent` or `machinarchy-exec`; any change to those groups; removing a user or group with an ID below 1000.
- **Removal.** A user with running processes, and a group that is a user's primary group or has members, fail with `precondition_failed`. Files are never searched for or deleted, and a later account may be given the removed account's ID and so its files.
- **Local accounts only.** Accounts from LDAP or another source are not managed; a name one of them holds fails with `precondition_failed`.
- **Time limit.** The default of 60 seconds applies. **Cancel and timeout** stop an item before its change; a started `useradd`, `usermod` or `userdel` is left to finish.

### Applying a plan

`machinarchy assignments apply PLAN-ID` shows the plan, asks (`--yes`, `--confirm-env`; `--dry-run` stops before), changes only the items the plan found `drifted`, waits and shows each result. It needs `inventory:read`, `operations:read` and `runs:execute`. `--status` reads the latest apply of the plan and changes nothing (no `runs:execute`; statuses and error classes only without it). The API is `POST /api/v1/managed/config-plans/{id}/apply` with `{"hash": "<the plan's hash>"}` and `GET` on the same path.

| Item status | Meaning |
|---|---|
| `changed` | Changed and verified |
| `unchanged` | Already as planned, for example when the same plan is applied again |
| `failed` | With an error class; `stale_plan` means the host changed since the plan and nothing was written for the item |
| `not_run` | Never started |
| `unknown` | Started, outcome not established; plan again to see the host |

| Exit code | The apply |
| ---: | --- |
| 0 | Every item is `changed` or `unchanged` (with nothing to apply, the command exits as the plan would) |
| 1 | Expired: results were cleared |
| 5 | Still pending after `--wait-timeout`; the command names how to cancel |
| 7 | Refused: the plan is not complete, something it showed changed since, or an apply of the assignment is unfinished |
| 8 | Some hosts failed, or have an item that did not succeed |
| 9 | Every host did |
| 10 | Waits for approval; the command names the runs to approve |

- An apply is one or more runs: hosts with the same changes share one. Cancel with `machinarchy run ID --cancel`. A host cancelled after the task was sent has an unknown outcome and no item results.
- A failed item does not stop the others, except the items that `requires` it (see [Item order](#item-order)). It fails its host's target (`items_failed`).
- The host's [allow list](#what-a-host-must-allow) needs `config.apply` lines, such as `config.apply file /etc/myapp/`.
- The approval policy counts every host of the apply. A held apply is approved one run at a time, and cannot be approved once the assignment changed.

### Rolling out in batches

`machinarchy assignments apply PLAN-ID --batch-size N [--failure-threshold M] [--canary-size C] [--health-gate [--health-gate-delay D]]` changes N hosts at a time and pauses when M hosts (default 1) have failed. With `--canary-size`, the first batch is C hosts (fewer than all) and the rollout is aborted if any of them fails. With `--health-gate`, after each batch but the last the server waits D (default `1m`, at most `1h`), observes every item on that batch's hosts and pauses the rollout unless all are compliant. It needs more than one batch. It asks as an apply does, starts the rollout, prints its ID and returns; exit code 10 means it waits for approval. What pauses or ends a rollout: [Batched rollouts](../operator/execution.md#batched-rollouts).

| Command | Does | Needs |
|---|---|---|
| `assignments rollout list [--state STATE]` | Rollouts, newest first; `--state pending_approval` shows the ones that wait | `inventory:read`, `operations:read` |
| `assignments rollout show ID` | State, reason, each batch, its health gate and the failed hosts (`-o json` lists every host) | `inventory:read`, `operations:read` |
| `assignments rollout pause ID` | Releases no further batch | `runs:execute` |
| `assignments rollout resume ID` | Goes on, with a new failure count; a health gate runs again (`--yes`, `--confirm-env`) | `runs:execute` |
| `assignments rollout abort ID` | Ends it | `runs:execute` |
| `assignments rollout approve ID`, `reject ID` | Decides a rollout that waits. With a canary there are [two approvals](../operator/execution.md#second-approval-after-a-canary): `--stage 1` (default) for the canary, `--stage 2` for the other hosts | `runs:approve`, not whoever started it or, for stage 2, last resumed it |

These exit 0 whatever the state: read the state. Pause and abort do not cancel batches already released; cancel their runs with `machinarchy run ID --cancel`.

The API is `POST /api/v1/managed/config-plans/{id}/apply` with `{"hash": "...", "rollout": {"batchSize": 10, "failureThreshold": 3, "canarySize": 1, "healthGate": {"delaySeconds": 60}}}`, `GET /api/v1/managed/config-rollouts` (`state`, `cursor`, `limit`; summaries without Hosts), `GET /api/v1/managed/config-rollouts/{id}` and `POST .../{id}/pause`, `/resume`, `/abort`, `/approve`, `/reject`. The last two take `{"stage": 2}`; without a body they decide stage 1.

### Promoting and rolling back

Give each environment its own assignment of the configuration. `promote` moves one to the revision another pins now; `rollback` moves one to an earlier revision. Both ask first (`--yes`, `--confirm-env`, `--dry-run`), then show the plan of the new revision. Neither applies it: run `assignments apply PLAN-ID`.

```bash
machinarchy assignments promote prod-motd --from staging-motd
```

```bash
machinarchy assignments rollback prod-motd --to 2          # or --to sha256:…
```

- Permissions, confirmations and approvals are those of `assignments update`. Nothing changes if the two assignments use different configurations, the revision is already pinned, `--to` is a later one, or a plan, apply or rollout of the assignment is unfinished.
- Each move is audited as `config_assignment.promoted` or `config_assignment.rolled_back`, with both revision numbers, the new digest and, for a promotion, the source assignment and its version. `assignments update --revision` still works and is audited as an update.
- If the plan cannot be created, the move stands and the command fails saying so; run `assignments plan NAME`.
- In `enforce` mode the server may apply the new revision on its own, without anyone applying the shown plan.
- The API is `POST /api/v1/managed/config-assignments/{id}/promote` with `{"expectedResourceVersion": 3, "from": "staging-motd"}`, and `/rollback` with `"to": 2`.

Not every change is undone by a rollback: [what it restores](../operator/execution.md#rolling-back).

### Item order

An item may list `requires: [ID, ...]`, the ids of other items of the same revision ([ADR-084](../adr/ADR-084-item-dependencies.md)). Items run in an order that puts each one after what it requires; among items that are ready, the earlier one in the document goes first, so a document without `requires` runs as before. At most 16 entries per item and 256 per revision. Self-references, repeated entries, unknown ids and cycles are refused when the revision is written, naming the items involved.

- `requires` means "apply after, and only if". It is not reversed for `state: absent`: to remove a service before its package, list the service item in the package item's `requires`.
- When an item fails, ends `unknown` or is `not_run`, the items that require it are not started. They show `skipped` with class `dependency_failed` and `blockedBy`, the direct dependencies that stopped them; follow the chain to the cause. The host's target counts as failed (`items_failed`, or `items_skipped` when no item failed). A plan only observes, so nothing is skipped there; it shows each item's `requires`, and under a drifted item `required by`: every item on that host that requires it, directly or through others, including compliant ones (`dependents` in the API). An item in conflict on that host is not listed and nothing is followed through it.
- An item that was compliant when the plan was made is not sent again and counts as satisfied. A change since then shows in the next plan.
- Needs a root executor service of 0.12.0 or later; an older one fails the item with `unsupported_item`.

## Explaining a host or an item

```sh
machinarchy explain host web-01              # every assignment of the host
machinarchy explain item web-motd motd       # one item, on each of its hosts
```

For each assignment and host, `explain` shows, in this order: why anything failed, was skipped or is held back (including a pending approval, a pause or a suspended enforcement); the last apply and the last plan with each item, who requested them and the run ID; the desired items; and the assignment's audit events. It reads stored results and asks nothing of the hosts. A long desired item is cut; `-o json|yaml` has it whole. It exits 0 whatever the explanation says.

It needs `inventory:read` and `operations:read`. What differs on a host, and messages from it, need `runs:execute`; without it statuses and error classes remain. Audit events are listed only for an owner's login session. Up to 200 assignments or hosts are listed, and a host's last plan is searched among the 20 newest plans of each assignment. The API is `GET /api/v1/managed/hosts/{id}/explain` and `GET /api/v1/managed/config-assignments/{id or name}/items/{item}/explain`.

## Tracing a change

```sh
machinarchy trace run r-4k2p9x1a                                # from a run that applied a change
machinarchy trace plan 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10     # from a plan
```

`trace` shows the configuration revision and who published it, who requested the plan, every apply of it (not only the latest) with its runs, hosts and approval decisions, and the audit events that name them. People are shown by name to an owner with a login session, and as `user N` to everyone else, who still see their own name. `-o json|yaml` prints the whole record. The API is `GET /api/v1/managed/config-plans/{id}/provenance` and `GET /api/v1/managed/operations/{id}/provenance`.

It needs `inventory:read` and `operations:read`; audit events are listed only for an owner's login session. An apply by enforce mode is recorded under the assignment's last editor. Up to 200 runs are listed. Applied plans can still be traced after their assignment or configuration is deleted. Anything deleted before the upgrade that added this cannot: only the audit trail has it.

## Compliance baselines

A baseline pack is a built-in list of security checks, each made of ordinary configuration items ([ADR-093](../adr/ADR-093-compliance-baselines.md)). The packs are built into the server (`GET /api/v1/managed/compliance-packs`, needs `inventory:read`).

The checks are recommendations, a reminder of what you may want to fix. Not every host has to meet them, for example where password login is still needed: delete those checks from the document, or do not use the pack. Nothing on a host changes until you apply a plan, or set the assignment to `enforce`.

| Pack | Check | Wants | Does not prove |
|---|---|---|---|
| `debian-base` | `no-telnet-server` | package `telnetd` absent | that no other telnet server is installed or running |
| `debian-base` | `audit-logging` | package `auditd` present; `auditd.service` running and enabled | which events are audited |
| `debian-ssh` | `ssh-no-root-login` | `PermitRootLogin no` in `/etc/ssh/sshd_config.d/00-machinarchy-root-login.conf` | what the running `sshd` does |
| `debian-ssh` | `ssh-no-password-login` | `PasswordAuthentication no` in `/etc/ssh/sshd_config.d/00-machinarchy-password-login.conf` | what the running `sshd` does, or that no other login method asks for a password |

**`debian-ssh` can lock you out.** Before applying it, confirm a non-root, key-based login on every target; the controller does not check it.

- `ssh-no-root-login` stops every SSH login as root, including Machinarchy's on a host whose access profile connects as root.
- `ssh-no-password-login` stops every SSH login by password, including Machinarchy's where the access profile uses one.
- An apply writes the files but does not reload `sshd`, so the change takes effect at the next reload or reboot, possibly long after the apply.

Using a pack is using a [configuration](#configurations-and-assignments). An assignment is in `detect` mode unless you choose otherwise:

```sh
machinarchy compliance packs                                          # NAME CHECKS TITLE
machinarchy compliance packs show debian-base > debian-base.yaml      # warnings go to standard error
machinarchy configs create debian-base --file debian-base.yaml
machinarchy assignments create base-web --configuration debian-base --on tier=web --max-targets 10
machinarchy assignments plan base-web                                 # observe the hosts; changes none
```

The hosts' root executor allow list must permit each item ([package](#package-items), [service](#service-items) and file items).

### Compliance report

```sh
machinarchy compliance report debian-base                             # every host, with counts per environment
machinarchy compliance report debian-base --environment production
machinarchy compliance report debian-ssh --host web-1                 # with the evidence behind each item
```

The report reads what [drift checks](#configurations-and-assignments) observed (`GET /api/v1/managed/compliance-report?pack=NAME`, with `environment` or `host`; needs `inventory:read` and `operations:read`). It stores nothing, creates no plan or run and contacts no host. It changes nothing and has no "fix": if you want to remediate a failed check, plan and apply the assignment.

A check is `fail` if any of its items was observed to differ, `pass` if every item was observed as declared, and `unknown` otherwise. An item counts only if an assignment that matches the host declares it with exactly the pack's type and spec (item IDs may differ), and its latest drift check was made for the assignment's present version less than 24 hours ago.

| Unknown because | Meaning |
|---|---|
| `not_assigned` | no assignment that matches the host declares the item, for example because you removed the check |
| `not_observed` | no drift check yet, one is still running, its results were cleared by output retention, or the report is incomplete |
| `stale` | the observation is 24 hours old, or the assignment changed since |
| `error` | the host or item could not be observed; the evidence shows the error class |
| `unsupported_platform` | the host's facts do not say Debian or Ubuntu, or it has reported none |

The counts per environment cover every selected host; the API lists hosts 100 at a time (`cursor`). The report is marked incomplete, and no check passes, if there are more than 200 assignments or the targets of an assignment that declares an item cannot be resolved.

A pass means the files, packages and services were observed in that state, not that the host is secure. A host that reaches the same state through different items, such as the same SSH setting in another file, is not recognised.

## Config policies

A config policy is a named list of numbered revisions of rules about configurations and assignments ([ADR-089](../adr/ADR-089-config-policies.md)). A revision only reports unless it is [set to enforce](#enforcing-a-config-policy). Every new plan, including a drift check, is evaluated against the latest revision of every config policy whose scope covers one of its hosts.

```yaml
rules:
  - {id: no-ssh-files, check: forbidden_path, paths: [/etc/ssh]}
  - {id: small-blast-radius, check: max_targets, limit: 20}
```

| `check` | Parameter | Reports |
|---|---|---|
| `forbidden_item_type` | `types`: `file`, `directory`, `package`, `service`, `user`, `group` | an item of one of the types |
| `forbidden_path` | `paths`, absolute | a file or directory item at or below one of them |
| `no_world_writable` | none | a file or directory mode that others may write |
| `max_targets` | `limit`, 1 to 200 | an assignment with a higher `maxTargets` |
| `max_batch_size` | `limit`, 1 to 200 | an assignment with no `maxBatchSize`, or a higher one |
| `no_enforce` | none | an assignment in enforce mode |
| `reviewed_revision` | `minApprovers`, 1 to 16, optional (default 1) | a configuration revision with no recorded review, or with fewer approvers |

Enforcing `reviewed_revision` blocks every apply of a revision without a review, including a [rollback](#promoting-and-rolling-back) to one published earlier. Publish the document again with a review, or publish a `report` revision of the policy.

A revision has 1 to 20 rules, a list parameter 1 to 32 values, and a workspace at most 20 config policies.

A revision applies to every host unless it has a `scope` ([ADR-092](../adr/ADR-092-config-policy-enforcement.md)). A host is in scope if it is in one of the environments **or** is one of the hosts listed:

```yaml
scope:
  environments: [production]
  hosts: [db-1]
rules:
  - {id: no-ssh-files, check: forbidden_path, paths: [/etc/ssh]}
```

Write names or IDs (quote a numeric environment ID); the revision stores IDs, so renaming a host or environment keeps it in scope. Each list holds up to 32 entries, and at least one list needs an entry. A name that does not exist is refused. Moving a host to another environment can move it out of scope.

`assignments plan` prints the violations, and the plan API returns them as `configPolicies`, to everyone who can read the plan. A violation changes neither the plan hash nor the exit code; whether the plan can be applied depends on the [enforcing revisions](#enforcing-a-config-policy) at the time of the apply. The result is stored with the plan, so publishing a revision later does not change it. A plan made before this feature says it was not evaluated. At most 100 violations are listed per plan, with the total.

`policies test --file FILE` (`-f`) tries a document before it is published ([ADR-092 §6](../adr/ADR-092-config-policy-enforcement.md)). It checks it against every assignment as it is now, its configuration revision and the hosts its target rule matches, and lists the violations and the hosts that would be blocked if the document were enforced. Nothing is stored, planned or sent to a host. The answer lists up to 100 assignments, violating ones first, and up to 100 violations and 500 blocked hosts for each, with the totals. An assignment whose targets cannot be resolved fails the whole test. A server runs at most 2 tests of one user, API tokens included, and 4 in total at once; one more is refused with 429, so try it again after a moment.

### Enforcing a config policy

A revision may set `mode: enforce`; without it the mode is `report`, which stops nothing ([ADR-092](../adr/ADR-092-config-policy-enforcement.md)). The latest revision decides at the time of a change, so one published after a plan was made still counts, and publishing a `report` revision releases it. An enforcing revision that the server cannot read blocks every host. There is no per-apply override.

Test, publish, then read what it decided:

```sh
machinarchy policies test --file no-ssh-files.yaml           # what it would block; changes nothing
machinarchy policies publish limits --file no-ssh-files.yaml # with mode: enforce, it blocks from now on
machinarchy assignments decisions web-motd                   # what was allowed or blocked, and by which rule
```

| When a host to be changed is blocked | What happens |
|---|---|
| `assignments apply`, or approving a held apply | The whole apply is refused; the message names the policy, revision and rule. Nothing is sent. |
| Starting, approving or resuming a rollout; starting a workflow run with an apply step | Refused the same way. |
| A rollout or workflow run in progress | Pauses before the next batch or apply step, with the reason, and sends nothing of it. Resume it once no revision blocks it. |
| An assignment in `enforce` mode | Blocked hosts are left out, using no attempt; the others are applied. |
| Agent-local convergence | A blocked host gets no catalog and the one it holds is withdrawn. An agent that cannot be reached runs it until it expires. |

Planning and drift checks are never stopped, nor is an Operation that was already queued, nor a change made with `run`.

A decision is stored when an enforcing revision covers hosts that are sent a change, and for every refusal, which is also audited (`config_policy.blocked`). `assignments decisions NAME` lists them newest first, with the path (`manual_apply`, `approval`, `rollout_start`, `rollout_approval`, `rollout_resume`, `rollout_batch`, `workflow_start`, `workflow_step`, `enforce_mode`, `agent_catalog`), the outcome, the blocked hosts and the rules; `-o json` adds the plan, the actor, every host with its environment ID, and each violating item. A decision that repeats unchanged is stored once, with the time it was first made. The latest 100 per assignment are kept.

| Command | Does | Needs |
|---|---|---|
| `assignments decisions NAME` | Lists what enforcing revisions allowed or blocked | `inventory:read` |
| `policies test --file FILE` | Shows what a document would block, without publishing it | `inventory:read` |
| `policies`, `policies show NAME`, `policies revisions NAME` | Lists config policies, a revision's rules (`--revision`), or the revisions | `inventory:read` |
| `policies create NAME --file FILE`, `publish NAME --file FILE` | Stores a first or a new revision (`--expected-revision`) | owner's login, not an API token |
| `policies delete NAME` | Deletes it with all revisions (asks first; `--yes`) | owner's login, not an API token |

The API is `/api/v1/managed/config-policies` (list, create), `.../{id}` (read, `DELETE ?revision=` with the latest), `.../{id}/revisions` (list, publish) and `.../{id}/revisions/{number}`. `POST /api/v1/managed/config-policy-tests` with `{"document": "..."}` tests a document, and `GET /api/v1/managed/config-assignments/{id}/decisions` lists an assignment's decisions.

## Workflows

A workflow takes hosts through several steps, a batch at a time. Document format and rules: [Workflows](../operator/execution.md#workflows).

```sh
machinarchy workflows create restart-web --file restart-web.yaml
machinarchy workflows start restart-web --on tier=web --batch-size 2
machinarchy workflows status 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10
```

| Command | Does | Needs |
|---|---|---|
| `workflows`, `workflows show NAME`, `workflows versions NAME` | Lists workflows, a version's document, or the versions. Arguments are hidden without `runs:execute` | `operations:read` |
| `workflows create NAME --file FILE`, `publish NAME --file FILE` | Stores a first or a new version; nothing runs. A step that can cut the connection or cannot be undone gets a **Careful** line | `runs:execute` |
| `workflows start NAME (--on T \| --group G) --batch-size N` | Shows the hosts, asks, and starts a run (`--failure-threshold`, `--version`, `--plan PLAN-ID` once per assignment, `--idempotency-key`, `--dry-run`, `--yes`, `--confirm-env`). Exit 10 when it waits for approval | `runs:execute` |
| `workflows runs NAME` | History: every run, newest first | `operations:read` |
| `workflows status RUN-ID` | State, reason, batches, and for each stage and step the hosts that run, failed or were skipped, with why (`-o json` adds every host's timing and run ID). While the run waits for approval, also the **Careful** lines of its steps | `operations:read` |
| `workflows pause RUN-ID`, `abort RUN-ID` | Starts no further step; steps already sent are not cancelled | `runs:execute` |
| `workflows resume RUN-ID` | Goes on with a new failure count (`--yes`, `--confirm-env`) | `runs:execute` |
| `workflows approve RUN-ID`, `reject RUN-ID` | Decides a run that waits; `--step ID` for an approval step, none before the first step | `runs:approve`, not whoever started or last resumed it |

`--idempotency-key` works as for [`run`](#running-programs): when no answer came, the CLI shows the key it sent, and the same command with that key and the version shown returns the first run, also when that run has ended. Another workflow, version, setting or set of hosts under the same key is refused (exit 7, "Nothing ran"). Keys need a server later than 0.52: an older one ignores them, so a second start can run everything again; the CLI warns when you gave the key.

The API is `/api/v1/managed/workflows` (list, create), `.../{id}`, `.../{id}/versions`, `.../{id}/versions/{number}`, `.../{id}/runs` (history; `POST` starts), `/api/v1/managed/workflow-runs/{id}` and `POST .../{id}/pause`, `/resume`, `/abort`, `/approve`, `/reject`. The last two take `{"stepId": "..."}` for an approval step.

## `version`

```sh
go run ./cmd/machinarchy version
go run ./cmd/machinarchy version -o json
go run ./cmd/machinarchy version --remote
```

`--remote` also prints the server's release and API range (`server`, `api`; JSON/YAML `server.version`, `apiMin`, `apiMax`). It reads the public `GET /api/v1/version`, sends no credential, and needs a saved server or `--server`. Plain `version` still makes no network call.

Prints the CLI version, commit, build time, Go version, and platform. `machinarchy --version` prints the first line only. It needs no config file or server, so it works on a fresh or damaged installation. On a terminal it starts with the logotype (also on the home screen when not signed in and on the first `login`); `--plain`, pipes and `-o json` never show it. The server's version is not available from the API.

## `config`

Hidden commands for support; nothing on the usual path needs them.

```sh
machinarchy config path       # the config file and the credentials file
machinarchy config show       # saved servers, credentials as ***, and every option with where it came from
machinarchy config show -o json
```

`config show` never prints a secret: every credential is `***`, and the token variable is `***` when it is set.

## Output compatibility (`-o json`, `-o yaml`)

Scripts may rely on the data output. The promise is: **keys are added, never renamed, removed or retyped** within a major version, and key names are the API's own names. The same command on the same data prints the same bytes (stable key and list order). `-o yaml` has the same names and types as `-o json`, but may leave out an empty optional value (for example a zero `lastSeenAt` that JSON prints). The key paths and types of these outputs are pinned by golden files in `internal/cli/commands/testdata/schema/`: `hosts`, `hosts show`, `hosts groups`, `hosts groups show`, `schedules`, `schedules show`, `configs`, `configs show`, `configs revisions`, `assignments`, `assignments show`, `envs`, `access`, `access show`, `tokens`, `whoami`, `run`, `run ID`, the home screen and `version`. A change that removes or retypes a pinned key fails `TestOutputSchemas`; adding keys does not. To record added keys, run `go test ./internal/cli/commands -run TestOutputSchemas -update` and review the diff. Outputs not pinned yet: `config show`, `hosts add`, `hosts enroll`, `tokens create`, `secret` and `runtime-config` commands.

## Command groups

`create`, `delete`, `config`, `runtime-config`, and `secret` are command groups; `tokens` lists tokens when run without a subcommand. Running a group with no subcommand prints its help and exits 0. An unknown subcommand (for example `machinarchy secret lst`) is a usage error and exits 2. Help for a group never reads the config file.

## Exit codes

Every failure prints up to three lines to stderr, in this order, and the process exit code identifies the kind of failure so scripts can react to it:

```text
Error: <what happened>
Why:   <the cause, when it is known>
Next:  <the exact command or action>
```

`Next:` was called `Hint:` before; the text is the same kind of advice. With `-o json` (or `MACHINARCHY_OUTPUT=json`) the same parts are written to stderr as one JSON object, and stdout stays empty:

```json
{"error":{"code":"auth","exit":3,"message":"...","why":"...","next":"..."}}
```

`code` is one of `usage`, `auth`, `unavailable`, `waitTimeout`, `notFound`, `conflict`, `partial`, `allFailed`, `approvalPending` or `failure`. `-o json` and `--plain` apply to the error even when the config file could not be loaded. Text that came from a server or a host is cleaned of terminal escape sequences before it is printed.

| Code | Meaning |
| ---: | --- |
| 0 | Success |
| 1 | Unexpected failure, or a question that was answered no |
| 2 | Usage error: unknown command or flag, invalid argument, bad value, unusable config file, missing confirmation, or input the API rejected as invalid (HTTP 400, 422) |
| 3 | Authentication or authorization failure (HTTP 401, 403) |
| 4 | API server, network, or timeout failure (HTTP 5xx, 408, 429, connection refused, request timeout, response that is not Machinarchy API JSON) |
| 5 | A local wait deadline (`--wait-timeout` of `run`, `assignments plan` or `assignments apply`) elapsed while the work it was watching is still running. |
| 6 | Not found (HTTP 404, or a named host or environment that does not exist) |
| 7 | Conflict or failed precondition (HTTP 409, 412), for example a stale `--expected-revision`; a plan with conflicting items |
| 8 | A run finished with some hosts failed (`run`; also `--fail-on-drift`), or a plan with some hosts failed; `import --dry-run --fail-on-changes` when something would change |
| 9 | A run finished with every host failed (`run`), or a plan with every host failed. |
| 10 | A run was accepted but waits for an owner's approval and has not started (`run`, `assignments plan`, `assignments apply`; ADR-066) |
| 130 | Interrupted (Ctrl-C or SIGTERM) |

Ctrl-C now exits 130; it previously exited 0. Interrupting a command stops only the local process: it does not cancel work already accepted by the server.

HTTP redirects are not followed and are reported as exit 2 with the redirect target in the hint, which usually means the server URL should use `https://`.

## Context, config, and verbosity examples

Flags can be combined with commands:

```sh
go run ./cmd/machinarchy --config ./cli.yaml --server staging hosts -n production -o json
go run ./cmd/machinarchy --verbose hosts
```

See [configuration](configuration.md) for file paths, servers and credentials, and environment overrides.

## Scripts and CI

Set `MACHINARCHY_SERVER`, `MACHINARCHY_TOKEN` (an API token), `MACHINARCHY_ENV`, `MACHINARCHY_NO_INPUT=1` and `MACHINARCHY_OUTPUT=json`; nothing is written to the config directory. Without a terminal, or with `--no-input`, a command never waits: it exits 2 and names the flag that answers the question (`--confirm NAME`, `--yes`, `--confirm-env ENV`, `--email`). With `-o json` an error is one JSON object on stderr and stdout stays empty. `-q` prints identifiers only, one per line; `-o name` is the same switch (kubectl style), so on list commands (`hosts`, `tokens`, `secret list`, `access`, `members`, `run` list) both print one ID or name per line, and on other commands it quiets status output exactly like `-q`. `--dry-run` is supported by `run`; every other changing command refuses it (exit 2) instead of ignoring it. Exit codes are in the table above; `8` is a partial run and `9` a run where every host failed.

## Supported servers

The CLI and the controller are released together: use a CLI of the same release as the server (`machinarchy version` shows the CLI's). The server reports its release and the API generations it serves at the public `GET /api/v1/version` (`{"version","apiMin","apiMax","ui"}`; `ui` says that the web UI is served; this CLI speaks generation 1). When an answer does not fit what this CLI expects, the CLI asks that endpoint: if the ranges do not overlap, the command exits 4 naming both ("this server speaks API version X; this CLI supports Y"). Otherwise, and for a server without the endpoint, valid JSON of the wrong shape says "Update the CLI" and anything that is not JSON says to check that the address points at the Machinarchy API.
