package httperr

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type postgresError string

func (e postgresError) Error() string {
	return "FATAL: user=app host=10.0.0.5 (SQLSTATE " + string(e) + ")"
}
func (e postgresError) SQLState() string { return string(e) }

type sqliteError int

func (e sqliteError) Error() string { return "unable to open /var/lib/machinarchy.db" }
func (e sqliteError) Code() int     { return int(e) }

func TestDatabaseErrorsAndTimeLimits(t *testing.T) {
	alive := context.Background()
	left, leave := context.WithCancel(alive)
	leave()
	late, cancel := context.WithTimeout(alive, 0)
	defer cancel()
	connect := fmt.Errorf("begin: %w: %w", domain.ErrDatabaseUnavailable, context.DeadlineExceeded)
	agentLate := Map(context.DeadlineExceeded, http.StatusGatewayTimeout, "the agent did not answer in time")
	for name, tc := range map[string]struct {
		ctx    context.Context
		err    error
		status int
		code   string
		level  string
	}{
		"no connection":                    {alive, connect, 503, CodeDatabaseUnavailable, "ERROR"},
		"no connection, client left":       {left, connect, 503, CodeDatabaseUnavailable, "ERROR"},
		"lost connection":                  {alive, fmt.Errorf("read: %w: %w", domain.ErrDatabaseConnectionLost, io.EOF), 503, CodeDatabaseUnavailable, "ERROR"},
		"broken connection":                {alive, fmt.Errorf("read: %w", driver.ErrBadConn), 503, CodeDatabaseUnavailable, "ERROR"},
		"PostgreSQL stops":                 {alive, postgresError("57P01"), 503, CodeDatabaseUnavailable, "ERROR"},
		"PostgreSQL starts":                {alive, postgresError("57P03"), 503, CodeDatabaseUnavailable, "ERROR"},
		"PostgreSQL is full":               {alive, postgresError("53300"), 503, CodeDatabaseUnavailable, "ERROR"},
		"PostgreSQL connection failure":    {alive, postgresError("08006"), 503, CodeDatabaseUnavailable, "ERROR"},
		"SQLite file cannot be opened":     {alive, sqliteError(14 | 2<<8), 503, CodeDatabaseUnavailable, "ERROR"},
		"PostgreSQL statement limit":       {alive, postgresError("57014"), 504, CodeTimeout, "ERROR"},
		"PostgreSQL lock limit":            {alive, postgresError("55P03"), 504, CodeTimeout, "ERROR"},
		"PostgreSQL idle transaction":      {alive, postgresError("25P03"), 504, CodeTimeout, "ERROR"},
		"SQLite locked":                    {alive, sqliteError(5), 504, CodeTimeout, "ERROR"},
		"time limit":                       {alive, fmt.Errorf("list: %w", context.DeadlineExceeded), 504, CodeTimeout, "ERROR"},
		"request over, transaction undone": {late, errors.New("sql: transaction has already been committed or rolled back"), 504, CodeTimeout, "ERROR"},
		"client left":                      {left, errors.New("sql: transaction has already been committed or rolled back"), 499, CodeClientClosed, "INFO"},
		"cancelled by the server itself":   {alive, context.Canceled, 500, CodeInternal, "ERROR"},
		"wrong password of the database":   {alive, postgresError("28P01"), 500, CodeInternal, "ERROR"},
		"SQLite file is damaged":           {alive, sqliteError(11), 500, CodeInternal, "ERROR"},
		"a known error stays, late or not": {late, resource.ErrConflict, 409, CodeConflict, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			defer slog.SetDefault(previous)
			for _, answer := range []func(echo.Context) error{
				func(c echo.Context) error { return FromError(c, tc.err) },
				func(c echo.Context) error { return Unexpected(c, tc.err, "unable to validate authorization") },
			} {
				logs.Reset()
				recorder := httptest.NewRecorder()
				c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx), recorder)
				if err := answer(c); err != nil {
					t.Fatal(err)
				}
				var body Body
				if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if recorder.Code != tc.status || body.Code != tc.code {
					t.Errorf("answer = %d %+v, want %d %s", recorder.Code, body, tc.status, tc.code)
				}
				if got := recorder.Header().Get("Retry-After") != ""; got != (tc.status == 503) {
					t.Errorf("Retry-After = %q with %d", recorder.Header().Get("Retry-After"), recorder.Code)
				}
				for _, detail := range []string{"10.0.0.5", "SQLSTATE", "/var/lib", "sql:"} {
					if strings.Contains(body.Error, detail) {
						t.Errorf("answer %q has the detail %q", body.Error, detail)
					}
				}
				if tc.level == "" {
					break // only FromError knows the mapping
				}
				if !strings.Contains(logs.String(), `"level":"`+tc.level+`"`) || !strings.Contains(logs.String(), `"error":`) {
					t.Errorf("log = %q, want the cause at %s", logs.String(), tc.level)
				}
			}
		})
	}

	// Whether a change was stored before the connection broke is not known, so
	// its answer does not invite to send it again. Without a connection it was not.
	for err, want := range map[error]int{domain.ErrDatabaseConnectionLost: 500, postgresError("57P01"): 500, postgresError("08006"): 500,
		connect: 503, postgresError("57P03"): 503} {
		recorder := httptest.NewRecorder()
		if err := FromError(echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/", nil), recorder), err); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != want {
			t.Errorf("POST with %v = %d, want %d", err, recorder.Code, want)
		}
	}

	// A connection that timed out is not an agent that did.
	for err, want := range map[error]string{connect: databaseUnavailableMessage, context.DeadlineExceeded: agentLate.Message} {
		c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
		if got := Message(c, err, agentLate); got != want {
			t.Errorf("message of %v = %q, want %q", err, got, want)
		}
	}
}
