package sshclient

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// failure says whether a failed connection may be tried again.
type failure int

const (
	// failureFinal is every failure that would repeat, and every one after the
	// host key was accepted: a password or a command may have been sent.
	failureFinal failure = iota
	// failureDropped is a connection closed before the host key was accepted,
	// as OpenSSH does over its MaxStartups. Nothing secret was sent.
	failureDropped
	// failureTimedOut is a TCP connection that was never answered.
	failureTimedOut
	// failureCutShort is a try that the caller's deadline ended before the host
	// key was accepted. It says nothing about the server.
	failureCutShort
)

// dropRetryDelays space the tries after a dropped connection; each is spread
// by up to half, so that connections dropped together do not come back
// together. A variable so tests can shorten it.
var dropRetryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// maxTimeoutRetries is lower: a timeout has already taken seconds, and holds a
// connection slot meanwhile.
const maxTimeoutRetries = 1

func connectFailure(ctx context.Context, classified error) failure {
	switch {
	case isCutShort(ctx, classified):
		return failureCutShort
	case errors.Is(classified, domain.ErrConnectionTimeout):
		return failureTimedOut
	case errors.Is(classified, syscall.ECONNRESET):
		return failureDropped
	}
	return failureFinal
}

// isCutShort reports a timeout that is the caller's deadline. The connection
// has the same deadline and may notice it just before ctx does.
func isCutShort(ctx context.Context, err error) bool {
	deadline, ok := ctx.Deadline()
	return ok && !time.Now().Before(deadline) &&
		(errors.Is(err, context.DeadlineExceeded) || errors.Is(err, domain.ErrConnectionTimeout))
}

// isDrop reports a connection that the other side closed or reset.
func isDrop(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// retries counts the ones made, by the failure that led to them.
type retries struct{ drops, timeouts int }

// next returns the pause before one more try, or false when there is none.
func (r *retries) next(failed failure) (time.Duration, bool) {
	switch {
	case failed == failureDropped && r.drops < len(dropRetryDelays):
		r.drops++
		return spread(dropRetryDelays[r.drops-1]), true
	case failed == failureTimedOut && r.timeouts < maxTimeoutRetries:
		r.timeouts++
		return spread(dropRetryDelays[0]), true
	}
	return 0, false
}

// dialWithRetries calls once until it succeeds or a failure is final. It gives
// up with the last reason when the pause would not end before ctx does, or when
// the deadline of ctx ends the pause or the next try.
func dialWithRetries(ctx context.Context, addr string, once func() (*ssh.Client, func(), failure, error)) (*ssh.Client, func(), error) {
	var made retries
	var reason error // of the last try that the server, not the deadline, ended
	for {
		client, cleanup, failed, err := once()
		tries := made.drops + made.timeouts + 1
		if err == nil {
			if tries > 1 {
				slog.Info("SSH connection opened after retries", "address", addr, "tries", tries)
			}
			return client, cleanup, nil
		}
		if failed == failureCutShort && reason != nil {
			err, failed = reason, failureFinal
		} else if ctx.Err() != nil {
			return nil, nil, err
		}
		reason = err
		delay, again := made.next(failed)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			again = false
		}
		if !again {
			if tries > 1 {
				slog.Warn("SSH connection failed after retries", "address", addr, "tries", tries, "error", err)
			}
			return nil, nil, err
		}
		if !pause(ctx, delay) {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, nil, ctx.Err()
			}
			return nil, nil, reason
		}
	}
}

// pause waits for d and reports whether ctx lasted that long.
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// spread returns a random duration between half and one and a half of d.
func spread(d time.Duration) time.Duration {
	return d/2 + rand.N(d) //nolint:gosec // spreads load, not a secret
}
