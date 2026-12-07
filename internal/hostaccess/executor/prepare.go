package executor

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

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

var (
	// ErrSudoUnavailable: the login cannot run `sudo -n`.
	ErrSudoUnavailable = errors.New("login cannot use sudo without a password")
	// ErrNoSystemd: the host does not run systemd.
	ErrNoSystemd = errors.New("host does not run systemd")
	// ErrLoginUnknown: the Host's own login user does not exist there.
	ErrLoginUnknown = errors.New("login user does not exist on the host")
	// ErrAgentInstalled: the agent manages the root executor on this host.
	ErrAgentInstalled = errors.New("the agent is installed on this host")
	// ErrPrepareFailed: the host refused or failed a step. Running again
	// completes the change.
	ErrPrepareFailed = errors.New("preparing the root executor failed")
	// ErrPrepareUnknown: the root script was sent and nothing says how it ended.
	ErrPrepareUnknown = errors.New("outcome of preparing the root executor is unknown")
)

// loginPattern is what useradd accepts; the name reaches a root command line.
var loginPattern = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,30}[a-z0-9_$-]?$`)

// PrepareRequest is one change to a host's root executor.
type PrepareRequest struct {
	// LoginUser is the Host's own login, which joins or leaves the group that
	// may use the service.
	LoginUser string
	// Allow is the new allow list, validated task names.
	Allow  []string
	Remove bool
	// Before is called with what is about to be written, after the host was
	// checked and before anything changes. An error stops the change.
	Before func(PrepareResult) error
}

// PrepareResult names what was written.
type PrepareResult struct {
	Version        string
	KeyFingerprint string
}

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
	for _, name := range request.Allow {
		if strings.ContainsAny(name, " \t\r\n#") || name == "" {
			return result, fmt.Errorf("%w: allow list entry", domain.ErrInvalidInput)
		}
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
	var stdin io.Reader = bytes.NewReader(wanted.compressed)
	if request.Remove {
		mode, done, stdin = "remove", "removed", nil
	}
	command := quote("sudo", "-n", "sh", "-c", rootScript, "machinarchy-prepare", mode, wanted.sum, request.LoginUser, hostID,
		base64.StdEncoding.EncodeToString(public), strings.Join(request.Allow, "\n"), socketUnit, serviceUnit)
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
	return result, prepareError(state, done)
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
	case "upload_corrupt":
		return ErrChecksumMismatch
	case "platform_unsupported", "tool_missing", "cannot_run":
		return fmt.Errorf("%w: %s", ErrUnsupported, state)
	}
	return ErrPrepareFailed
}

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
// user, host ID, controller public key, allow list, socket unit, service unit.
// The gzipped build is on standard input. Every file is replaced atomically and
// the socket starts last, so running it again completes an interrupted change.
const rootScript = `set -u
umask 022
PATH=/usr/sbin:/usr/bin:/sbin:/bin
say() { echo "state=$1"; exit 0; }
mode=$1 sum=$2 login=$3 host=$4 key=$5 allow=$6 socket=$7 service=$8
group=machinarchy-exec
dir=/usr/local/libexec/machinarchy
conf=/etc/machinarchy/executor
units=/etc/systemd/system
[ "$(id -u)" = 0 ] || say sudo_unavailable
for tool in getent groupadd usermod gpasswd systemctl sha256sum gzip mktemp install cut; do
	command -v "$tool" >/dev/null 2>&1 || say tool_missing
done
systemctl show-environment >/dev/null 2>&1 || say systemd_unavailable
[ ! -e "$units/machinarchy-agent.service" ] || say agent_installed
id -u -- "$login" >/dev/null 2>&1 || say login_unknown
if [ "$mode" = remove ]; then
	if [ -e "$units/machinarchy-executor.socket" ]; then
		systemctl disable --now machinarchy-executor.socket >/dev/null 2>&1 || say prepare_failed
		systemctl stop 'machinarchy-executor@*.service' >/dev/null 2>&1 || say prepare_failed
	fi
	rm -f -- "$units/machinarchy-executor.socket" "$units/machinarchy-executor@.service" || say prepare_failed
	rm -rf -- "$dir" "$conf" || say prepare_failed
	rmdir /etc/machinarchy 2>/dev/null
	gpasswd -d "$login" "$group" >/dev/null 2>&1
	systemctl daemon-reload || say prepare_failed
	say removed
fi
[ "$mode" = install ] || say prepare_failed
install -d -o root -g root -m 0755 "$dir" || say prepare_failed
tmp=$(mktemp "$dir/.new.XXXXXX") || say prepare_failed
trap 'rm -f -- "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
gzip -dc >"$tmp" || say upload_failed
[ "$(sha256sum <"$tmp" | cut -d " " -f 1)" = "$sum" ] || say upload_corrupt
chmod 0755 "$tmp" || say prepare_failed
"$tmp" --version >/dev/null 2>&1 || say cannot_run
# put PATH CONTENT replaces a root-owned file.
put() {
	new=$(mktemp "${1%/*}/.new.XXXXXX") || say prepare_failed
	printf '%s\n' "$2" >"$new" && chmod 0644 "$new" && mv -f -- "$new" "$1" || say prepare_failed
}
getent group "$group" >/dev/null || groupadd --system "$group" || say prepare_failed
usermod --append --groups "$group" "$login" || say prepare_failed
install -d -o root -g root -m 0755 /etc/machinarchy "$conf" || say prepare_failed
put "$conf/host-id" "$host"
put "$conf/trusted-keys" "$key"
put "$conf/allow" "# Written by executor.prepare; the next run replaces it.
$allow"
mv -f -- "$tmp" "$dir/executor" || say prepare_failed
put "$units/machinarchy-executor.socket" "$socket"
put "$units/machinarchy-executor@.service" "$service"
systemctl daemon-reload || say prepare_failed
systemctl enable --now machinarchy-executor.socket >/dev/null 2>&1 || say prepare_failed
say installed
`
