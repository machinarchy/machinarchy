# Install the server

One Machinarchy server on one Linux machine with Docker: from nothing to a
sign-in over HTTPS and a first command. The database is SQLite on a volume,
and Caddy provides HTTPS. For PostgreSQL or several servers, see
[Deploy and high availability](deploy.md).

**You need:**

- a Linux machine with [Docker Engine](https://docs.docker.com/engine/install/)
  and Compose 2.23.1 or later (`docker compose version`), and a user who may
  run `docker`;
- `curl` and `openssl`;
- ports 80 and 443 free on it;
- a name or address that people open. With a **public name** that points to the
  machine, and ports 80 and 443 open to the internet, the certificate is a
  public one. With an **IP address or a name in your own network**, Caddy makes
  its own certificate authority, and step 4 is for you.

Docker opens the ports itself: a firewall such as `ufw` on the same machine may
not hold them back. Anyone who can open the page can try passwords. If that is
the whole internet, read [Company login in front of owner
sign-in](deploy.md#company-login-in-front-of-owner-sign-in) first.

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
[network rules](settings.md#network-rules-for-ssh)); these lines do nothing
then. Every other [setting](settings.md) can stand in this file too, but no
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

## 4. Trust the certificate (only for an IP address or an inner name)

Copy the certificate of Caddy's authority out of the container. It is not
secret.

```sh
docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt ca.crt
```

Take `ca.crt` to each computer that uses the server. The CLI takes it with
`--ca-file`. For the browser, add it to the computer's or the browser's
trusted authorities; until then the browser warns.

## 5. Sign in and run a first command

On your own computer, [install the CLI](../user/install-and-start.md#1-install-the-cli)
and sign in as `admin` with the password from step 3:

```sh
machinarchy login https://machinarchy.example.com
```

With a certificate of your own authority:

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

With an IP address or an inner name, Caddy made a **new** authority: do
[step 4](#4-trust-the-certificate-only-for-an-ip-address-or-an-inner-name)
again, on every computer.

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
| `port is already allocated` or `address already in use` | Another program has port 80 or 443. Stop it, or [use the proxy you have](settings.md#behind-a-reverse-proxy). |
| `Pool overlaps with other one on this address space` | Another network uses `172.31.250.0/29`. Change the subnet and both addresses in `docker-compose.yml` together. |
| `no workspace owner exists` in the log | The first start was without `first-start.yml`. Do step 3 again; nothing is lost. |
| The browser warns about the certificate | With an IP address or an inner name: step 4. With a public name: `docker compose logs caddy` says why there is no certificate, most often the name points elsewhere or port 80 is closed. |
| You signed in and every page asks again, or 403 `cross-origin request refused` | The address in the browser is not the one in `.env`. |

More symptoms: [runbook](runbook.md).
