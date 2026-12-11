package docs_test

// Checks that every ADR named on an "**Amends:**" line carries an
// "**Amended by:**" line that links back to the amending ADR.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	adrFileNum  = regexp.MustCompile(`^(?:ADR-)?0*(\d+)-.*\.md$`)
	adrRef      = regexp.MustCompile(`ADR-0*(\d+)`)
	amendsLine  = regexp.MustCompile(`(?m)^\*\*Amends:\*\* (.*)$`)
	amendedLine = regexp.MustCompile(`(?m)^(?:- )?\*\*Amended by:\*\* (.*)$`)
)

func TestADRAmendsHaveBackLinks(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("adr", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	byNum := map[int]string{}
	for _, f := range files {
		if m := adrFileNum.FindStringSubmatch(filepath.Base(f)); m != nil {
			n, _ := strconv.Atoi(m[1])
			byNum[n] = f
		}
	}
	for n, f := range byNum {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		m := amendsLine.FindStringSubmatch(string(data))
		if m == nil {
			continue
		}
		seen := map[int]bool{}
		for _, r := range adrRef.FindAllStringSubmatch(m[1], -1) {
			target, _ := strconv.Atoi(r[1])
			if seen[target] || target == n {
				continue
			}
			seen[target] = true
			path, ok := byNum[target]
			if !ok {
				t.Errorf("%s amends ADR-%03d, which has no file", filepath.Base(f), target)
				continue
			}
			td, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, l := range amendedLine.FindAllStringSubmatch(string(td), -1) {
				if strings.Contains(l[1], "("+filepath.Base(f)+")") {
					found = true
				}
			}
			if !found {
				t.Errorf("%s has no \"Amended by\" line linking %s", filepath.Base(path), filepath.Base(f))
			}
		}
	}
}
