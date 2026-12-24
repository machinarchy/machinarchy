package managedresource_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// The limits of events.go, repeated so that a change of one is noticed.
const (
	streamsPerUser  = 20
	streamsInTotal  = 200
	hostsEventsPath = "/managed/hosts/events"
)

// openStream is a stream that stays open until close.
type openStream struct {
	status int
	header http.Header
	body   string
	cancel context.CancelFunc
	ended  chan struct{}
}

func (s *openStream) close() {
	s.cancel()
	<-s.ended
}

// firstFlush tells when a stream has sent its first bytes.
type firstFlush struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
}

func (w *firstFlush) Flush() {
	w.ResponseRecorder.Flush()
	select {
	case w.flushed <- struct{}{}:
	default:
	}
}

// open starts a stream and returns once it is accepted or refused.
func (f *apiFixture) open(user int, path string) *openStream {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	request.Header.Set("X-Role", string(domain.RoleReader))
	request.Header.Set("X-User", strconv.Itoa(user))
	writer := &firstFlush{ResponseRecorder: httptest.NewRecorder(), flushed: make(chan struct{}, 1)}
	stream := &openStream{status: http.StatusOK, cancel: cancel, ended: make(chan struct{})}
	go func() {
		defer close(stream.ended)
		f.server.ServeHTTP(writer, request)
	}()
	f.t.Cleanup(stream.close)
	select {
	case <-writer.flushed:
	case <-stream.ended:
		stream.status, stream.header, stream.body = writer.Code, writer.Header(), writer.Body.String()
	case <-time.After(10 * time.Second):
		f.t.Fatal("the stream neither opened nor ended")
	}
	return stream
}

func (f *apiFixture) expectRefused(stream *openStream, what string) {
	f.t.Helper()
	if stream.status != http.StatusTooManyRequests || stream.header.Get("Retry-After") == "" ||
		!strings.Contains(stream.body, "too_many_requests") {
		f.t.Fatalf("%s = %d %q %q, want 429 with Retry-After", what, stream.status, stream.header, stream.body)
	}
}

func TestEventStreamsAreLimitedPerUser(t *testing.T) {
	f := newAPI(t)
	submitted := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/operations", map[string]any{
		"hostIds":     []any{f.hosts[0].Metadata.ID},
		"task":        map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30},
		"concurrency": 1,
	}), http.StatusAccepted, "submit")
	id, _ := submitted.body["id"].(string)
	run := "/managed/operations/" + id + "/events"

	// Ten tabs, each with the hosts and one run.
	var streams []*openStream
	for i := range streamsPerUser {
		stream := f.open(1, []string{hostsEventsPath, run}[i%2])
		if stream.status != http.StatusOK {
			t.Fatalf("stream %d of one user = %d %s", i+1, stream.status, stream.body)
		}
		streams = append(streams, stream)
	}
	f.expectRefused(f.open(1, hostsEventsPath), "one hosts stream too many")
	f.expectRefused(f.open(1, run), "one run stream too many")
	if other := f.open(2, hostsEventsPath); other.status != http.StatusOK {
		t.Fatalf("another user's stream = %d %s", other.status, other.body)
	}

	// A closed tab makes room for exactly one.
	streams[0].close()
	if again := f.open(1, run); again.status != http.StatusOK {
		t.Fatalf("a stream after one closed = %d %s", again.status, again.body)
	}
	f.expectRefused(f.open(1, hostsEventsPath), "a second stream after one closed")
}

func TestEventStreamsAreLimitedInTotal(t *testing.T) {
	f := newAPI(t)
	var streams []*openStream
	for i := range streamsInTotal {
		stream := f.open(1+i/streamsPerUser, hostsEventsPath)
		if stream.status != http.StatusOK {
			t.Fatalf("stream %d in total = %d %s", i+1, stream.status, stream.body)
		}
		streams = append(streams, stream)
	}
	f.expectRefused(f.open(1000, hostsEventsPath), "a new user's stream on a full server")
	streams[0].close()
	if again := f.open(1000, hostsEventsPath); again.status != http.StatusOK {
		t.Fatalf("a stream after one closed = %d %s", again.status, again.body)
	}
}

// A stream that never opened, for example of an unknown run, holds no place.
func TestARefusedEventStreamHoldsNoPlace(t *testing.T) {
	f := newAPI(t)
	for range streamsPerUser + 1 {
		f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/operations/00000000-0000-4000-8000-000000000000/events", nil),
			http.StatusNotFound, "unknown operation")
	}
	if stream := f.open(1, hostsEventsPath); stream.status != http.StatusOK {
		t.Fatalf("stream = %d %s", stream.status, stream.body)
	}
}
