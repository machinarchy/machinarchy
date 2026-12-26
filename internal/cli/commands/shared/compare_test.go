package shared

import (
	"fmt"
	"strings"
	"testing"
)

func compared(t *testing.T, before, after any) (*Comparison, string) {
	t.Helper()
	c, err := CompareRevisions("motd", 1, 2, before, after)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	c.Write(&out)

	return c, out.String()
}

func TestCompareRevisions(t *testing.T) {
	doc := func(content string, extra ...any) any {
		return map[string]any{"items": append([]any{map[string]any{"id": "motd", "size": float64(3000000), "content": content}}, extra...)}
	}
	// A line inside a file's content is a line of its own.
	_, text := compared(t, doc("one\ntwo\nthree\n"), doc("one\n2\nthree\n"))
	want := "motd: 1 line added, 1 line removed.\n--- revision 1\n+++ revision 2\n@@ -1,7 +1,7 @@\n items:\n     - content: |\n         one\n" +
		"-        two\n+        2\n         three\n       id: motd\n       size: 3000000\n"
	if text != want {
		t.Errorf("got:\n%s\nwant:\n%s", text, want)
	}

	same, text := compared(t, doc("x"), doc("x"))
	if !same.Same || same.Changes == nil || text != "No difference between revisions 1 and 2 of motd.\n" {
		t.Errorf("same = %+v, %q", same, text)
	}

	// What a revision holds cannot drive the terminal, and the line still shows.
	if _, text = compared(t, doc("x"), doc("x\x1b[2J\u202e")); strings.ContainsAny(text, "\x1b\u202e") || strings.Count(text, "content") != 2 {
		t.Errorf("unsafe or hidden change:\n%q", text)
	}
}

// Applying the lines gives back both sides, also past the size where the exact
// comparison is given up.
func TestCompareLinesRebuildsBothSides(t *testing.T) {
	many := func(n int, prefix string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprint(prefix, i%7)
		}
		return out
	}
	for name, sides := range map[string][2][]string{
		"only added":   {{"a", "b"}, {"a", "x", "b"}},
		"only removed": {{"a", "x", "b"}, {"a", "b"}},
		"repeated":     {{"a", "a", "b", "a"}, {"a", "b", "b", "a", "a"}},
		"all other":    {{"a"}, {"b"}},
		"from empty":   {nil, {"b"}},
		"large":        {many(3000, "a"), many(3100, "b")},
	} {
		var before, after []string
		for _, line := range compareLines(sides[0], sides[1]) {
			if line.Op != "+" {
				before = append(before, line.Text)
				if line.From != len(before) {
					t.Fatalf("%s: line %d is numbered %d", name, len(before), line.From)
				}
			}
			if line.Op != "-" {
				after = append(after, line.Text)
				if line.To != len(after) {
					t.Fatalf("%s: line %d is numbered %d", name, len(after), line.To)
				}
			}
		}
		if strings.Join(before, "\n") != strings.Join(sides[0], "\n") || strings.Join(after, "\n") != strings.Join(sides[1], "\n") {
			t.Errorf("%s: the lines do not rebuild both sides", name)
		}
	}
}

func TestComparedRevisions(t *testing.T) {
	for _, tc := range []struct {
		args     string
		latest   uint64
		from, to uint64
	}{
		{"", 4, 3, 4}, {"2", 4, 2, 4}, {"1 3", 4, 1, 3}, {"3 1", 4, 3, 1},
		{"", 1, 0, 0}, {"4", 4, 0, 0}, {"2 2", 4, 0, 0}, {"0", 4, 0, 0}, {"-1", 4, 0, 0}, {"x", 4, 0, 0},
	} {
		from, to, err := ComparedRevisions(strings.Fields(tc.args), tc.latest)
		if from != tc.from || to != tc.to || (err == nil) != (tc.from > 0) {
			t.Errorf("%q of %d = %d, %d, %v", tc.args, tc.latest, from, to, err)
		}
	}
}
