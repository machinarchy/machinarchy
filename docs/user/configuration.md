# CLI configuration, servers and credentials

## Files

The CLI keeps two files side by side. Their location is chosen in this order:

1. `--config PATH`
2. `MACHINARCHY_CONFIG`
3. The operating system's user config directory, under `.machinarchy/config.yaml` (for example `~/.config/.machinarchy/config.yaml` on Linux, `~/Library/Application Support/.machinarchy/config.yaml` on macOS, `%AppData%\.machinarchy\config.yaml` on Windows)

| File | Holds | Mode |
| --- | --- | --- |
| `config.yaml` | The servers you have signed in to, which one is active, saved defaults. **No secrets.** | `0600` in a `0700` directory |
| `config.credentials.yaml` | The credentials: a login session and/or an API token per server. | `0600`, written atomically |
| `ca/NAME.pem` | The certificate authority of a server: a copy of your `--ca-file`, or the one whose fingerprint you gave or confirmed at sign-in. | `0600` |

The credentials file sits next to the config file with `.credentials` before the extension (`cli.yaml` → `cli.credentials.yaml`). `machinarchy config path` prints both paths and `machinarchy config show` prints everything that is saved with every secret replaced by `***`; both are hidden commands for support and scripts.

A credentials file that other users can read is **refused**, not tolerated: the command stops and prints `chmod 600 PATH` (on Windows two `icacls` commands). A file that is damaged, too large, or written by a newer CLI also stops the command; the CLI never falls back to something less safe.

A config file in the format of earlier versions (contexts, clusters and users) is not read. The CLI names it, says that its tokens were not copied, and prints the two commands that move it aside and sign in again:

```sh
mv "$HOME/.config/.machinarchy/config.yaml" "$HOME/.config/.machinarchy/config.yaml.old"
machinarchy login YOUR-SERVER-URL
```

### On Windows

- **Who can read the files.** Windows has no modes such as `0600`. Every file the CLI writes, tokens and exports included, gets an access list of its own that lets in only you and the system, also in a folder that others can read. The credentials file is refused when its list lets in anybody but you, the system and the administrators, or when it is on a disk without such lists (FAT, exFAT). If you choose another place with `--config`, use a folder that only you can change.
- **A file that is in use.** When another program holds the config or credentials file open, the CLI tries again for about two seconds, then stops with an error. The old file stays as it was.
- **Commands to copy.** What the CLI prints for your own computer is written for PowerShell; what it prints for a managed host stays a command for Linux. A value with a double quote in it is written for the PowerShell that comes with Windows (5.1). In PowerShell 7 type such a value yourself. PowerShell 5.1 cannot pass on every such value, for example `"a b"`: the command then shows `<VALUE>` in its place and does not run until you fill it in.
- **Passwords and tokens from a script.** `$env:TOKEN | machinarchy login SERVER --with-token`. PowerShell 5.1 sends letters outside ASCII as `?`, unless you run `$OutputEncoding = New-Object Text.UTF8Encoding $false` first.
- **Symbols and colours.** Windows Terminal and VS Code show both. An old console shows words such as `OK` for the symbols, and colours if it can. If you pipe the output, `[Console]::OutputEncoding = [Text.Encoding]::UTF8` keeps symbols and names whole.
- **Not on Windows:** `machinarchy server init`, and Windows as a managed host.

## Servers

A **server** is a Machinarchy API you have signed in to: a name, an address, and the choices made for it (`insecure-http`, a CA file, a default environment). `login` saves one and makes it active; `switch` changes the active one.

```yaml
version: 2
active: lab
servers:
  lab:
    url: https://machinarchy.example.com
    env: production        # optional default environment
  home:
    url: http://localhost:8080
    insecure-http: true
    ca-file: ca/home.pem
```

Server names are letters, digits, `.`, `_` and `-` (up to 63 characters). A name you do not choose is derived from the address (`machinarchy-example-com`, `localhost-8080`).

## Credentials and which one a command uses

Each saved server can hold two credentials: a **login session** (from an email and password, 24 hours by default) and an **API token** (a *device token* that "stay signed in" created, or a token you supplied with `login --with-token`).

A command uses, in this order:

1. `MACHINARCHY_TOKEN`, if set (never saved to disk)
2. the saved API token
3. the saved login session

A credential that is known to have expired is skipped. A command that acts as the workspace **owner** (`tokens`, `secret`, `runtime-config`, `hosts trust`, `access add`, `hosts agent-tokens` and others) uses the saved login session and nothing else: an API token can never be an owner. With only a token it stops before sending anything:

```text
Error: this needs an owner signed in with a password; you are using an API token (device-laptop, operator)
Why:   API tokens can never act as the owner
Next:  machinarchy login
```

**A saved credential is only ever sent to the server it was saved for.** `--server NAME` (or `MACHINARCHY_SERVER`) picks another saved server. `--server https://other.example`, an address that is not saved, is for that one command and takes no saved credential: use `MACHINARCHY_TOKEN=... machinarchy --server https://other.example ...` or `machinarchy login https://other.example`.

## Secrets are never accepted as flags

A password is typed without echo or read from stdin with `--password-stdin`. A token is typed without echo or read from stdin with `login --with-token`. There is no `--token`, `--password` or `--secret` flag; `tokens create` prints a new token once, or writes it to a private file with `--out`. A credential prints as `***` in every error, log and output format; the only place a token is ever shown is the output of `tokens create`, once.

## TLS and plain HTTP

Servers are reached with TLS verification on. There is no flag that turns it off. For a private CA or a self-signed certificate, give the CA when you sign in:

```sh
machinarchy login https://machinarchy.lab --ca-file ca.pem
```

The CA is copied next to the config and trusted for that server only. Plain `http://` to a host that is not on this computer is refused, because a sign-in can be read on the network; on a network you trust, opt in per server with `machinarchy login http://host:8080 --insecure-http`. Redirects are never followed, so a credential is not replayed to another location.

A server with an IP address or an inner name (a name without a dot, or one that ends like `.lan`, `.local` or `.internal`) has a certificate authority of its own, which your computer does not know. At the first sign-in on a terminal the CLI shows the SHA-256 fingerprint of that authority and asks, as SSH does:

```text
Type yes if it is the same, or paste the fingerprint from the server:
```

Compare it with the one that `machinarchy server init` showed, or with the one on the server's machine ([how to see it](troubleshooting.md#the-certificate--is-not-trusted); servers set up with an older command never showed it), or ask the person who runs the server. Only `yes` or the whole fingerprint goes on; anything else ends the sign-in, saves nothing and sends nothing secret. A script gives the fingerprint instead:

```sh
machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:…:C2
```

There is no question for other names, such as `ops.example.com`, which should have a public certificate, nor for a server you have saved (the same address with another path included), nor with `--no-input`. `--yes` does not answer it. After the sign-in the authority is saved for this server only, as with `--ca-file`; it is never added to the list of your computer, so your browser still warns. From then on only this authority counts for the address, also with another path or with `--server ADDRESS` (`ca-only: true` beside `ca-file` in the config; a CLI up to 0.66.0 drops it when it saves the config). When a saved server later shows a certificate from another signer, every command stops before it sends a credential, also when your computer trusts that signer, such as a company proxy. Only `login NAME --ca-fingerprint` or `--ca-file` replaces the authority, and `--forget-ca` lets go of it. With `--ca-file`, and for a server saved with a public certificate, what your computer trusts counts too, so there only a signer that it does not know is noticed. The same holds for a fingerprint given to a CLI up to 0.66.0, until you sign in with `--ca-fingerprint` again. When `--ca-file` ends a pin, or is given for another path of such an address, the CLI says so before it asks for the password. An address that an older CLI saved twice means the server with `ca-only`; for the other one use its name. Replacing the authority or ending the pin removes what was saved for that server, so an old token is not sent to the new one. See [ADR-136](../adr/ADR-136-cli-trusts-a-servers-own-authority-by-fingerprint.md).

## Environment variables and precedence

Global options are resolved in this order, highest priority first:

1. A flag on the command line
2. The environment variable `MACHINARCHY_<NAME>`
3. A saved default under `defaults:` in the config file (below)
4. The option's built-in default

Each variable is the upper-cased flag name with `-` replaced by `_`. A variable that is set but empty counts as not set.

| Variable | Purpose |
| --- | --- |
| `MACHINARCHY_SERVER` | A saved server name, or an address for this command only |
| `MACHINARCHY_TOKEN` | An API token for this command only; used before any saved credential |
| `MACHINARCHY_ENV` | Override the server's default environment filter |
| `MACHINARCHY_OUTPUT` | Set output format (`table`, `json`, or `yaml`) |
| `MACHINARCHY_VERBOSE` | Enable debug logging (`true` or `false`) |
| `MACHINARCHY_REQUEST_TIMEOUT` | Per-request HTTP timeout, for example `10s` or `2m` (default `30s`) |
| `MACHINARCHY_QUIET` | Suppress status output (`true` or `false`) |
| `MACHINARCHY_NO_HEADERS` | Omit table headers (`true` or `false`) |
| `MACHINARCHY_NO_INPUT` | Never prompt (`true` or `false`) |
| `MACHINARCHY_PLAIN` | Plain output: no colour, symbols or flavour text (`true` or `false`) |

The config path has its separate `MACHINARCHY_CONFIG` variable.

`--yes`, `--confirm`, `--confirm-env` and `--dry-run` are deliberately **not** available as environment variables or saved defaults. Each is an answer to one invocation, and a standing "yes" would defeat the confirmation it answers.

### Saved defaults

A few options can be saved in the config file so they apply when neither a flag nor a variable is given:

```yaml
defaults:
  output: json
  plain: true
  request-timeout: 60s
```

Allowed keys: `no-headers`, `no-input`, `output`, `plain`, `quiet`, `request-timeout`, `verbose`. Anything else (including `server`, `token`, `env`, `yes`) is refused when the file is read, with exit code 2 and the list of allowed keys; a boolean that is not `true` or `false` is refused too.

A value that cannot be used (for example `--output xml` or `--request-timeout banana`) fails immediately with exit code 2, before any command runs.

## Global flags

| Flag | Meaning |
| --- | --- |
| `--config PATH` | Use a particular CLI config file |
| `--server NAME-OR-ADDRESS` | A saved server, or an address for this command only (needs `MACHINARCHY_TOKEN`) |
| `--env NAME_OR_ID`, `-n` | Filter hosts by Machinarchy environment |
| `--output FORMAT`, `-o FORMAT` | Select `table`, `json`, or `yaml` output. Without it each command uses its own default (lists are tables; the existing `runtime-config` and `secret` commands print JSON). |
| `--verbose`, `-v` | Emit debug-level structured logs to stderr |
| `--request-timeout DURATION` | Timeout for each API request (default `30s`) |
| `--quiet`, `-q` | Suppress status output; print only identifiers where a command supports it |
| `--no-headers` | Omit table headers |
| `--no-input` | Never prompt; fail with exit code 2 if input or confirmation would be needed |
| `--yes`, `-y` | Pre-confirm destructive or sensitive actions (flag only). It never answers a "type the name" confirmation. |
| `--plain` | Plain output: no colour, symbols or flavour text. Also on when `MACHINARCHY_PLAIN` is true or `defaults.plain` is true. |

`--dry-run`, `--confirm NAME` and `--confirm-env ENV` are accepted but hidden: they belong to commands that do not exist yet. A command that does not support `--dry-run` refuses it (exit 2) instead of ignoring it, so a "dry run" can never change anything. `--confirm NAME` answers the "type the name" confirmation of `tokens revoke` in a script.

Colour is used only on a terminal, and not when `NO_COLOR` is set or `TERM=dumb`. Symbols such as ✔ and ✖ are used only when the locale is UTF-8 (`LC_ALL`, `LC_CTYPE` or `LANG`); otherwise the words `OK` and `FAILED` are printed. `--plain` turns all of it off.

`secret delete`, `secret rewrap`, `runtime-config allow` and `runtime-config rollback` ask for confirmation; `--yes` skips the prompt and `--no-input` makes them fail instead of prompting.

## Several servers

```sh
machinarchy login https://machinarchy.example.com --name prod
machinarchy login https://staging.example.com --name staging
machinarchy switch                    # list them and choose one
machinarchy switch staging            # make staging the active server
machinarchy --server prod hosts   # one command on another server
```

`switch` lists every saved server with an `*` on the active one and whether you are signed in.
