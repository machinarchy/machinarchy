package httperr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func serve(t *testing.T, e *echo.Echo, method, path string) (int, Body) {
	t.Helper()
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	var body Body
	_ = json.Unmarshal(recorder.Body.Bytes(), &body)
	return recorder.Code, body
}

// TestOneErrorShape covers AUDIT X-07: handler errors, mapped domain errors and
// the framework's own errors all produce {"error", "code"}.
func TestOneErrorShape(t *testing.T) {
	granted := time.Date(2026, 6, 14, 10, 0, 0, 0, time.UTC)
	onePerson := &domain.OnePersonError{From: granted.Add(domain.OnePersonWait),
		Grants: []domain.MemberGrant{{Username: "ben", GrantedByName: "anna", GrantedAt: granted}}}
	e := echo.New()
	e.HTTPErrorHandler = Handler
	e.GET("/mapped", func(c echo.Context) error {
		return FromError(c, fmt.Errorf("wrapped: %w", resource.ErrConflict))
	})
	e.GET("/input", func(c echo.Context) error {
		return FromError(c, fmt.Errorf("%w: name is too long", domain.ErrInvalidInput))
	})
	e.GET("/two", func(c echo.Context) error {
		return FromError(c, fmt.Errorf("%w: web-01", resource.ErrAgentOnTwoMachines))
	})
	e.GET("/policy", func(c echo.Context) error {
		return FromError(c, fmt.Errorf("%w: program \"rm\" is not on the allowed list", domain.ErrExecutionNotAllowed))
	})
	e.GET("/busy", func(c echo.Context) error {
		return FromError(c, fmt.Errorf("config plan creation: %w: %w", domain.ErrBusy, errors.New("deadlock detected")))
	})
	e.GET("/one-person", func(c echo.Context) error { return FromError(c, onePerson) })
	e.GET("/unknown", func(c echo.Context) error { return FromError(c, errors.New("db password=hunter2")) })
	e.GET("/escaped", func(echo.Context) error { return errors.New("boom") })

	for _, tc := range []struct {
		path, code, message string
		status              int
	}{
		{"/mapped", CodeConflict, "resource revision conflict", http.StatusConflict},
		{"/input", CodeInvalidRequest, "invalid input: name is too long", http.StatusBadRequest},
		{"/two", CodeAgentOnTwoMachines, "two machines say that they are one host: web-01", http.StatusConflict},
		{"/policy", CodeExecutionNotAllowed, `command execution is not permitted: program "rm" is not on the allowed list`, http.StatusForbidden},
		{"/busy", CodeUnavailable, domain.ErrBusy.Error(), http.StatusServiceUnavailable},
		{"/one-person", CodePermissionDenied, "you and the person who asked count as one person for now: anna set up ben on 2026-06-14. " +
			"Another owner can approve this; you can from 2026-06-21 10:00 UTC", http.StatusForbidden},
		{"/unknown", CodeInternal, "request failed", http.StatusInternalServerError}, // never leaks detail
		{"/escaped", CodeInternal, "request failed", http.StatusInternalServerError},
		{"/no-such-route", CodeNotFound, "Not Found", http.StatusNotFound},
	} {
		status, body := serve(t, e, http.MethodGet, tc.path)
		if status != tc.status || body.Code != tc.code || body.Error != tc.message {
			t.Errorf("%s = %d %+v, want %d %s %q", tc.path, status, body, tc.status, tc.code, tc.message)
		}
	}
	if status, body := serve(t, e, http.MethodPost, "/mapped"); status != http.StatusMethodNotAllowed || body.Code != CodeInvalidRequest {
		t.Errorf("method not allowed = %d %+v", status, body)
	}
}

// TestUnexpectedErrorsAreLogged (AUDIT/20 F20-06): an unknown error becomes
// a generic 500 for the client, and its cause is logged with the request ID,
// so an operator can find out what failed.
func TestUnexpectedErrorsAreLogged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	e := echo.New()
	e.GET("/boom", func(c echo.Context) error {
		c.Response().Header().Set(echo.HeaderXRequestID, "req-123")
		return FromError(c, errors.New("begin Operation creation: context deadline exceeded"))
	})
	status, body := serve(t, e, http.MethodGet, "/boom")
	if status != http.StatusInternalServerError || body.Error != "request failed" {
		t.Fatalf("response = %d %+v", status, body)
	}
	line := logs.String()
	for _, want := range []string{`"error":"begin Operation creation: context deadline exceeded"`, `"request_id":"req-123"`, `"route":"/boom"`} {
		if !strings.Contains(line, want) {
			t.Errorf("log %q lacks %s", line, want)
		}
	}
}

// TestInvalidResourceSaysWhichValueIsWrong: the reason the domain wrote is
// shown; a wrap that carries another error, a control character or too much
// text keeps the generic message and never repeats the cause.
func TestInvalidResourceSaysWhichValueIsWrong(t *testing.T) {
	const secret = "s3cr3t-marker-value"
	e := echo.New()
	e.HTTPErrorHandler = Handler
	cases := map[string]error{
		"/trust":   fmt.Errorf("create host: %w: Host trust value is invalid", resource.ErrInvalidResource),
		"/joined":  fmt.Errorf("%w: access profile ID: %w", resource.ErrInvalidResource, errors.New("pq: password="+secret)),
		"/control": fmt.Errorf("%w: bad\nvalue %s", resource.ErrInvalidResource, secret),
		"/long":    fmt.Errorf("%w: %s", resource.ErrInvalidResource, strings.Repeat(secret, 40)),
		"/bare":    resource.ErrInvalidResource,
	}
	for path, err := range cases {
		e.GET(path, func(c echo.Context) error { return FromError(c, err) })
	}
	for path, want := range map[string]string{
		"/trust":   "Host trust value is invalid",
		"/joined":  "invalid resource request",
		"/control": "invalid resource request",
		"/long":    "invalid resource request",
		"/bare":    "invalid resource request",
	} {
		status, body := serve(t, e, http.MethodGet, path)
		if status != http.StatusBadRequest || body.Code != CodeInvalidRequest || body.Error != want {
			t.Errorf("%s = %d %+v, want 400 invalid_request %q", path, status, body, want)
		}
		if strings.Contains(body.Error, secret) {
			t.Errorf("%s repeats the secret: %q", path, body.Error)
		}
	}
}
