# Agents and enrolment

The agent gateway, its certificates and signing key, command delivery, enrolment and capability Operations.

## Agent gateway

The gateway is on when `MACHINARCHY_AGENT_GATEWAY_ENABLED=true`. By default it
delivers commands from the database and needs no other server; see
[command delivery](#command-delivery). The pre-broker names
`MACHINARCHY_AGENT_GATEWAY_NATS_*` are rejected at startup with the new name. Its
signing key is generated at the first start and kept in the Secret Store;
see [rotating the controller signing key](#rotating-the-controller-signing-key).

| Variable | Purpose |
|---|---|
| `MACHINARCHY_AGENT_GATEWAY_ENABLED` | `true` turns the gateway on. Default `false`; `machinarchy server init` turns it on for a new server, at port 9443, unless its address is `localhost` ([how to turn it on or off](install.md#agents)). |
| `MACHINARCHY_BROKER_ENGINE` | Empty (default): deliver from the database. `nats` or `rabbitmq`: deliver through that broker. Refused while the gateway is off; every replica must use the same value. |
| `MACHINARCHY_BROKER_NATS_URL` | `tls://host:4222` (production) or `nats://` (development). No credentials in the URL. |
| `MACHINARCHY_BROKER_RABBITMQ_URL`, `_RABBITMQ_CA_FILE` | `amqps://host:5671` (production) or `amqp://`; no credentials in the URL. Optional CA bundle. |
| `MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE` | Optional. The controller signing key lives in the Secret Store. This file (a base64 32-byte Ed25519 seed) is imported once, at the first start after upgrading, so enrolled agents keep working; without it a key is generated. Remove the setting afterwards. The public key agents pin is at `GET /api/v1/agents/controller-key`. |
| `MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE` | **Development only** (refused in production): a shared token any host can enrol with. Normally hosts use per-host tokens; see [enrolling a host](#enrolling-a-host). |
| `MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE`, `_NATS_CA_FILE`, `_NATS_CERT_FILE`, `_NATS_KEY_FILE` | The controller's NATS authentication and TLS. Production needs the credentials file or a client certificate. |
| `MACHINARCHY_AGENT_GATEWAY_LEASE_TTL` / `_HEARTBEAT` | Default 60s / 15s; the heartbeat must be at least 5s and at most half the TTL. |
| `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR` | Listen address (`host:port`) of the agent-facing gRPC service (ADR-059). Off when empty. The service speaks HTTP/2; behind a proxy it must pass gRPC through. |
| `MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE` / `_KEY_FILE` | Optional, set together. The listener always has TLS with a [certificate the server makes itself](#the-certificate-of-the-agent-port); these files are for agents that do not accept that one (up to 0.14.0). |
| `MACHINARCHY_AGENT_GATEWAY_URL` | The address agents are told to connect to, `https://HOST[:PORT]` (`http` only in development). Set it on the process that serves the API. Unset: see [enrolling a host](#enrolling-a-host). |
| `MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT` | `true` serves the listener without TLS. Development only: production refuses to start with it. Not together with the files. |
| `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` | `required` (default in production when the gRPC listener is served) or `optional` (default otherwise); `required` needs TLS on the listener, with or without files. See [agent client certificates](#agent-client-certificates). |
| `MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS` / `_PER_ADDRESS` | Connections the listener holds, in total and from one address. Default 10000 / 1000. A connection over a bound is closed. An agent holds one, so raise `_PER_ADDRESS` when more than about 900 agents reach the listener from one address (NAT, or a proxy that hides client addresses), and both for a larger fleet. |

### Agent gRPC service

Agents reach the controller through one gRPC service (`machinarchy.agent.v1.AgentGateway`) and never see the database or a broker. `Register` (single-use, hostname-bound enrolment token) and `Renew` (sent within 2 minutes of the server's time, so a host needs a correct clock; a known agent refused for it gets the server's time in the gRPC trailer `machinarchy-server-time`, and its host says `AgentClockWrong`) return signed leases; `Commands` is a stream the agent opens with a signed request that names its current lease, then receives signed commands and acknowledges each one; `SendResult` carries signed results and needs a live lease; `Secrets` gives an agent the [secret values](#secret-values-for-configuration-tasks) of a command it holds. A revoked agent's stream is closed, an expired lease is refused, an agent only ever receives its own commands, and calls are rate limited per agent; calls without a verified agent are limited per connection and client address (messages are capped at 512 KiB, open `Commands` streams at 10000, calls on one connection at 16). Commands queued while an agent is away are delivered when it reconnects. Before a caller has proven who it is the service holds at most 2048 calls at once, 512 from one address (`Register` counts until the agent is stored), reads the messages of 128 of them at a time, 32 from one address, while the others wait, and ends a unary call after 30 seconds, also while its message still arrives. A call or connection over a limit is counted in `machinarchy_agent_gateway_grpc_refused_total{reason}`. An agent sends a refused result again, but does not repeat a refused `Secrets` request: the items that need a secret then fail as `secret_unavailable`. Released agents use only this service; they refuse to start with the old `MACHINARCHY_AGENT_NATS_*` settings.

**Agents behind one address.** Agents behind NAT, or behind a proxy that passes
TCP or TLS through, may share an address: 500 of them can renew at the same
moment, and junk calls from that address do not use up their limit, because each
agent has a connection of its own. A proxy that ends the connections and calls
over its own hides which caller is which: junk calls through it can block every
agent behind it (refusals with the reason `rate`). Pass TLS through, or limit
callers at the proxy. See the
[threat model](threat-model.md#agent-gateway-before-identity).

### The certificate of the agent port

The server makes it itself and signs it with the controller signing key, which
every agent pins already (ADR-135). There is no authority, no file and no date to
remember. It is valid for 7 days, made new every day and at once when another
signing key becomes active; connections that are open stay. Its private key is
only in memory, and each replica has its own. An agent that accepts it says so
when it connects (`machinarchy-pinned` beside `h2` in ALPN). It refuses a
certificate that none of its pinned keys signed, so it needs the new key before
you [activate it](#rotating-the-controller-signing-key).

Agents accept it from 0.15.0 on. Older ones need
`MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE` and `_KEY_FILE`, and verify them
against a public authority or the CA file they are given. With the files, one
port serves both kinds. A renewed file is used after a restart.
`machinarchy_agent_gateway_certificate_not_after_seconds{certificate="own"|"files"}`
says when each certificate ends. A proxy that ends TLS must present a
certificate the agents accept in the usual way; one that encrypts again towards
the server must not pass the agent's ALPN list on, or it gets the server's own
certificate. A host whose clock is more than an hour behind, or a week ahead,
cannot connect to that certificate and says to check its clock.

### Agent client certificates

An agent can authenticate the TLS connection with a self-signed certificate for
its identity key (ADR-069). There is no CA, and the certificate's names and
dates are ignored: its key must be the key of the agent that signed the call. A
certificate with any other key is always refused.

With `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=optional` a call without a
certificate is accepted, so mutual TLS is **not enforced**. With `required` it
is refused. Unset, production with a served listener means `required` and
development means `optional` (ADR-100). Agents from 0.2.0 present one over TLS;
`required` locks out older agents. Before relying on the production default:

1. Upgrade the controller, then every agent. An upgraded agent keeps its key and
   renews its lease; the controller stores the version it reports at that renewal,
   so `agent_version_unsupported` clears without a new enrolment.
2. Check `GET /api/v1/agents`: every agent that is not revoked must show
   `"clientCertificate": true` (the state of its last registration or lease
   renewal). `machinarchy_agent_gateway_client_certificates_total` counts calls
   by method and outcome (`presented`, `missing`, `mismatch`).
3. Leave the variable unset or set `required`. To roll back, set `optional`.

A proxy in front of the listener must pass TLS through: one that terminates TLS
hides the certificate and only works with `optional`. The setting covers the
gRPC listener only, which is the only way an agent reaches the controller.

### Secret values for configuration tasks

A configuration with secret references reaches an agent host (ADR-079 §3) only
when all of these hold:

- the agent and the host's root executor service are 0.7.0 or later;
- the gRPC listener has TLS and sees the agent's client certificate, whatever
  `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` says. A plaintext listener or a proxy
  that terminates TLS delivers no value;
- an owner accepted the host, and neither the assignment nor the host's agent
  binding changed since.

Without them the target fails (`agent_version_unsupported`,
`secret_access_denied`) or the secret-backed items fail with
`secret_unavailable` while the others run. The agent asks once, when it starts
the task, and the command must not have expired by then.
`machinarchy_agent_gateway_secret_requests_total{outcome}` counts the requests
(`answered`, `refused`, `error`).

### Rotating the controller signing key

The gateway signs everything it sends to agents with the **active** key,
whose private half is a Secret Store secret (protected by
`MACHINARCHY_KMS_PROVIDER`). Agents pin its public key and can pin two
during a rotation, so a key changes without stopping anything. Owner
actions, each audited (`agent.signing_key_*`):

| Step | Action | Effect |
|---|---|---|
| 1 | `POST /api/v1/agents/signing-keys/next` | Generates the next key; `GET /api/v1/agents/controller-key` returns `publicKeys` with both |
| 2 | On every agent: `MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=<publicKeys, comma-separated>`, restart the agent | Agents accept either key; identity and lease survive the restart |
| 3 | `POST /api/v1/agents/signing-keys/next/activate` | The next key signs; the old one retires. Other controller replicas follow within 5 s. No restart. |
| 4 | Later, on every agent: pin only the new key | — |

`DELETE /api/v1/agents/signing-keys/next` discards a staged key;
`GET /api/v1/agents/signing-keys` lists all keys (never key material). An
agent that skipped step 2 logs `discarding unauthenticated or malformed
command` after step 3: pin both keys on it and restart it.

`test/e2e/rotation_test.go` runs these steps with real binaries: import of
the old key file, stage, pin, activate without a restart, and a restart
without the file. Commands keep succeeding and the same agent process stays
up.

### Command delivery

Every command and result acknowledgement is a database row; the rows are the
source of truth with every engine ([ADR-082](../adr/ADR-082-agent-delivery-port.md)).
Commands of one agent are delivered one at a time, oldest first; a cancel is
the exception, see below. The agent has 30 s
to acknowledge. A command sent 5 times without an acknowledgement is given up
(`undeliverable`) so it no longer holds back the agent's queue. A request that
was never sent fails its target; one that was sent may be running, so its
target waits for the result and ends `Lost` without one.

**A cancel is not held back** by commands of other Operations: with the database
engine it is sent before them, but never before the request it cancels. It
normally goes out within about 30 s, also while the agent cannot save an older
command (a full disk). It takes longer when its own request is still
undelivered, or when more cancels of the same agent are not acknowledged; they
take turns. A cancel is valid for 5 minutes and is not sent a second time after
that. An agent acts on a cancel it cannot save from v0.13.5 on. With a broker
engine every command keeps its place, so a cancel can expire behind commands the
agent does not acknowledge: stop the work on the host then.

**Database (default).** The replica that holds an agent's stream claims the
agent's next row, signs it with the current key and sends it. On PostgreSQL a
`NOTIFY` (carrying the agent ID only) wakes that replica; each replica also
polls every 2 s with one query for all its agents. The listener needs a
session-level connection: behind PgBouncer in transaction pooling mode, or any
proxy that drops `LISTEN`, delivery still works but waits for the poll.

**Broker (optional).** A relay publishes row IDs, never command contents, to
NATS JetStream or RabbitMQ, and the replica holding the stream takes them from
there. Only controller processes connect to the broker: do not expose it to
agent hosts. Results never go through it.

**Changing the engine** needs every replica stopped: a replica refuses to start
while another one seen in the last minute uses a different engine
(`another control manager uses a different agent delivery engine`). Commands
already queued in a broker are not moved; their targets end as above.

**Upgrading from an earlier build.** Add
`MACHINARCHY_AGENT_GATEWAY_ENABLED=true`. Remove
`MACHINARCHY_BROKER_NATS_ACCOUNT`,
`MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE` and
`MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL` (startup refuses them). The `memory`
engine is gone. Unset `MACHINARCHY_BROKER_ENGINE` to drop the broker. The
database must be recreated ([upgrades and schema](maintenance.md#upgrades-and-schema)), and
RabbitMQ queues from before are not reused.

### NATS in operator mode

When delivery goes through NATS, run it in operator (JWT) mode with TLS and give
the controller its own credential. Generate a setup once:

```sh
go run ./deployments/nats/generate -out ./nats-auth
docker run -d --name nats -p 4222:4222 -v "$PWD/nats-auth:/etc/nats:ro" \
  nats:2.15.3-alpine -c /etc/nats/nats-server.conf
```

It writes, all `0600`:

| File | Use |
|---|---|
| `nats-server.conf` | Operator, system account and the `MACHINARCHY` account (JetStream on), preloaded in a memory resolver. Enable the `tls` block for production. |
| `controller.creds` | The controller (`MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE`). The only credential: agents get none. |
| `machinarchy.env` | The settings above, ready to copy. |
| `keys/*.nk` | Keep offline; needed only to change accounts or issue another controller credential. |

If you create the user with `nsc` instead, it needs to publish
`machinarchy-agent.v1.>` and `$JS.API.>` and to subscribe to
`_INBOX_CONTROLLER.>` (`ControllerPermissions` in `internal/broker/nats`), plus
allow responses (1 message): acknowledgements go to the reply subject of a
fetched command, and without it no agent receives more than its first one.
The gateway provisions the `MACHINARCHY_AGENT_COMMANDS` JetStream stream (file
storage, 24h max age, 15 min duplicate window) and one durable consumer per
agent; JetStream must be enabled on the server.

### Enrolling a host

A host reached through its agent is a managed host on an Access Profile with
the `agent` connector. Such a profile takes no username, credential, host-key
or execution settings, and its hosts need no endpoint:

```sh
curl -s -X POST https://machinarchy.example/api/v1/managed/access-profiles \
  -H "Authorization: Bearer $OWNER_SESSION" -H 'Content-Type: application/json' \
  -d '{"name":"agents","spec":{"connectorKind":"agent","enabled":true}}' | jq -r .id
machinarchy hosts add web-01 --agent --tag tier=web
```

An owner then issues one token per host. It is single-use, expires after 1
hour by default (at most 24 hours), can be bound to the host's name, and with
`hostId` binds the agent that enrols with it to that managed host:

```sh
curl -s -X POST https://machinarchy.example/api/v1/agents/enrollment-tokens \
  -H "Authorization: Bearer $OWNER_SESSION" -H 'Content-Type: application/json' \
  -d '{"hostname":"web-01.example","hostId":"<host id>","ttlSeconds":3600}' | jq -r .token
```

Enrolling with a host-bound token replaces any earlier binding of that host
(a replaced machine takes over its host) and is audited as
`agent.host_bound`. A revoked agent no longer serves its host. A token for a
host that does not exist is refused.

The secret (`mae_...`) is shown only in that response; only its SHA-256 is
stored. Put it on the host as `MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE`
(`0600`). The agent uses it once; retries of the same registration need no
new token. `GET /api/v1/agents/enrollment-tokens` lists tokens with their
state (never the secret), and `DELETE /api/v1/agents/enrollment-tokens/{id}`
revokes an unused one, also one whose secret was lost (`machinarchy hosts
agent-tokens revoke ID`). A token is deleted 90 days after it expired, whether
it was used or not. Issuing and revoking are audited, and an agent's
`agent.registered` event names the token it used.
A known key that enrols again
is audited as `agent.re_enrolled`, with the new and the previous host name, the
version and the enrolment used.

**Many machines with one token.** A [join token](../user/join.md) on an access
entry for agents lets several agents in, each as a host of its own. Nobody adds
the hosts first:

```sh
machinarchy hosts join-tokens create web --access agents --max 20 --tag tier=web > token
```

- The agent gets the secret (`maj_...`) in place of its one-time token, in the
  file of `MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE`. Agents of today need no
  change. The installer does not take such a token yet, and there is no start
  script for agents yet.
- The registration makes the host and binds the agent in one transaction.
  Environment, tags and access entry come from the token, the name from the
  machine; a name that is taken gets a short ending. Rules that select by name or
  by facts [reach it too](../user/join.md#limits).
- A token that is unknown, full, over or revoked, whose maker is no longer an
  owner, or whose environment was protected since gives the agent the same
  refusal (`enrollment_rejected`), and nothing is written. The log of the server
  says which it was, and `hosts join-tokens` counts the refusals of a known token.
- An agent that registers again with its key and the same token gets its own host,
  also when the token is full. An agent whose host came in another way is refused:
  a join token moves no host.
- A token is for SSH or for agents from the moment it is made, also when its
  access entry is changed later. An SSH token lets in no agent, and
  `POST /api/v1/join` takes no agent token.
- `--forget-after` counts the time since the agent last came in, and only while
  another agent of the workspace comes in. An agent that is back before its host
  is removed keeps it. A revoked agent (`hosts revoke-agent`) is not counted:
  remove its host yourself.
- The audit trail has `resource_host.joined` with the token and the agent, and
  `agent.registered` with `enrollment: join_token`; never the secret.

**Which version a host runs.** `machinarchy hosts`, `machinarchy hosts show NAME`
and the page of the host name the version of its agent. When the server carries a
newer agent release (the one it installs on SSH hosts), they add `0.15.0 is
available` and the command that updates the agent. The server compares only with
its own copy and asks nobody outside, so a release newer than that copy is not
announced. To update, run the command on the machine; settings and identity stay,
and a running agent is restarted. It is the [install command](#enrolling-a-host) without a token, or,
from a server that hands out no installer:

```sh
(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" && curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --remote-name https://github.com/machinarchy/machinarchy-agent/releases/download/vX.Y.Z/install.sh && sudo bash install.sh)
```

**Installing the agent.** Supported hosts are Linux with systemd on amd64 or arm64; no
distribution is tested or certified. `machinarchy hosts add NAME --agent`, `hosts enroll NAME` and
the web UI (**Add host**, **With an agent**) print what to run on the machine
([ADR-137](../adr/ADR-137-one-short-line-adds-a-host.md)). Only the token in it differs from host
to host; it works once, for one hour unless `--ttl` says otherwise.

With a certificate that every machine knows:

```sh
curl -fsS https://ops.example.com/install/agent.sh | sudo bash -s -- TOKEN
```

With an IP address, an inner name such as `ops.lan`, no HTTPS, or a server that the CLI trusts only
through a file or fingerprint, four lines that belong together:

```sh
(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&
curl -fsSko agent.sh https://192.168.1.20/install/agent.sh &&
echo 'SHA256  agent.sh' | sha256sum -c --quiet &&
sudo bash agent.sh TOKEN)
```

- `-k` is right there: the checksum comes from the signed-in answer of the server and proves the
  script, whatever the certificate is. Never pipe a script into `sudo bash` with `-k`: whoever
  stands in between could send another one.
- The first line makes a folder that only you can write to, and removes it at the end. In a shared
  folder another account could exchange the script between the checksum and `sudo`. Your own shell
  stays where it is.
- If `curl` reports a certificate problem with the short line, nothing was installed. Take the four
  lines: in the web UI under **curl reports a certificate problem**; the CLI prints them by itself
  when it does not know the certificate either.
- **Without the token** the script asks for it, so it stays out of the shell's history and the list
  of processes. On a machine that has joined, the same without a token updates the agent to the
  version that the server has. The short form is then `curl -fsS … | sudo bash`.
- With the token in the command, other accounts on the machine can see it while the script runs. It
  is worth nothing after the join; if the join fails, `hosts enroll NAME --revoke-old` ends it.
- The CLI first asks for the script itself, and warns when the address redirects (the command
  follows no redirect), does not answer or gives another script. The address comes from
  `MACHINARCHY_PUBLIC_URL`. A line made before the server was updated or its key rotated can stop at
  the checksum: make a new one.
- In a script use the four lines: in a pipe the exit status of `curl` is lost.

**What the root service may do.** With `hosts add NAME --agent --for ASSIGNMENT` the command also
holds the lines that the assignment needs, one below the other and never packed
(ADR-137 §4):

```sh
curl -fsS https://ops.example.com/install/agent.sh | sudo bash -s -- TOKEN \
  --allow 'config.observe file /etc/nginx/nginx.conf' \
  --allow 'config.apply file /etc/nginx/nginx.conf'
```

- They are the lines of [`hosts prepare --for`](execution.md#preparing-an-ssh-host), by the same
  rules: no folder, no `exec.run`, no `executor.upgrade`. Without `--for` the root service allows
  nothing.
- For a host that has joined, `machinarchy hosts prepare NAME --for ASSIGNMENT` prints the command
  with only the lines and no token.
- The script checks every line before it installs anything; one bad line installs nothing. It puts
  them into the marked block of `/etc/machinarchy/executor/allow`, leaves what somebody wrote there
  by hand as it is, and shows the list at its end. Running it again changes nothing.
- Only root on the machine can add them, so no second owner is asked. The audit trail says which
  lines were handed out, for which host and to whom (`executor.lines_issued`): `added` is what the
  assignments need, `by_owner` what the owner added with `--allow`. It does not say whether somebody
  used them, and a look with `--dry-run` (`validateOnly`) shows an owner the same lines without an
  event.

**With the installer from GitHub instead.** `--token-out FILE`, `--agent-url` and a server that
hands out no installer give an install blob (address for agents, public keys, one-time token, as
base64) and this command:

```sh
(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" && curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --remote-name https://github.com/machinarchy/machinarchy-agent/releases/latest/download/install.sh && sudo bash install.sh --blob-stdin --start)
```

The address for agents, in the blob and in the script of the server, is in this order:
`--agent-url https://HOST[:PORT]` (blob only);
`MACHINARCHY_AGENT_GATEWAY_URL` on the server; the host name of
`MACHINARCHY_PUBLIC_URL` with the port of `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR`;
else the web address of the server (in the blob the URL the CLI itself uses). Set
`MACHINARCHY_AGENT_GATEWAY_URL` when agents
reach the port under another name or number, for example a published container
port. The CLI and the web UI warn about an address that only the same machine
reaches, such as `localhost`.

Paste the blob and press Ctrl-D, or save it to a file and use `--blob-file` with its full path: the
command works in a private folder that it removes again. `"$OLDPWD/agent.blob"` is `agent.blob` in
the folder you are in. After the agent registers, delete `/etc/machinarchy-agent/enrollment.token` and any blob file.

The command needs an agent release that publishes `install.sh` (all but v0.1.0). It runs the script as root trusting HTTPS and the agent repository; the agent
repository's `docs/deployment/systemd.md` shows how to verify the script first.

For a release without `install.sh`, download
`machinarchy-agent_<tag>_linux_{amd64,arm64}.tar.gz` and the `checksums.txt` of the **same tag**
from <https://github.com/machinarchy/machinarchy-agent/releases>, then verify before installing:

```sh
grep -F "  machinarchy-agent_<tag>_linux_amd64.tar.gz" checksums.txt | sha256sum --check -
gh attestation verify machinarchy-agent_<tag>_linux_amd64.tar.gz --repo machinarchy/machinarchy-agent
```

Then follow `INSTALL.md` in the archive, adding the decoded blob (`base64 -d`) to the agent's
environment file. Controllers up to v0.2.0 also put `MACHINARCHY_AGENT_NAME` in the blob: remove
that line, or the agent refuses to start. Use an agent release whose protocol the controller
supports; a version mismatch shows up when the agent registers.

### The installer that the server hands out

With agents on, the server that answers the API hands out its own copy of the agent
([ADR-135](../adr/ADR-135-agents-join-with-one-paste.md) §3), so a machine needs no internet and gets
the version that fits:

| Path | What |
|---|---|
| `/install/agent.sh` | The installer of the release in the image, with the address for agents, the server's public keys and the checksums of the packed files filled in |
| `/install/machinarchy-agent_vX.Y.Z_linux_amd64.tar.gz`, `…_arm64.tar.gz` | The packed files, byte for byte as they were released |

- Nobody signs in for them, and nothing in them is secret: the program is public, and the token of a
  host is never in the script. Both answer 404 while agents are off. Other names answer 404 too.
- The script names the web address of the server: the one of `MACHINARCHY_PUBLIC_URL` and
  `MACHINARCHY_CORS_ALLOWED_ORIGINS` that the request came to, else `MACHINARCHY_PUBLIC_URL`. Without
  that setting and at any other address, such as behind a proxy that changes the `Host` header, the
  server hands out no installer, because an origin can be another site: the script answers 404, the
  log names the setting, and the CLI prints the way with the installer from GitHub. Outside
  production, without `MACHINARCHY_PUBLIC_URL`, it is the address of the request.
- The same server always gives the same bytes, so a checksum of the script can be compared.
  `GET /api/v1/agents/controller-key` says it, with the address (`installSha256`, `installUrl`). The
  script changes when the server is updated, its signing key is rotated or an address changes.
- A download that broke off goes on where it stopped (`Range`). Each may take 15 minutes, and ends
  when the machine takes nothing for 20 seconds. At most 512 run at once on a server process, 64 of
  them for one address; up to 2048 wait, 192 of them for one address, at most 45 seconds for their
  turn. Then they get 503 with `Retry-After`, and the installer tries again.
- A free place goes to the address with the fewest downloads. Only while all 512 places are taken and
  others wait, a download that makes less than 32 KiB a second is cut off to make room.
- Each address may ask for the packed agent 600 times at once and then once in two seconds, and for
  the script, counted apart, 600 times at once and then ten times a second. IPv6 addresses of one /48
  count as one address.
- **Behind a proxy**, pass `/install/` on to the API like `/api/`, do not send it through a sign-in
  page, and do not compress or change it: the machine checks the bytes. Without
  [trusted proxies](settings.md#behind-a-reverse-proxy) all machines count as one address.
- With an API process of its own (`machinarchy-api`), set `MACHINARCHY_AGENT_GATEWAY_ENABLED=true`
  there too; otherwise it answers 404 and only the installer from GitHub is offered.

### Two machines with one identity

An agent makes a key when it joins and keeps it in its state file. A machine
that is copied with that file (a cloned virtual machine, a snapshot started
beside the original, an image made after the first start) is the same agent to
the server. The server notices it
([ADR-134](../adr/ADR-134-one-agent-identity-one-machine.md)): each renewal
names the lease the agent got last, and two machines pass over each other's
leases. The server remembers the last 32 of them, which finds up to 33 machines
on one identity; more than that are noticed only by chance. When passed-over
leases are named twice within eight heartbeats (two
minutes by default), neither machine gets work any more.

| What | What happens |
|---|---|
| Commands, configurations, signed catalogs, secrets | Neither machine gets any. A signed catalog already on a machine goes on until it ends, at most four hours. |
| Anything new asked for the host | Refused at once (HTTP 409, code `agent_on_two_machines`). |
| Results of work already sent | Taken as always. |
| Renewals | Go on, so both machines stay visible. |
| The host | Needs attention, reason `AgentOnTwoMachines`, with the time and the addresses. |
| Audit trail | `agent.shared_identity`, once. |

The addresses are the ones the server sees. Behind a load balancer or NAT they
are its own, and both machines can show the same one. Runs from the seconds
before the detection stay as they were reported.

It does not end by itself, not even when the copy is switched off. An owner
settles it in one of two ways.

**Without touching the right machine:** switch the other one off, or remove its
agent, and wait ten minutes. Then run `machinarchy hosts trust NAME`, or use
the host's page. Until then both addresses are shown and neither is offered;
after it, the one that still reports is shown with a question for the name of
the host, and only that one goes on: if another machine reports by then, you are
refused and told where it is. Behind a load balancer or NAT both can show one
address, so make sure that the right machine is the one left running. In the
CLI the name is typed; in a script it is `--confirm NAME`. Only an owner who
signed in
can do this, not an API token. It is refused while the other machine was seen
within the last ten minutes, and also while neither reports. The host takes
work again within half a minute, and the audit trail has
`agent.identity_trusted` with the address. A copy that comes back is found
again.

**With a new identity:** on the right machine, stop the agent, delete its state
file, and enrol it with a new token (`machinarchy hosts enroll NAME`). The new
identity takes the host's place, the old one is revoked, and the other machine
stops by itself. Use this when you cannot tell whether the copy is gone.

A copy that runs only while the original is off looks like a restart and is not
noticed.

### Capability Operations

Agent work is an Operation like an SSH run ([ADR-057](../adr/ADR-057-capability-operations.md)):
`POST /api/v1/managed/operations` with the capability as the task name
([ADR-081](../adr/ADR-081-operations-carry-tasks.md)), or

```sh
machinarchy run --on tier=web --do service.status service=nginx.service
```

It needs the same permission as a run, every target must be on an `agent`
profile (and a run's targets on an `ssh` profile; `system.facts` and
[`executor.probe`](execution.md#privileged-tasks) run on both), and the capability input
is hidden from readers like a run's argv. Each target gets one durable
command, delivered as described in [command delivery](#command-delivery). Results are stored before
the agent's result is acknowledged, so a controller restart in the middle of
an Operation loses nothing. Cancelling sends `operation.cancel` to running
targets, whose final state then comes from the agent.

| Agent result | Target |
|---|---|
| `succeeded` | `Succeeded`, with the agent's output |
| `failed`, `rejected` | `Failed`; the error class is the agent's code |
| `timed_out` / `cancelled` | `TimedOut` / `Cancelled` |
| `unknown` | `Interrupted` (`outcome_unknown`): the agent cannot tell whether it ran; never retried. An agent older than 0.13.4 stops waiting for a package install after 5 min 15 s, although the controller allows 15 min, and the install goes on as root. On hosts that install packages through such an agent, upgrade it, or set `MACHINARCHY_AGENT_OPERATION_TIMEOUT=1h` in `/etc/machinarchy-agent/agent.env` and restart the agent; this also raises the limit for the other operations it runs |
| no result by lifetime + timeout + 2 min | `Lost` (`no_result`) |
| any result after the host was rebound or the agent revoked | `Interrupted` (`stale_assignment`): no output or facts are stored |

All targets of a capability Operation are dispatched at once, since each agent runs on its own host. The number of targets per Operation bounds the load.

Targets that cannot be dispatched fail with these error classes:
- `agent_not_bound`: no agent is enrolled for the host.
- `not_an_agent_host`: the host's profile is not an agent profile.
- `access_profile_unavailable`: the profile is missing or disabled.
- `host_snapshot_stale`: the host changed after submission.
- `agent_gateway_unavailable`: this process does not run the gateway.
- `agent_command_undelivered`: the command was never sent to the agent before it expired.
- `assignment_superseded`: the host was rebound or the agent revoked before the command was delivered.

A command is tied to the host binding it was issued under (ADR-069). Enrolling
again for the host, even with the same agent key, starts a new binding, so the
outcome of outstanding work is reported as unknown. A command that was already
published can still **run** on a replaced machine until it expires; only its
result is refused.

### An identity ends with its host

`hosts remove`, and another machine taking the place of a host, revoke the
agent's identity in the same transaction
([ADR-134](../adr/ADR-134-one-agent-identity-one-machine.md) §5), audited as
`agent.revoked` with the host and the reason. The agent stops within about 15
seconds with exit code 78; the program stays on the machine (the agent's
`uninstall-systemd.sh` removes it). The same machine joining again with its key
keeps it. The revocation is for good: whoever may remove a host can do it, also
with an API token or by removing it in an import, but the machine joins again
only with a new key and a token that an owner made signed in. A replaced agent is not asked to remove its signed catalog: it stops,
and with it everything it does; a machine that is off keeps the catalog until it
connects again or the catalog ends.

An identity without a host is revoked by ID
(`machinarchy hosts revoke-agent --agent-id ID`). `hosts revoke-agent --unused`
shows every identity that has no host and revokes them after asking. An agent of
the shared development token is left out only when it has joined with that token
on 0.63.0 or later; read the list before you confirm. The upgrade itself revokes
nothing.

To let a revoked machine join again, issue a new token with `hosts enroll NAME`.
With an agent older than 0.14 also delete its state file first: a revoked key is
never let in again.

An agent host's `Ready` condition reports `AgentConnected`,
`AgentDisconnected`, `AgentNotEnrolled` or `AgentGatewayDisabled`.
Machinarchy never contacts such a host over SSH. Enrolling or revoking its
agent queues the host for reconciliation, so `Ready` follows within seconds.
An agent losing its lease is noticed at the next host resync (5 minutes by
default). Dispatch does not wait for `Ready`.
