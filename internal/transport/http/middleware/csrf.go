package middleware

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

const cookieAuthKey = "auth_via_cookie"

// SameOrigin refuses a state-changing request authenticated by the session
// cookie unless a browser says it comes from this API's own origin or from
// one of allowedOrigins. The browser attaches the cookie by itself, so
// without this a page on a sibling subdomain could act as the signed-in user
// (SameSite=Lax does not stop it). Bearer credentials are never attached
// automatically and are exempt. requireHTTPS refuses a plain-http page of the
// same host; set it where the cookie is Secure.
//
// It runs after JWTAuth, and after DenialAuditor so that refusals are audited.
func SameOrigin(allowedOrigins []string, requireHTTPS bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			request := c.Request()
			switch request.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				return next(c)
			}
			if viaCookie, _ := c.Get(cookieAuthKey).(bool); !viaCookie || sameOrigin(request, allowedOrigins, requireHTTPS) {
				return next(c)
			}
			markDenied(c, DeniedCrossOrigin)
			return httperr.Status(c, http.StatusForbidden, "cross-origin request refused")
		}
	}
}

// SameOriginUnlessBearer is SameOrigin for a route that runs without JWTAuth
// and acts on the session cookie, such as logout. Every request without a
// bearer token must come from an allowed origin, also one that carries no
// cookie: SameSite keeps the cookie off a cross-site request, but the answer
// to it could still clear the cookie.
func SameOriginUnlessBearer(allowedOrigins []string, requireHTTPS bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if BearerToken(c) != "" || sameOrigin(c.Request(), allowedOrigins, requireHTTPS) {
				return next(c)
			}
			return httperr.Status(c, http.StatusForbidden, "cross-origin request refused")
		}
	}
}

func sameOrigin(request *http.Request, allowedOrigins []string, requireHTTPS bool) bool {
	// Set by the browser; a page cannot change it.
	if request.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return true
	}
	origin := request.Header.Get(echo.HeaderOrigin)
	if slices.ContainsFunc(allowedOrigins, func(allowed string) bool { return strings.EqualFold(allowed, origin) }) {
		return true
	}
	parsed, err := url.Parse(origin)
	// An absent or opaque ("null") origin has no host.
	if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Host, request.Host) {
		return false
	}
	return parsed.Scheme == "https" || (parsed.Scheme == "http" && !requireHTTPS && request.TLS == nil)
}
