package middleware

import (
	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// HeaderCode carries a fresh code of the authenticator app for the one request
// it comes with (ADR-123 §5).
const HeaderCode = "Machinarchy-Code"

// FreshCode hands the code of the request to the services, which decide whether
// they need one. A service that finds none refuses, so a route without this
// middleware stays closed. API tokens have no codes. Place it after JWTAuth.
func FreshCode() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			code := c.Request().Header.Get(HeaderCode)
			if principal, ok := Principal(c); ok && principal.APITokenID == 0 && code != "" {
				c.SetRequest(c.Request().WithContext(domain.WithFreshCode(c.Request().Context(), code)))
			}
			return next(c)
		}
	}
}
