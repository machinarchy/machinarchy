package api

import (
	"context"
	"errors"
	"net/http"
)

// headerCode carries a fresh code of the authenticator app for one request.
const headerCode = "Machinarchy-Code"

// freshCodeAttempts is how often one request asks for a code.
const freshCodeAttempts = 3

// WithFreshCode supplies the question for a fresh code, asked when the server
// wants one for a request (ADR-123 §5); again says that the last one was wrong.
// An error of ask leaves the answer of the server as it was.
func WithFreshCode(ask func(again bool) (string, error)) Option {
	return func(c *HTTPClient) { c.askCode = ask }
}

// exchange sends a request and returns the headers of the answer. A request
// that the server refuses for want of a fresh code has done nothing, so it is
// sent again with one.
func (c *HTTPClient) exchange(ctx context.Context, method, endpoint string, headers http.Header, payload, destination any) (http.Header, error) {
	answer, err := c.send(ctx, method, endpoint, headers, payload, destination)
	if c == nil || c.askCode == nil || answerCode(err) != "fresh_code_required" {
		return answer, err
	}
	for attempt := range freshCodeAttempts {
		code, askErr := c.askCode(attempt > 0)
		if askErr != nil || code == "" {
			return nil, err
		}
		withCode := headers.Clone()
		if withCode == nil {
			withCode = http.Header{}
		}
		withCode.Set(headerCode, code)
		answer, err = c.send(ctx, method, endpoint, withCode, payload, destination)
		if answerCode(err) != "second_factor_invalid" {
			return answer, err
		}
	}
	return nil, err
}

// answerCode is the code of the server's refusal, or "".
func answerCode(err error) string {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Fields["code"]
	}
	return ""
}
