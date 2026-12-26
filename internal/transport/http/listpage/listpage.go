// Package listpage holds what the list routes share about their pages.
package listpage

import (
	"errors"
	"strconv"
)

// NextCursorHeader carries the cursor of a list whose body has no place for it.
const NextCursorHeader = "X-Next-Cursor"

// ErrLimit reports a limit that is not a positive number (ADR-126 §1).
var ErrLimit = errors.New("limit must be a positive number")

// Limit reads ?limit=; an absent one is 0, which means the default.
func Limit(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 {
		return 0, ErrLimit
	}
	return limit, nil
}
