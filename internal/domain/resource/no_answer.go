package resource

import (
	"errors"
	"fmt"
)

// ErrNoAnswer marks an error of the database itself, such as a refused
// connection while it restarts: it says nothing about what was asked for, and
// asking again may work. An adapter that returns it for a request to a Host
// says that the request was not sent.
var ErrNoAnswer = errors.New("the database did not answer")

// NoAnswer marks err, from a call to the resource store, with ErrNoAnswer
// unless it is an answer.
func NoAnswer(err error) error {
	if err == nil {
		return nil
	}
	for _, answer := range []error{ErrHostNotFound, ErrAccessProfileNotFound, ErrOperationNotFound, ErrOperationFinished, ErrInvalidResource} {
		if errors.Is(err, answer) {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrNoAnswer, err)
}
