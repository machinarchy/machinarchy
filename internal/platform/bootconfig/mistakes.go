package bootconfig

import (
	"errors"
	"slices"
	"strings"
)

// Mistakes is every wrong setting found in one reading, so that a person can
// correct them together. Each names its setting and what is allowed, and shows
// no secret.
type Mistakes []error

// Error returns one line for each mistake.
func (m Mistakes) Error() string {
	lines := make([]string, len(m))
	for i, mistake := range m {
		lines[i] = mistake.Error()
	}
	return strings.Join(lines, "\n")
}

// Unwrap makes errors.Is and errors.As look at each mistake.
func (m Mistakes) Unwrap() []error { return m }

// add records err: nothing for nil, and each of its own for Mistakes. The same
// words are not said twice.
func (m *Mistakes) add(err error) {
	var several Mistakes
	if errors.As(err, &several) {
		for _, mistake := range several {
			m.add(mistake)
		}
		return
	}
	if err == nil || slices.ContainsFunc(*m, func(known error) bool { return known.Error() == err.Error() }) {
		return
	}
	*m = append(*m, err)
}

// err returns the mistakes as an error, and nil when there are none.
func (m Mistakes) err() error {
	if len(m) == 0 {
		return nil
	}
	return m
}
