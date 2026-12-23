package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/labstack/echo/v4"
	custommw "github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

func uiServer(files fstest.MapFS) *echo.Echo {
	e := echo.New()
	e.Use(custommw.SecurityHeaders(false))
	e.GET("/healthz", func(c echo.Context) error { return c.NoContent(http.StatusOK) })
	e.Group("/api").GET("/v1/version", func(c echo.Context) error { return c.String(http.StatusOK, "version") })
	registerUI(e, files)
	return e
}

func TestUIServesFilesAndFallsBackToTheIndex(t *testing.T) {
	server := uiServer(fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><title>ui</title>")},
		"assets/app-ab.js": {Data: []byte("export {}")},
		"favicon.svg":      {Data: []byte("<svg/>")},
	})
	for _, test := range []struct {
		path, body, cache string
		status            int
	}{
		{path: "/", status: 200, body: "<title>ui</title>", cache: "no-cache"},
		{path: "/hosts/abc", status: 200, body: "<title>ui</title>", cache: "no-cache"},
		{path: "/index.html", status: 200, body: "<title>ui</title>", cache: "no-cache"},
		{path: "/assets/app-ab.js", status: 200, body: "export {}", cache: "public, max-age=31536000, immutable"},
		{path: "/favicon.svg", status: 200, body: "<svg/>"},
		{path: "/assets/missing.js", status: 404},
		{path: "/assets/../../etc/passwd", status: 200, body: "<title>ui</title>", cache: "no-cache"},
		{path: "/api/v1/version", status: 200, body: "version"},
		{path: "/api/nothing", status: 404},
		{path: "/api", status: 404},
		{path: "/metrics", status: 404},
		{path: "/scalar/x", status: 404},
		{path: "/healthz/other", status: 404},
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.body) {
			t.Errorf("GET %s = %d %q, want %d containing %q", test.path, response.Code, response.Body, test.status, test.body)
		}
		if got := response.Header().Get("Cache-Control"); test.cache != "" && got != test.cache {
			t.Errorf("GET %s Cache-Control = %q, want %q", test.path, got, test.cache)
		}
	}
}

func TestUIHasItsOwnContentSecurityPolicyAndTheAPIKeepsIts(t *testing.T) {
	server := uiServer(fstest.MapFS{"index.html": {Data: []byte("ui")}})
	for path, want := range map[string]string{
		"/hosts":          uiContentSecurityPolicy,
		"/api/v1/version": custommw.DefaultContentSecurityPolicy,
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if got := response.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("%s policy = %q, want %q", path, got, want)
		}
	}
	if strings.Contains(uiContentSecurityPolicy, "unsafe") {
		t.Error("the UI policy allows unsafe content")
	}
}

func TestNoUIIsServedWhenItWasNotBuilt(t *testing.T) {
	response := httptest.NewRecorder()
	uiServer(fstest.MapFS{".gitkeep": {}}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("GET / = %d, want 404", response.Code)
	}
}

// A phone takes its home screen icon from these files (123.1).
func TestUIServesTheHomeScreenIcon(t *testing.T) {
	server := uiServer(fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>ui</title>")},
		"manifest.json":        {Data: []byte(`{"name":"Machinarchy"}`)},
		"apple-touch-icon.png": {Data: []byte("png bytes")},
	})
	for path, want := range map[string]struct{ contentType, body string }{
		"/manifest.json":        {contentType: "application/json", body: `"name":"Machinarchy"`},
		"/apple-touch-icon.png": {contentType: "image/png", body: "png bytes"},
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), want.body) {
			t.Errorf("GET %s = %d %q, want the file", path, response.Code, response.Body)
		}
		if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, want.contentType) {
			t.Errorf("GET %s Content-Type = %q, want %q", path, got, want.contentType)
		}
	}
	// Without this directive default-src 'none' blocks the manifest.
	if !strings.Contains(uiContentSecurityPolicy, "; manifest-src 'self';") {
		t.Errorf("policy %q does not allow a manifest of this origin only", uiContentSecurityPolicy)
	}
}
