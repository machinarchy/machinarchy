package middleware

import (
	"time"

	"github.com/labstack/echo/v4"
)

// SetDenialClock replaces the auditor's clock in tests.
func SetDenialClock(a *DenialAuditor, now func() time.Time) { a.now = now }

// SetTokenClock replaces the token auditor's clock in tests.
func SetTokenClock(a *TokenAuditor, now func() time.Time) { a.now = now }

// MarkCookieAuth does what JWTAuth does for a session cookie.
func MarkCookieAuth(c echo.Context) { c.Set(cookieAuthKey, true) }
