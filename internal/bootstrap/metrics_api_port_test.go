package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// /metrics needs no sign-in, so the API port of a production server serves it
// only when the settings say so, and the start says that it does not.
func TestMetricsOnTheAPIPort(t *testing.T) {
	const warning = "/metrics is not served"
	for _, tc := range []struct {
		name        string
		environment bootconfig.Environment
		address     string
		served      bool
		warned      bool
	}{
		{"production without the address", bootconfig.Production, "", false, true},
		{"production with its own address", bootconfig.Production, "127.0.0.1:0", false, false},
		{"production that asks for it", bootconfig.Production, "api", true, false},
		{"development without the address", bootconfig.Development, "", true, false},
		{"development with its own address", bootconfig.Development, "127.0.0.1:0", false, false},
		{"development that asks for it", bootconfig.Development, "api", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			cfg := bootconfig.Config{
				ListenAddr: "127.0.0.1:0", Environment: bootconfig.Development,
				SessionSigningKey: sessionKeyA, SessionTTL: time.Hour,
				EncryptionSecret: "session-encryption-secret-0123456789abcdef",
				ShutdownTimeout:  10 * time.Second,
				Database:         bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: newDBPath(t), ConnectTimeout: time.Second, MaxOpenConns: 1, MaxIdleConns: 1},
				BootstrapAdmin:   bootconfig.BootstrapAdminConfig{Username: "admin", Email: "admin@example.test", Password: "session-owner-secret-phrase"},
			}
			runtime, err := Open(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = runtime.Close() })

			var logs bytes.Buffer
			before := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(before) })
			cfg.Environment, cfg.MetricsListenAddr = tc.environment, tc.address
			cfg.HTTP.CORSAllowedOrigins = []string{"https://console.example.test"}
			server, err := runtime.NewAPIServer(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = server.Shutdown(context.Background()) })

			if warned := strings.Contains(logs.String(), warning); warned != tc.warned {
				t.Errorf("the start warned = %v, want %v:\n%s", warned, tc.warned, logs.String())
			}
			if tc.warned && (!strings.Contains(logs.String(), `"level":"WARN"`) || !strings.Contains(logs.String(), "MACHINARCHY_METRICS_LISTEN_ADDR")) {
				t.Errorf("the warning does not name the setting:\n%s", logs.String())
			}
			for _, path := range []string{"/metrics", "/metrics/", "//metrics", "/metrics?x=1"} {
				for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
					recorder := httptest.NewRecorder()
					server.Handler().ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, method, "http://api.test"+path, nil))
					exposed := strings.Contains(recorder.Body.String(), "machinarchy_db_connections")
					if want := tc.served && method == http.MethodGet && strings.TrimSuffix(path, "?x=1") == "/metrics"; exposed != want {
						t.Errorf("%s %s exposed metrics = %v (%d), want %v", method, path, exposed, recorder.Code, want)
					}
					if path == "/metrics" && method == http.MethodGet && !tc.served && recorder.Code != http.StatusNotFound {
						t.Errorf("GET /metrics = %d, want 404", recorder.Code)
					}
				}
			}
		})
	}
}
