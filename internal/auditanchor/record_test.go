package auditanchor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func seal(ws domain.WorkspaceID, id int64, hash, prev string) Record {
	return NewRecord(ws, id, hash, int(id), "", prev, time.Unix(1000+id, 0))
}

func TestRecordHashCoversEveryField(t *testing.T) {
	base := seal(1, 2, "h2", "p")
	if base.ComputeHash() != base.AnchorHash {
		t.Fatal("NewRecord must seal the record")
	}
	for name, change := range map[string]func(*Record){
		"workspace": func(r *Record) { r.WorkspaceID++ }, "event": func(r *Record) { r.EventID++ },
		"hash": func(r *Record) { r.Hash += "x" }, "events": func(r *Record) { r.Events++ },
		"checkpoint": func(r *Record) { r.CheckpointHash = "cp" }, "time": func(r *Record) { r.CreatedAt += "x" },
		"prev": func(r *Record) { r.PrevAnchorHash += "x" },
	} {
		changed := base
		change(&changed)
		if changed.ComputeHash() == base.AnchorHash {
			t.Errorf("changing %s does not change the anchor hash", name)
		}
	}
}

func TestFileSinkAppendsPrivateLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "anchors.jsonl")
	sink := FileSink{Path: path}
	a1 := seal(1, 1, "h1", "")
	a2 := seal(1, 2, "h2", a1.AnchorHash)
	for _, r := range []Record{a1, a2} {
		if err := sink.Write(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	var second Record
	if len(lines) != 2 || json.Unmarshal(lines[1], &second) != nil || second.PrevAnchorHash != a1.AnchorHash {
		t.Fatalf("file holds %q", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	if err := (FileSink{Path: filepath.Join(t.TempDir(), "missing", "a")}).Write(context.Background(), a1); err == nil {
		t.Error("an unwritable path must fail, so the anchor is not marked sent")
	}
}

func TestHTTPSinkAcknowledgesOnlyOn2xxAndNeverFollowsRedirects(t *testing.T) {
	var gotAuth, gotKey string
	var gotBody Record
	status := http.StatusAccepted
	redirected := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotKey = r.Header.Get("Authorization"), r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if status == http.StatusFound {
			http.Redirect(w, r, target.URL, status)
			return
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	sink := NewHTTPSink(server.URL, "s3cret")
	rec := seal(1, 1, "h1", "")
	if err := sink.Write(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer s3cret" || gotKey != rec.AnchorHash || gotBody.AnchorHash != rec.AnchorHash {
		t.Errorf("request auth=%q key=%q body=%+v", gotAuth, gotKey, gotBody)
	}
	for _, code := range []int{http.StatusInternalServerError, http.StatusUnauthorized, http.StatusFound} {
		status = code
		if err := sink.Write(context.Background(), rec); err == nil {
			t.Errorf("status %d must not acknowledge the anchor", code)
		}
	}
	if redirected {
		t.Error("the sink followed a redirect and could leak the bearer token")
	}
	if err := NewHTTPSink("http://127.0.0.1:1/", "").Write(context.Background(), rec); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("unreachable error = %v, want one that does not echo the URL", err)
	}
}
