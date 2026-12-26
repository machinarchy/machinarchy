package middleware

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

// CORS returns middleware that configures Cross-Origin Resource Sharing (CORS)
// using the specified allowed origins.
func CORS(allowOrigins []string) echo.MiddlewareFunc {
	return middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     allowOrigins,
		AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
		AllowHeaders:     []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization, "Idempotency-Key", HeaderCode},
		ExposeHeaders:    []string{echo.HeaderRetryAfter, echo.HeaderXRequestID, "X-Next-Cursor"},
		AllowCredentials: true,
	})
}
