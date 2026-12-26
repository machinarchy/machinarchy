package httperr

import (
	"database/sql/driver"
	"errors"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const (
	// statusClientClosed is what nginx logs for it; no standard status says
	// that nobody waited for the answer.
	statusClientClosed = 499
	// retryDatabaseAfter is in seconds. A failover takes longer, a restart of
	// the database about as long.
	retryDatabaseAfter = "5"

	// Both may come after a change was stored, so neither says it was not.
	databaseUnavailableMessage = "the server cannot reach its database right now; try again in a moment, and check first whether a change was already made"
	timeoutMessage             = "the request took longer than the server allows and was stopped; check whether a change was made before you try again"
)

// databaseUnavailable reports whether to answer that the database is not there
// and to try again. No connection could be opened, or an open one broke. A
// request that changes something does not say so of a broken one: the commit may
// have arrived, and clients take a 503 as "nothing happened".
func databaseUnavailable(c echo.Context, err error) bool {
	if errors.Is(err, domain.ErrDatabaseUnavailable) || errors.Is(err, driver.ErrBadConn) || sqliteCode(err) == sqliteCantOpen {
		return true
	}
	state := sqlState(err)
	if state == "57P03" || state == "53300" { // starting or stopping, too many connections
		return true
	}
	broken := errors.Is(err, domain.ErrDatabaseConnectionLost) ||
		state == "57P01" || state == "57P02" || strings.HasPrefix(state, "08") // stopped, crashed, connection failure
	method := c.Request().Method
	return broken && (method == http.MethodGet || method == http.MethodHead)
}

// databaseTimeout reports whether the database ended a statement, a wait for a
// lock or a transaction in which nothing happened at its own time limit. The
// first two are shorter than that of the request. The transaction is undone.
func databaseTimeout(err error) bool {
	switch sqlState(err) {
	case "57014", "55P03", "25P03":
		return true
	}
	return sqliteCode(err) == sqliteBusy
}

// Primary result codes of SQLite.
const (
	sqliteBusy     = 5 // another connection kept the database locked
	sqliteCantOpen = 14
)

// sqlState is the SQLSTATE of a PostgreSQL error, or "".
func sqlState(err error) string {
	var postgres interface{ SQLState() string }
	if errors.As(err, &postgres) {
		return postgres.SQLState()
	}
	return ""
}

// sqliteCode is the primary result code of an SQLite error, or 0.
func sqliteCode(err error) int {
	var sqlite interface{ Code() int }
	if errors.As(err, &sqlite) {
		return sqlite.Code() & 0xff
	}
	return 0
}
