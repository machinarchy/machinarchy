# Settings

Environment variables and runtime settings of the server.

## Configuration

Configuration comes from environment variables, a JSON file (`--config FILE`)
and non-secret flags; precedence is flags, environment, file, defaults.
Everything is validated at startup and the process exits with one line for each
wrong setting: its name and what is allowed, never a secret. `.env.example` lists the common settings; the page of each
feature names the others. `check-config` as the first argument of the
monolith does only this check: no database, no port.

Secrets are accepted only from the environment or from files with permissions
`0600` or stricter, never from flags or the JSON file:
`MACHINARCHY_SESSION_SIGNING_KEY[_FILE]`, `MACHINARCHY_SESSION_PREVIOUS_KEYS[_FILE]`,
`MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD[_FILE]`, `MACHINARCHY_ENCRYPTION_SECRET[_FILE]`,
the keyring file, and the agent gateway key and enrollment token. A flag or the
JSON file may give the path of a secret file.

`MACHINARCHY_DATABASE_URL` holds a password too: prefer
`MACHINARCHY_DATABASE_URL_FILE`. A secret file must be a regular file, not a
symbolic link. Spaces and line breaks around the value are dropped. If a session
key, the previous keys, the database URL or the first owner's password is set
both as a value and as a file, the server does not start.

| Setting | Notes |
|---|---|
| `MACHINARCHY_QUIET_CHECK_RETENTION`, `MACHINARCHY_RUN_RETENTION`, `MACHINARCHY_CHANGE_RETENTION`, `MACHINARCHY_RUN_OUTPUT_RETENTION` | Ages after which finished work is deleted and run output is cleared ([ADR-119](../adr/ADR-119-finished-work-is-deleted-after-a-set-age.md)). **Deletion is on by default**; `0` keeps. See [how long finished work is kept](execution.md#how-long-finished-work-is-kept). |
| `MACHINARCHY_AUDIT_ANCHOR_SINK` (`off`, `file`, `http`), `_FILE`, `_URL`, `_TOKEN_FILE` / `_TOKEN`, `_INTERVAL`, `_REQUIRED` | Audit anchors ([ADR-063](../adr/ADR-063-audit-anchor-sink.md)); see [audit anchors](observability.md#audit-anchors). Off by default; in production every process then logs a warning at start, and starts. |
| `MACHINARCHY_SMTP_HOST`, `_PORT`, `_TLS`, `_USERNAME`, `_PASSWORD_FILE`, `_FROM`, `MACHINARCHY_PUBLIC_URL` | Mail for `members invite` ([ADR-060](../adr/ADR-060-member-onboarding.md)); off unless `_HOST` is set, then `_FROM` and `MACHINARCHY_PUBLIC_URL` (the address invitees are told to use) are required. `_TLS` is `starttls` (default, port 587; the server must offer it), `tls` (implicit, 465) or `none` (loopback hosts only). The password comes from a `0600` file (`_PASSWORD_FILE`) or `MACHINARCHY_SMTP_PASSWORD`. Without mail, `members invite` answers 501; accepting, listing and revoking still work. |
| `MACHINARCHY_AGENT_GATEWAY_URL`, `MACHINARCHY_PUBLIC_URL` | The address agents are told to connect to. Without the first, the host name of the second (read also without mail) with the port for agents. The second is also the address in the [installer that the server hands out](agents.md#the-installer-that-the-server-hands-out). See [agents](agents.md#enrolling-a-host). |
| `MACHINARCHY_LOG_LEVEL` | `debug`, `info`, `warn` or `error`. When set (also as `--log-level` or in the bootstrap file), the process logs at this level whatever the runtime configuration's `logging.level` says. Unset: `logging.level` applies and can be changed without a restart. It also seeds `logging.level` of a new database. The `log level` line at start shows the level and its source. |
| `MACHINARCHY_ENVIRONMENT` | `production` (default) enforces secure cookies (one exception: [a server for this computer only](#a-server-for-this-computer-only)), explicit `MACHINARCHY_CORS_ALLOWED_ORIGINS`, PostgreSQL `sslmode=verify-full` and TLS to a configured broker. |
| `MACHINARCHY_KMS_PROVIDER` | Root of trust for the Secret Store: `local` (default, built in: root keys from `MACHINARCHY_ENCRYPTION_SECRET[_FILE]` and the keyring file). External KMS providers are optional adapters added later. New key IDs are written as `local:<MACHINARCHY_ENCRYPTION_KEY_ID>`; IDs stored without the prefix keep working. |
| `MACHINARCHY_METRICS_LISTEN_ADDR` | Where the API and the monolith serve `/metrics`, which needs no sign-in: an address with its own port (for example `:9090`; reach it from inside the cluster only), or `api` for the API port, where everybody who reaches the API can read it. Not set: the API port in development; in production `/metrics` is not served and the start logs a warning. The Control Manager serves `/metrics` on that address too, and only there; not set, or with `api`, it serves it on its own `MACHINARCHY_LISTEN_ADDR`, in production too, next to the health checks. Processes on one machine need a different address each. |
| `MACHINARCHY_API_DOCS_ENABLED` | Serve `/openapi.json` and the `/scalar` reference. Default `true` in development, `false` in production. |
| `MACHINARCHY_PPROF_ENABLED` | Serve `/debug/pprof/` on the metrics listener only. Default `false`; requires an address in `MACHINARCHY_METRICS_LISTEN_ADDR` (not `api`). The Control Manager does the same. See [profiling](observability.md#profiling). |
| `MACHINARCHY_CORS_ALLOWED_ORIGINS` | Comma-separated exact browser origins (`https://console.example.com`). Required in production; in development the console dev server (`http://localhost:5173`, `http://127.0.0.1:5173`). The earlier name `CORS_ALLOWED_ORIGINS` still works. |
| `MACHINARCHY_TRUSTED_PROXIES` | Reverse proxies whose `X-Forwarded-For` is believed: IPs or CIDRs. Empty (default): the TCP peer is the client. See [behind a reverse proxy](#behind-a-reverse-proxy). |
| `MACHINARCHY_RATE_LIMIT_RPS`, `_BURST` | Requests per second and burst on `/api`, per signed-in user or API token and otherwise per client network, defaults `20` and `30`. See [rate limits](#rate-limits). |
| `MACHINARCHY_HTTP_MAX_BODY_BYTES` | Largest request body, default `1048576` (1 MiB). |
| `MACHINARCHY_HTTP_REQUEST_TIMEOUT` | Deadline of one `/api` request, default `25s` (1s–5m). The listener's write timeout is 5s longer. |
| `MACHINARCHY_OWNER_SECOND_FACTOR` | `optional` (default) or `required`: an owner without a second factor can then only set one up. See [login sessions](#login-sessions). |
| `MACHINARCHY_SESSION_TTL` | Login session lifetime, default `24h` (5m–168h). See [sessions](#login-sessions). |
| `MACHINARCHY_LOGIN_FREE_FAILURES`, `_MAX_BACKOFF`, `_IP_MAX_FAILURES`, `_ACCOUNT_MAX_FAILURES`, `_FAILURE_WINDOW` | Failed-login throttling, defaults `5`, `15m`, `20`, `100`, `15m`. See [sessions](#login-sessions). |
| `MACHINARCHY_SESSION_SIGNING_KEY` / `_FILE` | Secret, required: the key that signs login sessions, 32 characters or more. Its old name `MACHINARCHY_OPERATOR_TOKEN` still works; both names together must have the same value. |
| `MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD` / `_FILE` | Secret. Password of the first owner, used only while there is no owner. |
| `MACHINARCHY_DATABASE_URL` / `_FILE` | PostgreSQL connection URL. |
| `MACHINARCHY_DATABASE_MAX_OPEN_CONNS` | Most database connections of one server, default `20` for PostgreSQL. PostgreSQL needs at least 2 and the server does not start with 1; SQLite always uses 1. |
| `MACHINARCHY_DATABASE_CONNECT_TIMEOUT` | Longest wait for a new database connection, default `5s`; on PostgreSQL for each address, at the start and later. A `connect_timeout` in the PostgreSQL URL is used instead for connections opened later. |
| `MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME` | A PostgreSQL connection that nobody used for this long is closed. Default `5m`; `0s` keeps up to `MACHINARCHY_DATABASE_MAX_IDLE_CONNS` of them open. SQLite: off. |
| `MACHINARCHY_SESSION_PREVIOUS_KEYS` / `_FILE` | Secret. Earlier signing keys (comma-separated; in a file also one per line) still accepted to verify existing sessions during a key rotation. |
| `MACHINARCHY_SHUTDOWN_TIMEOUT` | One budget (default 25s) for HTTP drain, worker drain and closing the database. Keep it below the orchestrator grace period. |
| `MACHINARCHY_EXECUTION_ENABLED` / `_ALLOWED_PROGRAMS` | Operations stay disabled until both are set. The list holds [argument templates](#execution-policy), comma-separated. It seeds the runtime configuration of a new database only; afterwards the policy is changed in the runtime configuration. It is re-checked when each Operation runs. |
| `MACHINARCHY_RUN_REQUESTS_ENABLED` | `true` lets signed-in people who may only look ask for a command; an owner decides whether it starts. Default `false`. Set it for every process that serves the API. See [asking without the right to run](execution.md#asking-without-the-right-to-run). |
| `MACHINARCHY_HOST_PROBE_SLOTS` | Host checks one Control Manager runs at once, default `16` (1–128). See [dispatcher classes](observability.md#dispatcher-classes). |
| `MACHINARCHY_EXECUTOR_DIR` | Absolute directory of the pinned executor builds; set by the server image. Empty: command runs and facts on SSH hosts fail with `executor_unavailable`. See [executor upload](execution.md#executor-upload). |
| `MACHINARCHY_SSH_*` | Egress policy: private ranges, loopback and all ports are denied unless allowed. |
| `MACHINARCHY_SSH_HOST_KEY_POLICY` | Host-key trust for profiles without their own policy: `tofu` (development default), `approve` (production default) or `pinned`. See [SSH host keys](execution.md#ssh-host-keys). |
| `MACHINARCHY_AGENT_GATEWAY_*` | See [agent gateway](agents.md#agent-gateway). Off unless `MACHINARCHY_AGENT_GATEWAY_ENABLED=true`. |

### Execution policy

The execution policy allows commands, not just programs (D-11). Each entry is a template: the program, then one pattern per argument.

| Entry | Allows |
|---|---|
| `uptime` | `uptime` with no arguments |
| `systemctl is-active {unit}` | exactly `systemctl is-active` and one unit name |
| `df -h {path}` | `df -h` and one absolute path without `..` |
| `journalctl -u {unit} -n {int}` | those words, a unit name and a number |
| `backup.sh *` | `backup.sh` with any arguments |
| `*` | any program with any arguments |

- A literal must equal the argument.
- Placeholders are `{unit}` (letters, digits, `@ _ . : -`), `{word}` (letters, digits, `_ . -`), `{int}` (digits), `{path}` (absolute, no `..`) and `{any}` (any one argument).
- No placeholder matches an argument that starts with `-`, so an option cannot be slipped in where a value is expected.
- A final `*` allows any further arguments: an explicit choice for scripts you trust.
- A program can have several entries; a command must match one of them.
- A literal can't contain spaces, and an entry for one path (`/usr/bin/df`) doesn't cover another (`df`).

A refused command gets HTTP 403 with code `execution_not_allowed`. The message names the program and its allowed entries, never the arguments.

To allow one more entry on a running deployment, an owner signs in and runs:

```sh
machinarchy runtime-config allow "systemctl is-active {unit}"
```

It shows the list before and after, asks, and publishes a new runtime configuration revision. An entry ending in `*` has to be typed again (`--confirm` in a script; `--yes` is not enough). It asks for a [fresh code](#a-fresh-code-for-dangerous-changes) too. It never turns execution on, and it refuses to overwrite a revision published in the meantime. To remove entries, or turn execution on, edit the document from `machinarchy runtime-config get` and use `runtime-config publish`. Restarting with a different `MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS` does nothing once the database has a configuration.

**Upgrading from a version before Phase 18:** a bare program name used to allow any arguments. It now allows none. If your commands pass arguments, add templates for them, or `PROGRAM *` to keep the old behaviour for that program. Do this before upgrading, or with the command above afterwards.

### Network rules for SSH

A new server allows SSH to port 22 only; `MACHINARCHY_SSH_ALLOWED_PORTS` replaces that list. A database made by an earlier version keeps its own list. A refusal says which rule refused and names the one setting that lifts it:

| Refused | Setting |
|---|---|
| the port | `ssh.allowedPorts` |
| a private address | `ssh.allowPrivate` |
| a loopback address | `ssh.allowLoopback` |
| a link-local address, or one outside the listed networks | `ssh.allowedCIDRs` |
| a blocked address | `ssh.deniedCIDRs` |

Cloud metadata, multicast, broadcast and unspecified addresses are never allowed.

`ssh.allowedCIDRs`, when it is not empty, lists the only public networks Hosts may be reached on; `0.0.0.0/0` and `::/0` together mean every public address. An entry also opens private, loopback or link-local addresses when it lies wholly inside such a range (`10.0.0.0/8` does, `0.0.0.0/0` does not). In production the list cannot be published empty.

The `MACHINARCHY_SSH_*` variables fill a new database only. On a running deployment an owner publishes a runtime configuration revision, as for the [execution policy](#execution-policy) or with `machinarchy runtime-config publish`; it applies at once. Wider rules need a [fresh code](#a-fresh-code-for-dangerous-changes).

### Behind a reverse proxy

Behind a load balancer or ingress every connection comes from the proxy, so
without help all clients share one address: one client's failed logins or
burst would block everyone. List the proxies in `MACHINARCHY_TRUSTED_PROXIES`
(for example the ingress pods' CIDR `10.42.0.0/16`). Then:

- `X-Forwarded-For` is read only on connections from a listed proxy;
- it is read from the right, skipping listed proxies, and the first address
  that is not one is the client, so a client cannot choose its address by
  sending the header itself;
- loopback and private ranges are not trusted unless listed.

List only the proxies' own addresses: a range that includes clients lets those
clients pick their address. Configure the proxy to append to, not pass
through, `X-Forwarded-For`. The client address is used for rate limits,
login throttling and the session list.

[A server that joins](../user/join.md) is stricter, as its address becomes the
address of a host: the header has to name one address. With two proxies in a
chain the outer one has to overwrite the header and the inner one pass it on
unchanged, else joins are refused with 400.

### Rate limits

On `/api` each signed-in user and each API token has a token bucket, wherever
its requests come from: `MACHINARCHY_RATE_LIMIT_BURST` requests at once,
refilled at `MACHINARCHY_RATE_LIMIT_RPS` per second. All other requests, such as
sign-ins and wrong or ended credentials, share a bucket of the same size per
client network; IPv6 clients count per /64. The first request with a credential
counts for the network too, and again after 10 minutes without one: in a network
that has used up its requests, a new sign-in waits. A request beyond the limit
gets 429 with `Retry-After` (seconds until the next one is allowed); there is no
escalating ban, so a client that slows down is served at once.

These counters are in memory, **per replica**: with N replicas a client can
make up to N times as many requests. Failed-login throttling is different: it
is kept in the database and shared (see [sessions](#login-sessions)).

Live updates in the web UI are event streams, and each open one reads the
database every 1 to 3 seconds. A server keeps at most 20 open for one user, API
tokens included, and 200 in total; one more gets 429. A browser tab uses one,
or two while it shows a run. The web UI tries again by itself after 1 to 30
seconds. These limits are fixed and also count per replica.

A test of a config policy reads the hosts of every assignment. A server runs at
most 2 at once for one user, API tokens included, and 4 in total; one more gets
429. These limits are fixed and count per replica too.

### Login sessions

Every login creates a session on the server. The session token (cookie or
bearer) carries the session's ID and is accepted only while that session is
active, so ending a session takes effect at once:

| Action | API | Effect |
|---|---|---|
| Log out | `POST /api/auth/logout` | Ends the session of the token sent and clears the cookie; without a bearer token, only from an allowed origin (see **Cross-origin requests**) |
| List my sessions | `GET /api/v1/sessions` | Active sessions with time, client IP and user agent; `current` marks this one |
| End one session | `DELETE /api/v1/sessions/{id}` | E.g. a lost laptop |
| Log out everywhere | `DELETE /api/v1/sessions` | Ends every session of the caller, this one included |
| Change my password | `POST /api/v1/me/password` | Needs the current password; ends every session of the caller. API tokens stay, unless the request has `"revokeTokens": true` |

The session cookie is `__Host-auth_token` in production (`Secure`, `Path=/`,
no `Domain`) and `auth_token` in development; it expires with the session,
after `MACHINARCHY_SESSION_TTL`. Upgrading from a release that named the
production cookie `auth_token` signs browsers out once: log in again. Bearer
tokens are not affected.

The answer to a sign-in (`POST /api/auth/login`) also holds `previousSignIn`: the
time, the program in fixed words (as "Firefox on macOS") and the address of the
account's sign-in before, and how many tries failed since then for a wrong
password or code. A try that was refused because it had to wait is not checked
and not counted, so during an attack the number is too low; the audit trail has
more. A refused sign-in never holds any of it. For this the server keeps one row
per account, the last sign-in only, until the member is removed; ended
sessions themselves still go after 7 days. The first sign-in after the
upgrade that brings this has nothing to tell.

These need a login session: API tokens are refused, and logout does not
affect them (revoke them with `DELETE /api/v1/tokens/{id}`).

**A password change keeps API tokens** unless it asks for more, so scripts and
CI go on working. That includes the token a device got at sign-in, and any
token made with a stolen session. If the password may be known to someone
else, send `"revokeTokens": true`: it ends all your API tokens in the same
step, and every script and device that used one needs a new one. The answer
says how many were ended (`revokedTokens`) and how many still work
(`liveTokens`). The change is audited with both numbers, and each ended token
as `api_token.revoked`. A user keeps at most 50 active sessions; a new
login past that ends the oldest. Logout, session ends and password changes
are audited (`auth.session_revoked`, `auth.sessions_revoked`,
`user.password_changed`).

**A second factor** (ADR-123) is a code from an authenticator app. Any person
can set one up through `/api/v1/me/second-factor`, with their password and the
first code; that ends their other sessions and shows 10 recovery codes once.
Replacing or removing it needs the password and a code or a recovery code.
An **owner** who has one is asked for a code at sign-in; everybody else is
not, and API tokens never are. A right password without a code answers 401
with the code `second_factor_required`, and the web UI and the CLI then ask.
A wrong code counts as a failed sign-in (`auth.login_failed` with `reason`
`wrong_code`). With `MACHINARCHY_OWNER_SECOND_FACTOR=required` the session of
an owner without one answers 403 `second_factor_setup_required` to everything
but the setup, also a session from before the setting.
After 10 wrong codes on one account within 24 hours only a recovery code works
there until the 24 hours are over. The keys are sealed with
`MACHINARCHY_ENCRYPTION_SECRET` and move with a key rotation. Audited as
`user.second_factor_set`, `user.second_factor_removed`,
`user.recovery_code_used` and `auth.second_factor_stopped`; with mail set up
(`MACHINARCHY_SMTP_HOST`) the person is mailed too. For a lost device see the
[runbook](runbook.md#an-owner-lost-their-second-factor).

#### A fresh code for dangerous changes

Some changes need a code from the authenticator app even from an owner who is
signed in, so that a stolen session cannot make them:

- turning execution on, or allowing a program or an argument template that was
  not allowed before;
- wider SSH network rules: a new entry in `ssh.allowedCIDRs` or
  `ssh.allowedPorts`, one of these lists becoming empty, an entry less in
  `ssh.deniedCIDRs`, `ssh.allowPrivate` or `ssh.allowLoopback` turned on;
- going back to a revision that allows more than the active one;
- giving somebody the owner role;
- removing another owner's or member's second factor;
- confirming a held change as the [only owner](execution.md#a-workspace-with-one-owner).

A change that only takes something away needs none. The server compares the
lists as they are written: a smaller network in place of a larger one is a new
entry and needs a code. The settings of a server's first start need none.

The CLI and the web UI ask for the code and send the request again. Over the
API it is the header `Machinarchy-Code`; without it the answer is 403
`fresh_code_required` and nothing has changed. A code covers one request and a
recovery code is refused. Wrong codes count as at sign-in. **An owner without a
second factor cannot make these changes** (403
`fresh_code_needs_second_factor`) until they set one up in the web UI. API
tokens never could.

#### Limits for failed sign-ins

**Failed logins are throttled**, so that someone who guesses waits and the
account's owner does not:

- **Per account and client network:** after `MACHINARCHY_LOGIN_FREE_FAILURES`
  (5) failures from one network on one account within `_FAILURE_WINDOW`
  (15 min), that network waits before each further attempt on it: 1 s,
  doubling up to `_MAX_BACKOFF` (15 min), the right password too. Other
  networks do not wait. A successful login clears this count.
- **Per client network:** `_IP_MAX_FAILURES` (20) failures across all accounts
  block that network until the window ends. IPv6 clients count per /64.
- **Per account, over all networks:** `_ACCOUNT_MAX_FAILURES` (100) failures
  block the account until the window ends. A successful login does not clear
  this count. It bounds guesses spread over many networks: at most 100 wrong
  passwords per account per window, about 9 600 a day.
- **Guesses sent at the same moment** are counted before the password is
  checked, so they pass no limit. At once, only as many attempts are checked
  as could all fail within a limit; past it, one at a time. The others get 429
  and are not counted, the right password too: many sign-ins at the same
  moment on one account (more than 5 from one network with the defaults) must
  retry. A right password costs no failure.
- **What a stranger can still do:** someone with enough networks (at least 5
  with the defaults) can reach the account limit and keep its owner from
  signing in, window after window, for as long as they keep guessing. Someone
  behind the owner's own network address shares the owner's counts.
- **Unknown accounts** count exactly like real ones, and cost the same bcrypt
  time, as do locked accounts and those with an older hash, so neither the
  timing nor the throttle reveals which usernames exist.
- **Password hashes** use bcrypt with cost 12. One sign-in, right or wrong,
  takes about 0.2 s of one CPU, and 0.5 s on half a CPU. An account from before
  cost 12 gets a new hash at its next sign-in, which takes that time once more.
- A wrong current password on `POST /api/v1/me/password` counts as a failed
  login. These attempts have their own delay, which failed logins from any
  network do not set; the account limit holds for them too.
- **Invitations and activation links:** `_IP_MAX_FAILURES` (20) refused tries to
  accept one, from one network, make that network wait until the window ends,
  with a valid token too. They are counted apart from failed logins, so neither
  blocks the other. They are not audited.

The client receives 429 with `Retry-After`. Counts are kept in the database,
so every replica enforces the same limits; the Control Manager deletes them every
hour once they are a day old and hold nobody back. A network entering backoff on an
account, and an account reaching its limit, are each audited once per window
(`auth.login_throttled`, outcome `denied`; details `limit` = `network` or
`account`, `network`, `failures`, `retry_after`). The first
failed login of an existing account per window is audited as
`auth.login_failed` (outcome `denied`; details `network`, `reason`; never the
password or submitted name), so a guessing loop adds one event per account per
window. Unknown accounts have no workspace chain: the first failure per name
per window is a `Warn` log line with the client network only.

**Rejected tokens.** A token refused with 401 is counted in
`machinarchy_auth_token_rejected_total{reason}`; the response does not say why.
If the token belongs to a workspace, it is audited as `auth.token_rejected`
(outcome `denied`; no actor; target is the API token, or the user for a
session; details `reason`, `network`, `session` or `user`, `suppressed`; never
the token): a validly signed session that is no longer active
(`session_ended`), or a stored API token (`api_token_revoked`,
`api_token_expired`, `api_token_refused`). At most one event per API token, or
per user for sessions, and reason per 15 minutes. Other rejections (`invalid`, which includes a session
token past its signed expiry or signed with a dropped key,
`api_token_unknown`, `api_token_cookie`) have no audit chain: one `Warn` log
line per reason and client network per 15 minutes. Both tables are per process
and bounded to 4096 entries; once the log table is full, new networks are only
counted. Requests with no token at all are not recorded. A removed member's API
tokens are deleted, so they report `api_token_unknown`, and so does an API token
that expired or was revoked more than 90 days ago: the hourly clean-up deletes it.

**Cross-origin requests.** A `POST`, `PUT`, `PATCH` or `DELETE` under
`/api/v1` that is authenticated by the session cookie must come from the API's
own origin or from one in `MACHINARCHY_CORS_ALLOWED_ORIGINS`: the browser's
`Sec-Fetch-Site: same-origin`, or a matching `Origin` header. Anything else
gets 403. Requests with a bearer token (the CLI, API tokens) are not affected.
`POST /api/auth/logout` follows the same rule for every
request without a bearer token, with or without a cookie, so another site
cannot sign a user out.
A script that sends the cookie itself must also send `Origin`. Behind a proxy
that rewrites the `Host` header, list the public origin in the setting.

**Denied requests.** A signed-in user or API token refused by a permission,
owner-only, human-session, or same-origin rule is audited as `authz.denied`
(outcome `denied`; target is the permission name, `owner_only`,
`human_session_required`, or `cross_origin`; details `method`, `route`, `role`, `via`). The first
denial per actor, rule, and route is recorded, then at most one more per 15
minutes carrying `suppressed`, so a refusal loop cannot grow the chain. The
table is per process: with several API replicas each records its own first
denial. The counter `machinarchy_authz_denied_total{target}` counts every
denial. Service-level refusals are not audited; for 401s see "Rejected
tokens" above.

**Rotating the signing key.** Sessions are signed with
`MACHINARCHY_SESSION_SIGNING_KEY`, and each token names its key (`kid`). Changing
only the setting's name from `MACHINARCHY_OPERATOR_TOKEN` keeps every session.

1. Set a new `MACHINARCHY_SESSION_SIGNING_KEY` (or change its file).
2. Set `MACHINARCHY_SESSION_PREVIOUS_KEYS` to the old value, and restart.
   Existing sessions keep working, and new ones use the new key.
3. After `MACHINARCHY_SESSION_TTL` has passed, remove the old value and
   restart.

To end every session at once instead, rotate without listing the old key.

**Upgrading to this release ends existing sessions once:** tokens issued before
it carry no session ID. Log in again.

#### A server for this computer only

When **every** origin in `MACHINARCHY_CORS_ALLOWED_ORIGINS` is `http://` with
`localhost` or a loopback address (`http://127.0.0.1:8080`), and
`MACHINARCHY_TRUSTED_PROXIES` is empty, production uses the cookie
`auth_token` without `Secure`: Safari does not keep a `Secure` cookie over
plain HTTP, not even from `127.0.0.1`. The server says so in its log at the
start. The other production rules stay. Open the server by an address in the
list.

Browsers do not separate cookies by port. Another web server on the same
computer that you open under the same name receives this cookie too, so do not
open one you do not trust while you are signed in.

Do not use such a list for a server that others reach, also not behind an
HTTPS proxy: list its public origin, and the cookie is `Secure` again.

### Restart-required settings

Most runtime settings apply to every running process at once (SSH policy, allowed programs, log level unless [`MACHINARCHY_LOG_LEVEL`](#configuration) pins it, signup). These are read once at process start, so a change applies only after each process restarts:

| Setting | Meaning |
|---|---|
| `controlManager.workers`, `controlManager.resyncSeconds` | Control Manager workers, also the number of Operations each process runs at once; full resync interval |
| `workQueue.capacity`, `retryBaseSeconds`, `retryMaxSeconds`, `ratePerSecond` | Reconcile queue and its retry and rate limits |
| `reconciliation.timeoutSeconds` | Reconcile and Host check budget |
| `reconciliation.managedHostResyncSeconds` | How soon a Host that is not `Ready` is checked again |
| `reconciliation.sshHostCheckSeconds` | How often a `Ready` SSH Host is checked again (default 600, 10 minutes; 300–2592000) |
| `ssh.connectTimeoutSeconds`, `ssh.maxConcurrent` | Time to open the TCP connection, and then for the SSH key exchange and login; concurrent SSH sessions |
| `ssh.keepaliveSeconds` | Keepalive on the SSH session of a command (default 30; 0 is off; 10–300) |
| `operations.targetLeaseSeconds` | How long a dispatched target stays with its Control Manager without a renewal (default 120; 30–900) |
| `operations.workers`, `operations.timeoutSeconds` | No effect: validated and stored, but nothing reads them. For parallel Operations use `controlManager.workers`; a task without its own timeout gets its task type's default |

Publishing a revision that changes one of them succeeds: the revision is stored, the response lists the settings in `restartRequired`, and any hot-reloadable change in it applies at once. Restart the processes one at a time (a rolling restart keeps the service up). Until then `GET /api/v1/runtime-config/status` shows `restartPending: true` for every process that started with other values (`startedRevision` is the revision it read at startup), and the flag clears when the process has restarted or the settings are rolled back.

## Timeouts

| Bound | Value |
|---|---|
| HTTP read header / read / write / idle | 5s / 15s / request timeout + 5s / 60s |
| API request context (database and gateway calls) | `MACHINARCHY_HTTP_REQUEST_TIMEOUT`, default 25s |
| One database statement | Request timeout − 5s (at least half of it): 20s by default. PostgreSQL `statement_timeout` on every connection; the SQLite busy timeout. Migrations are exempt and bounded by `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT`; the clean-up jobs have 90s per statement instead |
| One wait for a database lock (PostgreSQL) | Half the statement limit: 10s by default (`lock_timeout`). A request then answers 504 `timeout`. A `lock_timeout` in the database URL is used instead. Migrations have 10s of their own and wait for another server's migrations as long as `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT` allows |
| A database transaction in which nothing happens (PostgreSQL) | 1 min, then the database ends it and closes the connection (`idle_in_transaction_session_timeout`, also taken from the URL when it is there) |
| Agent capability call | `timeoutSeconds` of the Operation (default 60s, max 3600s); no result by command lifetime + timeout + 2 min makes the target `Lost` |
| Per-host command | `timeoutSeconds` of the Operation: max 900s attached, 86400s detached |
| Reconcile | runtime configuration `reconciliation.timeoutSeconds` |
| Shutdown | `MACHINARCHY_SHUTDOWN_TIMEOUT` |
