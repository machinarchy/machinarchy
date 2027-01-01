package managedresource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// Server-Sent Events for the web UI (ADR-105 §3). A stream is an ordinary
// request: it keeps the request deadline, and ends ahead of it so that the
// browser reconnects and is authenticated again.
const (
	streamLifetime = 20 * time.Second
	// streamMargin is left of the request deadline to write the last events.
	streamMargin      = time.Second
	runPollInterval   = time.Second
	hostsPollInterval = 3 * time.Second
	// streamRetry is how soon a browser reconnects.
	streamRetry = time.Second
	// hostEventsLimit bounds the hosts one stream watches.
	hostEventsLimit = 2000
	// Each open stream reads the database again and again, so their number is
	// bounded on each server. A browser tab holds one stream, two while it
	// shows a run.
	maxStreamsPerUser = 20
	maxStreams        = 200
	// streamRetryAfter is the Retry-After in seconds of a stream over a limit.
	streamRetryAfter = "5"
)

// streamState is what the event streams need of the Handler.
type streamState struct {
	// stopping closes when the server shuts down; nil never does.
	stopping <-chan struct{}
	open     userLimit
}

// SetStopping ends open streams when the channel closes, so that they do not
// hold up a shutdown.
func (h *Handler) SetStopping(stopping <-chan struct{}) { h.stopping = stopping }

// streamStep reads once for principal and sends what is new.
type streamStep func(ctx context.Context, principal domain.Principal, open func() (eventStream, error)) (bool, error)

type eventStream struct {
	response *echo.Response
}

func (s eventStream) send(event, id string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if id != "" {
		if _, err := fmt.Fprintf(s.response, "id: %s\n", id); err != nil {
			return err
		}
	}
	// JSON has no line breaks, so one data line carries it.
	if _, err := fmt.Fprintf(s.response, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return err
	}
	s.response.Flush()
	return nil
}

// stream refuses a stream over the limits with 429 before it reads anything.
// It reads once before any header is sent, so that a refusal is a normal
// error response, then calls step every interval until it says it is done,
// the client leaves, the server stops or the stream's time is up. Each step gets
// the caller as they are then: a lost role, an ended session or a revoked token
// counts at the next step, not at the next connection.
func (h *Handler) stream(c echo.Context, principal domain.Principal, interval time.Duration, step streamStep) error {
	if !h.open.take(principal.UserID, maxStreamsPerUser, maxStreams) {
		c.Response().Header().Set("Retry-After", streamRetryAfter)
		return httperr.Status(c, http.StatusTooManyRequests, "too many open event streams; close some or retry after the time in Retry-After")
	}
	defer h.open.release(principal.UserID)
	ctx := c.Request().Context()
	lifetime := streamLifetime
	if deadline, ok := ctx.Deadline(); ok {
		lifetime = min(lifetime, time.Until(deadline)-streamMargin)
	}
	end := time.NewTimer(lifetime)
	defer end.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	resolve := middleware.PrincipalNow(c)
	started := false
	open := func() (eventStream, error) {
		response := c.Response()
		if !started {
			response.Header().Set(echo.HeaderContentType, "text/event-stream")
			response.WriteHeader(http.StatusOK)
			if _, err := io.WriteString(response, fmt.Sprintf("retry: %d\n\n", streamRetry.Milliseconds())); err != nil {
				return eventStream{}, err
			}
			response.Flush()
			started = true
		}
		return eventStream{response: response}, nil
	}
	for {
		done, err := step(ctx, principal, open)
		if err != nil {
			if !started {
				return httperr.FromError(c, err)
			}
			// The stream is already a 200: end it, and the browser asks again.
			return nil
		}
		if _, err := open(); err != nil || done {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-h.stopping:
			return nil
		case <-end.C:
			return nil
		case <-ticker.C:
		}
		if principal, err = resolve(ctx); err != nil {
			return nil // the browser asks again and is told why
		}
	}
}

// @Summary Follow an operation
// @Description Server-Sent Events: "operation" (the Operation, as GET returns it but without output) on each change,
// @Description "access" (whether the caller may see the output, as {"output":false}) before the first one,
// @Description "output" (a TargetOutput with the whole kept text of one stream; only for callers allowed to run) and
// @Description "done" once the operation is final. The stream ends within the request deadline; reconnect to go on. A
// @Description reconnect with Last-Event-ID gets only the output that changed since.
// @Tags Managed
// @Produce text/event-stream
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {string} string "event stream"
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/events [get]
func (h *Handler) OperationEvents(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	var id resource.ID
	if err := pathID(c, &id)(); err != nil {
		return httperr.Status(c, http.StatusBadRequest, "invalid operation ID")
	}
	lastEventID := c.Request().Header.Get("Last-Event-ID")
	var last []byte
	var sent *sentOutput // set while the caller may read the output
	return h.stream(c, principal, runPollInterval, func(ctx context.Context, principal domain.Principal, open func() (eventStream, error)) (bool, error) {
		followed, err := h.operations.FollowOperation(ctx, principal, id)
		if err != nil {
			return false, err
		}
		if sent != nil && !followed.ShowsOutput {
			// The browser reconnects and is told what it may still see.
			return false, domain.ErrPermissionDenied
		}
		stream, err := open()
		if err != nil {
			return false, err
		}
		if last, err = sendOperation(stream, followed, last, sent == nil); err != nil {
			return false, err
		}
		if followed.ShowsOutput {
			if sent == nil {
				sent = newSentOutput(lastEventID, len(followed.Operation.Status.Targets))
			}
			if err := sent.send(stream, followed); err != nil {
				return false, err
			}
		}
		if !operationFinal(followed.Operation.Status.State) {
			return false, nil
		}
		return true, stream.send("done", "", struct{}{})
	})
}

// sendOperation sends the Operation when it is not what the client has (last),
// and returns what it has now. Before the first one, and when the right to the
// output is new, it says whether the caller may see the output: without that a
// client takes output that is withheld for none.
func sendOperation(stream eventStream, followed *service.FollowedOperation, last []byte, noOutputYet bool) ([]byte, error) {
	body, err := json.Marshal(followed.Operation.WithoutOutput().Explained())
	if err != nil {
		return last, err
	}
	if last == nil || (followed.ShowsOutput && noOutputYet) {
		if err := stream.send("access", "", map[string]bool{"output": followed.ShowsOutput}); err != nil {
			return last, err
		}
	}
	if bytes.Equal(body, last) {
		return last, nil
	}
	return body, stream.send("operation", "", json.RawMessage(body))
}

func operationFinal(state resource.OperationState) bool {
	switch state {
	case resource.OperationPendingApproval, resource.OperationQueued, resource.OperationRunning, resource.OperationCancelRequested:
		return false
	default:
		return true
	}
}

// @Summary Watch hosts
// @Description Server-Sent Events: "hosts" whenever a Host's spec or status changed, with a digest as the event id.
// @Description A reconnect with Last-Event-ID hears only of a later change. The data holds no Host; read the list again.
// @Tags Managed
// @Produce text/event-stream
// @Security BearerAuth
// @Success 200 {string} string "event stream"
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/events [get]
func (h *Handler) HostEvents(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	known := c.Request().Header.Get("Last-Event-ID")
	return h.stream(c, principal, hostsPollInterval, func(ctx context.Context, principal domain.Principal, open func() (eventStream, error)) (bool, error) {
		digest, err := h.hostsDigest(ctx, principal)
		if err != nil {
			return false, err
		}
		if digest == known {
			return false, nil
		}
		stream, err := open()
		if err != nil {
			return false, err
		}
		if err := stream.send("hosts", digest, struct{}{}); err != nil {
			return false, err
		}
		known = digest
		return false, nil
	})
}

// hostsDigest changes when a Host is added, removed or written.
func (h *Handler) hostsDigest(ctx context.Context, principal domain.Principal) (string, error) {
	digest := sha256.New()
	query := service.HostQuery{Limit: 100}
	for seen := 0; seen < hostEventsLimit; {
		page, err := h.hosts.ListHosts(ctx, principal, query)
		if err != nil {
			return "", err
		}
		for _, host := range page.Items {
			fmt.Fprintf(digest, "%s:%d;", host.Metadata.ID, host.Metadata.Revision)
		}
		seen += len(page.Items)
		if page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		query.After = resource.ID(page.NextCursor)
	}
	return hex.EncodeToString(digest.Sum(nil)[:16]), nil
}
