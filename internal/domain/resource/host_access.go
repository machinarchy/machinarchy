package resource

import "errors"

// What reaching a host can fail with. The dispatchers read these; the adapters
// in internal/hostaccess, internal/agentgateway and internal/broker return
// them.
var (
	ErrHostAccessUnavailable = errors.New("host access configuration unavailable")
	ErrHostAccessCapacity    = errors.New("host connector capacity unavailable")
	ErrSSHConnection         = errors.New("ssh connection failed")
	ErrSSHHostKey            = errors.New("ssh host key verification failed")
	ErrSSHAuth               = errors.New("ssh authentication failed")
	ErrSSHTimeout            = errors.New("ssh operation timed out")
	ErrSSHRefused            = errors.New("ssh connection refused")
	ErrSSHNameNotResolved    = errors.New("ssh host name not resolved")
)

var (
	// ErrExecutorNoReply: the session ended without a reply from the
	// executor, so what the request did is unknown.
	ErrExecutorNoReply = errors.New("no reply from the executor")
	// ErrExecutorChecksumMismatch: the host held a file that was not the
	// pinned build. It was replaced, not run; the target that found it must
	// fail.
	ErrExecutorChecksumMismatch = errors.New("executor on the host did not match its checksum")
	// ErrExecutorUnsupported: the host cannot hold or run the executor.
	ErrExecutorUnsupported = errors.New("host cannot run the executor")
	// ErrExecutorInstall: this attempt did not finish; another one may.
	ErrExecutorInstall = errors.New("executor install failed")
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
	// ErrAllowListChanged: the host's list is not the one that was looked at.
	// Nothing was changed.
	ErrAllowListChanged = errors.New("the allow list of the host changed since it was read")
	// ErrAllowListChangedLate: the host's list changed after other parts of the
	// root executor were written or removed. The list itself was left alone.
	ErrAllowListChangedLate = errors.New("the allow list of the host changed while the host was being prepared")
	// ErrAllowListUnreadable: the login cannot read the list, or it is not a
	// plain text file that belongs to root.
	ErrAllowListUnreadable = errors.New("the allow list of the host cannot be read")
	// ErrPrepareFailed: the host refused or failed a step. Running again
	// completes the change.
	ErrPrepareFailed = errors.New("preparing the root executor failed")
	// ErrPrepareUnknown: the root script was sent and nothing says how it ended.
	ErrPrepareUnknown = errors.New("outcome of preparing the root executor is unknown")
)

// PrepareRequest is one change to a host's root executor.
type PrepareRequest struct {
	// LoginUser is the Host's own login, which joins or leaves the group that
	// may use the service.
	LoginUser string
	// BeforeSum names the list the Host must still have, NoAllowFile for none.
	BeforeSum string
	// List is the whole new allow list and AfterSum its name. With Remove and
	// AfterSum NoAllowFile no list stays.
	List     string
	AfterSum string
	Remove   bool
	// Before is called with what is about to be written, after the host was
	// checked and before anything changes. An error stops the change.
	Before func(PrepareResult) error
}

// PrepareResult names what was written.
type PrepareResult struct {
	Version        string
	KeyFingerprint string
	// OtherLogins may use the service besides the approved login, such as the
	// login of an earlier preparation.
	OtherLogins []string
}

// ErrAgentNotAuthorized reports a request whose signature, agent or lease does
// not check out. Callers answer it without detail.
var ErrAgentNotAuthorized = errors.New("agent request is not authorized")

// ErrSecretValuesUnavailable reports that no value can be given now.
var ErrSecretValuesUnavailable = errors.New("secret values are not available")

// ErrBrokerUnavailable reports that the message bus is not connected or not
// running.
var ErrBrokerUnavailable = errors.New("agent command broker is not available")
