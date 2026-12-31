package executor

// The three fixed host scripts. Their only arguments are the state root, the
// release version, checksums and the host ID, all validated before use; nothing else
// reaches the command line. They report with "key=value" lines.

// prepare sets $dir, the executor directory, and refuses one another user
// could write to.
const prepare = `set -u
umask 077
unusable() { echo state=directory_unusable; exit 0; }
root=$1
if [ -z "$root" ]; then
	case ${HOME:-} in /?*) root=$HOME/.local/state/machinarchy ;; *) unusable ;; esac
fi
dir=$root/executor
mkdir -p "$dir" 2>/dev/null
[ -d "$root" ] && [ -O "$root" ] && [ ! -k "$root" ] && chmod go-w "$root" 2>/dev/null || unusable
[ -d "$dir" ] && [ ! -L "$dir" ] && [ -O "$dir" ] && chmod 700 "$dir" 2>/dev/null || unusable
digest() { sha256sum <"$1" | cut -d " " -f 1; }
start() {
	out=$("$1" --version 2>/dev/null)
	case $? in
	0) echo "version_line=$out"; echo state=ready ;;
	126) echo state=noexec ;;
	*) echo state=cannot_run ;;
	esac
}
`

// checkScript arguments: state root, version, amd64 SHA-256, arm64 SHA-256.
// A file that is not the pinned build is removed and never run.
const checkScript = `case "$(uname -s)/$(uname -m)" in
Linux/x86_64) arch=amd64; sum=$3 ;;
Linux/aarch64 | Linux/arm64) arch=arm64; sum=$4 ;;
*) echo state=platform_unsupported; exit 0 ;;
esac
command -v sha256sum >/dev/null 2>&1 && command -v gzip >/dev/null 2>&1 && command -v mktemp >/dev/null 2>&1 &&
	command -v tail >/dev/null 2>&1 && command -v head >/dev/null 2>&1 && command -v wc >/dev/null 2>&1 || { echo state=tool_missing; exit 0; }
` + prepare + `echo "arch=$arch"
file=$dir/machinarchy-agent-$2-$sum
if [ ! -e "$file" ] && [ ! -L "$file" ]; then
	echo state=missing
elif [ -f "$file" ] && [ ! -L "$file" ] && [ "$(digest "$file")" = "$sum" ]; then
	chmod 700 "$file" && start "$file"
else
	rm -rf -- "$file"
	echo state=mismatch
fi
`

// takeProgram writes the program out of the release archive on standard input
// to $tmp. An uncompressed tar holds its files as they are, so a host needs
// gzip and no tar: $from is the program's first byte, counted from 1, and $size
// its length. The upload is read to its end, or the sender would see a broken
// connection. An archive that is cut off gives a program that is too short.
const takeProgram = `gzip -dc | tail -c "+$from" | { head -c "$size" && cat >/dev/null; } >"$tmp" && [ "$(wc -c <"$tmp")" -eq "$size" ]`

// installScript arguments: state root, version, SHA-256, first byte and length
// of the program in the unpacked archive. The release archive is on standard
// input. It keeps the installed build and one older one.
const installScript = prepare + `name=machinarchy-agent-$2-$3 from=$4 size=$5
tmp=$(mktemp "$dir/.upload.XXXXXX") || unusable
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
` + takeProgram + ` || { echo state=upload_failed; exit 0; }
[ "$(digest "$tmp")" = "$3" ] || { echo state=upload_corrupt; exit 0; }
chmod 700 "$tmp" && mv -f "$tmp" "$dir/$name" || unusable
start "$dir/$name"
cd "$dir" || exit 0
kept=0
for old in $(ls -t); do
	case $old in
	"$name") ;;
	machinarchy-agent-*)
		kept=$((kept + 1))
		[ "$kept" -gt 1 ] && rm -f -- "$old"
		;;
	esac
done
find . -name ".upload.*" -mtime +0 -exec rm -f {} +
`

// notStarted is startScript's reply when the pinned build is not there. It has
// not read standard input, so the request can be sent again.
const notStarted = "state=not_installed"

// startScript arguments: state root, version, amd64 SHA-256, arm64 SHA-256,
// host ID. It starts the executor only if the file is the pinned build; the
// request is on standard input.
const startScript = `set -u
umask 077
missing() { echo state=not_installed; exit 0; }
case "$(uname -s)/$(uname -m)" in
Linux/x86_64) sum=$3 ;;
Linux/aarch64 | Linux/arm64) sum=$4 ;;
*) missing ;;
esac
root=$1
if [ -z "$root" ]; then
	case ${HOME:-} in /?*) root=$HOME/.local/state/machinarchy ;; *) missing ;; esac
fi
file=$root/executor/machinarchy-agent-$2-$sum
[ -d "$root" ] && [ -O "$root" ] && [ -d "$root/executor" ] && [ ! -L "$root/executor" ] && [ -O "$root/executor" ] || missing
[ -f "$file" ] && [ ! -L "$file" ] && [ -x "$file" ] && [ "$(sha256sum <"$file" | cut -d " " -f 1)" = "$sum" ] || missing
exec "$file" exec --stdio --host-id "$5" ${1:+--state-root "$1"}
`
