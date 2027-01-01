# ADR-135: Agents join with one paste: the server vouches for itself and hands out the agent

**Status:** Accepted 2026-12-27 (owner), as proposed that day. The main parts were tried in a throwaway copy. Built in phase 162; what stands where is in the [index](README.md).
**Date:** 2026-12-27
**Amended by:** [ADR-137](ADR-137-one-short-line-adds-a-host.md) (2026-12-30, accepted; built 2026-12-31): §3 to §5, one short line with only the token in it
**Amended by:** [ADR-142](ADR-142-agents-are-updated-from-machinarchy.md) (2027-01-01, proposed, not decided): §3, the image also carries the signature and the differences of its agent release; §5, a paste may hold the line `agent.update`
**Decides:** how the agent gets onto a machine, how it knows that it talks to the right server, and what is packed on the way
**Amends:** ADR-059 (§2 and §6: the server makes the certificate of the agent port itself, and knows the address for agents), ADR-069 (§1.3: `required` works without certificate files), ADR-075 (§2: SSH hosts and agents get the same release), ADR-100 (§3: the same), ADR-129 (§2 and §6: the installer finds out the ID of the host by itself, and can prepare the server for configurations)
**Builds on:** ADR-050, ADR-060, ADR-078, ADR-125, ADR-128, ADR-134

## Context

A person who wants a server with the agent has to do this today:

| Step | What makes it hard |
|---|---|
| Make a certificate for the agent port | With agents on, a production server does not start without one. The automatic certificate of the web page is not used for this port. A certificate has to be renewed, and the server uses a new one only after a restart |
| Copy the file of the own authority to each machine | Only when the certificate is not a public one |
| Get the installer | It comes from GitHub, so each server needs the internet, also where Machinarchy itself runs in a closed network |
| Paste the token | The address in it is the one that the CLI uses itself. With `localhost` no other machine can connect, and nothing says so |
| Find out if it worked | The installer ends before the agent has joined. A wrong token or a closed port shows only in the log of the machine |
| Let it take configurations | The printed command leaves that out. Somebody looks up the ID of the host, runs the installer again, and writes lines by hand into `/etc/machinarchy/executor/allow` |

- Yet the agent knows the server already. The one-time token comes with the public key of the server, and the agent accepts only messages that this key has signed. The certificate is a second proof of the same thing.
- The image of the server carries this program already, for hosts over SSH (ADR-075). It sends it there packed.

## Decision

### 1. The server makes its own certificate

- It makes the certificate of the agent port itself and signs it with the key that every agent knows. No authority, no file, no date to remember.
- It is valid for a week. The server makes a new one every day, and at once when the signing key changes. Its private part is only in memory. Each server has its own.
- An agent that sees a wrong signature stops: "this is another server". It does not try again with less.
- **Agents of today go on.** They get the certificate from the files, as now. A new agent says at the start of the connection that it takes the server's own one (one more name beside `h2` in ALPN). So one port serves both, and an older server ignores it.
- A certificate that is valid in the usual way is still accepted, for older servers and for a proxy that ends the encryption.
- `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required` works without files. Without encryption the port runs only in development, and only when a setting says so.

### 2. The server knows the address for agents

- A setting names it, `MACHINARCHY_AGENT_GATEWAY_URL`. Without it, it is the name in `MACHINARCHY_PUBLIC_URL` and the port for agents. If that is not set either, the CLI and the web UI use the name under which they reach the server themselves, as today.
- `hosts add --agent` and the web UI take it from the server. `--agent-url` still wins. An address that only the same machine can reach, such as `localhost`, gives a warning.
- `server init` turns agents on, at port 9443, and asks nothing about certificates. An installation that is there already does not change. On a laptop agents stay off.

### 3. The server hands out the agent

- `/install/agent.sh` and the packed agent for amd64 and arm64 come from the address of the web page. They need no sign-in, because everybody can get the same files from GitHub. They are there only when agents are on.
- **Each step checks the next.** The command holds the checksum of the script, and the script holds the one of the agent. The command comes from the signed-in page or CLI. So the download needs no valid certificate, and a changed byte stops it. The paste says this in one line, because `curl -k` looks wrong to a careful person, and rightly so.
- A download that broke off goes on where it stopped. A limit for each address and for all together keeps the server free for other work.
- The image carries exactly one release of the agent, packed as it was released. SSH hosts get the same one.
- GitHub stays as a second way. A machine that reaches only the agent port gets the two files by hand.

### 4. One paste, and it says how it ended

```text
$ machinarchy hosts add web-03 --agent --for web-nginx

Paste this into a terminal on web-03, within one hour:

curl -fsSko agent.sh https://ops.example.com/install/agent.sh &&
echo '21c230ff…  agent.sh' | sha256sum -c --quiet &&
sudo bash agent.sh <<'END'
TUFDSElOQVJDSFlf…
config.observe file /etc/nginx/nginx.conf
config.apply file /etc/nginx/nginx.conf
END
```

```text
The agent v0.15.0 is here (5.3 MB).
Joined as web-03.
Machinarchy may change this as root on this machine:
  file /etc/nginx/nginx.conf
```

- The token comes through standard input, so no list of processes shows it. It works once. The script deletes it from the machine afterwards, and itself too.
- The script waits until the machine has joined. If it does not, it says why in words and ends with an error: the token was used already, this machine cannot reach the server, or another server answers there. What worked before goes on working (ADR-134 §6).
- It finds out the ID of the host itself, so the root service comes in the same run.
- Run again without a token, it updates the agent to the release that the server carries.
- The web UI shows the same text to copy.

### 5. What the root service may do comes with the paste

- `--for ASSIGNMENT` means the same as in `hosts prepare` (ADR-133, accepted and on its way): the exact lines this assignment needs, never a folder. They stand in the paste as plain text, and the script shows them again.
- They go into the block that ADR-133 marks in the file. What somebody wrote there by hand stays.
- An owner makes the paste, as today, and it needs no second one. Whoever pastes it is root on the machine already and could write the lines there anyway. The server alone still cannot change the list.
- For a host that is in already, `hosts prepare web-03 --for web-nginx` prints a paste with only the lines, instead of refusing hosts with the agent.

### 6. What is packed, and what is not

| What is sent | Plain | Packed |
|---|---|---|
| The agent, to a new machine | 13.2 MB | 5.3 MB, with gzip, as it was released |
| The same program, to a host over SSH | 13.2 MB | 5.2 MB, already today |
| An update of the agent | 13.2 MB | Later only the difference: 0.3 MB from 0.13.4 to 0.13.5. A decision of its own |
| The files of the web page | 0.6 MB | Not packed today. 0.2 MB with gzip. A small step of its own, no decision |
| Commands, configurations, results | A few KB | Not packed |

- **Gzip and not something newer.** zstd would save 0.8 MB for each machine and 0.06 seconds. But of eight fresh systems (Debian 12 and 13, Ubuntu 24.04, Alma, Rocky, Fedora, Amazon Linux, openSUSE, as containers) six can unpack gzip and one can unpack zstd. A machine that cannot is told what to install.
- **Small messages stay as they are.** Packing a few KB saves no time. And when a secret is packed together with text that somebody else chooses, the size of the result can give the secret away.

### 7. Not in the first version

A start script for clouds with a join token (the agent part of ADR-129, which this makes short) · updating agents from Machinarchy · everything over one port · packages for `apt` and `dnf` · macOS and Windows.

## Consequences

- From an installed server to a machine that takes configurations: one command and one paste. No certificate, no internet on the machine, no file to delete.
- A new server has one more open port. It has its own limits for callers that nobody knows (threat model, "Agent gateway before identity"). A firewall that does not open it keeps everything as it was.
- The key that signs messages now also signs a certificate. The two cannot be mixed up: a message starts with `machinarchy-agent/v1`, a certificate with another byte.
- Whoever steals this key and stands between the server and an agent needs no certificate any more to pose as the server. Today that is a second hurdle, though a low one, because the key of the certificate lies on the same server.
- An agent that does not know a new signing key can no longer connect. Today it stays connected and refuses every command. Both need the new key on the machine. A later decision lets the old key vouch for the new one, and the certificate is the place for it.
- With each new release of the agent, each SSH host gets it once, 5 MB, at its first task after the server was updated. Today that happens only when somebody raises the version for SSH.
- Agents up to 0.13.5 cannot join a server without certificate files. New ones can join an older server.
- A renewed certificate file is still used only after a restart. That now concerns only servers that keep files for older agents.
- Tried on 2026-12-27 in a throwaway copy of `main`:
  - A production server without certificate files started. Fresh machines (Ubuntu 24.04) were in after 2 seconds with one paste, root service included. The web address had a certificate that the machine did not know. Nothing came from GitHub.
  - On a server with files, an agent 0.13.5 and new agents worked on one port at the same time. A new agent also worked with server 0.60.0. An agent 0.13.5 was refused by the server without files, and a new agent refused a server with another key.
  - A used token, an address that does not answer and another server each gave a clear sentence and an error. A wrong token on a machine that worked left it working.
- Not tried: the lines of §5, arm64, a real network with a slow line, several servers, SELinux.

## Alternatives considered

- **Use the certificate of the web page (Caddy) for agents too:** one certificate less. But then the agent port depends on this proxy, and not every installation has it.
- **Agents come in over the web address:** no second port. But a proxy there ends the encryption, and production wants to see the certificate of the agent (ADR-100).
- **A file of the own authority inside the token:** works with the agents of today. But somebody still makes certificates and renews them.
- **A public certificate that the server gets by itself:** needs a public name and an open port 80 or 443. Many of these servers are in a closed network.
- **Packages for `apt` and `dnf`:** known by every admin, and updated with the system. But then we sign and keep a package source, and closed networks need a copy of it. It can come later.
- **Only describe how to copy the files from GitHub into the own network:** no code. But every team then builds for itself what the server can do for all.
- **Pack configurations too, so that bigger files fit:** the whole `php.ini` (72 KiB) would become 23 KiB and `redis.conf` (104 KiB) 35 KiB, and both would fit into the message of today. That changes ADR-077 and needs new agents. It is worth a look when somebody needs such files.

## Open questions

None. Answered by the owner on 2026-12-27, each as recommended:

1. Are agents on in a new installation, at port 9443? **Yes.** Otherwise the first machine that needs the agent leads back to the settings of the server.
2. Do the lines for the root service come with the paste, without a second owner? **Yes.** They stand there in plain text, and only somebody who is root on the machine can use them.
