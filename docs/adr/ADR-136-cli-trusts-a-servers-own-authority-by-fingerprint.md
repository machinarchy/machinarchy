# ADR-136: The CLI trusts a server's own certificate authority by its fingerprint

**Status:** Accepted 2026-12-30 (owner), as proposed that day. What is built stands in the [index](README.md).
**Date:** 2026-12-30
**Decides:** how the CLI comes to trust a server with an IP address or an inner name, and that the server gets no HTTPS of its own for now
**Amends:** ADR-120 (§4: `server init` also prints the fingerprint of the authority, the login command it prints carries it, and Caddy hands out the authority's certificate)
**Builds on:** ADR-029, ADR-035, ADR-098, ADR-120, ADR-135

## Context

- No public authority signs a certificate for an IP address in the own network or a name such as `ops.lan`. There Caddy makes its own certificate authority (`deployments/production/docker-compose.yml`), and no computer knows it.
- So a person copies `root.crt` out of the container, brings it to every computer and signs in with `--ca-file` ([step 4](../operator/install.md#4-compare-the-fingerprint-only-for-an-ip-address-or-an-inner-name)). `server init` copies the file for its own computer only (`fetchAuthority` in `internal/cli/commands/server/start.go`).
- The CLI keeps the file as `ca/NAME.pem` beside its settings, mode `0600`, and uses it for this server only, beside the authorities the computer knows (`copyCA` in `internal/cli/commands/account/loginca.go`, `transportFor` in `internal/cli/api/auth.go`). Nothing switches the check of certificates off, and no flag may.
- **The connection does not bring the authority's certificate.** Caddy sends the certificate of the server and the intermediate one that signed it, not the root. The intermediate lasts 7 days and the server's 12 hours; the root lasts about 10 years. So the root is the only one worth trusting, and the CLI has to get it in another way. (Read in the source of Caddy 2.11.9, the version in the compose file: `modules/caddypki/ca.go` and `modules/caddytls/internalissuer.go`. Not tried with a running Caddy.)
- The first contact is the weak moment. After it the CLI sends a password. Whoever stands between the two can show an authority of their own.

## Decision

### 1. The server hands out its authority's certificate

- Caddy answers `https://ADDRESS/install/ca.crt` with its root certificate, without a sign-in. The certificate is not secret. The path stands beside `/install/agent.sh` of ADR-135.
- Caddy does this itself, with a fixed answer that names this one file. It is **not** a file server on the folder: the private key of the authority lies in the same folder. The Machinarchy server gets no access to that folder either.
- With a public certificate there is no such file, and the answer is empty.
- Another proxy may offer its own authority under the same path. It does not have to.

### 2. The fingerprint decides, not the way the certificate came

The CLI cannot trust the connection over which it gets the certificate. That is fine, because it trusts only what fits the fingerprint.

1. The CLI connects as today. If the certificate is trusted, nothing below happens.
2. If the only fault is an unknown authority, it opens a second connection without checking the certificate and asks for `/install/ca.crt`. **This connection carries nothing secret**: no password, no token, no cookie. It follows no redirect and reads at most 64 KiB.
3. The answer has to be exactly one certificate of an authority, signed by itself and valid today. Anything else, such as a web page, counts as "no authority offered".
4. The CLI connects again, now with the full check and this authority. The certificate of the server has to lead to it and fit the address. If not, it stops before it asks anything.
5. Only then it compares the fingerprint (§3 to §5). What is compared, used and saved is the same piece of data; nothing is fetched twice.
6. The password or token is asked for and sent only afterwards, over a connection with the full check.

- The fingerprint is the SHA-256 of the whole certificate, written as `openssl x509 -fingerprint -sha256` and browsers write it: `4F:0A:…`. It always appears in full. SSH keys are written differently (`SHA256:…`), so the two are not mixed up.
- The connection without a check is in one function that can do only this. A test refuses `InsecureSkipVerify` anywhere else in the CLI. There is still no flag that turns the check off.

### 3. The first sign-in asks, like SSH

```text
$ machinarchy login https://192.168.1.20
Checking https://192.168.1.20 ...
This server signs its own certificate, and this computer does not know it yet.

  Fingerprint of its authority (SHA-256):
  4F:0A:91:…:C2

Compare it with the one that `machinarchy server init` showed, or ask the person
who runs the server. If it differs, somebody else may get your password.

Type yes if it is the same, or paste the fingerprint from the server:
```

- Only `yes` or the full fingerprint goes on. Enter, `y` or anything else ends the sign-in, and nothing is saved. A pasted fingerprint that differs does too.
- The CLI shows the address and the fingerprint. It does not show the name in the certificate, because anybody can choose that.
- **It asks only for an IP address or an inner name:** a name without a dot, or one that ends like `.local`, `.internal` or `.lan`. This is the list that `server init` uses already (`innerSuffixes`). It looks at the name only and not at what DNS says, because DNS can be forged.
- **For every other name it does not ask.** `ops.example.com` should have a public certificate. If it suddenly has another one, that is an alarm and not a question, as today. Whoever uses such a name with an own authority gives the fingerprint (§4) or the file.
- **It asks only for a server that is not saved yet** (§5).

### 4. Scripts give the fingerprint

```sh
machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:…:C2
```

- With the flag nothing is asked. The authority must have exactly this fingerprint, or the sign-in stops before a password or token is sent. It works for every name, and with `--password-stdin`, `--with-token` and `--invite`. Colons and upper case are optional; a part of a fingerprint is refused.
- With the flag, only this authority counts for the sign-in, also when the computer would trust the certificate anyway. So the flag never passes without having checked something. Against a public certificate it stops and says that it is not needed. It says instead that the certificate comes from another authority when the server hands out another one, when an authority is saved for the address, and for an IP address or an inner name: there a trusted certificate is a surprise, and whoever is in between can hide the authority.
- Without the flag, and where nothing can be asked, the CLI stops with exit code 4, as today, and names the flag. **`--yes` does not answer this question**, as with SSH keys.
- `--ca-file` stays, for other authorities and older servers. The two flags cannot be used together.

### 5. A changed authority is an alarm

- The authority changes when Caddy's volume is lost: after a restore on a new machine, or `docker compose down --volumes`. It also looks changed when somebody stands between.
- For a saved server the CLI never asks. Every command stops, before it sends a credential, and says: this is not the authority you trusted for this server; the server was set up anew, or somebody is in between.
- It names the fingerprint it trusted, but not the new one. A fingerprint printed beside the command would be pasted without a look at the server. It says where to get the new one.
- `machinarchy login SERVER --ca-fingerprint …` replaces the saved authority. The old one stays until the sign-in has worked.
- The same holds for a server that was saved with a public certificate.
- **An authority that a fingerprint decided about counts alone** (added 2026-12-31, after the security review): the other certificates that the computer trusts do not count for this server, in later commands neither. Else a proxy whose authority the computer knows would get the token without an alarm. With `--ca-file` both count, as before. The CLI says so when that ends a pin, and removes the old credentials. It also says so when `--ca-file` is given for another path of a pinned address, which is then saved without the pin. The errors about the certificate, the offered authority or the saved file of a pinned server do not name `--ca-file`, those of `--ca-fingerprint` neither. The one exception is an `https://` proxy that this computer is set to use, where nothing else works (§8). When the certificate changes after the fingerprint was compared, the CLI says that, and stops.
- **The pin is for the address** (added 2026-12-31): the scheme, host and port. Another path of it, and `--server ADDRESS` for one command, use the same authority and raise the same alarm. Addresses are compared as the connection reads them: a name in other letters or dots as ASCII, a port as a number. A name or port that cannot be read so is refused before anything is sent, and so is an IP address in an old writing (`127.1`), which systems read differently. When an older CLI saved one address twice, `login ADDRESS` takes the one with the pin; the other one keeps its name, and what is trusted for it.
- Another fault beside the unknown signer, such as an old date or another name, does not hide the alarm. The same address with another path is not asked about either: it has the same certificate (both 2026-12-31).
- `machinarchy login SERVER --forget-ca` lets go of the authority, for a server that has a public certificate now. The CLI does not name this flag beside the alarm, because a proxy looks the same.

### 6. `server init` and the install page say the fingerprint

- `init` works it out from the file that it copies out of the container on the same computer, so nobody can stand between. It prints it, and prints the command for the CLI with it:

```text
  Authority  4F:0A:91:…:C2
Sign in, on this or another computer:
  machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:91:…:C2
```

- With this command nobody has to copy a file or compare anything. `-o json` gets `caFingerprint` beside `caFile`. The file `ca.crt` is still written, for browsers.
- With a certificate of your own (`https: certificate`), `init` prints `--ca-file` as today. Caddy has no authority there.
- To see it later, on the server's machine, in the folder of the server:

```sh
docker compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt | openssl x509 -noout -fingerprint -sha256
```

- `machinarchy config show` shows the fingerprint of a saved authority.
- The web UI does not show the fingerprint. The page comes over the same connection that is in doubt, so it proves nothing.

### 7. What is written, and where

| What | Where | Mode |
|---|---|---|
| The authority's certificate | `ca/NAME.pem` beside the settings of the CLI, as with `--ca-file` | `0600`, folder `0700` |
| Its path, and that it counts alone | `ca-file` and, since 2026-12-31, `ca-only` of this server in `config.yaml` | `0600` |

It is written only after the sign-in has worked. The fingerprint is worked out from the file and not saved a second time. The authority is never added to the computer's own list, and no other server uses it.

### 8. Proxies

- All connections go through the same proxy settings as today (`HTTPS_PROXY`). As built, the authority is not fetched through a proxy whose own address is `https://`; `--ca-file` works there (2026-12-30).
- A company proxy that opens the encryption has an authority that the company's computers know already. Then nothing is asked at a first sign-in without a fingerprint. For a server whose fingerprint was confirmed or given, the CLI stops (§5); `--ca-file` with the proxy's authority accepts it. If this computer does not know it, the certificate does not lead to the authority that the server hands out, and the CLI stops with that reason (§2, point 4).
- A proxy of your own in front (`https: proxy`) works as today, with a public certificate or with `--ca-file`.

### 9. No HTTPS inside the server for now

The server still speaks plain HTTP behind a proxy. HTTPS of its own would come only if users ask for it:

- **It would not remove the question.** An own certificate has to be trusted in the same way, and the browser would warn just the same.
- **It would need an authority of its own that lasts.** Its private key would be kept encrypted in the database and shared by all servers of one installation, or each server and each restart would look like an attack. Making, renewing and replacing it would become our code.
- **The certificate of ADR-135 cannot do it.** That one is only in memory, new every day, and each server has another. It is signed with the Ed25519 key that agents know from their token. A browser knows nothing of that key, and whether every browser takes a certificate signed with Ed25519 was not checked. And if somebody told a computer to trust this key for websites, the key that signs commands to agents could also pose as any website there.

## Consequences

- With an IP address or an inner name, a second computer needs one command, and no file.
- **The browser still warns** until somebody adds `ca.crt` to the computer or the browser. This ADR changes nothing there, and the install page goes on saying so.
- Public certificates: nothing changes. No question, no second connection.
- **Whoever types `yes` without comparing trusts whoever answered.** If somebody stands between at that moment, they get the password. Today the missing file prevents that, though it also leads people to plain HTTP. The limit is the same as with SSH. The command that `init` prints does not have it.
- A server whose compose file is older does not hand out its authority. The CLI then says what it says today, and that a newer compose file or `--ca-file` helps. An older CLI works with a new server as before, but does not know the flag.
- `/install/ca.crt` tells everybody who can open the address that this server has an own authority. The certificate it sends in every connection says that already.
- Whoever steals the private key from Caddy's volume can pose as this server, as today. The new path does not make this easier, and a test holds that no path gives out another file of that folder.
- Caddy does not renew its root by itself. After about 10 years, §5 applies to everyone.
- A single command with `MACHINARCHY_TOKEN` and `--server`, without a sign-in, still cannot name an authority. A script signs in once with `--with-token --ca-fingerprint`.
- The threat model gets this first contact as a row of its own.

## Alternatives considered

- **Trust what the connection shows, and save that:** no extra path. But the connection does not hold the root, and the intermediate one is replaced every week. The question would come back each time, and people would learn to type `yes`.
- **Check the fingerprint of the root without having it:** the intermediate certificate names its root, but anybody can write that name. Only the root itself proves it.
- **Caddy signs with the root directly, or sends it along:** Caddy advises against the first, and it offers no simple setting for the second.
- **Get the certificate over port 80, without encryption:** equally safe, because only the fingerprint counts, and no connection without a check in the code. But then port 80 has to be open to every computer, and Caddy's redirect there needs an exception.
- **The Machinarchy server hands out the file:** it would need Caddy's folder, and with it the private key.
- **Ask for every name:** simpler to explain. But then somebody in between could turn the hard stop for a public name into a question.
- **Ask again when the authority has changed:** more comfortable after a restore. But this is the case in which an attack looks like a routine, so the fingerprint has to come from the server.
- **A short code instead of the fingerprint:** easier to compare by eye. But a short one can be matched by trying, and `openssl` and browsers do not show it.
- **Add the authority to the computer's own list:** the browser would stop warning too. But then it could sign for every website on this computer, and it needs administrator rights.
- **`--insecure-skip-verify`:** no.

## Decided by the owner

Answered on 2026-12-30, each as proposed:

1. The CLI asks only for IP addresses and inner names, and wants the flag for all others (§3).
2. A changed authority is settled only with the flag, never with a question (§5).
3. `yes` is enough at the first sign-in; `y` is not.
