package middleware_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

func TestSameOrigin(t *testing.T) {
	const console = "https://console.example.com"
	headers := func(pairs ...string) http.Header {
		h := http.Header{}
		for i := 0; i < len(pairs); i += 2 {
			h.Set(pairs[i], pairs[i+1])
		}
		return h
	}
	for name, tc := range map[string]struct {
		method       string
		headers      http.Header
		requireHTTPS bool
		tls          bool
		want         int
	}{
		"fetch metadata same-origin":        {method: "POST", headers: headers("Sec-Fetch-Site", "same-origin"), want: 204},
		"own origin, direct":                {method: "POST", headers: headers("Origin", "http://api.example.com"), want: 204},
		"own origin over TLS":               {method: "POST", headers: headers("Origin", "https://api.example.com"), tls: true, want: 204},
		"own origin behind a TLS proxy":     {method: "POST", headers: headers("Origin", "https://api.example.com"), requireHTTPS: true, want: 204},
		"configured origin behind a proxy":  {method: "POST", headers: headers("Origin", console, "Sec-Fetch-Site", "same-site"), requireHTTPS: true, want: 204},
		"configured origin, other case":     {method: "DELETE", headers: headers("Origin", "https://Console.example.com"), want: 204},
		"sibling subdomain":                 {method: "POST", headers: headers("Origin", "https://evil.example.com", "Sec-Fetch-Site", "same-site"), want: 403},
		"cross-site":                        {method: "POST", headers: headers("Origin", "https://evil.test", "Sec-Fetch-Site", "cross-site"), want: 403},
		"no origin at all":                  {method: "POST", headers: headers(), want: 403},
		"opaque origin":                     {method: "POST", headers: headers("Origin", "null"), want: 403},
		"own host, other port":              {method: "POST", headers: headers("Origin", "http://api.example.com:8081"), want: 403},
		"own host as a prefix":              {method: "POST", headers: headers("Origin", "https://api.example.com.evil.test"), want: 403},
		"configured host, other scheme":     {method: "POST", headers: headers("Origin", "http://console.example.com"), want: 403},
		"plain http where cookie is secure": {method: "POST", headers: headers("Origin", "http://api.example.com"), requireHTTPS: true, want: 403},
		"plain http against TLS":            {method: "POST", headers: headers("Origin", "http://api.example.com"), tls: true, want: 403},
		"forwarded host is not believed":    {method: "POST", headers: headers("Origin", "https://evil.test", "X-Forwarded-Host", "evil.test"), want: 403},
		"PUT":                               {method: "PUT", headers: headers(), want: 403},
		"PATCH":                             {method: "PATCH", headers: headers(), want: 403},
		"DELETE":                            {method: "DELETE", headers: headers(), want: 403},
		"GET":                               {method: "GET", headers: headers("Origin", "https://evil.test"), want: 204},
		"HEAD":                              {method: "HEAD", headers: headers("Origin", "https://evil.test"), want: 204},
	} {
		t.Run(name, func(t *testing.T) {
			e := echo.New()
			// What JWTAuth sets for a session cookie.
			e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
				return func(c echo.Context) error {
					middleware.MarkCookieAuth(c)
					return next(c)
				}
			}, middleware.SameOrigin([]string{console}, tc.requireHTTPS))
			e.Any("/", func(c echo.Context) error { return c.NoContent(http.StatusNoContent) })
			request := httptest.NewRequest(tc.method, "/", nil)
			request.Host = "api.example.com"
			request.Header = tc.headers
			if tc.tls {
				request.TLS = &tls.ConnectionState{}
			}
			recorder := httptest.NewRecorder()
			e.ServeHTTP(recorder, request)
			if recorder.Code != tc.want {
				t.Fatalf("status = %d %s, want %d", recorder.Code, recorder.Body, tc.want)
			}
		})
	}
}

// Only the cookie is attached by the browser: a request without it, such as a
// bearer one, needs no Origin.
func TestSameOriginExemptsRequestsWithoutTheCookie(t *testing.T) {
	e := echo.New()
	e.POST("/", func(c echo.Context) error { return c.NoContent(http.StatusNoContent) }, middleware.SameOrigin(nil, true))
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
}
