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
)

// dropRetryDelays space the tries after a dropped connection; each is spread
// by up to half, so that connections dropped together do not come back
// together. A variable so tests can shorten it.
var dropRetryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// maxTimeoutRetries is lower: a timeout has already taken seconds, and holds a
// connection slot meanwhile.
const maxTimeoutRetries = 1

func connectFailure(classified error) failure {
	switch {
	case errors.Is(classified, domain.ErrConnectionTimeout):
		return failureTimedOut
	case errors.Is(classified, syscall.ECONNRESET):
		return failureDropped
	}
	return failureFinal
}

// isDrop reports a connection that the other side closed or reset.
func isDrop(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// dialWithRetries calls once until it succeeds or a failure is final. It gives
// up with the last reason when the pause would not end before ctx does.
func dialWithRetries(ctx context.Context, addr string, once func() (*ssh.Client, func(), failure, error)) (*ssh.Client, func(), error) {
	drops, timeouts := 0, 0
	for {
		client, cleanup, failed, err := once()
		tries := drops + timeouts + 1
		if err == nil {
			if tries > 1 {
				slog.Info("SSH connection opened after retries", "address", addr, "tries", tries)
			}
			return client, cleanup, nil
		}
		if ctx.Err() != nil {
			return nil, nil, err
		}
		again := false
		var delay time.Duration
		switch failed {
		case failureDropped:
			if again = drops < len(dropRetryDelays); again {
				delay = spread(dropRetryDelays[drops])
				drops++
			}
		case failureTimedOut:
			if again = timeouts < maxTimeoutRetries; again {
				delay = spread(dropRetryDelays[0])
				timeouts++
			}
		case failureFinal:
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			again = false
		}
		if !again {
			if tries > 1 {
				slog.Warn("SSH connection failed after retries", "address", addr, "tries", tries, "error", err)
			}
			return nil, nil, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// spread returns a random duration between half and one and a half of d.
func spread(d time.Duration) time.Duration {
	return d/2 + rand.N(d) //nolint:gosec // spreads load, not a secret
}
