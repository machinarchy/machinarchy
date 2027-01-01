# New servers that add themselves

A **join token** lets a new server add itself as a host. You make the token once, give its start script to the servers you create, and they show up in `machinarchy hosts`. Nobody types an address or approves a host key.

## Before you start

- An [access entry](commands.md#access-how-machinarchy-reaches-machines) that signs in over SSH with a key whose public half the server knows. The start script lets that key in. Password entries cannot be joined. With an entry for agents see [servers with an agent](#servers-with-an-agent).
- The new servers reach Machinarchy over HTTPS, and Machinarchy reaches them on port 22. The address it stores is the one the request comes from, so the [SSH network rules](../operator/settings.md) must allow it: for servers on a private network, allow that network, and keep 22 in `ssh.allowedPorts`.
- Behind a reverse proxy, `MACHINARCHY_TRUSTED_PROXIES` names the proxy, else every join is refused. For a join `X-Forwarded-For` has to name one address. One proxy that appends or overwrites does so, as the start script sends no such header; with two in a chain, the outer one has to overwrite it and the inner one pass it on unchanged. Name the proxies only, never a range that also holds servers: a server inside a listed range cannot join through the proxy, and whoever holds a token and connects from inside it can name an address of their choice.
- A token stops working when its maker is no longer an owner of the workspace, or when its environment becomes protected after the token was made: make a new one.
- An owner who is signed in. An API token cannot make or revoke join tokens.

## Make a token

```sh
machinarchy hosts join-tokens create web --access deploy --max 20 --tag tier=web > join.sh
```

The script is the only thing on standard output. On standard error the command lists the assignments and schedules that these servers will get, and warns when they would go over a limit of targets. Rules that pick hosts by name or by facts are not listed: nobody knows either before the server joins.

| Flag | Meaning |
|---|---|
| `--access ENTRY` | The access entry Machinarchy signs in with, or one for agents |
| `--max N` | How many servers may join, 1 to 200 |
| `--tag KEY=VALUE` | Tag of every server that joins (repeatable) |
| `--env NAME` | Environment of the servers; a protected one needs its name (`--confirm-env NAME` in a script) |
| `--expires 12h` or `7d` | How long the token lasts: 1m to 90d, 24h without the flag |
| `--forget-after 7d` | Remove a host that joined with this token and has not answered for so long: 1h to 90d; without the flag nothing is removed |
| `--url https://...` | The address the new servers use, if it differs from the one you use |

**`join.sh` holds the token.** Whoever has it can add servers until the token ends, is full or is revoked. Keep it out of Git.

## Run the script

It runs as root on Debian, Ubuntu, Rocky and other systems with `apt-get`, `dnf` or `yum`. It installs the SSH server and `curl` if they are missing, makes the login of the access entry without a password, lets in its key (working as that account, so a link in its home cannot make root write elsewhere), and sends the server's name and SSH host keys to Machinarchy. Running it again changes nothing. It waits and tries again while Machinarchy is not reachable.

**cloud-init**: give the file as the user data of the server. cloud-init runs a user data file that starts with `#!` once, as root, on the first start.

**Terraform** (the same idea for any provider with user data):

```hcl
resource "aws_instance" "web" {
  count     = 3
  ami       = var.ami
  user_data = file("join.sh")
  # ...
}
```

The user data is kept in the Terraform state, and most clouds let the server read its own user data. Treat both as secrets, use one token for each group of servers, give it a short life and revoke it when the servers are up.

**By hand**: copy the file to the server and run `sudo sh join.sh`.

## Servers with an agent

For servers that Machinarchy cannot reach, name an access entry for agents. There is no start script for them yet: the command prints only the token. An agent that gets it in place of its one-time token adds its server as a host, with the environment and tags of the token ([how](../operator/agents.md#enrolling-a-host)). The installer of the agent does not take join tokens yet. What this page says about addresses and host keys does not apply there; limit, end, `revoke` and `--forget-after` do. A machine that is built again has a new key, so it joins as another host.

## Watch and end

```sh
machinarchy hosts join-tokens                          # NAME ENV TAGS ACCESS HOSTS ENDS STATE
machinarchy hosts join-tokens revoke web --confirm web # no more servers can join; the hosts stay
```

STATE says when a token is in the last quarter of its life (at most seven days before its end, so six hours for a token of one day), is full, or refused a server. The metric `machinarchy_join_tokens_needing_attention{reason="ends_soon|full|refused"}` counts the same for alerts.

## Servers that are gone

A server that you delete stays in the list as `cannot connect`. With `--forget-after 7d`, Machinarchy removes a host that came in with that token and has not answered for seven days. Only time in which Machinarchy itself was running and asking counts, so a Machinarchy that was off for a week removes nobody when it starts. A server that answers, even with a refused login or a broken SSH handshake, is not gone. Nothing is counted while no other SSH host answers, or for a server with an agent no other agent comes in, because the fault may then be Machinarchy's own; so the last servers of a fleet stay until another host answers. An agent is silent from when it last came in, so a machine that is up for some minutes now and then stays. Nothing is counted either while three or more watched hosts, and more than half of them, are silent: after removing most of a fleet, delete its hosts yourself. A smaller part of the network failing is not noticed: servers behind a broken VPN or route are removed while most others answer, so give `--forget-after` more time than such a repair takes. The machine is never touched, its runs stay, and the audit trail says why the host went (`resource_host.forgotten`). The token keeps removing after it has ended or was revoked. A host with unfinished runs waits for them.

## Limits

- Each server needs its own address. Servers that leave through one NAT address cannot all join.
- "A host has this address" means a host registered with the IP address itself. A host you added by name is not recognized: its server can join a second time, as another host with the token's tags.
- A server that is built again at the same address replaces the host that came with the same token, if the old server is gone: Machinarchy checks it on each try, and it has given no answer for 5 minutes, or the address shows the new server's key. The script waits for that, up to about 15 minutes. A host that still answers, that you have edited (tags or environment), or that a [relationship](commands.md) names is never replaced. A host that was added another way, or with another token, is never replaced: the join is refused until you remove it. Where only you can change the answer (such a host, one you edited or one in a relationship, or an access entry that cannot be used any more), the script says why and stops at once; run it again after you have acted. A token that is full says only that it does not let the server in, as an unknown one does.
- A server that runs the script again after it got another host key is the same host, as long as one key is the same. The new key is not trusted by this: a public host key is no proof of being the server. The script prints which keys are not trusted; check them with `machinarchy hosts trust NAME`.
- A name that a host already has gets a short ending, such as `web-1f3a`.
- A server chooses its own name and reports its own facts, over SSH and with an agent. So a rule that selects by name (`name=prod-db-*`, or a name in `include`) or by `facts.` also reaches a server that joined with such a name, also with the name of a host you removed. Select by a tag instead, or as well (`tier=db,name=db-*`): a server cannot set its tags, the token gives them. An environment beside the name is not enough: a token for web servers in `prod` still reaches `environment=prod,name=db-*`, and the CLI adds only the environment by itself. Two limits: an [import file](import.md) that lists such a name gives the server of that name in the same environment the tags of the file, so look at the host before you import. And nothing holds back a name that a server gave itself yet; that an owner confirms it first is planned, not built.
- When you change the key of the access entry, old scripts let in the old key. Make a new token.
- Unknown, ended, full and revoked tokens all get the same answer, so read the state with `hosts join-tokens`.
- After several unknown tokens, the address they came from waits longer and longer. A token that lets a server in does not wait, so servers behind a shared address are not held back.

What a stolen token can do is in the [threat model](../operator/threat-model.md).
