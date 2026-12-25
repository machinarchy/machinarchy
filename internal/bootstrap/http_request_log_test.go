package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	httpserver "github.com/machinarchy/machinarchy/internal/transport/http"
)

const panicSecret = "value-of-the-panic"

// panickingCheck makes GET /healthz/ready panic on a fully wired server.
type panickingCheck struct{}

func (panickingCheck) ReadinessName() string                { return "panicking" }
func (panickingCheck) CheckReadiness(context.Context) error { panic(errors.New(panicSecret)) }

// unreadBody fails the test when the server reads from it.
type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("a body declared over the limit was read")
	return 0, io.EOF
}

// A request that panics or is over the body limit is logged and counted once,
// and its answer has a request ID and the security headers, like any other.
func TestFailedRequestsAreLoggedAndCounted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := testConfig(newDBPath(t))
	runtime, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	api, err := runtime.NewAPIServer(ctx, cfg, panickingCheck{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Shutdown(context.Background()) })
	operations, err := httpserver.NewOperationsServer(runtime.stores, bootconfig.Config{}, panickingCheck{})
	if err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	overLimit := httptest.NewRequest(http.MethodPost, "/api/auth/login", unreadBody{t})
	overLimit.ContentLength = bootconfig.DefaultMaxBodyBytes + 1
	overLimit.Header.Set("Content-Type", "application/json")
	overLimit.Header.Set("Origin", bootconfig.DevelopmentCORSOrigins[0])

	for _, tc := range []struct {
		name    string
		handler http.Handler
		request *http.Request
		status  int
		body    string
		panics  int
		metrics bool
	}{
		{"API server, panic", api.Handler(), httptest.NewRequest(http.MethodGet, "/healthz/ready", nil),
			http.StatusInternalServerError, `{"error":"request failed","code":"internal"}`, 1, true},
		{"API server, body over the limit", api.Handler(), overLimit,
			http.StatusRequestEntityTooLarge, `"code":"invalid_request"`, 0, true},
		{"operations server, panic", operations.Handler(), httptest.NewRequest(http.MethodGet, "/healthz/ready", nil),
			http.StatusInternalServerError, `{"error":"request failed","code":"internal"}`, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			recorder := httptest.NewRecorder()
			tc.handler.ServeHTTP(recorder, tc.request)

			if recorder.Code != tc.status || !strings.Contains(recorder.Body.String(), tc.body) {
				t.Errorf("answer = %d %s, want %d with %s", recorder.Code, recorder.Body, tc.status, tc.body)
			}
			requestID := recorder.Header().Get("X-Request-ID")
			if requestID == "" {
				t.Error("the answer has no request ID")
			}
			for _, name := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy"} {
				if recorder.Header().Get(name) == "" {
					t.Errorf("the answer has no %s header", name)
				}
			}
			if tc.request.Header.Get("Origin") != "" && recorder.Header().Get("Access-Control-Allow-Origin") == "" {
				t.Error("the web console cannot read the answer: no CORS header")
			}

			requests, panics := 0, 0
			for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
				var entry struct {
					Level, Msg, Route, Error, Stack string
					Status                          int
					RequestID                       string `json:"request_id"`
				}
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatalf("log line %q: %v", line, err)
				}
				switch {
				case entry.Msg == "http request":
					requests++
					if entry.Status != tc.status || entry.Route != tc.request.URL.Path || entry.RequestID != requestID {
						t.Errorf("request log = %s, want status %d and request ID %s", line, tc.status, requestID)
					}
				case entry.Level == "ERROR":
					panics++
					if entry.Error == "" || !strings.Contains(entry.Stack, "panickingCheck") || entry.RequestID != requestID {
						t.Errorf("panic log = %s, want the error, the stack and request ID %s", line, requestID)
					}
				}
			}
			if requests != 1 || panics != tc.panics {
				t.Errorf("logged %d requests and %d panics, want 1 and %d", requests, panics, tc.panics)
			}
			if strings.Contains(logs.String(), panicSecret) || strings.Contains(recorder.Body.String(), panicSecret) {
				t.Error("the value of the panic is in the log or the answer")
			}

			if tc.metrics {
				metrics := httptest.NewRecorder()
				tc.handler.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
				want := fmt.Sprintf("machinarchy_http_requests_total{method=%q,route=%q,status=\"%d\"} 1\n",
					tc.request.Method, tc.request.URL.Path, tc.status)
				if !strings.Contains(metrics.Body.String(), want) {
					t.Errorf("the metrics lack %s", want)
				}
			}
		})
	}
}
