package middleware

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestRecover(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	for _, tc := range []struct {
		name    string
		handler echo.HandlerFunc
		status  int // sent to the client; the request log always says 500
		cause   string
	}{
		{"text", func(echo.Context) error { panic("a-secret") }, 500, `"error":"panic: string"`},
		// Its own status and message must not reach the client.
		{"HTTP error", func(echo.Context) error { panic(echo.NewHTTPError(http.StatusTeapot, "a-secret")) }, 500, `"error":"panic: *echo.HTTPError"`},
		{"runtime error", func(echo.Context) error { return []error{}[len(t.Name())] }, 500, "index out of range"},
		{"after the answer began", func(c echo.Context) error { _ = c.String(http.StatusOK, "part"); panic("a-secret") }, 200, `"error":"panic: string"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			e := echo.New()
			e.Use(Logging(), Recover())
			e.GET("/", tc.handler)
			recorder := httptest.NewRecorder()
			e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
			if recorder.Code != tc.status {
				t.Errorf("status = %d, want %d", recorder.Code, tc.status)
			}
			text := logs.String()
			if strings.Count(text, `"level":"ERROR"`) != 1 || strings.Count(text, `"msg":"http request"`) != 1 ||
				!strings.Contains(text, tc.cause) || !strings.Contains(text, `"status":500`) {
				t.Errorf("log = %s, want one panic (%s) and one request with status 500", text, tc.cause)
			}
			if strings.Contains(text+recorder.Body.String(), "a-secret") {
				t.Error("the value of the panic is in the log or the answer")
			}
		})
	}
}

// http.ErrAbortHandler is how a handler asks net/http to drop the connection.
func TestRecoverLeavesAnAbortedRequestAlone(t *testing.T) {
	defer func() {
		if err, _ := recover().(error); !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want http.ErrAbortHandler", err)
		}
	}()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	_ = Recover()(func(echo.Context) error { panic(http.ErrAbortHandler) })(c)
}
