# Install and start

From nothing to your first command on a host, in five steps. For macOS,
Linux and Windows. You need no knowledge of Machinarchy.

**Have these ready:**

- the address of your Machinarchy server, and your email or username and password.
  Adding a host needs an owner account.
- one machine you can reach over SSH: its address, a login user and a private
  key without a passphrase, or a password.

No server yet? On a computer with Docker, do step 1 and run
`machinarchy server init`: one question, and you have one. More in
[Install the server](../operator/install.md). Then come back here.

## 1. Install the CLI

**Your server runs already?** Open its address with `/cli` at the end, for example
`https://machinarchy.example.com/cli`. That page has the download for your
computer, in the version of the server, and the command that puts it in place.
Then go on with [Tab](#2-turn-on-tab).

Or copy the whole block below. It picks the right file for your computer and
checks it before installing.

### macOS and Linux

The download goes to a private folder that is removed again, so nobody else on the
computer can change the file before `sudo` installs it.

```sh
(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&
os=$(uname -s | tr '[:upper:]' '[:lower:]') &&
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/') &&
file=machinarchy-$os-$arch &&
url=https://github.com/machinarchy/machinarchy/releases/latest/download &&
curl -fsSLO "$url/$file" &&
curl -fsSLO "$url/checksums.txt" &&
grep "  $file\$" checksums.txt | shasum -a 256 -c - &&
sudo mkdir -p /usr/local/bin &&
sudo install -m 0755 "$file" /usr/local/bin/machinarchy)
```

### Windows

In PowerShell, as yourself; you need no administrator:

```powershell
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$file = "machinarchy-windows-$arch.exe"
$url = 'https://github.com/machinarchy/machinarchy/releases/latest/download'
$dir = "$env:LOCALAPPDATA\Programs\machinarchy"
$ProgressPreference = 'SilentlyContinue'

Invoke-WebRequest "$url/$file" -OutFile $file -UseBasicParsing
Invoke-WebRequest "$url/checksums.txt" -OutFile checksums.txt -UseBasicParsing
$want = (Select-String checksums.txt -Pattern "^([0-9a-f]{64})  $([regex]::Escape($file))$").Matches.Groups[1].Value
if ($want -and (Get-FileHash $file -Algorithm SHA256).Hash -eq $want) {
  New-Item -ItemType Directory -Force $dir | Out-Null
  Move-Item -Force $file "$dir\machinarchy.exe"
  "${file}: OK"
} else {
  "${file}: FAILED, nothing is installed"
}
```

When it says `OK`, add the folder to your `PATH`, once:

```powershell
$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($path -split ';') -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', "$path;$dir".Trim(';'), 'User')
}
$env:Path += ";$dir"
```

**The file is not signed,** so Windows cannot say who made it. If you download it
with a browser and open it, Windows can show "Windows protected your PC" and
"Unknown publisher". Check the file as above first; then **More info** and **Run
anyway**, or `Unblock-File machinarchy-windows-amd64.exe` in PowerShell. A
computer that your company manages, or one with Smart App Control, can refuse a
file that is not signed: ask who runs it.

On Windows you get the CLI only. The server and the managed hosts run on Linux;
`machinarchy server init` does not work there.

### Check it

You should see `OK` after the file name. If you see `FAILED`, nothing is
installed: run the block again. On Windows, delete the file first.

Then see that it works:

```sh
machinarchy version
```

To check who built the file as well, see [Install the CLI](../../README.md#install-the-cli).

## 2. Turn on Tab

With Tab you type a few letters and the CLI finishes the command, host name or
tag. Set it up once for zsh, bash or fish:

```sh
machinarchy completion install
```

It finds your shell, shows the one file it will write and asks. It never changes
`~/.zshrc` or another startup file. For zsh it
prints two lines to add there yourself, if they are not there yet. bash also needs the
package `bash-completion`, version 2; the bash that comes with macOS is too old
for it.

**PowerShell**:

```powershell
if (!(Test-Path $PROFILE)) { New-Item -Force $PROFILE | Out-Null }
Add-Content $PROFILE 'machinarchy completion powershell | Out-String | Invoke-Expression'
```

If a new window says that running scripts is disabled, allow your own with
`Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`.

Open a new terminal, type `machinarchy ho` and press Tab. It becomes
`machinarchy hosts`. Host names and tags work after you sign in.

## 3. Sign in

Use your own server address:

```sh
machinarchy login https://machinarchy.example.com
```

It asks a few questions. Press Enter to accept the answer in brackets.

| Question | Answer |
|---|---|
| Name for this server | a short name, such as `company` |
| How do you want to sign in? | `1`, email and password |
| Stay signed in on this computer? | `Y` on your own computer, `n` on a shared one |

Your password is not shown while you type.

## 4. Add your first host

```sh
machinarchy hosts add
```

| Question | Answer |
|---|---|
| Name for this machine | any name without spaces, such as `web-01` |
| Address | `10.0.0.5`, or `10.0.0.5:2222` if SSH uses another port |
| How should Machinarchy sign in? | `1` for an SSH key, `2` for a password |
| Login user | the user you use with `ssh` |
| Private key file | the path to your key, such as `~/.ssh/id_ed25519` |
| Send it? | `Y`. The server stores the key encrypted |
| Approve new SSH host keys yourself? | `1`, recommended |

Type `back` to change the previous answer. A mistyped name, address or key path
stops the questions. Nothing was saved, so run the command again.

**Then check that it is really your machine.** The CLI shows a fingerprint that
starts with `SHA256:`. On the machine itself, run:

```sh
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
```

The CLI asks about each key the server saw. For the `ssh-ed25519` key: if it
matches, type `yes`; one trusted key is enough. Press Enter to leave out a key
you have not compared. If a key does not match, type `no`, so that nothing is
trusted, and ask whoever runs the machine. You can approve it later:

```sh
machinarchy hosts trust web-01
```

## 5. Run your first command

```sh
machinarchy run --on web-01 -- uptime
```

You see which hosts it will reach. Type `y` to run it. This is a good result:

```text
✔ 1 of 1 hosts succeeded
```

Everything after `--` is the command that runs on the host.

## Everyday commands

| I want to | Command |
|---|---|
| See if anything needs me | `machinarchy` |
| List my hosts | `machinarchy hosts` |
| See what is wrong with one host | `machinarchy hosts show web-01` |
| Test the connection again | `machinarchy hosts check web-01` |
| Test every connection | `machinarchy hosts check --all` |
| Tag a host | `machinarchy hosts tag web-01 tier=web` |
| Run on every host with a tag | `machinarchy run --on tier=web -- uptime` |
| See recent runs | `machinarchy run` |
| Get help on any command | `machinarchy hosts --help` |

**Using environments?** `hosts` lists every environment. `run` finds a host name
in any of them; for tags or `all` that match outside `default` it asks which
environment you mean, and a script has to say it with `--env`. To always work in
one:

```sh
machinarchy envs
machinarchy envs use production
```

## If something goes wrong

| You see | Do this |
|---|---|
| `command not found: machinarchy` | Open a new terminal. If it stays, check that `/usr/local/bin` is in your `PATH` |
| `machinarchy` is not recognized (Windows) | Open a new window. If it stays, run the `PATH` block of step 1 again |
| `command not found: compdef` | Add `autoload -Uz compinit && compinit` above the `source` line in `~/.zshrc` |
| Tab offers no host names | Sign in first. When the server cannot be reached, Tab stays silent |
| `waiting for key approval` | `machinarchy hosts trust web-01` |
| `cannot connect` | `machinarchy hosts show web-01` gives the reason. Private addresses such as `10.0.0.5` are blocked until the [server settings](../operator/settings.md) allow them |
| `no hosts match in environment`, or `matches hosts in several environments` | Choose the environment: add `--env production` to the command. The error names the ones that have such hosts |
| `execution is disabled on this server` | Running commands is off by default. Ask whoever runs the server to allow your program ([settings](../operator/settings.md#execution-policy)) |
| `executor_unavailable` | The server was built from source and needs [one more download](../developer/getting-started.md#run-programs-on-ssh-hosts) |

More in [Troubleshooting](troubleshooting.md).

## Update or remove

**Update:** repeat step 1. Your servers and sign-ins stay.

**Remove:** sign out, then delete the program.

```sh
machinarchy logout
sudo rm /usr/local/bin/machinarchy
```

Then delete the Tab lines from `~/.zshrc` or `~/.bashrc`.

## Next

- [Full user guide](user-full-guide.md): a practice lab with three SSH servers
- [Commands and output](commands.md): every command in detail
- [Scripts and CI](ci.md): use the CLI without a person
