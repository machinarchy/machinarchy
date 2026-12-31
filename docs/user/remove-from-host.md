# Remove Machinarchy from a host

What Machinarchy puts on a server, how to take it away, and what stays. The
steps were run on Debian 13 containers with systemd: one host over SSH, one with
the agent 0.15.0. Files, services, users and sudo rules were compared before and
after. [What was not tried](#what-was-not-tried) is at the end.

**`machinarchy hosts remove` changes nothing on the server.** It takes the host
out of the list. Clean the server first: `hosts prepare --remove` needs a host
that is still in the list.

## A host over SSH

### What is on it

| What | Where | When |
|---|---|---|
| The program that runs commands, and a record of what ran | `~/.local/state/machinarchy` of the login | after the first run |
| The root service: program, units, settings | `/usr/local/libexec/machinarchy`, `/etc/systemd/system/machinarchy-executor.socket` and `machinarchy-executor@.service`, `/etc/machinarchy/executor` | after `hosts prepare` |
| The record of the root service | `/var/lib/machinarchy-executor` | after its first task |
| The group `machinarchy-exec`, with the login in it | `/etc/group` | after `hosts prepare` |
| A socket and a lock file | `/run/machinarchy`, `/run/machinarchy-prepare.lock` | after `hosts prepare`, until a restart |

If the access entry names another state folder (`execution.stateRoot`), look
there and not in `~/.local/state/machinarchy`.

You made the rest yourself: the login, its key or password, and the login with
`sudo` that `hosts prepare --access` uses. On a
[server that joined by itself](join.md) the start script made the login, let the
key in and installed `curl` and the SSH server if they were missing.

### Take it away

1. If you ever ran `hosts prepare` for this host, take the root service away. An
   owner starts it, and it waits for approval like every `hosts prepare`:

   ```sh
   machinarchy hosts prepare web-01 --access sudo-admin --remove
   machinarchy run ID --approve
   ```

   If somebody wrote into `/etc/machinarchy/executor/allow` by hand, that file
   stays, with only those lines in it.

2. Take the host out of the list:

   ```sh
   machinarchy hosts remove web-01
   ```

3. On the server, as the login Machinarchy used:

   ```sh
   rm -r ~/.local/state/machinarchy
   ```

4. If it had the root service, also remove its record and its group:

   ```sh
   sudo rm -r /var/lib/machinarchy-executor
   sudo groupdel machinarchy-exec
   ```

5. Take back the access you gave. Machinarchy never does this:
   - delete the line with its public key from `~/.ssh/authorized_keys` of the
     login, or change the password;
   - delete the sudo rule of the login that `--access` named;
   - delete the logins, if nothing else uses them: `sudo userdel -r NAME` deletes
     the home folder too.

### If the host is out of the list already

Then `hosts prepare --remove` cannot find it, and the root service still listens.
Do steps 3 to 5, and before step 4 this, on the server:

```sh
sudo systemctl disable --now machinarchy-executor.socket
sudo rm /etc/systemd/system/machinarchy-executor.socket /etc/systemd/system/machinarchy-executor@.service
sudo systemctl daemon-reload
sudo rm -r /usr/local/libexec/machinarchy /etc/machinarchy/executor
sudo rmdir /etc/machinarchy
```

`rmdir` refuses when something else is in the folder, such as your own
`facts.d`: leave it then.

## A host with the agent

### What is on it

| What | Where |
|---|---|
| The program and the copy it can go back to | `/usr/local/bin/machinarchy-agent`, `/usr/local/lib/machinarchy-agent` |
| Its service | `/etc/systemd/system/machinarchy-agent.service` |
| Settings | `/etc/machinarchy-agent` |
| Its identity and state | `/var/lib/machinarchy-agent` |
| The user and group `machagent` | `/etc/passwd`, `/etc/group` |
| With `--privileged`: the root service, its record and the group `machinarchy-exec` | the same places as [over SSH](#what-is-on-it) |

The agent needs no SSH key, no login for Machinarchy and no sudo rule.

### Take it away

1. Take the host out of the list. This also ends the identity of its agent, which
   stops by itself within about 15 seconds. The root service still listens until
   the next step:

   ```sh
   machinarchy hosts remove web-01
   ```

2. On the server, run the installer again to uninstall. It works in a
   private folder that it removes again, downloads the release and runs the `uninstall-systemd.sh` in it:

   ```sh
   (d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" && curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --remote-name https://github.com/machinarchy/machinarchy-agent/releases/latest/download/install.sh && sudo bash install.sh --uninstall --purge)
   ```

   It asks you to type `PURGE`; in a script add `--yes`.

3. Delete `install.sh`, `agent.sh` and `agent.blob` if an earlier installation left them.

Without `--purge` the programs and services go, but the settings, the state, the
record of the root service, the user `machagent` and both groups stay. Running it
again with `--purge` removes them.

## What stays

- **Everything your runs and configurations made**: files, packages, services,
  users and groups. A file from a configuration was still there after every way
  above. To have Machinarchy remove such a thing, publish it with
  `state: absent` and apply that before you start, or delete it by hand.
- **Lines in the system journal** about the agent and the root service, until the
  journal drops them.
- **`/run/machinarchy`**, an empty folder, and over SSH the lock file beside it.
  Both are gone after a restart.
- **On the Machinarchy server**: the access entry, its key or password, and the
  history of runs. `machinarchy access remove NAME` removes the entry and keeps the
  key or password; `machinarchy secret list` shows it, and
  `machinarchy secret delete` retires it: the encrypted value is not deleted at
  once. Other hosts may use the same entry.

To look for what is left:

```sh
sudo find / -xdev \( -name '*machinarchy*' -o -user machagent \) 2>/dev/null
getent passwd machagent; getent group machagent machinarchy-exec
systemctl list-unit-files 'machinarchy*'
```

## What was not tried

- Signing in with a key: the test host used a password. Machinarchy has no command
  that takes a key out of `authorized_keys`.
- A server that joined by itself with the start script.
- A server that is not a container, and a system other than Debian 13.
