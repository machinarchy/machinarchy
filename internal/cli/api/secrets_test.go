package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestListSecretsReadsEveryPage(t *testing.T) {
	pages := map[string]struct{ body, next string }{"": {`[{"id":"a"},{"id":"b"}]`, "b"}, "b": {`[{"id":"c"}]`, "c"}, "c": {`[]`, ""}}
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := pages[r.URL.Query().Get("cursor")]
		if page.next != "" {
			w.Header().Set("X-Next-Cursor", page.next)
		}
		_, _ = w.Write([]byte(page.body))
	}))
	raw, err := client.ListSecrets(t.Context())
	var got []struct{ ID string }
	if err != nil || json.Unmarshal(raw, &got) != nil || len(got) != 3 || got[2].ID != "c" {
		t.Fatalf("secrets = %s, %v; want a, b and c", raw, err)
	}
}

// A server from before the pages answers with a list and no header.
func TestListSecretsOfAnOlderServer(t *testing.T) {
	for _, body := range []string{`[{"id":"a"}]`, `[]`} {
		calls := 0
		client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls++
			_, _ = w.Write([]byte(body))
		}))
		if raw, err := client.ListSecrets(t.Context()); err != nil || string(raw) != body || calls != 1 {
			t.Errorf("secrets = %s, %v after %d calls; want %s after one", raw, err, calls, body)
		}
	}
}

func TestListSecretsStopsWhenAPageRepeats(t *testing.T) {
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Next-Cursor", "a")
		_, _ = w.Write([]byte(`[{"id":"a"}]`))
	}))
	if raw, err := client.ListSecrets(t.Context()); err == nil {
		t.Fatalf("secrets = %s, want an error", raw)
	}
}
