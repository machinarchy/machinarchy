package shared

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// knownCapabilities are the capabilities agents implement today. The server
// decides what it accepts; there is no catalogue endpoint (C-08), so any name
// is passed through.
var KnownCapabilities = []string{"runtime.info", "system.facts", "service.status", "service.control", "system.packages"}

// idempotencyKeyPattern is what the server accepts as an Idempotency-Key.
var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// runOptions are the flags of `machinarchy run`.
type RunOptions struct {
	// SkipUnsupported leaves out the hosts that cannot run programs.
	SkipUnsupported bool
	// AskApproval holds the run for another owner though no rule asks.
	AskApproval                      bool
	On, Except, Do, InputJSON        string
	Timeout, Concurrency             string
	WaitTimeoutText, Groups          string
	Host, Stream, State              string
	HostGroups                       []string
	ExportPath                       string
	Template                         string
	TemplateRevision                 uint64
	Params                           []string
	IdempotencyKey                   string
	Reason                           string
	Force                            bool
	Limit                            int
	Detach, NoWait, NoGroups         bool
	Retry                            int
	RetryBackoff                     string
	RetryBackoffSeconds              int
	FailOnDrift, Follow, RetryFailed bool
	Cancel, Raw                      bool
	Approve, Reject                  bool
	IncludeUnknown, IncludeCancelled bool

	// Read from the flags by parse.
	TimeoutSet       bool
	TimeoutSeconds   int
	concurrencyValue int
	waitFor          time.Duration
}

// Modes of `run`, decided from the arguments and flags.
const (
	ModeExecute = "execute"
	ModeList    = "list"
	modeShow    = "show"
	ModeHost    = "host"
	ModeFollow  = "follow"
	ModeRetry   = "retry"
	ModeCancel  = "cancel"
	ModeExport  = "export"
	ModeDecide  = "decide"
)

// allowedFlags are the flags each mode accepts; any other flag the person set
// is refused rather than ignored.
var allowedFlags = map[string][]string{
	ModeExecute: {"on", "group", "except", "do", "input-json", "reason", "template", "revision", "param", "timeout", "concurrency", "detach", "idempotency-key", "retry", "retry-backoff", "wait-timeout", "no-groups", "groups", "fail-on-drift", "skip-unsupported", "ask-approval"},
	ModeList:    {"state", "host", "limit"},
	modeShow:    {"no-groups", "groups", "fail-on-drift"},
	ModeHost:    {"host", "stream", "raw", "follow"},
	ModeFollow:  {"follow", "wait-timeout", "no-groups", "groups", "fail-on-drift"},
	ModeRetry: {"retry-failed", "ask-approval", "reason", "idempotency-key", "include-unknown", "include-cancelled", "timeout", "concurrency", "detach", "wait-timeout",
		"no-groups", "groups", "fail-on-drift"},
	ModeExport: {"export", "force"},
	ModeDecide: {"approve", "reject"},
	ModeCancel: {"cancel", "no-wait", "wait-timeout", "no-groups", "groups", "fail-on-drift"},
}

var modeNames = map[string]string{
	ModeExecute: "a run", ModeList: "listing runs", modeShow: "showing a run", ModeHost: "showing a host's output",
	ModeFollow: "following a run", ModeRetry: "--retry-failed", ModeCancel: "--cancel", ModeExport: "--export", ModeDecide: "--approve or --reject",
}

// mode works out what is being asked for.
func (o *RunOptions) Mode(command *cobra.Command, pos, program []string, dash int) (string, error) {
	flags := command.Flags()
	switch {
	case flags.Changed("template"):
		// A template has its own default target, so --on is optional.
		return ModeExecute, nil
	case flags.Changed("on") || flags.Changed("group") || flags.Changed("except") || flags.Changed("do"):
		if !flags.Changed("on") && !flags.Changed("group") {
			return "", clierr.Newf(clierr.ExitUsage, "for example: machinarchy run --on tier=web -- uptime", "say where to run it with --on")
		}

		return ModeExecute, nil
	case len(pos) == 0 && len(program) == 0:
		if o.RetryFailed || o.Cancel || o.Follow || o.Approve || o.Reject || flags.Changed("export") {
			return "", clierr.Newf(clierr.ExitUsage, "machinarchy run   lists the recent runs and their IDs", "which run? give its ID, for example: machinarchy run r-4k2p9x1a --follow")
		}

		return ModeList, nil
	case len(program) > 0 && len(pos) == 0:
		return "", clierr.Newf(clierr.ExitUsage, "for example: machinarchy run --on tier=web -- uptime", "say where to run it with --on")
	case len(pos) > 1 || dash >= 0:
		return "", clierr.Newf(clierr.ExitUsage, "give one run ID", "too many arguments; put a program after -- and its hosts after --on")
	}

	switch {
	case (o.Approve || o.Reject) && (flags.Changed("export") || o.RetryFailed || o.Cancel || o.Follow || o.Host != ""):
		return "", clierr.Usagef("--approve and --reject cannot be combined with other actions")
	case o.Approve && o.Reject:
		return "", clierr.Usagef("--approve and --reject cannot be used together")
	case o.Approve || o.Reject:
		return ModeDecide, nil
	case flags.Changed("export") && (o.RetryFailed || o.Cancel):
		return "", clierr.Usagef("--export cannot be combined with --retry-failed or --cancel")
	case flags.Changed("export"):
		return ModeExport, nil
	case o.RetryFailed && o.Cancel:
		return "", clierr.Usagef("--retry-failed and --cancel cannot be used together")
	case o.RetryFailed:
		return ModeRetry, nil
	case o.Cancel:
		return ModeCancel, nil
	case o.Host != "":
		return ModeHost, nil
	case o.Follow:
		return ModeFollow, nil
	}

	return modeShow, nil
}

// checkFlags refuses a flag that does not apply to what is being done.
func (o *RunOptions) CheckFlags(command *cobra.Command, mode string) error {
	var refused error
	command.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
		if flag.Changed && refused == nil && flag.Name != "help" && !slices.Contains(allowedFlags[mode], flag.Name) {
			refused = clierr.Usagef("--%s does not apply to %s", flag.Name, modeNames[mode])
		}
	})

	return refused
}

// parse reads the values that need more than a type.
func (o *RunOptions) Parse(command *cobra.Command, mode string) error {
	flags := command.Flags()
	var err error
	if flags.Changed("timeout") {
		if o.TimeoutSeconds, err = ParseSeconds("--timeout", o.Timeout, 1, maxRunTimeout); err != nil {
			return err
		}
		o.TimeoutSet = true
	}
	if flags.Changed("concurrency") {
		n := 0
		if _, scanErr := fmt.Sscanf(o.Concurrency, "%d", &n); scanErr != nil || n < 1 || n > MaxDetachedConcurrency || fmt.Sprint(n) != strings.TrimSpace(o.Concurrency) {
			return clierr.Usagef("--concurrency must be 1 to %d (at most %d when you watch the run)", MaxDetachedConcurrency, MaxConcurrency)
		}
		o.concurrencyValue = n
	}
	if err := CheckIdempotencyKey(command, o.IdempotencyKey); err != nil {
		return err
	}
	if err := o.parseRetry(command); err != nil {
		return err
	}
	if flags.Changed("wait-timeout") {
		seconds, err := ParseSeconds("--wait-timeout", o.WaitTimeoutText, 1, 30*24*60*60)
		if err != nil {
			return err
		}
		o.waitFor = time.Duration(seconds) * time.Second
	}
	if _, err := o.Result().maxGroups(); err != nil {
		return clierr.Usagef("%s", err.Error())
	}
	if flags.Changed("groups") && flags.Changed("no-groups") {
		return clierr.Usagef("--groups and --no-groups cannot be used together")
	}
	if mode == ModeHost && o.Stream != "" && o.Stream != "stdout" && o.Stream != "stderr" {
		return clierr.Usagef("--stream must be stdout or stderr")
	}

	return nil
}

func (o RunOptions) WaitTimeout() time.Duration { return o.waitFor }

func (o RunOptions) Result() ResultOptions {
	return ResultOptions{noGroups: o.NoGroups, groups: o.Groups, failOnDrift: o.FailOnDrift}
}

func (o RunOptions) WatchOptions(f *cli.Factory) WatchOptions {
	return WatchOptions{waitTimeout: o.waitFor, quiet: f.Config().Quiet()}
}

// concurrencyFor is how many hosts the run works on at once: --concurrency, or
// what the old run used, or the default for how it is run (all hosts at once
// when detached); never more than there are hosts, and at most MaxConcurrency
// when the run is watched.
func (o RunOptions) ConcurrencyFor(detached bool, hosts, previous int) int {
	n := o.concurrencyValue
	switch {
	case n > 0:
	case previous > 0:
		n = previous
	case detached:
		n = MaxDetachedConcurrency
	default:
		n = DefaultAttachedConcurrency
	}
	if !detached {
		n = min(n, MaxConcurrency)
	}

	return max(1, min(n, hosts))
}

// FollowUp says what to do after a run is accepted: whether to watch it, for
// how long, and how to print the result. r is nil when an existing run is
// followed.
func (o RunOptions) FollowUp(f *cli.Factory, r *RunRequest) FollowUp {
	fu := FollowUp{watch: o.WatchOptions(f), waitText: o.waitFor, result: o.Result()}
	if r == nil {
		return fu
	}
	seconds := 0
	switch {
	case r.Run != nil:
		seconds = r.Run.TimeoutSeconds
	case r.Do != nil:
		seconds = r.Do.TimeoutSeconds
	}
	long := seconds > MaxAttachedTimeout
	fu.returnAfter = o.Detach || long
	fu.long = long && !o.Detach

	return fu
}

// Bounds and default of --retry-backoff, in seconds.
const (
	maxRetryBackoff     = 300
	defaultRetryBackoff = 5
)

// parseRetry reads --retry and --retry-backoff. Retry is for programs the
// person watches: not capabilities and not detached runs.
func (o *RunOptions) parseRetry(command *cobra.Command) error {
	flags := command.Flags()
	if !flags.Changed("retry") {
		if flags.Changed("retry-backoff") {
			return clierr.Usagef("--retry-backoff needs --retry")
		}

		return nil
	}
	if o.Retry < 2 || o.Retry > 5 {
		return clierr.Usagef("--retry must be 2 to 5: the number of tries in all, the first included")
	}
	if o.Do != "" {
		return clierr.Usagef("--retry is for programs, not --do")
	}
	if o.Detach || o.TimeoutSeconds > MaxAttachedTimeout {
		return clierr.Usagef("--retry does not apply to detached runs (--detach, or --timeout over %s)", HumanSeconds(MaxAttachedTimeout))
	}
	o.RetryBackoffSeconds = defaultRetryBackoff
	if flags.Changed("retry-backoff") {
		var err error
		if o.RetryBackoffSeconds, err = ParseSeconds("--retry-backoff", o.RetryBackoff, 1, maxRetryBackoff); err != nil {
			return err
		}
	}

	return nil
}

// capabilityInput is the JSON object a capability gets: KEY=VALUE words (all
// text, sent unchanged) or --input-json.
func (o *RunOptions) CapabilityInput(pairs []string) ([]byte, error) {
	if o.InputJSON != "" {
		if len(pairs) > 0 {
			return nil, clierr.Usagef("give the input as KEY=VALUE or with --input-json, not both")
		}

		return validObject(o.InputJSON)
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	return inputObject(pairs)
}
