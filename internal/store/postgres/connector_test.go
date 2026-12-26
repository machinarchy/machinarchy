package postgres

import (
	"context"
	"database/sql/driver"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type failing struct{ err error }

func (f failing) Connect(context.Context) (driver.Conn, error) { return nil, f.err }
func (f failing) Driver() driver.Driver                        { return nil }

// Only a failure that may pass is marked, and the cause stays readable.
func TestConnectorMarksAnUnreachableServer(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	leave()
	for name, tc := range map[string]struct {
		ctx  context.Context
		err  error
		want bool
	}{
		"refused":        {context.Background(), &net.OpError{Op: "dial", Err: errors.New("connection refused")}, true},
		"timed out":      {context.Background(), context.DeadlineExceeded, true},
		"starting":       {context.Background(), &pgconn.PgError{Code: "57P03"}, true},
		"full":           {context.Background(), &pgconn.PgError{Code: "53300"}, true},
		"wrong password": {context.Background(), &pgconn.PgError{Code: "28P01"}, false},
		"no database":    {context.Background(), &pgconn.PgError{Code: "3D000"}, false},
		"client left":    {left, context.Canceled, false},
	} {
		_, err := connector{failing{tc.err}}.Connect(tc.ctx)
		if got := errors.Is(err, domain.ErrDatabaseUnavailable); got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%s: %v, marked = %v, want %v", name, err, got, tc.want)
		}
	}
}

// The server going away is marked; our own deadline and Close are not.
func TestLostConnectionIsMarked(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt func(client, server net.Conn)
		want    bool
	}{
		"server gone": {func(_, server net.Conn) { _ = server.Close() }, true},
		"deadline":    {func(client, _ net.Conn) { _ = client.SetDeadline(time.Unix(1, 0)) }, false},
		"closed here": {func(client, _ net.Conn) { _ = client.Close() }, false},
	} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		client, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		server, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		tc.breakIt(client, server)
		_, err = serverConn{client}.Read(make([]byte, 1))
		if err == nil || errors.Is(err, domain.ErrDatabaseConnectionLost) != tc.want {
			t.Errorf("%s: read = %v, marked want %v", name, err, tc.want)
		}
		for _, c := range []interface{ Close() error }{client, server, listener} {
			_ = c.Close()
		}
	}
}
