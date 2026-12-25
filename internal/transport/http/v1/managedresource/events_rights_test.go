package managedresource_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/managedresource"
)

// look follows the run for one stream of at most d.
func (w *follower) look(t *testing.T, server *httptest.Server, role domain.Role, id resource.ID, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	w.one(ctx, server, role, id)
}

// has fails unless the follower holds exactly the output the API gives.
func (w *follower) has(t *testing.T, run *followedRun) {
	t.Helper()
	op, err := run.f.stores.Operations.GetOperation(context.Background(), 1, run.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range op.Status.Targets {
		for _, stream := range []resource.OutputStream{resource.StreamStdout, resource.StreamStderr} {
			key := string(target.Spec.HostID) + "/" + string(stream)
			if want := target.OutputOf(op.ID, stream, 0).Text; w.text[key] != want {
				t.Errorf("%s: the follower has %d bytes, want %d", key, len(w.text[key]), len(want))
			}
		}
	}
}

func TestFollowingSendsOutputOnce(t *testing.T) {
	f := newAPI(t)
	run := f.followedRun(4)
	run.progress("first\n")
	server := httptest.NewServer(f.server)
	defer server.Close()
	w := newFollower()

	w.look(t, server, domain.RoleOwner, run.id, 1500*time.Millisecond)
	w.has(t, run)
	if w.outputs != 7 { // both streams of three hosts and one of the last
		t.Fatalf("first stream had %d output events, want 7", w.outputs)
	}
	for _, target := range w.operation.Status.Targets {
		if result := target.Result; result != nil && (result.Stdout != "" || result.Stderr != "" || result.StdoutBytes == 0) {
			t.Fatalf("the operation event carries output or lost its size: %.80q, %d bytes", result.Stdout, result.StdoutBytes)
		}
	}

	w.look(t, server, domain.RoleOwner, run.id, 1500*time.Millisecond)
	if w.outputs != 0 {
		t.Fatalf("a reconnect sent %d outputs again", w.outputs)
	}

	// What changed between two streams and during one arrives, and only that.
	run.progress("second\n")
	time.AfterFunc(1200*time.Millisecond, func() { run.progress("third\n") })
	w.look(t, server, domain.RoleOwner, run.id, 3*time.Second)
	if w.outputs != 2 {
		t.Fatalf("two changes gave %d output events", w.outputs)
	}
	w.has(t, run)

	// The last output and the end come between two streams.
	run.finish(3, "all of it\n")
	run.end()
	w.look(t, server, domain.RoleOwner, run.id, 5*time.Second)
	if !w.done || w.outputs != 2 {
		t.Fatalf("done = %v after %d output events, want both streams of the last host", w.done, w.outputs)
	}
	w.has(t, run)

	// An id that is not ours for this run counts for nothing.
	for _, id := range []string{"x", "1.", "1.AAAA", "1." + strings.Repeat("!", 32), "2." + w.lastID[2:], w.lastID + "AAAAAAAA"} {
		fresh := newFollower()
		fresh.lastID = id
		fresh.look(t, server, domain.RoleOwner, run.id, 5*time.Second)
		if fresh.outputs != 8 {
			t.Errorf("Last-Event-ID %.12q: %d output events, want all 8", id, fresh.outputs)
		}
	}
}

// Followers share what was read of a run, never what they may see of it.
func TestFollowersOfOneRunKeepTheirOwnRights(t *testing.T) {
	f := newAPI(t)
	run := f.followedRun(2)
	server := httptest.NewServer(f.server)
	defer server.Close()
	owner := newFollower()
	owner.look(t, server, domain.RoleOwner, run.id, 1200*time.Millisecond)
	if owner.outputs == 0 || owner.lastID == "" {
		t.Fatalf("the owner got %d outputs, id %q", owner.outputs, owner.lastID)
	}
	for _, lastID := range []string{"", owner.lastID} {
		body := f.stream(domain.RoleReader, "/managed/operations/"+string(run.id)+"/events", lastID, 1500*time.Millisecond).Body.String()
		if !strings.Contains(body, "event: operation\n") {
			t.Fatalf("a reader's stream = %q", body)
		}
		for _, secret := range []string{"event: output", "full-0", "secret-argument", "\nid: "} {
			if strings.Contains(body, secret) {
				t.Errorf("a reader's stream holds %q", secret)
			}
		}
	}
	// The run of another workspace does not exist, also while it is followed.
	other := echo.New()
	other.Use(as(domain.Principal{UserID: 9, WorkspaceID: 2, Role: domain.RoleOwner}))
	managedresource.RegisterRoutes(other.Group(""), f.handler)
	recorder := httptest.NewRecorder()
	other.ServeHTTP(recorder, httptest.NewRequest("GET", "/managed/operations/"+string(run.id)+"/events", nil))
	if recorder.Code != 404 {
		t.Fatalf("another workspace's stream = %d", recorder.Code)
	}
}

func as(principal domain.Principal) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			middleware.SetPrincipal(c, principal)
			return next(c)
		}
	}
}

// A scoped token may run in one environment, read in a second and does not see
// a third. A host that moves takes the right to its output along.
func TestARightTakenAwayEndsTheStream(t *testing.T) {
	for name, again := range map[string]int{"reads": 200, "unseen": 404} {
		t.Run(name, func(t *testing.T) {
			f := newAPI(t)
			ctx := context.Background()
			environments := map[string]int{}
			for _, env := range []string{"runs", "reads", "unseen"} {
				created := &domain.Environment{WorkspaceID: 1, Name: env}
				if err := f.stores.Environments.CreateEnvironment(ctx, created); err != nil {
					t.Fatal(err)
				}
				environments[env] = created.ID
			}
			run := f.followedRun(2)
			move := func(i int, env string) {
				host, err := f.stores.ResourceHosts.GetHost(ctx, 1, run.hosts[i])
				if err == nil {
					err = f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{WorkspaceID: 1, ID: host.Metadata.ID,
						ExpectedRevision: host.Metadata.Revision, Name: host.Metadata.Name, EnvironmentID: environments[env], Now: time.Now()})
				}
				if err != nil {
					t.Error(err)
				}
			}
			move(0, "runs")
			move(1, "runs")
			token := echo.New()
			token.Use(as(domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOperator, APITokenID: 5,
				TokenEnvironments: map[int]domain.Role{environments["runs"]: domain.RoleOperator, environments["reads"]: domain.RoleReader}}))
			managedresource.RegisterRoutes(token.Group(""), f.handler)
			server := httptest.NewServer(token)
			defer server.Close()

			w := newFollower()
			time.AfterFunc(1500*time.Millisecond, func() {
				move(0, name)
				run.progress("after the move\n")
			})
			started := time.Now()
			w.look(t, server, "", run.id, 15*time.Second)
			if took := time.Since(started); took > 10*time.Second {
				t.Fatalf("the stream went on for %s", took)
			}
			if w.outputs != 2 || strings.Contains(fmt.Sprint(w.text), "after the move") {
				t.Fatalf("output events = %d, text %.200v", w.outputs, w.text)
			}
			// Who comes back gets what is left of the rights.
			w.look(t, server, "", run.id, 1500*time.Millisecond)
			if w.status != again || w.outputs != 0 {
				t.Fatalf("reconnect = %d with %d outputs, want %d and none", w.status, w.outputs, again)
			}
		})
	}
}
