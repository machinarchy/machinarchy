package auditanchor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Sink stores anchors outside the database. Write returns nil only once the
// record is durably accepted.
type Sink interface {
	Write(ctx context.Context, record Record) error
}

// ErrRefused marks a refusal that sending the same record again cannot change:
// a wrong address, token or format. Somebody has to repair it.
var ErrRefused = errors.New("refused by the anchor endpoint")

// FileSink appends one JSON line per record. The operator protects the path
// (append-only mount, `chattr +a`, a shipper to WORM storage).
type FileSink struct{ Path string }

// Write implements Sink. The file is opened per write so rotation works.
func (s FileSink) Write(_ context.Context, record Record) error {
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(s.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- operator configuration
	if err != nil {
		return fmt.Errorf("open anchor file: %w", err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		_ = file.Close()
		return fmt.Errorf("write anchor file: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync anchor file: %w", err)
	}
	return file.Close()
}

// HTTPSink POSTs each record to an operator-owned endpoint; a 2xx answer
// acknowledges it. Redirects are not followed, so the bearer token cannot be
// forwarded elsewhere.
type HTTPSink struct {
	URL    string
	Token  string
	Client *http.Client
}

// NewHTTPSink builds a sink with a bounded timeout and no redirects.
func NewHTTPSink(url, token string) *HTTPSink {
	return &HTTPSink{URL: url, Token: token, Client: &http.Client{Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Write implements Sink.
func (s *HTTPSink) Write(ctx context.Context, record Record) error {
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build anchor request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", record.AnchorHash)
	if s.Token != "" {
		request.Header.Set("Authorization", "Bearer "+s.Token)
	}
	response, err := s.Client.Do(request)
	if err != nil {
		return errors.New("anchor endpoint unreachable")
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096)) //nolint:errcheck // draining only
	if code := response.StatusCode; code >= 400 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests {
		return fmt.Errorf("%w with status %d", ErrRefused, code)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("anchor endpoint answered %d", response.StatusCode)
	}
	return nil
}
