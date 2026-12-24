package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// A1: an HTTP method is any token the caller likes. One that is not standard
// is counted, logged and traced as "other", so it cannot fill the memory.
func TestInventedHTTPMethodsAreCountedAsOther(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(previousProvider) })

	s := startSessionServer(t, newDBPath(t), sessionKeyA)

	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	serve := func(method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		request.Method = method
		recorder := httptest.NewRecorder()
		s.client.handler.ServeHTTP(recorder, request)
		return recorder
	}
	series := func() (count int, body string) {
		body = serve(http.MethodGet, "/metrics").Body.String()
		for line := range strings.SplitSeq(body, "\n") {
			if strings.HasPrefix(line, "machinarchy_http_requests_total{") {
				count++
			}
		}
		return count, body
	}

	// A request ID is 32 random letters and digits, so only a marker with a
	// hyphen cannot appear in one by chance.
	long := strings.Repeat("LONG-", 13<<10)
	for _, path := range []string{"/", "/healthz", "/no/such/page", "/api/v1/me"} {
		before, _ := series()
		for i := range 500 {
			serve(fmt.Sprintf("INVENTED-%d", i), path)
		}
		serve(long, path)
		serve("get", path) // methods are case-sensitive: this one is not GET
		after, body := series()
		// The general rate limit of /api answers some of them with 429.
		limit := 1
		if strings.HasPrefix(path, "/api/") {
			limit = 2
		}
		if added := after - before; added > limit {
			t.Errorf("%s: invented methods added %d series, want at most %d", path, added, limit)
		}
		if strings.Contains(body, "INVENTED-") || strings.Contains(body, "LONG-") || strings.Contains(body, `method="get"`) {
			t.Errorf("%s: an invented method is a label value", path)
		}
	}

	if _, body := series(); !strings.Contains(body, `method="other"`) {
		t.Error("invented methods are not counted as other")
	}
	if text := logs.String(); !strings.Contains(text, `"method":"other"`) || strings.Contains(text, "INVENTED-") || strings.Contains(text, "LONG-") {
		t.Error("the request log does not name an invented method as other")
	}
	ended := spans.Ended()
	if len(ended) == 0 {
		t.Fatal("no spans were recorded")
	}
	for _, span := range ended {
		for _, attribute := range span.Attributes() {
			if value := attribute.Value.String(); strings.Contains(value, "INVENTED-") || strings.Contains(value, "LONG-") {
				t.Fatalf("span attribute %s holds an invented method", attribute.Key)
			}
		}
		if strings.Contains(span.Name(), "INVENTED-") || strings.Contains(span.Name(), "LONG-") {
			t.Fatal("a span name holds an invented method")
		}
	}

	// A standard method is still itself.
	serve(http.MethodDelete, "/healthz")
	if _, body := series(); !strings.Contains(body, `method="DELETE"`) {
		t.Error("a standard method lost its name")
	}
}
