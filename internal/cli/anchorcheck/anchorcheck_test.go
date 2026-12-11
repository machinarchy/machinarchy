package anchorcheck_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/cli/anchorcheck"
	"github.com/machinarchy/machinarchy/internal/domain"
)

func chain(ids ...int64) anchorcheck.Chain {
	c := anchorcheck.Chain{Hashes: map[int64]string{}}
	for _, id := range ids {
		c.Hashes[id] = "h" + string(rune('0'+id))
		c.Head = max(c.Head, id)
	}
	return c
}

// seal builds a record with the server's code and reads it back the way the CLI
// does, so the two implementations are checked against each other.
func seal(t *testing.T, ws int, id int64, hash, prev string) anchorcheck.Record {
	t.Helper()
	line, err := json.Marshal(auditanchor.NewRecord(domain.WorkspaceID(ws), id, hash, int(id), "", prev, time.Unix(1000+id, 0)))
	if err != nil {
		t.Fatal(err)
	}
	records, err := anchorcheck.Parse(bytes.NewReader(line))
	if err != nil || len(records) != 1 {
		t.Fatalf("Parse() = %+v, %v", records, err)
	}
	if records[0].ComputeHash() != records[0].AnchorHash {
		t.Fatalf("the CLI and the server disagree on the anchor hash: %s vs %s", records[0].ComputeHash(), records[0].AnchorHash)
	}
	return records[0]
}

func TestVerifyAcceptsAChainOfAnchors(t *testing.T) {
	a1 := seal(t, 1, 2, "h2", "")
	a2 := seal(t, 1, 4, "h4", a1.AnchorHash)
	got := anchorcheck.Verify(1, []anchorcheck.Record{a1, a2, seal(t, 2, 9, "x", "")}, chain(1, 2, 3, 4, 5))
	if !got.OK() || got.Checked != 2 {
		t.Fatalf("result = %+v, want 2 checked and no problems (other workspaces are ignored)", got)
	}
}

func TestVerifyFindsEveryKindOfTampering(t *testing.T) {
	a1 := seal(t, 1, 2, "h2", "")
	a2 := seal(t, 1, 4, "h4", a1.AnchorHash)
	altered := a2
	altered.Events = 99
	cases := map[string]struct {
		records []anchorcheck.Record
		chain   anchorcheck.Chain
		want    string
	}{
		"edited record":     {[]anchorcheck.Record{a1, altered}, chain(1, 2, 3, 4), "altered"},
		"removed record":    {[]anchorcheck.Record{a2}, chain(1, 2, 3, 4), "previous anchor is missing"},
		"rewritten history": {[]anchorcheck.Record{seal(t, 1, 2, "other", "")}, chain(1, 2, 3), "history was rewritten"},
		"tail removed":      {[]anchorcheck.Record{a1, a2}, chain(1, 2, 3), "the tail was removed"},
		"event gone":        {[]anchorcheck.Record{a1}, anchorcheck.Chain{Hashes: map[int64]string{1: "h1", 3: "h3"}, Head: 3}, "missing from the server"},
	}
	for name, tc := range cases {
		got := anchorcheck.Verify(1, tc.records, tc.chain)
		if got.OK() || !strings.Contains(strings.Join(got.Problems, "|"), tc.want) {
			t.Errorf("%s: problems = %v, want %q", name, got.Problems, tc.want)
		}
	}
}

func TestVerifyHandlesPrunedHistory(t *testing.T) {
	old := seal(t, 1, 2, "h2", "")
	atCheckpoint := seal(t, 1, 5, "cp", old.AnchorHash)
	c := anchorcheck.Chain{Hashes: map[int64]string{6: "h6", 7: "h7"}, Head: 7, CheckpointID: 5, CheckpointHash: "cp"}
	if got := anchorcheck.Verify(1, []anchorcheck.Record{old, atCheckpoint}, c); !got.OK() || got.Covered != 1 {
		t.Fatalf("result = %+v, want the old anchor covered and the checkpoint one matched", got)
	}
	c.CheckpointHash = "different"
	if got := anchorcheck.Verify(1, []anchorcheck.Record{old, atCheckpoint}, c); got.OK() {
		t.Fatal("a checkpoint hash that differs from the anchor must be reported")
	}
}

func TestParseSkipsBlankLinesAndRejectsGarbage(t *testing.T) {
	r := seal(t, 1, 3, "h3", "")
	line, _ := json.Marshal(r)
	got, err := anchorcheck.Parse(bytes.NewReader(append(append(line, '\n', '\n'), line...)))
	if err != nil || len(got) != 2 {
		t.Fatalf("Parse() = %+v, %v", got, err)
	}
	if _, err := anchorcheck.Parse(strings.NewReader("not json\n")); err == nil {
		t.Error("garbage must be rejected")
	}
}
