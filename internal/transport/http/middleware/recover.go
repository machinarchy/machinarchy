package middleware

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"runtime/debug"

	"github.com/labstack/echo/v4"
)

// errPanicked is what the middleware outside Recover sees of a panic: a
// failure that httperr.Handler answers with a 500 without detail.
var errPanicked = errors.New("request handler panicked")

// Recover returns middleware that turns a panic into an error, so the request
// is answered, logged and counted like any other that failed. It must run
// inside the middleware that does the logging and the counting.
//
// The value of a panic can quote the request, so only its type is logged,
// except for the runtime's own errors.
func Recover() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) (err error) {
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				if recovered == http.ErrAbortHandler { //nolint:errorlint // net/http compares the value itself
					panic(recovered)
				}
				cause := fmt.Sprintf("%T", recovered)
				if own, ok := recovered.(runtime.Error); ok {
					cause = own.Error()
				}
				slog.ErrorContext(c.Request().Context(), "http request panicked",
					"request_id", c.Response().Header().Get(echo.HeaderXRequestID), "method", c.Request().Method,
					"route", c.Path(), "error", "panic: "+cause, "stack", string(debug.Stack()))
				err = errPanicked
			}()
			return next(c)
		}
	}
}
