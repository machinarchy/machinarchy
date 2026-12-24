package managedresource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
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
	open     openStreams
}

// openStreams counts the open streams by user. The zero value is ready.
type openStreams struct {
	mu     sync.Mutex
	total  int
	byUser map[int]int
}

// take holds a place for a stream of the user, or reports that a limit is
// reached. A user's API tokens count as the user, so that more tokens do not
// give more streams.
func (o *openStreams) take(userID int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.total >= maxStreams || o.byUser[userID] >= maxStreamsPerUser {
		return false
	}
	if o.byUser == nil {
		o.byUser = map[int]int{}
	}
	o.total++
	o.byUser[userID]++
	return true
}

// release gives back a place that take held.
func (o *openStreams) release(userID int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.total--
	if o.byUser[userID]--; o.byUser[userID] <= 0 {
		delete(o.byUser, userID)
	}
}

// SetStopping ends open streams when the channel closes, so that they do not
// hold up a shutdown.
func (h *Handler) SetStopping(stopping <-chan struct{}) { h.stopping = stopping }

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
// the client leaves, the server stops or the stream's time is up.
func (h *Handler) stream(c echo.Context, principal domain.Principal, interval time.Duration, step func(context.Context, func() (eventStream, error)) (bool, error)) error {
	if !h.open.take(principal.UserID) {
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
		done, err := step(ctx, open)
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
	}
}

// @Summary Follow an operation
// @Description Server-Sent Events: "operation" (the Operation, as GET returns it) on each change, "output" (a
// @Description TargetOutput with the whole kept text of one stream; only for callers allowed to run) and "done" once
// @Description the operation is final. The stream ends within the request deadline; reconnect to go on.
// @Tags Managed
// @Produce text/event-stream
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {string} string "event stream"
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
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
	// Output needs the same authority as the output endpoint.
	mayReadOutput := principal.Role.Allows(domain.PermissionRunsExecute)
	var last []byte
	sent := map[string]resource.TargetOutput{}
	return h.stream(c, principal, runPollInterval, func(ctx context.Context, open func() (eventStream, error)) (bool, error) {
		operation, err := h.operations.GetOperation(ctx, principal, id)
		if err != nil {
			return false, err
		}
		stream, err := open()
		if err != nil {
			return false, err
		}
		body, err := json.Marshal(operation)
		if err != nil {
			return false, err
		}
		if string(body) != string(last) {
			if err := stream.send("operation", "", json.RawMessage(body)); err != nil {
				return false, err
			}
			last = body
		}
		if mayReadOutput {
			if err := sendOutput(stream, operation, sent); err != nil {
				return false, err
			}
		}
		if !operationFinal(operation.Status.State) {
			return false, nil
		}
		return true, stream.send("done", "", struct{}{})
	})
}

// sendOutput sends each stream of each target whose kept text changed since
// the one in sent.
func sendOutput(stream eventStream, operation *resource.Operation, sent map[string]resource.TargetOutput) error {
	for _, target := range operation.Status.Targets {
		for _, name := range []resource.OutputStream{resource.StreamStdout, resource.StreamStderr} {
			output := target.OutputOf(operation.ID, name, 0)
			key := string(target.Spec.HostID) + "/" + string(name)
			if output.Text == sent[key].Text && output.Truncated == sent[key].Truncated {
				continue
			}
			if err := stream.send("output", "", output); err != nil {
				return err
			}
			sent[key] = output
		}
	}
	return nil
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
// @Router /api/v1/managed/hosts/events [get]
func (h *Handler) HostEvents(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	known := c.Request().Header.Get("Last-Event-ID")
	return h.stream(c, principal, hostsPollInterval, func(ctx context.Context, open func() (eventStream, error)) (bool, error) {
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
