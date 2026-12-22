package docs_test

// Checks the ADR index: every ADR file has exactly one row in
// docs/adr/README.md, every row points at an existing file, and each Status is
// one of the words the index defines. An ADR whose own status line still says
// "Proposed" must not be listed as Implemented or Partially implemented.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var adrOwnStatus = regexp.MustCompile(`(?im)^(?:- )?\*\*Status:\*\*\s*(\w+)`)

var adrRow = regexp.MustCompile(`^\| \[[^\]]+\]\(([^)]+\.md)\) \| ([^|]*?) \|`)

func TestADRIndex(t *testing.T) {
	allowed := map[string]bool{
		"Accepted": true, "Implemented": true, "Partially implemented": true,
		"Deferred": true, "Superseded": true,
	}
	data, err := os.ReadFile(filepath.Join("adr", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]int{}
	status := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		m := adrRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rows[m[1]]++
		status[m[1]] = m[2]
		if !allowed[m[2]] {
			t.Errorf("%s: status %q is not an allowed word", m[1], m[2])
		}
	}
	files, err := filepath.Glob(filepath.Join("adr", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := filepath.Base(f)
		if name == "README.md" || name == "TEMPLATE.md" {
			continue
		}
		if st := status[name]; st == "Implemented" || st == "Partially implemented" {
			if body, err := os.ReadFile(f); err != nil {
				t.Error(err)
			} else if m := adrOwnStatus.FindSubmatch(body); m != nil && strings.EqualFold(string(m[1]), "Proposed") {
				t.Errorf("%s: its own status line says Proposed but the index says %q", name, st)
			}
		}
		if n := rows[name]; n != 1 {
			t.Errorf("%s has %d rows in docs/adr/README.md, want 1", name, n)
		}
		delete(rows, name)
	}
	for name := range rows {
		t.Errorf("docs/adr/README.md row points at missing file %s", name)
	}
}
