package executor

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The unit files of the pinned agent release; the layout on the host is the one
// its `install.sh --privileged` makes.
var (
	//go:embed units/machinarchy-executor.socket
	socketUnit string
	//go:embed units/machinarchy-executor@.service
	serviceUnit string
)

// The errors of Prepare, as the dispatchers know them.
var (
	ErrSudoUnavailable = resource.ErrSudoUnavailable
	ErrNoSystemd       = resource.ErrNoSystemd
	ErrLoginUnknown    = resource.ErrLoginUnknown
	ErrAgentInstalled  = resource.ErrAgentInstalled
	ErrPrepareFailed   = resource.ErrPrepareFailed
	ErrPrepareUnknown  = resource.ErrPrepareUnknown

	ErrAllowListChanged     = resource.ErrAllowListChanged
	ErrAllowListChangedLate = resource.ErrAllowListChangedLate
	ErrAllowListUnreadable  = resource.ErrAllowListUnreadable
)

// sumPattern is the name of a list: its SHA-256, or that there is none.
var sumPattern = regexp.MustCompile(`^([0-9a-f]{64}|none)$`)

// loginPattern is what useradd accepts; the name reaches a root command line.
var loginPattern = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,30}[a-z0-9_$-]?$`)

// PrepareRequest and PrepareResult are the domain's.
type (
	PrepareRequest = resource.PrepareRequest
	PrepareResult  = resource.PrepareResult
)

// Prepare installs, updates or removes the root executor service on host with
// profile, whose login has sudo. The build is sent straight to a root-owned
// file and checked there, so no file the login can change is ever run as root.
func (i *Installer) Prepare(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request PrepareRequest) (PrepareResult, error) {
	var result PrepareResult
	hostID := string(host.Metadata.ID)
	if !agentv1.ValidIdentifier(hostID) || !loginPattern.MatchString(request.LoginUser) || request.Before == nil {
		return result, fmt.Errorf("%w: host ID or login user", domain.ErrInvalidInput)
	}
	if !sumPattern.MatchString(request.BeforeSum) || !sumPattern.MatchString(request.AfterSum) || len(request.List) > resource.MaxAllowFileBytes ||
		(request.AfterSum == resource.NoAllowFile && (!request.Remove || request.List != "")) {
		return result, fmt.Errorf("%w: allow list", ErrPrepareFailed)
	}
	signer := i.signer
	if rotating, ok := signer.(interface{ Snapshot() crypto.Signer }); ok {
		signer = rotating.Snapshot()
	}
	if signer == nil {
		return result, fmt.Errorf("%w: no signing key", ErrInstall)
	}
	public, ok := signer.Public().(ed25519.PublicKey)
	if !ok {
		return result, fmt.Errorf("%w: the signing key is not Ed25519", ErrInstall)
	}
	sum := sha256.Sum256(public)
	result = PrepareResult{Version: "v" + i.release.Version, KeyFingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()

	// Nothing here changes the host.
	reply, err := i.run(ctx, host, profile, operationID, probeScript, nil)
	if err != nil {
		return result, err
	}
	if err := prepareError(reply["state"], "ready"); err != nil {
		return result, err
	}
	wanted, ok := i.release.builds[reply["arch"]]
	if !ok {
		return result, fmt.Errorf("%w: unexpected platform reply", ErrPrepareFailed)
	}
	if err := request.Before(result); err != nil {
		return result, err
	}
	mode, done := "install", "installed"
	var stdin io.Reader = bytes.NewReader(wanted.archive)
	if request.Remove {
		mode, done, stdin = "remove", "removed", nil
	}
	command := quote("sudo", "-n", "sh", "-c", rootScript, "machinarchy-prepare", mode, wanted.sum, request.LoginUser, hostID,
		base64.StdEncoding.EncodeToString(public), base64.StdEncoding.EncodeToString([]byte(request.List)), request.BeforeSum, request.AfterSum, socketUnit, serviceUnit,
		wanted.from(), wanted.length())
	out, err := i.runner.RunExecutor(ctx, host, profile, operationID, command, stdin)
	if err != nil {
		return result, fmt.Errorf("%w: %w", ErrPrepareUnknown, err)
	}
	state := ""
	for _, line := range strings.Split(out, "\n") {
		if value, ok := strings.CutPrefix(line, "state="); ok {
			state = value
		}
	}
	if state == "" {
		return result, ErrPrepareUnknown
	}
	result.OtherLogins = otherMembers(out)
	return result, prepareError(state, done)
}

// otherMembers are the accounts besides the approved login that may use the
// service, as rootScript named them.
func otherMembers(out string) []string {
	var others []string
	for _, line := range strings.Split(out, "\n") {
		if value, ok := strings.CutPrefix(line, "member="); ok {
			others = append(others, value)
		}
	}
	return others
}

func prepareError(state, want string) error {
	switch state {
	case want:
		return nil
	case "sudo_unavailable":
		return ErrSudoUnavailable
	case "systemd_unavailable":
		return ErrNoSystemd
	case "login_unknown":
		return ErrLoginUnknown
	case "agent_installed":
		return ErrAgentInstalled
	case "allow_list_changed":
		return ErrAllowListChanged
	case "allow_list_changed_late":
		return ErrAllowListChangedLate
	case "allow_list_unreadable":
		return ErrAllowListUnreadable
	case "upload_corrupt":
		return ErrChecksumMismatch
	case "platform_unsupported", "tool_missing", "cannot_run":
		return fmt.Errorf("%w: %s", ErrUnsupported, state)
	}
	return ErrPrepareFailed
}

// Look reads the root executor's allow list with the Host's own login. It
// uploads nothing and changes nothing.
func (i *Installer) Look(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (resource.ExecutorLook, error) {
	var look resource.ExecutorLook
	reply, err := i.run(ctx, host, profile, operationID, lookScript, nil, strconv.Itoa(resource.MaxAllowFileBytes))
	if err != nil {
		return look, err
	}
	if err := prepareError(reply["state"], "read"); err != nil {
		return look, err
	}
	list, err := base64.StdEncoding.DecodeString(reply["list"])
	if err != nil || len(list) > resource.MaxAllowFileBytes || !utf8.Valid(list) || bytes.IndexByte(list, 0) >= 0 {
		return look, ErrAllowListUnreadable
	}
	return resource.NewExecutorLook(reply["service"] == "present", reply["exists"] == "yes", string(list)), nil
}

// lookScript takes the largest list it may send and changes nothing. What it says
// is the login's word: rootScript compares it before anything is written.
const lookScript = `max=$1
PATH=/usr/sbin:/usr/bin:/sbin:/bin
say() { echo "state=$1"; exit 0; }
conf=/etc/machinarchy/executor
units=/etc/systemd/system
[ "$(uname -s)" = Linux ] || say platform_unsupported
[ ! -e "$units/machinarchy-agent.service" ] || say agent_installed
[ -d /run/systemd/system ] || say systemd_unavailable
for tool in base64 tr wc; do
	command -v "$tool" >/dev/null 2>&1 || say tool_missing
done
service=missing
[ ! -e "$units/machinarchy-executor.socket" ] || service=present
echo "service=$service"
for dir in /etc/machinarchy "$conf"; do
	[ -e "$dir" ] || [ -L "$dir" ] || { echo exists=no; say read; }
	[ -d "$dir" ] && [ -x "$dir" ] || say allow_list_unreadable
done
[ -e "$conf/allow" ] || [ -L "$conf/allow" ] || { echo exists=no; say read; }
[ -f "$conf/allow" ] && [ ! -L "$conf/allow" ] && [ -r "$conf/allow" ] || say allow_list_unreadable
[ "$(wc -c <"$conf/allow")" -le "$max" ] || say allow_list_unreadable
list=$(base64 <"$conf/allow" | tr -d '\n') || say allow_list_unreadable
echo exists=yes
echo "list=$list"
say read
`

// probeScript takes no arguments and changes nothing.
const probeScript = `case "$(uname -s)/$(uname -m)" in
Linux/x86_64) arch=amd64 ;;
Linux/aarch64 | Linux/arm64) arch=arm64 ;;
*) echo state=platform_unsupported; exit 0 ;;
esac
[ -d /run/systemd/system ] || { echo state=systemd_unavailable; exit 0; }
command -v sudo >/dev/null 2>&1 && sudo -n sh -c true >/dev/null 2>&1 || { echo state=sudo_unavailable; exit 0; }
echo "arch=$arch"
echo state=ready
`

// rootScript runs as root. Arguments: install or remove, build SHA-256, login
// user, host ID, controller public key, the whole new allow list in base64, the
// SHA-256 of the list that was looked at and of the new one ("none" for no list), socket
// unit, service unit, first byte and length of the program in the unpacked
// archive. The release archive is on standard input.
//
// One run after the other: the lock is held until the script ends. Its file is
// root's alone, so nobody else can hold it.
//
// Nothing changes unless the list is the one that was looked at, or the new one
// already. Every file is replaced atomically. The list is written after
// everything else and before the socket starts, so an interrupted change leaves
// the old list or the whole new one, and running it again completes it.
const rootScript = `set -u
umask 022
PATH=/usr/sbin:/usr/bin:/sbin:/bin
# The upload is read to its end first: a sender that is cut off sees a broken
# connection and not the answer.
say() { cat >/dev/null 2>&1; echo "state=$1"; exit 0; }
mode=$1 sum=$2 login=$3 host=$4 key=$5 allow=$6 before=$7 after=$8 socket=$9
shift 9
service=$1 from=$2 size=$3
group=machinarchy-exec
dir=/usr/local/libexec/machinarchy
conf=/etc/machinarchy/executor
units=/etc/systemd/system
lock=/run/machinarchy-prepare.lock
[ "$(id -u)" = 0 ] || say sudo_unavailable
for tool in getent groupadd usermod gpasswd systemctl sha256sum gzip tail head wc mktemp install cut stat base64 flock; do
	command -v "$tool" >/dev/null 2>&1 || say tool_missing
done
systemctl show-environment >/dev/null 2>&1 || say systemd_unavailable
[ ! -e "$units/machinarchy-agent.service" ] || say agent_installed
id -u -- "$login" >/dev/null 2>&1 || say login_unknown
# refuse ends the script because of the list. Once other parts were written it
# says that instead of what is wrong with the list.
late=
refuse() { [ -z "$late" ] || say allow_list_changed_late; say "$1"; }
# unchanged ends the script unless the list is still the expected one.
unchanged() {
	now=none
	if [ -e "$conf/allow" ] || [ -L "$conf/allow" ]; then
		[ -f "$conf/allow" ] && [ ! -L "$conf/allow" ] || refuse allow_list_unreadable
		[ "$(stat -c %u "$conf/allow")" = 0 ] || refuse allow_list_unreadable
		case "$(stat -c %A "$conf/allow")" in
		?????w???? | ????????w?) refuse allow_list_unreadable ;;
		esac
		now=$(sha256sum <"$conf/allow" | cut -d " " -f 1)
	fi
	[ "$now" = "$before" ] || [ "$now" = "$after" ] || refuse allow_list_changed
}
# put PATH CONTENT replaces a root-owned file with exactly CONTENT.
put() {
	new=$(mktemp "${1%/*}/.new.XXXXXX") || say prepare_failed
	printf '%s' "$2" >"$new" && chmod 0644 "$new" && mv -f -- "$new" "$1" || say prepare_failed
}
# put_list replaces the allow list, once what will be there is what was approved.
put_list() {
	new=$(mktemp "$conf/.new.XXXXXX") || say prepare_failed
	printf '%s' "$allow" | base64 -d >"$new" || say prepare_failed
	[ "$(sha256sum <"$new" | cut -d " " -f 1)" = "$after" ] || say prepare_failed
	unchanged
	chmod 0644 "$new" && mv -f -- "$new" "$conf/allow" || say prepare_failed
}
nl='
'
# name_others says who else is in the group, such as a login of before: it may
# still use the service. There may be no group after a removal.
name_others() {
	members=$(getent group "$group") || { [ "$?" = 2 ] || say prepare_failed; }
	set -f
	IFS=,
	for member in ${members##*:}; do
		[ "$member" = "$login" ] || printf 'member=%s\n' "$member"
	done
	unset IFS
}
(umask 077 && : >>"$lock") || say prepare_failed
exec 9>>"$lock"
tries=0
until flock -n 9; do
	tries=$((tries + 1))
	[ "$tries" -lt 120 ] || say prepare_failed
	sleep 1
done
unchanged
late=1
if [ "$mode" = remove ]; then
	if [ -e "$units/machinarchy-executor.socket" ]; then
		systemctl disable --now machinarchy-executor.socket >/dev/null 2>&1 || say prepare_failed
		systemctl stop 'machinarchy-executor@*.service' >/dev/null 2>&1 || say prepare_failed
	fi
	rm -f -- "$units/machinarchy-executor.socket" "$units/machinarchy-executor@.service" || say prepare_failed
	rm -rf -- "$dir" || say prepare_failed
	if [ "$after" = none ]; then
		unchanged
		rm -rf -- "$conf" || say prepare_failed
	else
		rm -f -- "$conf/host-id" "$conf/trusted-keys" "$conf"/.new.* || say prepare_failed
		put_list
	fi
	rmdir /etc/machinarchy 2>/dev/null
	gpasswd -d "$login" "$group" >/dev/null 2>&1
	systemctl daemon-reload || say prepare_failed
	name_others
	say removed
fi
[ "$mode" = install ] || say prepare_failed
install -d -o root -g root -m 0755 "$dir" || say prepare_failed
tmp=$(mktemp "$dir/.new.XXXXXX") || say prepare_failed
trap 'rm -f -- "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
` + takeProgram + ` || say upload_failed
[ "$(sha256sum <"$tmp" | cut -d " " -f 1)" = "$sum" ] || say upload_corrupt
chmod 0755 "$tmp" || say prepare_failed
"$tmp" --version >/dev/null 2>&1 || say cannot_run
getent group "$group" >/dev/null || groupadd --system "$group" || say prepare_failed
usermod --append --groups "$group" "$login" || say prepare_failed
install -d -o root -g root -m 0755 /etc/machinarchy "$conf" || say prepare_failed
put "$conf/host-id" "$host$nl"
put "$conf/trusted-keys" "$key$nl"
mv -f -- "$tmp" "$dir/executor" || say prepare_failed
put "$units/machinarchy-executor.socket" "$socket"
put "$units/machinarchy-executor@.service" "$service"
systemctl daemon-reload || say prepare_failed
put_list
systemctl enable --now machinarchy-executor.socket >/dev/null 2>&1 || say prepare_failed
name_others
say installed
`
