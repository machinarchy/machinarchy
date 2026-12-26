package bootstrap

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// relay passes connections on to PostgreSQL until it is cut.
type relay struct {
	listener net.Listener
	mu       sync.Mutex
	conns    []net.Conn
}

func newRelay(t *testing.T, target string) *relay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{listener: listener}
	t.Cleanup(r.cut)
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				_ = client.Close()
				continue
			}
			r.mu.Lock()
			r.conns = append(r.conns, client, server)
			r.mu.Unlock()
			go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
			go func() { _, _ = io.Copy(client, server); _ = client.Close() }()
		}
	}()
	return r
}

func (r *relay) cut() {
	_ = r.listener.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, conn := range r.conns {
		_ = conn.Close()
	}
}

type outage struct {
	client  apiClient
	runtime *Runtime
	token   string
	// down makes the database unreachable.
	down func()
	logs *bytes.Buffer
}

// newOutage serves requests with a time limit; settings are added to the URL of
// a PostgreSQL database.
func newOutage(t *testing.T, engine bootconfig.DatabaseEngine, limit time.Duration, settings ...string) *outage {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := testConfig("")
	cfg.Database = engineDatabase(t, engine)
	cfg.HTTP = bootconfig.HTTPConfig{RateLimitRPS: 100000, RateLimitBurst: 100000}
	o := &outage{logs: &bytes.Buffer{}}
	if engine == bootconfig.Postgres {
		parsed, err := url.Parse(cfg.Database.URL)
		if err != nil {
			t.Fatal(err)
		}
		r := newRelay(t, parsed.Host)
		parsed.Host = r.listener.Addr().String()
		parsed.RawQuery = strings.Join(append([]string{parsed.RawQuery}, settings...), "&")
		cfg.Database.URL = parsed.String()
		o.down = r.cut
	}
	runtime, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	if engine == bootconfig.SQLite {
		o.down = func() {
			// The pool lets go of its connection, and the directory is gone when
			// it opens the next one.
			conn, err := runtime.stores.DB.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			_ = conn.Close()
			dir := filepath.Dir(cfg.Database.Path)
			if err := os.Rename(dir, dir+"-away"); err != nil {
				t.Fatal(err)
			}
		}
	}
	serve := func(limit time.Duration) apiClient {
		cfg.HTTP.RequestTimeout = limit
		api, err := runtime.NewAPIServer(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = api.Shutdown(context.Background()) })
		return apiClient{t: t, handler: api.Handler(), calls: new(int)}
	}
	o.runtime = runtime
	// A sign-in is slow on a busy computer, so it has no short limit.
	o.client = serve(bootconfig.DefaultHTTPRequestTimeout)
	var login struct {
		Token string `json:"token"`
	}
	o.client.mustJSON(http.MethodPost, "/api/auth/login", "",
		map[string]string{"username": "admin", "password": "session-owner-secret-phrase"}, http.StatusOK, &login)
	o.token = login.Token
	o.client = serve(limit)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(o.logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return o
}

func (o *outage) get(ctx context.Context, path, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	o.client.handler.ServeHTTP(recorder, request)
	return recorder
}

// busy takes every connection of the pool until the returned function runs.
func (o *outage) busy(t *testing.T) (free func()) {
	t.Helper()
	db := o.runtime.stores.DB
	var release []func() error
	for range db.Stats().MaxOpenConnections {
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		release = append(release, conn.Close)
	}
	return func() {
		for _, f := range release {
			_ = f()
		}
	}
}

type errorBody struct{ Error, Code string }

func bodyOf(t *testing.T, recorder *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer %q: %v", recorder.Body, err)
	}
	return body
}

// A database that cannot be reached is a 503 to try again, a request at its
// time limit a 504, and a client that left is no error of the server
// (147.6). The sign-in check is the first to ask the database, so it answers
// like any handler.
func TestDatabaseOutageAnswers(t *testing.T) {
	const path = "/api/v1/managed/hosts"
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		t.Run("time limit", func(t *testing.T) {
			o := newOutage(t, engine, time.Second)
			free := o.busy(t)
			defer free()
			answer := o.get(context.Background(), path, o.token)
			if body := bodyOf(t, answer); answer.Code != http.StatusGatewayTimeout || body.Code != "timeout" {
				t.Errorf("answer = %d %+v, want 504 timeout", answer.Code, body)
			}
			if !strings.Contains(o.logs.String(), `"level":"ERROR"`) {
				t.Errorf("the cause is not in the log: %s", o.logs)
			}
		})
		t.Run("client left", func(t *testing.T) {
			o := newOutage(t, engine, bootconfig.DefaultHTTPRequestTimeout)
			free := o.busy(t)
			defer free()
			ctx, leave := context.WithCancelCause(context.Background())
			time.AfterFunc(50*time.Millisecond, func() { leave(errors.New("the client left")) })
			answer := o.get(ctx, path, o.token)
			if answer.Code != 499 {
				t.Errorf("status = %d, want 499", answer.Code)
			}
			if strings.Contains(o.logs.String(), `"level":"ERROR"`) {
				t.Errorf("a client that left is logged as an error: %s", o.logs)
			}
		})
		if engine == bootconfig.Postgres {
			// The database gives up on the lock long before the request ends (145.30).
			t.Run("waits for a lock", func(t *testing.T) {
				o := newOutage(t, engine, bootconfig.DefaultHTTPRequestTimeout, "lock_timeout=300ms")
				holder, err := o.runtime.stores.DB.BeginTx(context.Background(), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = holder.Rollback() }()
				if _, err := holder.ExecContext(context.Background(), `LOCK TABLE managed_hosts IN ACCESS EXCLUSIVE MODE`); err != nil {
					t.Fatal(err)
				}
				answer := o.get(context.Background(), path, o.token)
				if body := bodyOf(t, answer); answer.Code != http.StatusGatewayTimeout || body.Code != "timeout" || strings.Contains(body.Error, "lock") {
					t.Errorf("answer = %d %+v, want 504 timeout without the cause", answer.Code, body)
				}
				if !strings.Contains(o.logs.String(), "55P03") {
					t.Errorf("the cause is not in the log: %s", o.logs)
				}
			})
		}
		t.Run("not reachable", func(t *testing.T) {
			o := newOutage(t, engine, bootconfig.DefaultHTTPRequestTimeout)
			o.down()
			for range 2 {
				answer := o.get(context.Background(), path, o.token)
				if body := bodyOf(t, answer); answer.Code != http.StatusServiceUnavailable || body.Code != "database_unavailable" {
					t.Errorf("answer = %d %+v, want 503 database_unavailable; log: %s", answer.Code, body, o.logs)
				} else if lower := strings.ToLower(body.Error); strings.Contains(lower, "127.0.0.1") || strings.Contains(lower, "postgres") ||
					strings.Contains(lower, "sqlite") || strings.Contains(lower, "dial") || strings.Contains(lower, "file") {
					t.Errorf("the answer has a detail of the database: %q", body.Error)
				}
				if answer.Header().Get("Retry-After") == "" {
					t.Error("no Retry-After")
				}
			}
			if !strings.Contains(o.logs.String(), `"level":"ERROR"`) {
				t.Errorf("the cause is not in the log: %s", o.logs)
			}
			// The alerts count 5xx answers, so a dead database stays visible.
			metrics := o.get(context.Background(), "/metrics", "").Body.String()
			if want := `machinarchy_http_requests_total{method="GET",route="/api/v1/managed/hosts",status="503"} 2`; !strings.Contains(metrics, want) {
				t.Errorf("metrics lack %s", want)
			}
		})
	})
}
