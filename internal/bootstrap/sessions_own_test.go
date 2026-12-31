package bootstrap

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type listedSession struct {
	ID        string    `json:"id"`
	Current   bool      `json:"current"`
	Client    string    `json:"client"`
	ClientIP  string    `json:"clientIp"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *sessionServer) sessions(token string) []listedSession {
	s.t.Helper()
	var list struct {
		Items []listedSession `json:"items"`
	}
	s.client.mustJSON(http.MethodGet, "/api/v1/sessions", token, nil, http.StatusOK, &list)
	return list.Items
}

// 135.2: the list says with what, from where and since when, and somebody
// else's session can be neither seen nor ended, whoever asks.
func TestOnlyYourOwnSessionsEndToEnd(t *testing.T) {
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	owner, _ := s.login("session-owner-secret-phrase")
	var reader struct {
		Token string `json:"token"`
	}
	body, _ := json.Marshal(map[string]string{"username": "reader", "password": "quiet-orchard-lantern-47"})
	request := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	request.RemoteAddr = "203.0.113.7:5000"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "machinarchy-cli/0.64.0 (linux/amd64)")
	recorder := httptest.NewRecorder()
	s.client.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated || json.Unmarshal(recorder.Body.Bytes(), &reader) != nil {
		t.Fatalf("signup = %d %s", recorder.Code, recorder.Body)
	}

	mine, theirs := s.sessions(owner), s.sessions(reader.Token)
	if len(mine) != 1 || len(theirs) != 1 || mine[0].ID == theirs[0].ID {
		t.Fatalf("each person must see one session, their own: %+v, %+v", mine, theirs)
	}
	if got := theirs[0]; !got.Current || got.Client != "CLI on Linux" || got.ClientIP != "203.0.113.7" || time.Since(got.CreatedAt) > time.Minute {
		t.Fatalf("session = %+v", got)
	}

	for name, attempt := range map[string]struct{ token, id string }{
		"an owner on a reader":  {owner, theirs[0].ID},
		"a reader on an owner":  {reader.Token, mine[0].ID},
		"one that never was":    {reader.Token, "00000000000000000000000000000000"},
		"not an ID of a sesson": {reader.Token, "1"},
	} {
		if status, _ := s.client.call(http.MethodDelete, "/api/v1/sessions/"+attempt.id, attempt.token, nil); status != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", name, status)
		}
	}
	// Ending all of one's own ends nobody else's.
	s.client.mustJSON(http.MethodDelete, "/api/v1/sessions", reader.Token, nil, http.StatusOK, nil)
	if s.me(reader.Token) != http.StatusUnauthorized || s.me(owner) != http.StatusOK {
		t.Fatalf("after ending the reader's sessions: reader %d, owner %d", s.me(reader.Token), s.me(owner))
	}
	// Ending this one signs you out; an ended session lists nothing.
	s.client.mustJSON(http.MethodDelete, "/api/v1/sessions/"+mine[0].ID, owner, nil, http.StatusOK, nil)
	if status, _ := s.client.call(http.MethodGet, "/api/v1/sessions", owner, nil); status != http.StatusUnauthorized {
		t.Fatalf("an ended session still lists = %d", status)
	}
}

// An API token sees and ends no session, not even of the person who made it.
func TestAPITokenManagesNoSessions(t *testing.T) {
	s := startSessionServer(t, newDBPath(t), sessionKeyA)
	owner, _ := s.login("session-owner-secret-phrase")
	var created struct {
		Token string `json:"token"`
	}
	s.client.mustJSON(http.MethodPost, "/api/v1/tokens", owner, map[string]any{"name": "ci", "role": "operator"}, http.StatusCreated, &created)
	id := s.sessions(owner)[0].ID
	for _, route := range [][2]string{{http.MethodGet, ""}, {http.MethodDelete, ""}, {http.MethodDelete, "/" + id}} {
		if status, _ := s.client.call(route[0], "/api/v1/sessions"+route[1], created.Token, nil); status != http.StatusForbidden {
			t.Errorf("%s /api/v1/sessions%s with an API token = %d, want 403", route[0], route[1], status)
		}
	}
	if s.me(owner) != http.StatusOK {
		t.Fatal("the session was ended")
	}
}
