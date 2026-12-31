# ADR-137: One short line adds a host, and only the token is in it

**Status:** Accepted 2026-12-30 (owner). Cut down by the owner the same day, before anything was built: no other packing, and what nobody needs yet waits (§8).
**Date:** 2026-12-30
**Decides:** what a person pastes on a machine to install the agent, how the token gets there, where the agent comes from, and what waits
**Amends:** ADR-135 (§3 and §4: the script carries the key and the address, the token stands in the command, and a trusted certificate replaces the checksum; §5: the lines are arguments)
**Builds on:** ADR-059, ADR-129, ADR-133, ADR-134, ADR-135

## Context

- ADR-135 §4 has one paste of three commands and a block of base64. It is safe but long, and a person cannot see which part matters.
- The block holds the address of the server, its public key and the token. Only the token differs from host to host. The server can write the rest into the script, because it hands the script out (ADR-135 §3).
- The checksum in the paste is there because the machine may not know the certificate of the server. Where it does, HTTPS proves the same thing.
- Others do it like this (read on 2026-12-30):

| Tool | The command | What we learn |
|---|---|---|
| Rancher 2.16 | `curl … \| sudo sh -s - --server … --token … --ca-checksum …` | The server already writes its address and the checksum into the script. For its own certificate it prints `curl --insecure`, and the checksum is compared only when the script runs as root already |
| k3s | `curl … \| K3S_URL=… K3S_TOKEN=… sh -` | Address and token in one line |
| Teleport | The server writes the token into the script | It asks for the token when it is missing |

- The agent also runs in Docker. There a person writes `.env`, makes a folder with the right owner, starts Compose and deletes the token by hand (`docs/deployment/docker.md` in the agent's repository). ADR-135 does not name this way.
## Decision

All decisions in one view; the sections below give the rules.

| Question | Decision | Section |
|---|---|---|
| What does a person paste? | One line, with only the token in it | §1 |
| And with an own certificate? | Three lines; the checksum stays | §2 |
| No token? | A new machine asks for it, a joined one updates | §3 |
| What may Machinarchy do as root? | Readable lines, `--allow '…'` | §4 |
| Does it say what it is doing? | Numbered steps, a bar, a wait counter and the reason when a try failed | §5 |
| Binary or Docker? | Binary. Docker with `--docker` waits until somebody needs it, and takes no configurations | §6 |
| From GitHub or from the server? | From the server. GitHub stays as a second way | §7 |
| Does the server need the agent in its image? | Yes. It is there already for SSH | §7 |
| Do we pack it in another way? | No. The archive of the release stays as it is | §8 |

### 1. With a certificate that everybody knows: one line

```text
curl -fsS https://ops.example.com/install/agent.sh | sudo bash -s -- mae_…
```

- The server writes into the script: its address for agents, its public keys, and the checksums of the agent. The script is the same for every host and holds no secret.
- The token is the only thing that differs. It works once, for one host, for one hour unless told otherwise.
- Without `-k`, `curl` stops at a certificate that the machine does not know, and nothing is installed.
- Without `-L`, a redirect is not followed, so no part of the way is without encryption. The CLI asks for the script itself before it prints the line; it says so when the address redirects or does not answer.

### 2. With an own certificate: the checksum stays

```text
(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&
curl -fsSko agent.sh https://192.168.1.20/install/agent.sh &&
echo '50d858e0…  agent.sh' | sha256sum -c --quiet &&
sudo bash agent.sh mae_…)
```

- **`curl -k … | sudo bash` is never printed.** Whoever stands between the two could send another script, and it would run as root.
- The script goes into a folder of its own that only this account can write to (`mktemp -d`), and the folder goes away at the end, after an error and after Ctrl-C too. In a shared folder another account could own `agent.sh` and exchange it between the checksum and `sudo`. The parentheses leave the shell of the person in its folder. (Added on 2026-12-31 after the security review of phase 162.)
- The CLI prints this form when the address is an IP address or an inner name (`innerSuffixes` in `internal/cli/commands/server/address.go`), has no HTTPS, or is trusted only through a CA file. The web UI goes by the address, and offers this form under "curl reports a certificate problem" too.

### 3. Without a token the script asks, or updates

| The machine | Token given | No token |
|---|---|---|
| Has not joined | Joins | Asks for the token on the terminal and does not show it. Without a terminal it ends with an error that says what to run |
| Has joined | Joins anew; what worked before comes back if that fails (ADR-135 §4) | Updates the agent |

- So a person who wants no token in the history of the shell leaves it out and pastes it when asked.
- **This changes how the token gets to the machine.** ADR-135 §4 had it come only through standard input, so that no list of processes shows it. Now it may stand in the command; the price is under Consequences.
- Standard input and the base64 block of today go on working, for scripts, for the installer from GitHub and for an older CLI.

### 4. The lines for the root service stay readable

```text
curl -fsS https://ops.example.com/install/agent.sh | sudo bash -s -- mae_… \
  --allow 'config.observe file /etc/nginx/nginx.conf' \
  --allow 'config.apply file /etc/nginx/nginx.conf'
```

- They come from the same code as in ADR-135 §5, never packed. All other rules of that section stay: each line is checked, goes into the marked block and is shown at the end.
- With `--allow` and no token, a host that has joined gets only the lines.

### 5. The script is safe to pipe

- All of it stands in functions, and the last statement starts it. A download that broke off does nothing.
- It deletes itself only when it was started from a file. Piped, `$0` is `bash`, and a file of that name in the current folder is not its own.
- It reads the token from the terminal, never from the pipe that carries the script.
- It says what it is doing: numbered steps, a bar for the download, and how long it waits, with the reason when a try failed.

### 6. Docker: the same line with `--docker`, when somebody needs it

Not planned now. When it is built, these rules hold:

```text
curl -fsS https://ops.example.com/install/agent.sh | sudo bash -s -- --docker mae_…
```

- It writes the settings and the token file, starts the container with the limits of the agent's `compose.yaml`, waits until it has joined and deletes the token file. The token is never a variable of the container, because `docker inspect` would show it.
- The server names the image by its digest, not `latest`.
- **The container stays without root:** no privileged mode, no Docker socket, no disk of the host. So it can take no configurations and list no packages. The script and the web UI say so.
- It refuses `--allow`, rootless Docker, and a machine that has the agent as a binary; the binary refuses a machine that has the container.
- The web UI shows "Binary" first and "Docker" beside it.

### 7. The server hands out the script and the agent

- **The script has to come from the server.** The line holds only the token, so the script has to know the address and the public key. Only the server can write them in.
- The agent itself could come from GitHub. It comes from the server so that machines need no internet and get the version that fits.
- The machine gets both from its Machinarchy server and does not need the internet. The server decides the version, so agent and server fit together. A new version comes with an update of the server.
- **The image carries one release of the agent**, packed, for amd64 and arm64. Hosts over SSH get the same one. Today the program lies there unpacked for them (25.5 MB); the two archives have 10 MB.
- GitHub stays as a second way, with the longer paste and the base64 block, because a script from there knows neither the address nor the key.

### 8. What waits until somebody needs it

Tried or thought through on 2026-12-30, and left out because the line above works without it:

- **Other packing.** The archive of the release stays (`tar.gz`), and the machine needs `tar` and `gzip`, as today. The installer names a missing tool and the command that installs it. Hosts over SSH need `gzip`, as today.
- **An installer in Go** (`machinarchy-agent install`). Its main reason was a machine without `tar` and `gzip`. That is rare, and about 1,200 lines of tested shell would be written again.
- **A smaller program.** The build option `grpcnotrace` leaves out a debugging page that the agent does not use: 10.7 instead of 13.2 MB, packed 4.3 instead of 5.2 (v0.14.0, amd64). The tests of the agent pass with it (one ran out of time once on a busy computer, then passed three times). It is one word in the build, if the size ever matters.
- **`curl` that unpacks by itself** (`--compressed`). It worked with Rocky Linux 9 and a small Go server.
- **Archives with the same bytes each time, a size limit in CI, updates that send only the difference, and the agent in Docker** (§6).

## Consequences

- Most people paste one line of about 115 characters. The same line without the token updates the agent.
- **The token can be seen on the machine for a moment.** Every account there can read it in the list of processes while the script runs, and it can stay in the log of `sudo` and in the history of the shell. After the join it is worth nothing. If the join fails, it is valid until its time is over or somebody revokes it (`hosts enroll NAME --revoke-old`).
- Somebody on the machine who is faster could join with it. Then the script reports a used token, and the owner removes that host (ADR-134).
- In the first form the public key comes over HTTPS and no longer from the signed-in page. Whoever controls the certificate of the web address, such as a proxy of the company, could send another key. They could already send another script.
- When the signing key or the agent's release changes, the script changes, and an unused paste of the second form stops at its checksum. The person makes a new one.
- In a pipe the exit status of `curl` is lost: `curl` prints its error, but the line ends with 0. Automation uses the second form.
- The Docker image still comes from GitHub's registry, so this way needs the internet.
- The server's line carries about 5 MB for each install, 1 GB for 200 machines. The limits of ADR-135 §3 stay.
- Tried on 2026-12-30:
  - In a container another account saw a token given as an argument, and did not see one that was typed at the prompt or came through standard input.
  - `docker inspect` showed a token given as a variable.
  - The installer being built in the agent's repository did not start from a pipe (`BASH_SOURCE[0]: unbound variable`). With that corrected in a copy it started, did nothing when any part of its end was cut off, and **deleted a file called `bash` in the current folder**. Hence §5. Both are corrected there since (`c08da70`, tried again).
- Not tried: a whole join with these lines, `sudo` that asks for a password while the script comes through the pipe, and everything in §6.

## Alternatives considered

- **Only the prompt, never a token in the command:** the token is seen nowhere. But every host needs two pastes, and automation needs another way.
- **Rancher's line as it is:** known to many. But it says twice what the script knows, and with `--insecure` it runs what it has not checked.
- **The whole command in base64:** one block, but longer (340 instead of 236 characters for the second form). It hides what runs as root, and `base64 -d | bash` looks like an attack.
- **The token in the address of the script, as Teleport does:** nothing after `bash`. But addresses stay in the logs of servers and proxies.
- **A plain `docker run`:** no script. But it needs all the limits of `compose.yaml` in one command, and the token as a variable.
- **A container with root on the host, as Rancher 1 had:** it could take configurations. But then Docker protects nothing, and the binary does the same with less.
- **The container with the root service on the host:** looks possible, because the two talk through a local socket. But a program is installed on the host all the same. It needs a decision of its own when somebody has to have it.
- **Packages for `apt` and `dnf`:** they bring their own unpacking. ADR-135 leaves them for later.
- **Only GitHub, nothing in the image:** no load on the server. But every machine needs the internet, and the image needs the agent for SSH anyway.

## Order of the work

1. The installer of the agent's repository is released with its numbered steps and the start from a pipe (its steps 6.3 and 6.4). The token in the command is not part of it.
2. The installer takes the token and `--allow` (its step 7.1, after that release). The same change adds both to ADR-0016 there, which names only standard input, and only for the lines.
3. The server hands out the script and the agent (roadmap 162.3, 162.4), then the CLI and the web UI print the new line (162.5, 162.6).
