package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// An open stream follows the rights of whoever reads it: a role that is lost
// takes the output away at the next step, and a session that ends, or a token
// that is revoked, ends the stream. Before, both lasted up to 20 seconds.
func TestAnOpenStreamLosesItsRights(t *testing.T) {
	t.Parallel()
	s := newRequestServer(t, bootconfig.SQLite, false)
	operator, operatorID := s.person("anna")
	role := func(role string) {
		t.Helper()
		s.mustJSON(http.MethodPut, fmt.Sprintf("/api/v1/members/%d/role", operatorID), s.owner, map[string]string{"role": role}, http.StatusOK, nil)
	}
	role("operator")
	var run struct{ ID string }
	s.mustJSON(http.MethodPost, submitPath, s.owner, s.command(false, "uptime"), http.StatusAccepted, &run)
	var token struct {
		ID    int
		Token string
	}
	s.mustJSON(http.MethodPost, "/api/v1/tokens", s.owner, map[string]any{"name": "ci", "role": "operator"}, http.StatusCreated, &token)

	for name, tc := range map[string]struct {
		token, path string
		lose        func()
	}{
		"a lost role":                      {operator, submitPath + "/" + run.ID + "/events", func() { role("reader") }},
		"a revoked token":                  {token.Token, submitPath + "/" + run.ID + "/events", func() { s.call(http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", token.ID), s.owner, nil) }},
		"a removed member, watching hosts": {"removed", "/api/v1/managed/hosts/events", nil},
	} {
		if tc.lose == nil {
			who, id := s.person("removed")
			tc.token, tc.lose = who, func() { s.call(http.MethodDelete, fmt.Sprintf("/api/v1/members/%d", id), s.owner, nil) }
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			request := httptest.NewRequest(http.MethodGet, tc.path, nil).WithContext(ctx)
			request.Header.Set("Authorization", "Bearer "+tc.token)
			recorder := httptest.NewRecorder()
			ended := make(chan struct{})
			go func() { defer close(ended); s.handler.ServeHTTP(recorder, request) }()
			time.Sleep(300 * time.Millisecond) // the first step has been answered with the right
			tc.lose()
			lost := time.Now()
			<-ended
			if recorder.Code != http.StatusOK {
				t.Fatalf("the stream was refused: %d %s", recorder.Code, recorder.Body)
			}
			if after := time.Since(lost); after > 6*time.Second {
				t.Errorf("the stream stayed open for %s", after)
			}
		})
	}
}
