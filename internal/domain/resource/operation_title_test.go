package resource

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommandTitle(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		argv []string
		want string
	}{
		{nil, ""},
		{[]string{"systemctl", "restart", "nginx"}, "systemctl restart nginx"},
		{[]string{"echo", "", "a b", "it's", "$HOME"}, `echo '' 'a b' 'it'\''s' '$HOME'`},
		{[]string{"echo", "a\x1b[2Jb", "c\u202ed", "e\nf", "g\u2028h"}, `echo 'a\u{1b}[2Jb' 'c\u{202e}d' 'e\u{a}f' 'g\u{2028}h'`},
		{[]string{"echo", strings.Repeat("x", MaxOperationTitle-5)}, "echo " + strings.Repeat("x", MaxOperationTitle-5)},
		{[]string{"echo", strings.Repeat("é", 5000)}, "echo '" + strings.Repeat("é", MaxOperationTitle-7) + "…"},
		{[]string{"echo", strings.Repeat("x", 5000), "secret"}, "echo " + strings.Repeat("x", MaxOperationTitle-6) + "…"},
	} {
		got := CommandTitle(c.argv)
		if got != c.want {
			t.Errorf("CommandTitle(%.60q) = %q, want %q", c.argv, got, c.want)
		}
		if utf8.RuneCountInString(got) > MaxOperationTitle {
			t.Errorf("CommandTitle(%.60q) is longer than the limit", c.argv)
		}
	}
}

// What the store reads for the service to judge never leaves in an answer.
func TestOperationSummaryKeepsUnjudgedFieldsInside(t *testing.T) {
	t.Parallel()
	encoded, err := json.Marshal(OperationSummary{Command: "cat hunter2", CreatedByUsername: "olena", HostEnvironments: []int{77}})
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"hunter2", "olena", "77"} {
		if strings.Contains(string(encoded), leaked) {
			t.Errorf("summary = %s, holds %q", encoded, leaked)
		}
	}
}
