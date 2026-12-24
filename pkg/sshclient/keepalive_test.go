package sshclient

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

// silentConn can stop delivering what the client writes, like a firewall that
// forgot the flow: nothing fails, nothing is answered.
type silentConn struct {
	net.Conn
	silent *atomic.Bool
}

func (c silentConn) Write(p []byte) (int, error) {
	if c.silent.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func TestKeepalive(t *testing.T) {
	const interval = 100 * time.Millisecond
	silent := &atomic.Bool{}
	dialer := func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := loopbackDialer(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return silentConn{Conn: conn, silent: silent}, nil
	}

	t.Run("a quiet command on a live connection finishes", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, Exec: func(context.Context, string, io.Writer) int {
			time.Sleep(10 * interval)
			return 0
		}})
		params := passwordParams(server)
		params.Keepalive = interval
		if _, err := ExecuteRemoteCommand(timeout(t, 10*time.Second), params, "sleep"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("an unanswered keepalive ends the session without an exit status", func(t *testing.T) {
		// The server's goroutine sends the time of the cut to the test's.
		cuts := make(chan time.Time, 1)
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, Exec: func(ctx context.Context, _ string, _ io.Writer) int {
			cuts <- time.Now()
			silent.Store(true)
			<-ctx.Done()
			return 0
		}})
		params := passwordParams(server)
		params.Keepalive, params.Dialer = interval, dialer
		ctx := timeout(t, 10*time.Second)
		_, err := ExecuteRemoteCommand(ctx, params, "block")
		if err == nil || ctx.Err() != nil {
			t.Fatalf("error = %v, context = %v", err, ctx.Err())
		}
		var cut time.Time
		select {
		case cut = <-cuts:
		default:
			t.Fatalf("the command never started: %v", err)
		}
		// Four intervals at most; the rest is room for a busy computer.
		if took := time.Since(cut); took < keepaliveMissed*interval-interval/2 || took > 8*interval {
			t.Fatalf("the session ended %v after the cut, want three to four intervals of %v", took, interval)
		}
		var missing *ssh.ExitMissingError
		if !errors.As(err, &missing) {
			t.Fatalf("error = %v, want a session without an exit status", err)
		}
		eventually(t, "the connection to be released", func() bool { return server.OpenConnections() == 0 })
	})
}
