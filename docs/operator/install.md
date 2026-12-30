# Install the server

One Machinarchy server on one Linux machine with Docker: from nothing to a
sign-in over HTTPS and a first command. The database is SQLite on a volume,
and Caddy provides HTTPS. An existing PostgreSQL, a certificate or proxy of your
own, agents and mail: [choose everything yourself](#choose-everything-yourself).
For several servers, see
[Deploy and high availability](deploy.md).

**You need:**

- a Linux machine with [Docker Engine](https://docs.docker.com/engine/install/)
  and Compose 2.23.1 or later (`docker compose version`), and a user who may
  run `docker`;
- `curl` and `openssl`;
- ports 80 and 443 free on it, and 9443 for hosts that use the
  [agent](agents.md);
- a name or address that people open. With a **public name** that points to the
  machine, and ports 80 and 443 open to the internet, the certificate is a
  public one. With an **IP address or a name in your own network**, Caddy makes
  its own certificate authority, which no computer knows yet, and step 4 is for
  you.

Docker opens the ports itself: a firewall such as `ufw` on the same machine may
not hold them back. Anyone who can open the page can try passwords. If that is
the whole internet, read [Company login in front of owner
sign-in](deploy.md#company-login-in-front-of-owner-sign-in) first.

## The quick way

With the [CLI](../user/install-and-start.md#1-install-the-cli) on the machine, one
command does steps 1 to 4 of this page. It also works on a Mac with Docker
Desktop.

```sh
machinarchy server init
```

It asks where you will open the server:

- **only on this computer:** `http://127.0.0.1:8080`, no certificate needed.
  `--port` chooses another port.
- **from other computers:** give the name or IP address that people type. It
  opens ports 80 and 443, always with HTTPS, and port 9443 for
  [agents](#agents). A firewall in front of the machine has to let all three
  through.

Everything else is chosen: the owner `admin` with a random password, random
secrets, and the settings that step 2 lists. It writes the files of this page
into `machinarchy-server` (`--dir` chooses another folder), starts the server,
checks the sign-in and shows the password **once**. Copy the file `.env` to a
safe place, as it says.

With an IP address or an inner name it also shows the **fingerprint** of the
server's own certificate authority, and a command to sign in with it:

```text
  Authority 4F:0A:91:…:C2
…
  machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:91:…:C2
```

That command works on every computer with the CLI. There is no file to copy and
nothing to compare. For browsers, see [step 4](#4-compare-the-fingerprint-only-for-an-ip-address-or-an-inner-name).

| | |
|---|---|
| See the files first, write nothing | `machinarchy server init --dry-run` |
| Write the files, start later | `machinarchy server init --no-start` |
| No questions | `machinarchy server init --address 192.168.1.20 --yes` |
| Choose everything yourself | `machinarchy server init --advanced` |
| Choose everything in a file | `machinarchy server init --file server.yaml` |

If it stops half way, correct what it names and run the same command again: it
goes on with the same files and secrets. It never replaces a server that is
there. Back up, restore, update and remove work as described below, in that
folder.

### Choose everything yourself

`machinarchy server init --advanced` asks group by group: HTTPS, the owner,
networks and ports of hosts, commands, approvals, the database, agents, mail,
logs and metrics, and secrets. Enter skips a group; without a change you get
the same files as above. At the end it can save the answers as `server.yaml`,
without the secrets.

`--file` takes such a file and asks nothing, which suits scripts and a second
server. Only `address` is required:

```yaml
address: machinarchy.example.com   # or localhost
https: certificate                 # leave out: chosen for the address
certificateFile: web.pem           # with the ones between it and its authority
certificateKeyFile: web-key.pem
metricsPort: 9100                  # /metrics on 127.0.0.1 of this computer
databaseCAFile: db-ca.pem          # only for an authority of your own
settings:                          # any setting of the server
  MACHINARCHY_DATABASE_ENGINE: postgres
  MACHINARCHY_DATABASE_URL_FILE: db-url.txt
  MACHINARCHY_SSH_ALLOWED_CIDRS: 10.20.0.0/16
  MACHINARCHY_LOG_LEVEL: warn
```

| Name | Meaning |
|---|---|
| `address` | `localhost`, or the name or IPv4 address that people open |
| `port` | with `localhost`: the port, 8080 if left out |
| `https` | `public` (Caddy gets and renews the certificate), `own` (Caddy signs it itself), `certificate` (yours; nothing renews it), `proxy` (one that is there already; Caddy is not started) |
| `proxyPort`, `proxyAddress` | with `proxy`: where it finds the server (8080 if left out), and the IPv4 address it connects from. Leave the address out for a proxy on this computer; the port is then open on `127.0.0.1` only. For another computer the port is open to everybody who reaches it, without encryption: limit it with a firewall in front of this machine |
| `settings` | every [setting](settings.md) by its name, except the few that follow from the lines above |

- **Secrets never stand in the file.** Give each as `NAME_FILE`: the path of a
  file on this computer, seen from the folder of `server.yaml`. `init` copies
  the content into `.env`, and the server gets it as a secret file. An own
  first password is `MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD_FILE`. Delete your
  copies afterwards if nothing else needs them.
- An unknown name is refused. The server itself checks the values before it
  starts; after a wrong one, correct the file and run the same command again.
- PostgreSQL has to be empty or this server's own, with `sslmode=verify-full`.
  `localhost` does not work there: the server runs in a container.
- Agents are on at port 9443, except with `localhost`.
  `MACHINARCHY_AGENT_GATEWAY_ENABLED: "false"` turns them off, and
  `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR: ":7443"` takes another port. With
  `localhost`, `"true"` opens the port on `127.0.0.1` only.

What differs from the files of this page is in `docker-compose.override.yml`.
Compose adds it by itself, so the commands below stay the same.

The rest of this page is the same by hand.

## 1. Get the files

```sh
mkdir -m 700 machinarchy && cd machinarchy
version=$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/machinarchy/machinarchy/releases/latest | sed 's|.*/v||')
for f in docker-compose.yml first-start.yml server.env; do
  curl -fsSLO "https://raw.githubusercontent.com/machinarchy/machinarchy/v$version/deployments/production/$f"
done
echo "$version"
```

You should see a version, such as `0.53.0`.

## 2. Make the settings and secrets

Put your own name or address in the first line, without `https://`.

```sh
address=machinarchy.example.com
(set -C; umask 077; cat > .env <<END
INSTALL_VERSION=$version
INSTALL_ADDRESS=$address
INSTALL_SESSION_SIGNING_KEY=$(openssl rand -hex 32)
INSTALL_ENCRYPTION_SECRET=$(openssl rand -hex 32)
END
)
```

If it says that the file exists, there is a server here already. Do not replace
the file: with a new encryption secret, every stored password and key is lost.

**Copy `.env` to a safe place now**, such as a password manager, and not next to
the backups.

Look at `server.env` before the first start. It says what the server may do:

| | At first | Example of a change |
|---|---|---|
| Hosts it may reach over SSH | private networks, port 22 | `MACHINARCHY_SSH_ALLOWED_CIDRS=10.0.0.0/8,203.0.113.0/24` |
| Commands it may run | `uptime`, `df -h`, `free -m`, `uname -a` | `MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS=uptime,systemctl is-active {unit}` |

Later, an owner changes both with `machinarchy runtime-config`
([execution policy](settings.md#execution-policy),
[network rules](settings.md#network-rules-for-ssh)); allowing more needs a
[code from an authenticator app](settings.md#a-fresh-code-for-dangerous-changes).
These lines do nothing then. Every other [setting](settings.md) can stand in this file too, but no
secret.

A name in your own network that does not end in `.local`, `.internal` or
`.home.arpa` also needs the line `INSTALL_TLS=tls internal` in `.env`.

## 3. Start it, with the first owner

This makes a random password for the owner `admin` and shows it. Write it down:
it is stored nowhere.

```sh
export INSTALL_OWNER_PASSWORD=$(openssl rand -hex 12)
echo "admin / $INSTALL_OWNER_PASSWORD"
docker compose -f docker-compose.yml -f first-start.yml up --detach --wait
```

Then start it once more without the password. From now on this is the only
command you need to start the server; it also starts by itself after a reboot.

```sh
unset INSTALL_OWNER_PASSWORD
docker compose up --detach --wait
```

## 4. Compare the fingerprint (only for an IP address or an inner name)

Your computer does not know the authority that Caddy made, so at the first
sign-in you have to make sure that it is your server that answers. Show the
fingerprint on the server's machine, in the folder of the server:

```sh
docker compose exec -T caddy cat /data/caddy/pki/authorities/local/root.crt | openssl x509 -noout -fingerprint -sha256
```

You should see `sha256 Fingerprint=` and 32 pairs of digits and letters. Keep
them for step 5. They are not secret, but they have to come from this machine or
from the person who runs it, not from the address you are about to check.

**The browser warns** until its computer trusts the authority; the CLI cannot
change that. Copy the certificate out of the container. It is not secret either.

```sh
docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt ca.crt
```

Take `ca.crt` to each computer that opens the server in a browser, and add it to
the trusted authorities of the computer or the browser.

## 5. Sign in and run a first command

On your own computer, [install the CLI](../user/install-and-start.md#1-install-the-cli)
and sign in as `admin` with the password from step 3:

```sh
machinarchy login https://machinarchy.example.com
```

With an IP address or an inner name, the CLI shows the fingerprint of the
server's authority and asks before it sends the password. Compare it with the
one from step 4 and type `yes`, or paste that one. Whoever types `yes` without
comparing may give the password to somebody else. In a script, or to be asked
nothing, give the fingerprint:

```sh
machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:91:…:C2
```

With a [certificate of your own](#choose-everything-yourself) that this computer
does not trust, give the certificate of its authority instead:

```sh
machinarchy login https://192.168.1.20 --ca-file ca.crt
```

In the browser, open the same address. You can change the password there:
your account, then **Change password**.

Then [add a host](../user/install-and-start.md#4-add-your-first-host) and run:

```sh
machinarchy run --on web-01 -- uptime
```

The builds that the server uploads to hosts for longer runs are in the image
already. There is nothing to download.

## Agents

Most hosts need nothing: the server reaches them over SSH. A host that it cannot
reach connects to the server by itself, with the [agent](agents.md#enrolling-a-host),
on port 9443. `machinarchy server init` has turned that on, unless the address
is `localhost`. The server makes the certificate of this port itself, and there
is nothing to renew. Agents older than 0.15.0 need
[certificate files](agents.md#the-certificate-of-the-agent-port).

Set up by hand, or before `init` did this? Then agents are off, and an update
does not change that. To turn them on, in the folder of the server:

```sh
cat >> server.env <<'END'
MACHINARCHY_AGENT_GATEWAY_ENABLED=true
MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=:9443
END
(set -C; cat > docker-compose.override.yml <<'END'
services:
  machinarchy:
    environment:
      MACHINARCHY_AGENT_GATEWAY_URL: https://${INSTALL_ADDRESS}:9443
    ports:
      - 9443:9443
END
)
docker compose up --detach --wait
```

If it says that the file exists, add these lines to the file that is there. If
the name leads to a proxy on another machine, the proxy has to pass port 9443 on
as it is (TCP), or `MACHINARCHY_AGENT_GATEWAY_URL` has to name this machine.

To turn agents off, set `MACHINARCHY_AGENT_GATEWAY_ENABLED=false` in
`server.env`, take the port out of `docker-compose.override.yml` and run the last
command again.

## Back up

Two things, kept in **different places**: the database, and `.env` with
`server.env`. The database is of no use without `.env`, and whoever has both can
read every stored password and key.

This stops the server for a few seconds, copies the database and starts it
again:

```sh
(umask 077
docker compose stop machinarchy
docker cp "$(docker compose ps --all --quiet machinarchy)":/data - > "machinarchy-$(date -u +%Y%m%dT%H%M%SZ).tar"
docker compose up --detach --wait)
ls -l machinarchy-*.tar
```

Copy the file to another machine. To run it every night, and to back up without
a stop, see [Backup and restore](maintenance.md#backup-and-restore).

## Restore

Do this once before you need it. On a new machine, do step 1 with the version
the backup is from, and put your saved `.env` and `server.env` in the folder. Then:

```sh
docker compose create
docker cp - "$(docker compose ps --all --quiet machinarchy)":/ < machinarchy-20270102T030405Z.tar
docker compose up --detach --wait
```

With an IP address or an inner name, Caddy made a **new** authority. Every CLI
that knew the old one now stops and sends nothing, because it cannot tell this
from an attack. Show the new fingerprint as in
[step 4](#4-compare-the-fingerprint-only-for-an-ip-address-or-an-inner-name),
and sign in again with it on every computer (`machinarchy switch` lists the
names):

```sh
machinarchy login NAME --ca-fingerprint 4F:0A:91:…:C2
```

Browsers need the new `ca.crt`.

Sign in with the password you had, and check that a stored key still opens:

```sh
machinarchy hosts check web-01
```

`docker compose create` must make a **new** database volume. On a machine that
had this server before, an old one may be there, and a backup copied over it
gives a broken database. See what is there with
`docker volume ls --filter label=com.docker.compose.project=machinarchy`.
More: [after any restore](maintenance.md#backup-and-restore).

## Update

1. Read the [upgrade notes](upgrade-notes.md) between your version and the new
   one.
2. Back up, as above. There is no way back to an older version without it.
3. In the same folder, get the new compose file, set the new version and start
   it. If you changed the compose file, compare the two first.

```sh
version=$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/machinarchy/machinarchy/releases/latest | sed 's|.*/v||')
curl -fsSLO "https://raw.githubusercontent.com/machinarchy/machinarchy/v$version/deployments/production/docker-compose.yml"
sed -i "s/^INSTALL_VERSION=.*/INSTALL_VERSION=$version/" .env
docker compose pull
docker compose up --detach --wait --force-recreate
```

## Remove

`docker compose down` in the folder stops the server and keeps its data. With
`--volumes` it **deletes the database** and Caddy's certificates too. There is
no way back without a backup and `.env`.

## When it does not start

Look at the state and the last lines first:

```sh
docker compose ps --all
docker compose logs --tail 30
```

| You see | Do this |
|---|---|
| `required variable INSTALL_… is missing a value` or `environment variable … required by secret … is not set` | You are in another folder, or a line is missing in `.env`. |
| `unauthorized` or `denied` while it gets the image | The version in `.env` does not exist. Look at the [releases](https://github.com/machinarchy/machinarchy/releases). |
| `ENCRYPTION_SECRET_FILE must be a regular file` or the same for the signing key, in the log | The secret has no value in `.env`. If this server ran before, put back the saved value, not a new one. |
| `The settings are not valid`, or a setting's name in the log | Correct it in `server.env`. To ask the server without starting it: `docker compose run --rm --no-deps machinarchy check-config`. |
| `port is already allocated` or `address already in use` | Another program has port 80, 443 or 9443. Stop it, or use the proxy you have: `https: proxy` in [server.yaml](#choose-everything-yourself). Port 9443 is for [agents](#agents) and can be another one. |
| `Pool overlaps with other one on this address space` | Another network uses `172.31.250.0/29`. Change the subnet and both addresses in `docker-compose.yml` together. |
| `no workspace owner exists` in the log | The first start was without `first-start.yml`. Do step 3 again; nothing is lost. |
| The CLI says that the certificate authority is not the one you trusted | The server was set up anew, or somebody is in between. Look up the fingerprint on the server's machine ([step 4](#4-compare-the-fingerprint-only-for-an-ip-address-or-an-inner-name)) and sign in with `--ca-fingerprint`. |
| The CLI says that the certificate is not trusted and asks nothing, or that the server does not hand out a certificate authority | `docker-compose.yml` is older than 0.64.0: get the new one as in [Update](#update). Or another proxy stands in front: use `--ca-file`. A name with a dot, such as `ops.example.com`, is never asked about: give `--ca-fingerprint`. |
| The browser warns about the certificate | With an IP address or an inner name: step 4. With a public name: `docker compose logs caddy` says why there is no certificate, most often the name points elsewhere or port 80 is closed. |
| You signed in and every page asks again, or 403 `cross-origin request refused` | The address in the browser is not the one in `.env`. |

More symptoms: [runbook](runbook.md).
