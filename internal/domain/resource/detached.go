package resource

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Detached execution (AUDIT/10b §1): a short SSH session starts the command
// under a supervisor on the host; later short sessions read its state and
// output. These types are what the controller keeps per target.

const (
	// MaxAttachedTimeoutSeconds bounds a run that keeps its SSH session open.
	MaxAttachedTimeoutSeconds = 900
	// MaxDetachedTimeoutSeconds bounds a detached run (24 h).
	MaxDetachedTimeoutSeconds = 24 * 60 * 60
	// CaptureHeadBytes and CaptureTailBytes are kept of each output stream:
	// the first and the last bytes. Both streams together stay within
	// MaxTargetOutputBytes.
	CaptureHeadBytes = 15 << 10
	CaptureTailBytes = 15 << 10
)

// ExecutionSupervisor chooses how a profile's detached runs are supervised.
type ExecutionSupervisor string

const (
	SupervisorAuto     ExecutionSupervisor = "auto"
	SupervisorSystemd  ExecutionSupervisor = "systemd"
	SupervisorSetsid   ExecutionSupervisor = "setsid"
	SupervisorAttached ExecutionSupervisor = "attached" // no detached runs
)

// ExecutionSettings are an Access Profile's detached-execution options.
type ExecutionSettings struct {
	// Supervisor: auto (default; systemd-run when usable, else setsid),
	// systemd, setsid, or attached (detached runs are refused).
	Supervisor ExecutionSupervisor `json:"supervisor,omitempty"`
	// StateRoot holds per-target directories on the host; the default is
	// $HOME/.local/state/machinarchy of the login user.
	StateRoot string `json:"stateRoot,omitempty"`
	// MaxOutputFileBytes caps each output file on the host (ulimit -f);
	// 0 means 100 MiB.
	MaxOutputFileBytes int64 `json:"maxOutputFileBytes,omitempty"`
}

var stateRootPattern = regexp.MustCompile(`^/[A-Za-z0-9._/-]{0,255}$`)

func (e *ExecutionSettings) validate() error {
	if e == nil {
		return nil
	}
	switch e.Supervisor {
	case "", SupervisorAuto, SupervisorSystemd, SupervisorSetsid, SupervisorAttached:
	default:
		return fmt.Errorf("%w: execution supervisor must be auto, systemd, setsid or attached", ErrInvalidResource)
	}
	if e.StateRoot != "" && (!stateRootPattern.MatchString(e.StateRoot) || strings.Contains(e.StateRoot, "..")) {
		return fmt.Errorf("%w: execution state root must be an absolute path of [A-Za-z0-9._/-] without \"..\"", ErrInvalidResource)
	}
	if e.MaxOutputFileBytes != 0 && (e.MaxOutputFileBytes < 1<<20 || e.MaxOutputFileBytes > 100<<30) {
		return fmt.Errorf("%w: execution output file cap must be 1 MiB..100 GiB", ErrInvalidResource)
	}
	return nil
}

// LaunchHandle is how the controller finds a detached target again.
type LaunchHandle struct {
	// Mode is systemd or setsid; empty means the launch reply never arrived
	// (the connection failed mid-launch), so the poller must find out
	// whether the command started.
	Mode string `json:"mode,omitempty"`
	Unit string `json:"unit,omitempty"`
	PID  int    `json:"pid,omitempty"`
	// Root is the state root used at launch ("" = the default).
	Root string `json:"root,omitempty"`
	// Endpoint is the Host endpoint at launch; a poll of a moved Host is
	// treated as unreachable rather than sent to another machine.
	Endpoint   string    `json:"endpoint"`
	LaunchedAt time.Time `json:"launchedAt"`
	// Attempt counts launches of this target (1 for the first). A launch
	// proven never to have started is retried up to MaxLaunchAttempts.
	Attempt int `json:"attempt,omitempty"`
	// Deadline is when the command must have finished: launch time plus
	// the run's timeout, or the Operation deadline if earlier.
	Deadline time.Time `json:"deadline"`
}

// MaxLaunchAttempts bounds relaunches of a target whose launch was cut off
// before it started anything.
const MaxLaunchAttempts = 3

// Confirmed reports whether the executor acknowledged the launch.
func (h LaunchHandle) Confirmed() bool { return h.Mode != "" }

// StreamCapture keeps the head and the tail of one output stream as the
// poller reads it in chunks.
type StreamCapture struct {
	Head []byte `json:"head,omitempty"`
	Tail []byte `json:"tail,omitempty"`
	// Next is the offset of the next byte to read; Tail ends there.
	Next int64 `json:"next"`
	// Size is the stream's size on the host at the last poll.
	Size int64 `json:"size"`
}

// Apply adds the bytes [from, from+len(data)) of a stream whose current
// size is size. A chunk past Next means bytes were skipped.
func (c *StreamCapture) Apply(from, size int64, data []byte) {
	if size > c.Size {
		c.Size = size
	}
	end := from + int64(len(data))
	if end <= c.Next {
		return // already seen
	}
	if from < c.Next {
		data = data[c.Next-from:]
		from = c.Next
	}
	if from == c.Next && int64(len(c.Head)) == from && len(c.Head) < CaptureHeadBytes {
		take := min(CaptureHeadBytes-len(c.Head), len(data))
		c.Head = append(c.Head, data[:take]...)
	}
	if from > c.Next {
		c.Tail = nil // a gap: the old tail is no longer contiguous
	}
	c.Tail = append(c.Tail, data...)
	if len(c.Tail) > CaptureTailBytes {
		c.Tail = append([]byte(nil), c.Tail[len(c.Tail)-CaptureTailBytes:]...)
	}
	c.Next = end
}

// NextFrom is the offset to ask for next: edge bytes before Next are read
// again, so that a match reaching past Next is seen whole. The executor itself
// skips ahead when a poll past the head has fallen far behind.
func (c *StreamCapture) NextFrom(edge int) int64 { return max(c.Next-int64(edge), 0) }

// ApplyMasked masks a chunk read from NextFrom and adds what is safe to keep
// (ADR-072 §2). Until final, the last Edge bytes are held back, except where
// a match that starts before them ends. Where bytes were skipped, the first
// Edge bytes after the cut are dropped. Neither depends on what the bytes are.
func (c *StreamCapture) ApplyMasked(m *OutputMasker, from, size int64, data []byte, final bool) {
	c.Size = max(c.Size, size)
	if m.Withholds() {
		c.Tail, c.Next = nil, c.Size // everything shows as omitted
		return
	}
	edge := int64(m.Edge())
	end := from + int64(len(data))
	start := c.Next
	if from > 0 && from > c.Next-edge {
		start = max(start, from+edge) // too little context before Next
	}
	commit := end
	if !final || end < c.Size {
		commit = end - edge
	}
	masked := append([]byte(nil), data...)
	commit = from + int64(m.mask(masked, int(max(commit-from, 0))))
	commit = min(commit, end)
	if commit <= start {
		return
	}
	c.Apply(start, c.Size, masked[start-from:commit-from])
}

// CaughtUp reports whether every byte up to the last known size was read.
func (c *StreamCapture) CaughtUp() bool { return c.Next >= c.Size }

// Render returns the captured output: everything if nothing was skipped,
// otherwise head, an omission marker and tail. omitted counts bytes that
// were never read.
func (c *StreamCapture) Render() (text string, omitted int64) {
	tailStart := c.Next - int64(len(c.Tail))
	head := int64(len(c.Head))
	if tailStart <= head {
		joined := append(append([]byte(nil), c.Head...), c.Tail[head-tailStart:]...)
		return string(joined) + c.unread(), max(c.Size-c.Next, 0)
	}
	omitted = tailStart - head
	return string(c.Head) + fmt.Sprintf("\n[… %d bytes omitted …]\n", omitted) + string(c.Tail) + c.unread(), omitted + max(c.Size-c.Next, 0)
}

// Slice returns the captured bytes of the stream from offset from: the rest
// of the head, then the tail, with one omission line for a part that was
// not kept. omitted counts the bytes of that part.
func (c *StreamCapture) Slice(from int64) (text string, omitted int64) {
	from = max(from, 0)
	var b strings.Builder
	head := int64(len(c.Head))
	cursor := from
	if cursor < head {
		b.Write(c.Head[cursor:])
		cursor = head
	}
	tailStart := c.Next - int64(len(c.Tail))
	if cursor < tailStart {
		omitted = tailStart - cursor
		fmt.Fprintf(&b, "\n[… %d bytes omitted …]\n", omitted)
		cursor = tailStart
	}
	if cursor < c.Next {
		b.Write(c.Tail[cursor-tailStart:])
	}
	return b.String(), omitted
}

func (c *StreamCapture) unread() string {
	if c.Size > c.Next {
		return fmt.Sprintf("\n[… %d bytes not read …]", c.Size-c.Next)
	}
	return ""
}

// LiveOutput is a running detached target's progress.
type LiveOutput struct {
	Stdout StreamCapture `json:"stdout"`
	Stderr StreamCapture `json:"stderr"`
	// LastContactAt is the last successful poll; nil before the first.
	LastContactAt *time.Time `json:"lastContactAt,omitempty"`
	// CancelSentAt is when the poller asked the host to stop the command
	// (an Operation cancel or a timeout).
	CancelSentAt *time.Time `json:"cancelSentAt,omitempty"`
	// CancelReason is "cancelled" or "timeout".
	CancelReason string `json:"cancelReason,omitempty"`
	Polls        int    `json:"polls"`
}

// DetachedTarget is a running detached target, as the poller lists it.
type DetachedTarget struct {
	WorkspaceID           domain.WorkspaceID
	OperationID           ID
	HostID                ID
	HostGeneration        uint64
	AccessProfileID       ID
	AccessProfileRevision uint64
	OperationState        OperationState
	Launch                LaunchHandle
	Live                  LiveOutput
	// Unreadable: what is stored of the target cannot be read, so its Host is
	// not asked and it ends at its deadline.
	Unreadable bool
}

// ErrTargetUnreadable is a stored detached target that cannot be decrypted or
// decoded. It never carries the content.
var ErrTargetUnreadable = errors.New("stored detached target cannot be read")

// Result turns a finished detached target's capture into its stored result.
func (l *LiveOutput) Result(exitCode *int, errorClass ErrorClass) *TargetResult {
	stdout, stdoutOmitted := l.Stdout.Render()
	stderr, stderrOmitted := l.Stderr.Render()
	return &TargetResult{ExitCode: exitCode, Stdout: stdout, Stderr: stderr, ErrorClass: errorClass,
		StdoutBytes: l.Stdout.Size, StderrBytes: l.Stderr.Size, Truncated: stdoutOmitted > 0 || stderrOmitted > 0}
}

// TargetProgressSummary is what any Operation reader may see of a running
// detached target: no output, only sizes and timing.
type TargetProgressSummary struct {
	StdoutBytes   int64      `json:"stdoutBytes"`
	StderrBytes   int64      `json:"stderrBytes"`
	LastContactAt *time.Time `json:"lastContactAt,omitempty"`
	Polls         int        `json:"polls"`
	CancelSentAt  *time.Time `json:"cancelSentAt,omitempty"`
	CancelReason  string     `json:"cancelReason,omitempty"`
}

// Summary returns the progress summary of l.
func (l *LiveOutput) Summary() *TargetProgressSummary {
	return &TargetProgressSummary{StdoutBytes: l.Stdout.Size, StderrBytes: l.Stderr.Size, LastContactAt: l.LastContactAt,
		Polls: l.Polls, CancelSentAt: l.CancelSentAt, CancelReason: l.CancelReason}
}

// OutputStream names a target output stream.
type OutputStream string

const (
	StreamStdout OutputStream = "stdout"
	StreamStderr OutputStream = "stderr"
)

// TargetOutput is one stream of one target's output, live while the target
// runs detached, final afterwards.
type TargetOutput struct {
	OperationID ID           `json:"operationId"`
	HostID      ID           `json:"hostId"`
	Stream      OutputStream `json:"stream"`
	State       TargetState  `json:"state"`
	// Live is true until the target is final (pending or running): more
	// output can follow, so a follower keeps asking.
	Live bool   `json:"live"`
	Text string `json:"text"`
	// From and Next are stream byte offsets: Text covers the stream from
	// From on, and the next request should ask for Next. A detached target
	// keeps its first and last 15 KiB; a part of the stream that was not
	// kept appears in Text as one "[… N bytes omitted …]" line.
	From int64 `json:"from"`
	Next int64 `json:"next"`
	// Bytes is the stream's full size; Truncated means part of it is gone.
	Bytes     int64 `json:"bytes"`
	Truncated bool  `json:"truncated"`
}

// OutputOf returns one stream of target's output from byte offset from.
func (target OperationTarget) OutputOf(operationID ID, stream OutputStream, from int64) TargetOutput {
	out := TargetOutput{OperationID: operationID, HostID: target.Spec.HostID, Stream: stream, State: target.State,
		Live: target.State == TargetPending || target.State == TargetRunning, From: max(from, 0)}
	switch {
	case target.Live != nil:
		capture := &target.Live.Stdout
		if stream == StreamStderr {
			capture = &target.Live.Stderr
		}
		text, omitted := capture.Slice(out.From)
		_, totalOmitted := capture.Render()
		if out.Live {
			totalOmitted -= max(capture.Size-capture.Next, 0) // not read yet, not gone
		}
		out.Text, out.Next, out.Bytes, out.Truncated = sanitizeOutput(text, MaxTargetOutputBytes), capture.Next, capture.Size, omitted > 0 || totalOmitted > 0
		if out.From > capture.Next {
			out.From = capture.Next
		}
	case target.Result != nil:
		// An attached run: the stored text is the whole output we have.
		result := target.Result
		text, size := result.Stdout, result.StdoutBytes
		if stream == StreamStderr {
			text, size = result.Stderr, result.StderrBytes
		} else if result.Stdout == "" && result.Output != "" {
			text = result.Output // an older combined result
		}
		if size == 0 {
			size = int64(len(text))
		}
		out.Bytes, out.Truncated, out.Next = size, result.Truncated, int64(len(text))
		if out.From < int64(len(text)) {
			out.Text = text[out.From:]
		} else {
			out.From = out.Next
		}
	}
	return out
}
