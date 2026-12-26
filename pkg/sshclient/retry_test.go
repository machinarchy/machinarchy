package sshclient

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

// quickRetries shortens the pauses between two tries.
func quickRetries(t *testing.T) {
	t.Helper()
	before := dropRetryDelays
	dropRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { dropRetryDelays = before })
}

// logged collects the log. The test server may still write to it, so the
// buffer is one with a lock.
func logged(t *testing.T) *limitedBuffer {
	t.Helper()
	out := &limitedBuffer{limit: 1 << 20}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return out
}

func TestADroppedConnectionIsTriedAgain(t *testing.T) {
	quickRetries(t)
	log := logged(t)
	server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropFirst: 2})
	if _, err := ExecuteRemoteCommand(timeout(t, 10*time.Second), passwordParams(server), "uptime"); err != nil {
		t.Fatal(err)
	}
	if server.Accepted() != 3 || server.AuthAttempts() != 1 || server.Execs() != 1 {
		t.Fatalf("connections %d, logins %d, commands %d; want 3, 1, 1", server.Accepted(), server.AuthAttempts(), server.Execs())
	}
	if !strings.Contains(log.String(), "tries=3") {
		t.Fatalf("the log does not say how many tries it took: %s", log)
	}
}

func TestDroppedConnectionsAreNotTriedForever(t *testing.T) {
	quickRetries(t)
	log := logged(t)
	server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropFirst: 100})
	if err := TestConnection(timeout(t, 10*time.Second), passwordParams(server)); err == nil {
		t.Fatal("a server that drops everything was reached")
	}
	if server.Accepted() != 4 || !strings.Contains(log.String(), "tries=4") {
		t.Fatalf("connections = %d, want 4; log: %s", server.Accepted(), log)
	}
}

// Once the host key was accepted, a credential or a command may have been
// sent, so nothing is repeated.
func TestNothingIsRepeatedAfterTheHostKeyWasAccepted(t *testing.T) {
	quickRetries(t)
	t.Run("a wrong password", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropFirst: 1})
		params := passwordParams(server)
		params.SecretData = "wrong"
		if err := TestConnection(timeout(t, 10*time.Second), params); !errors.Is(err, domain.ErrAuthenticationFailed) {
			t.Fatalf("error = %v", err)
		}
		if server.AuthAttempts() != 1 || server.Accepted() != 2 {
			t.Fatalf("the password was sent %d times on %d connections", server.AuthAttempts(), server.Accepted())
		}
	})
	t.Run("a connection lost during the login", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropAtLogin: true})
		if err := TestConnection(timeout(t, 10*time.Second), passwordParams(server)); err == nil {
			t.Fatal("the login succeeded")
		}
		if server.AuthAttempts() != 1 || server.Accepted() != 1 {
			t.Fatalf("the password was sent %d times on %d connections", server.AuthAttempts(), server.Accepted())
		}
	})
	t.Run("a session lost during the command", func(t *testing.T) {
		var conn atomic.Pointer[net.Conn]
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, Exec: func(ctx context.Context, _ string, _ io.Writer) int {
			_ = (*conn.Load()).Close()
			<-ctx.Done()
			return 0
		}})
		params := passwordParams(server)
		params.Dialer = func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := loopbackDialer(ctx, network, address)
			if err == nil {
				conn.Store(&c)
			}
			return c, err
		}
		if _, err := ExecuteRemoteCommand(timeout(t, 10*time.Second), params, "reboot"); err == nil {
			t.Fatal("a lost session succeeded")
		}
		if server.Execs() != 1 || server.Accepted() != 1 {
			t.Fatalf("the command ran %d times on %d connections", server.Execs(), server.Accepted())
		}
	})
	t.Run("a host key that is not trusted", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword})
		params := passwordParams(server)
		params.ExpectedFingerprint = "SHA256:other"
		var unknown *domain.ErrHostKeyUnknown
		if err := TestConnection(timeout(t, 10*time.Second), params); !errors.As(err, &unknown) {
			t.Fatalf("error = %v", err)
		}
		// The second connection asks for a key of another type.
		if server.AuthAttempts() != 0 || server.Accepted() != 2 {
			t.Fatalf("logins %d, connections %d", server.AuthAttempts(), server.Accepted())
		}
	})
}

func TestWhichConnectErrorsAreTriedAgain(t *testing.T) {
	quickRetries(t)
	for name, tc := range map[string]struct {
		err   error
		tries int
	}{
		"timed out":      {&net.OpError{Op: "dial", Err: timeoutError{}}, 2},
		"reset":          {&net.OpError{Op: "dial", Err: syscall.ECONNRESET}, 4},
		"port closed":    {&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, 1},
		"not allowed":    {domain.ErrTargetNotAllowed, 1},
		"unknown name":   {&net.DNSError{IsNotFound: true}, 1},
		"other problems": {errors.New("no route"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			tries := 0
			params := DialParams{IP: "192.0.2.1", Port: 22, Username: "deploy", AuthMethod: AuthPassword, SecretData: "x",
				Dialer: func(context.Context, string, string) (net.Conn, error) { tries++; return nil, tc.err }}
			if err := TestConnection(timeout(t, 10*time.Second), params); err == nil || tries != tc.tries {
				t.Fatalf("tries = %d, want %d (%v)", tries, tc.tries, err)
			}
		})
	}
}

func TestRetriesStopWithTheCaller(t *testing.T) {
	before := dropRetryDelays
	dropRetryDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { dropRetryDelays = before })
	t.Run("at a cancel", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropFirst: 100})
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		if err := TestConnection(ctx, passwordParams(server)); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("when the pause does not fit before the deadline", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropFirst: 100})
		started := time.Now()
		err := TestConnection(timeout(t, 10*time.Second), passwordParams(server))
		// The reason stays: it says more than "deadline exceeded".
		if err == nil || errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
			t.Fatalf("error = %v after %v", err, time.Since(started))
		}
	})
}

// The caller's deadline may end a repeat at any point. What the server did
// before that is the reason, not the repeat that had no time left.
func TestADeadlineDuringARepeatKeepsTheReason(t *testing.T) {
	quickRetries(t)
	// repeatVia sends the first connection to a server that does not speak SSH
	// and every later one through repeat.
	repeatVia := func(t *testing.T, repeat func(ctx context.Context) (net.Conn, error)) DialParams {
		params := passwordParams(sshtest.Start(t, sshtest.Options{Mode: sshtest.ModeGarbage}))
		tries := 0
		params.Dialer = func(ctx context.Context, network, address string) (net.Conn, error) {
			if tries++; tries > 1 {
				return repeat(ctx)
			}
			return loopbackDialer(ctx, network, address)
		}
		return params
	}
	connectNever := func(ctx context.Context) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for name, repeat := range map[string]func(t *testing.T) func(context.Context) (net.Conn, error){
		"while it connects": func(*testing.T) func(context.Context) (net.Conn, error) { return connectNever },
		"while it waits for the server": func(t *testing.T) func(context.Context) (net.Conn, error) {
			silent := sshtest.Start(t, sshtest.Options{Mode: sshtest.ModeSilent})
			return func(ctx context.Context) (net.Conn, error) { return loopbackDialer(ctx, "tcp", silent.Addr()) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := TestConnection(timeout(t, 300*time.Millisecond), repeatVia(t, repeat(t)))
			if err == nil || !strings.Contains(err.Error(), "negotiate SSH connection") {
				t.Fatalf("error = %v, want the negotiation failure of the first try", err)
			}
		})
	}
	t.Run("a cancel stays a cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(timeout(t, 10*time.Second))
		params := repeatVia(t, func(ctx context.Context) (net.Conn, error) {
			cancel()
			return connectNever(ctx)
		})
		if err := TestConnection(ctx, params); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	})
	t.Run("a login that takes too long stays a timeout", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword, DropFirst: 1, LoginDelay: time.Minute})
		err := TestConnection(timeout(t, time.Second), passwordParams(server))
		if !errors.Is(err, context.DeadlineExceeded) || server.AuthAttempts() != 1 {
			t.Fatalf("error = %v after %d logins, want context.DeadlineExceeded after 1", err, server.AuthAttempts())
		}
	})
}
