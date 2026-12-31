// The CLI for a person's own computer: which file it is, and the commands that
// check it and put it in place. They are the lines of
// docs/user/install-and-start.md for one version, the server's own.
import { REPOSITORY } from "./components/ReportProblem";

export type System = "darwin" | "linux" | "windows";
export type Arch = "arm64" | "amd64";

export const systems: { value: System; label: string }[] = [
  { value: "darwin", label: "macOS" },
  { value: "linux", label: "Linux" },
  { value: "windows", label: "Windows" },
];

/**
 * The tag of the release a server runs. A development build has none, and
 * neither has a version with anything else in it: people run these commands
 * with sudo.
 */
export const tagOf = (version = ""): string | undefined => (/^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$/.test(version) ? `v${version}` : undefined);

/** The system of the computer this browser runs on, as far as it says. */
export function systemHere(agent = navigator.userAgent): System {
  if (/Windows/.test(agent)) return "windows";
  return /Mac/.test(agent) ? "darwin" : "linux";
}

/** A browser cannot tell every processor: the usual one of each system. */
export const usualArch = (system: System): Arch => (system === "darwin" ? "arm64" : "amd64");

export const releasePage = (tag?: string) => `${REPOSITORY}/releases${tag ? `/tag/${tag}` : ""}`;
const files = (tag: string) => `${REPOSITORY}/releases/download/${tag}`;
export const fileName = (system: System, arch: Arch) => `machinarchy-${system}-${arch}${system === "windows" ? ".exe" : ""}`;
export const fileLink = (tag: string, system: System, arch: Arch) => `${files(tag)}/${fileName(system, arch)}`;

/**
 * Puts a file that a click has downloaded in place. It takes the newest one,
 * also "name (1)" and the "name.dms" of Safari, and installs nothing that is
 * not the file of the release.
 */
export function placeCommand(tag: string, system: System, arch: Arch): string {
  const name = fileName(system, arch);
  if (system === "darwin")
    return String.raw`name=${name}; file=$(ls -t ~/Downloads/$name* | head -1)
curl -fsSL ${files(tag)}/checksums.txt |
  grep "^$(shasum -a 256 "$file" | cut -c1-64)  $name\$" && xattr -c "$file" &&
sudo mkdir -p /usr/local/bin && sudo install -m 0755 "$file" /usr/local/bin/machinarchy &&
machinarchy version || echo "That did not work. Download the file again."`;
  if (system === "linux")
    return String.raw`name=${name}; file=$(ls -t ~/Downloads/$name* | head -1)
curl -fsSL ${files(tag)}/checksums.txt |
  grep "^$(sha256sum "$file" | cut -c1-64)  $name\$" &&
sudo install -D -m 0755 "$file" /usr/local/bin/machinarchy &&
machinarchy version || echo "That did not work. Download the file again."`;
  const newest = "\\Downloads\\" + name.replace(".exe", "*.exe");
  return String.raw`& {
  $ErrorActionPreference = 'Stop'
  $name = '${name}'
  $file = Get-ChildItem "$HOME${newest}" | Sort-Object LastWriteTime | Select-Object -Last 1
  $dir = "$env:LOCALAPPDATA\Programs\machinarchy"
  $sums = "$env:TEMP\machinarchy-checksums.txt"

  Invoke-WebRequest '${files(tag)}/checksums.txt' -OutFile $sums -UseBasicParsing
  if ($file -and (Select-String $sums -SimpleMatch -Pattern "$((Get-FileHash $file).Hash)  $name")) {
    New-Item -ItemType Directory -Force $dir | Out-Null
    Move-Item -Force $file "$dir\machinarchy.exe"
    Unblock-File "$dir\machinarchy.exe"
    $path = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($path -split ';') -notcontains $dir) { [Environment]::SetEnvironmentVariable('Path', "$path;$dir".Trim(';'), 'User') }
    $env:Path += ";$dir"
    machinarchy version
  } else { 'That did not work. Download the file again.' }
}`;
}

/**
 * Starts each command that saves a file and gives it to sudo, as in the CLI: no
 * other account can change this folder, and it is removed at the closing parenthesis.
 */
export const privateFolder = `(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&`;

/** Downloads, checks and installs in one go; it finds the processor itself. */
export function installCommand(tag: string, system: System): string {
  if (system === "darwin")
    return String.raw`${privateFolder}
from=${files(tag)} &&
file=machinarchy-darwin-$(uname -m | sed 's/x86_64/amd64/') &&
curl -fsSLO "$from/$file" &&
curl -fsSLO "$from/checksums.txt" &&
grep "  $file\$" checksums.txt | shasum -a 256 -c - &&
sudo mkdir -p /usr/local/bin &&
sudo install -m 0755 "$file" /usr/local/bin/machinarchy &&
machinarchy version)`;
  if (system === "linux")
    return String.raw`${privateFolder}
from=${files(tag)} &&
file=machinarchy-linux-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/') &&
curl -fsSLO "$from/$file" &&
curl -fsSLO "$from/checksums.txt" &&
grep "  $file\$" checksums.txt | sha256sum -c - &&
sudo mkdir -p /usr/local/bin &&
sudo install -m 0755 "$file" /usr/local/bin/machinarchy &&
machinarchy version)`;
  return String.raw`& {
  $ErrorActionPreference = 'Stop'
  $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
  $file = "machinarchy-windows-$arch.exe"
  $url = '${files(tag)}'
  $dir = "$env:LOCALAPPDATA\Programs\machinarchy"
  $ProgressPreference = 'SilentlyContinue'

  Invoke-WebRequest "$url/$file" -OutFile $file -UseBasicParsing
  Invoke-WebRequest "$url/checksums.txt" -OutFile checksums.txt -UseBasicParsing
  if (Select-String checksums.txt -SimpleMatch -Pattern "$((Get-FileHash $file).Hash)  $file") {
    New-Item -ItemType Directory -Force $dir | Out-Null
    Move-Item -Force $file "$dir\machinarchy.exe"
    $path = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($path -split ';') -notcontains $dir) { [Environment]::SetEnvironmentVariable('Path', "$path;$dir".Trim(';'), 'User') }
    $env:Path += ";$dir"
    machinarchy version
  } else { 'That did not work. Nothing was installed.' }
}`;
}
