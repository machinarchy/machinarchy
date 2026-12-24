package bootstrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// A separate metrics address serves what the API port would serve, also the
// metrics of the components that are added after the server is built.
func TestSeparateMetricsListenerServesEveryMetric(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	free, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	_ = free.Close()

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
	runtime.metrics.MustRegister(prometheus.NewCounter(prometheus.CounterOpts{Name: "component_probe_total", Help: "test"}))

	onAPIPort, err := runtime.NewAPIServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = onAPIPort.Shutdown(context.Background()) })
	cfg.MetricsListenAddr = address
	separate, err := runtime.NewAPIServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- separate.StartWithReady("127.0.0.1:0", func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = separate.Shutdown(context.Background()); <-done })

	families := func(body string) []string {
		var names []string
		for line := range strings.SplitSeq(body, "\n") {
			// Labelled HTTP series appear only after a request was served.
			if rest, ok := strings.CutPrefix(line, "# TYPE "); ok && !strings.HasPrefix(rest, "machinarchy_http_") {
				names = append(names, strings.Fields(rest)[0])
			}
		}
		slices.Sort(names)
		return names
	}
	recorder := httptest.NewRecorder()
	onAPIPort.Handler().ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil))
	want := families(recorder.Body.String())

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	got := families(string(body))
	if !slices.Contains(want, "component_probe_total") || !slices.Equal(got, want) {
		t.Fatalf("metrics address serves %v, the API port %v", got, want)
	}
}
