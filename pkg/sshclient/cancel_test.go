package sshclient

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

// cancelOnDeadline cancels the call from inside SetDeadline and waits for the
// cancellation to close the connection, forcing an interleaving that otherwise
// depends on scheduling.
type cancelOnDeadline struct {
	net.Conn
	cancel context.CancelFunc
	// clearing selects the call that clears the handshake deadline instead of
	// the one that sets it.
	clearing bool
	// after cancels once the deadline call has succeeded, so the failure shows
	// up in the next use of the connection.
	after  bool
	closed chan struct{}
	once   sync.Once
}

func (c *cancelOnDeadline) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { close(c.closed) })
	return err
}

func (c *cancelOnDeadline) SetDeadline(deadline time.Time) error {
	if deadline.IsZero() != c.clearing {
		return c.Conn.SetDeadline(deadline)
	}
	var err error
	if c.after {
		err = c.Conn.SetDeadline(deadline)
	}
	c.cancel()
	select {
	case <-c.closed:
	case <-time.After(5 * time.Second):
		return errors.New("cancellation did not close the connection")
	}
	if c.after {
		return err
	}
	return c.Conn.SetDeadline(deadline)
}

func TestSSHCancellationIsReportedAsCancellation(t *testing.T) {
	server := sshtest.Start(t, sshtest.Options{Password: serverPassword})
	calls := map[string]func(context.Context, DialParams) error{
		"test connection": TestConnection,
		"execute command": func(ctx context.Context, params DialParams) error {
			_, err := ExecuteRemoteCommand(ctx, params, "uptime")
			return err
		},
	}
	for stage, at := range map[string]struct{ clearing, after bool }{
		"before the handshake deadline is set":     {},
		"before the handshake deadline is cleared": {clearing: true},
		"before the session is opened":             {clearing: true, after: true},
	} {
		for name, call := range calls {
			t.Run(name+" cancelled "+stage, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				params := passwordParams(server)
				params.Dialer = func(ctx context.Context, network, address string) (net.Conn, error) {
					dialed, err := loopbackDialer(ctx, network, address)
					if err != nil {
						return nil, err
					}
					return &cancelOnDeadline{
						Conn: dialed, cancel: cancel, clearing: at.clearing, after: at.after,
						closed: make(chan struct{}),
					}, nil
				}
				if err := call(ctx, params); !errors.Is(err, context.Canceled) {
					t.Fatalf("error = %v, want context.Canceled", err)
				}
			})
		}
	}
}
