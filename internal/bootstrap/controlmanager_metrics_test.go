package bootstrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

func request(t *testing.T, method, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

// The whole Control Manager serves /metrics and profiles where the settings
// say, as the API does (145.19). Its own port has served /metrics from the
// start and keeps doing so when no address is set.
func TestControlManagerServesMetricsWhereTheSettingsSay(t *testing.T) {
	const metric = "machinarchy_controlmanager_queue_depth"
	for _, tc := range []struct {
		name        string
		environment bootconfig.Environment
		own         bool   // an address of its own
		setting     string // the value otherwise
		pprof       bool
	}{
		{name: "production, not set", environment: bootconfig.Production},
		{name: "development, not set", environment: bootconfig.Development},
		{name: "its own port asked for", environment: bootconfig.Production, setting: bootconfig.MetricsOnAPIPort},
		{name: "an address", environment: bootconfig.Production, own: true},
		{name: "an address, with profiles", environment: bootconfig.Production, own: true, pprof: true},
		// The settings refuse this at the start; the server must not serve them either.
		{name: "profiles without an address", environment: bootconfig.Production, pprof: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			main, metrics := freeAddress(t), freeAddress(t)
			cfg := bootconfig.Config{ListenAddr: main, Environment: tc.environment, ShutdownTimeout: 10 * time.Second,
				MetricsListenAddr: tc.setting, PprofEnabled: tc.pprof,
				Database: engineDatabase(t, bootconfig.SQLite), EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes"}
			if tc.own {
				cfg.MetricsListenAddr = metrics
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- RunControlManager(ctx, cfg) }()
			t.Cleanup(func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("RunControlManager() = %v", err)
				}
			})
			for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if code, _ := request(t, http.MethodGet, "http://"+main+"/healthz/ready"); code == http.StatusOK {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the Control Manager did not become ready")
				}
			}

			code, body := request(t, http.MethodGet, "http://"+main+"/metrics")
			if served := code == http.StatusOK && strings.Contains(body, metric); served == tc.own {
				t.Errorf("its own port serves /metrics = %v (%d), want %v", served, code, !tc.own)
			}
			if tc.own && code != http.StatusNotFound {
				t.Errorf("GET /metrics on its own port = %d, want 404", code)
			}
			for _, path := range []string{"/metrics/", "//metrics"} {
				if _, body := request(t, http.MethodGet, "http://"+main+path); tc.own && strings.Contains(body, metric) {
					t.Errorf("its own port serves the metrics at %s", path)
				}
			}
			for _, path := range []string{"/debug/pprof/", "/debug/pprof/cmdline", "/debug/pprof/heap"} {
				if code, _ := request(t, http.MethodGet, "http://"+main+path); code != http.StatusNotFound {
					t.Errorf("GET %s on its own port = %d, want 404", path, code)
				}
			}

			code, body = request(t, http.MethodGet, "http://"+metrics+"/metrics")
			if served := code == http.StatusOK && strings.Contains(body, metric); served != tc.own {
				t.Errorf("the metrics address serves /metrics = %v (%d), want %v", served, code, tc.own)
			}
			if !tc.own {
				if code != 0 {
					t.Errorf("something listens on an address that is not set (%d)", code)
				}
				return
			}
			want := http.StatusNotFound
			if tc.pprof {
				want = http.StatusOK
			}
			if code, _ := request(t, http.MethodGet, "http://"+metrics+"/debug/pprof/"); code != want {
				t.Errorf("GET /debug/pprof/ on the metrics address = %d, want %d", code, want)
			}
			if code, _ := request(t, http.MethodPost, "http://"+metrics+"/metrics"); code == http.StatusOK {
				t.Error("the metrics address accepts POST")
			}
			if code, _ := request(t, http.MethodGet, "http://"+metrics+"/healthz/ready"); code != http.StatusNotFound {
				t.Errorf("GET /healthz/ready on the metrics address = %d, want 404", code)
			}
		})
	}
}
