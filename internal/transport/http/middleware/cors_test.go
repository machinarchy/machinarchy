package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

func preflight(t *testing.T, origin, method string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	e.Use(middleware.CORS([]string{"https://console.example.test"}))
	e.PATCH("/hosts/:id/labels", func(c echo.Context) error { return c.NoContent(http.StatusOK) })

	req := httptest.NewRequest(http.MethodOptions, "/hosts/1/labels", nil)
	req.Header.Set(echo.HeaderOrigin, origin)
	req.Header.Set(echo.HeaderAccessControlRequestMethod, method)
	req.Header.Set(echo.HeaderAccessControlRequestHeaders, "authorization,content-type")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestCORSPreflightAllowsEveryMethodTheAPIUses(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec := preflight(t, "https://console.example.test", method)
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s preflight status = %d, want 204", method, rec.Code)
		}
		if !strings.Contains(rec.Header().Get(echo.HeaderAccessControlAllowMethods), method) {
			t.Errorf("%s preflight allow-methods = %q; browsers would block the call", method, rec.Header().Get(echo.HeaderAccessControlAllowMethods))
		}
	}
}

func TestCORSPreflightRejectsUnlistedOrigins(t *testing.T) {
	rec := preflight(t, "https://evil.example.test", http.MethodPatch)
	if got := rec.Header().Get(echo.HeaderAccessControlAllowOrigin); got != "" {
		t.Errorf("allow-origin = %q for an unlisted origin, want none", got)
	}
}

// A page on an allowed other origin sends Idempotency-Key when it starts a run,
// and Machinarchy-Code with a change that needs a fresh code;
// the preflight must allow that header or the browser blocks the call.
func TestCORSPreflightAllowsTheIdempotencyKeyHeader(t *testing.T) {
	e := echo.New()
	e.Use(middleware.CORS([]string{"https://console.example.test"}))
	e.POST("/runs", func(c echo.Context) error { return c.NoContent(http.StatusOK) })
	req := httptest.NewRequest(http.MethodOptions, "/runs", nil)
	req.Header.Set(echo.HeaderOrigin, "https://console.example.test")
	req.Header.Set(echo.HeaderAccessControlRequestMethod, http.MethodPost)
	req.Header.Set(echo.HeaderAccessControlRequestHeaders, "authorization,content-type,idempotency-key,machinarchy-code")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if allowed := strings.ToLower(rec.Header().Get(echo.HeaderAccessControlAllowHeaders)); !strings.Contains(allowed, "idempotency-key") || !strings.Contains(allowed, "machinarchy-code") {
		t.Errorf("allow-headers = %q; browsers would block Idempotency-Key or Machinarchy-Code", allowed)
	}
}

// A browser hides response headers from a page on another origin unless they
// are exposed.
func TestCORSExposesTheHeadersAClientNeeds(t *testing.T) {
	e := echo.New()
	e.Use(middleware.CORS([]string{"https://console.example.test"}))
	e.GET("/", func(c echo.Context) error { return c.NoContent(http.StatusTooManyRequests) })
	for origin, want := range map[string]string{"https://console.example.test": "Retry-After,X-Request-Id,X-Next-Cursor", "https://evil.example.test": ""} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(echo.HeaderOrigin, origin)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if got := rec.Header().Get(echo.HeaderAccessControlExposeHeaders); got != want {
			t.Errorf("exposed to %s = %q, want %q", origin, got, want)
		}
	}
}
