package postgres_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/store/postgres"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
)

// database stands in front of PostgreSQL. While it is silent it accepts
// connections and never answers, like a server that hangs; otherwise it passes
// them on to target.
type database struct {
	addr     string
	silent   atomic.Bool
	accepted chan struct{}
}

func newDatabase(t *testing.T, target string) *database {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &database{addr: listener.Addr().String(), accepted: make(chan struct{}, 100)}
	d.silent.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			context.AfterFunc(ctx, func() { _ = client.Close() })
			d.accepted <- struct{}{}
			if d.silent.Load() {
				continue
			}
			server, err := (&net.Dialer{}).DialContext(ctx, "tcp", target)
			if err != nil {
				_ = client.Close()
				continue
			}
			go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
			go func() { _, _ = io.Copy(client, server); _ = client.Close() }()
		}
	}()
	return d
}

func (d *database) url(query string) string {
	return "postgres://u:p@" + d.addr + "/db?sslmode=disable" + query
}

// within fails the test when call takes longer than limit.
func within(t *testing.T, limit time.Duration, call func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("still waiting after %s", limit)
		return nil
	}
}

// The caller's context has no deadline here, as in a background job: the
// connection itself must give up.
func TestNewConnectionGivesUpOnASilentDatabase(t *testing.T) {
	for _, tt := range []struct {
		name, query string
		timeout     time.Duration
	}{
		{"configured", "", 200 * time.Millisecond},
		{"connect_timeout of the URL", "&connect_timeout=1", time.Hour},
		{"neither", "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, err := postgres.OpenDB(postgres.Config{PostgresURL: newDatabase(t, "").url(tt.query), ConnectTimeout: tt.timeout})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if err := within(t, 15*time.Second, func() error { return db.PingContext(context.Background()) }); err == nil {
				t.Fatal("connected to a database that never answers")
			}
		})
	}
}

func TestListenerGivesUpOnASilentDatabase(t *testing.T) {
	d := newDatabase(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := postgres.Config{PostgresURL: d.url(""), ConnectTimeout: 200 * time.Millisecond}
	go cfg.Listen(ctx, "c", func(string) {}, slog.New(slog.DiscardHandler))
	for attempt := range 2 { // a second attempt means that the first one ended
		select {
		case <-d.accepted:
		case <-time.After(15 * time.Second):
			t.Fatalf("no attempt %d", attempt+1)
		}
	}
}

// The database answers again: the pool and the listener work without a restart.
func TestConnectionsRecoverFromASilentDatabase(t *testing.T) {
	target, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	d := newDatabase(t, target.Host)
	target.Host = d.addr
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg := postgres.Config{PostgresURL: target.String(), ConnectTimeout: 2 * time.Second}
	db, err := postgres.OpenDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	heard := make(chan string, 100)
	go cfg.Listen(ctx, "recovery_test", func(payload string) { heard <- payload }, slog.New(slog.DiscardHandler))
	if err := within(t, 15*time.Second, func() error { return db.PingContext(ctx) }); err == nil {
		t.Fatal("connected to a database that never answers")
	}

	d.silent.Store(false)
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("the pool after the database answers again: %v", err)
	}
	for {
		if _, err := db.ExecContext(ctx, `SELECT pg_notify('recovery_test', 'hello')`); err != nil {
			t.Fatal(err)
		}
		select {
		case <-heard:
			return
		case <-time.After(200 * time.Millisecond): // not listening yet
		}
	}
}
