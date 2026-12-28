package importfile

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The bounds are looked at before the work, and a file that is named many times
// is read once: a file of the allowed size is answered at once, right or wrong.
func TestParseIsQuick(t *testing.T) {
	const limit = 10 * time.Second // each takes well under one; the rest is for the race detector and a busy machine
	named := func(n int) string {
		return strings.Repeat("- {id: a, type: file, spec: {path: /a, contentFile: c}}\n", n)
	}
	configs := func(n int, one string) string {
		var b strings.Builder
		b.WriteString("name: x\nconfigs:\n")
		for i := range n {
			fmt.Fprintf(&b, "- {name: c%d, %s}\n", i, one)
		}
		return b.String()
	}
	list := func(n int, format string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	dashes := func(size int) string { return strings.Repeat("-----BEGIN A", size/12) }
	one := "name: x\nconfigs: [{name: c, file: i.yaml}]\n"
	// Every name is as long as the ids and nearly like them, and none is there.
	alike := func(configurations int) string {
		long := strings.Repeat("a", 75)
		var b strings.Builder
		b.WriteString("name: x\nconfigs:\n")
		for c := range configurations {
			fmt.Fprintf(&b, "- name: c%d\n  items:\n", c)
			for i := range 100 {
				fmt.Fprintf(&b, "  - {id: %s%04d, type: package, spec: {name: b}", long, i)
				if i < 16 {
					b.WriteString(", requires: [" + list(16, long[:71]+fmt.Sprintf("%04d", 1000+i)+"%04d,") + "]")
				}
				b.WriteString("}\n")
			}
		}
		return b.String()
	}
	assignment := "name: x\nassignments: [{name: a, config: c, env: e, maxTargets: 1, targets: \"%s\"}]\n"
	for name, tc := range map[string]struct {
		text  string
		files []File
		want  string
	}{
		"1,000 items that name one large file":       {one, []File{{"i.yaml", "items:\n" + named(1000)}, {"c", dashes(900_000)}}, "at most 100 items"},
		"100 items that name one large file":         {one, []File{{"i.yaml", "items:\n" + named(100)}, {"c", dashes(900_000)}}, "at most 32 KiB fit"},
		"100 configurations of 100 such items":       {configs(100, "file: i.yaml"), []File{{"i.yaml", "items:\n" + named(100)}, {"c", dashes(32 << 10)}}, "too large"},
		"the same, each with items of its own":       {configs(100, "items: ["+strings.Repeat("{id: a, type: file, spec: {path: /a, contentFile: c}},", 100)+"]"), []File{{"c", dashes(32 << 10)}}, "too large"},
		"100 configurations of one large file":       {configs(100, "file: i.yaml"), []File{{"i.yaml", "items:\n" + named(16_000)}}, "at most 256 KiB"},
		"100 configurations of one long file":        {configs(100, "file: i.yaml"), []File{{"i.yaml", "items:\n" + strings.Repeat("# note\n", 30_000) + "- {id: a, type: package, spec: {name: b, state: started}}\n"}}, "state cannot be"},
		"100 configurations of 4,000 items":          {configs(100, "file: i.yaml"), []File{{"i.yaml", "items:\n" + strings.Repeat("- {id: a, type: package, spec: {name: b}, requires: [q]}\n", 4000)}}, "at most 100 items"},
		"many requires":                              {configs(100, "items: ["+strings.Repeat("{id: abcdefgh, type: package, spec: {name: b}, requires: [abcdefxy"+strings.Repeat(",a", 15)+"]},", 90)+"]"), nil, "too many entries under  requires"},
		"as many requires as fit":                    {configs(100, "items: ["+strings.Repeat("{id: abcdefgh, type: package, spec: {name: b}, requires: [abcdefxy"+strings.Repeat(",a", 15)+"]},", 16)+"]"), nil, "requires names"},
		"requires that are nearly the ids, 28 times": {alike(28), nil, "requires names"},
		"one item with a long list of requires":      {"name: x\nconfigs: [{name: c, items: [{id: abcdefgh, type: package, spec: {name: b}, requires: [" + list(200, "q%d,") + "]}]}]\n", nil, "at most 16"},
		"a long list of names in targets":            {fmt.Sprintf(assignment, list(100_000, "h%d,")+"z"), nil, "at most 50 names"},
		"100,000 hosts":                              {"name: x\nhosts:\n" + strings.Repeat("- {name}\n", 100_000), nil, "at most 100. Split"},
		"100,000 other things":                       {"name: x\nenvs:\n" + strings.Repeat("- {name}\n", 100_000), nil, "at most 100. Split"},
	} {
		t.Run(name, func(t *testing.T) {
			if size := len(tc.text); size > MaxBytes {
				t.Fatalf("the file has %d bytes", size)
			}
			done := make(chan []Mistake, 1)
			start := time.Now()
			go func() {
				_, mistakes := Parse(File{"a.yaml", tc.text}, tc.files)
				done <- mistakes
			}()
			select {
			case mistakes := <-done:
				t.Log(time.Since(start))
				if strings.Contains(fmt.Sprint(mistakes), "names it") {
					t.Errorf("a file of a part that was not read is called superfluous: %+v", mistakes)
				}
				for _, m := range mistakes {
					if strings.Contains(m.Message, tc.want) {
						return
					}
				}
				t.Fatalf("no mistake says %q: %+v", tc.want, mistakes)
			case <-time.After(limit):
				t.Fatalf("still reading after %v", limit)
			}
		})
	}
}

// Two configurations may take their items from one file, and both get them.
func TestTwoConfigurationsOfOneFile(t *testing.T) {
	got, mistakes := Parse(File{"a.yaml", "name: x\nconfigs: [{name: a, file: nginx.yaml}, {name: b, file: nginx.yaml}]\n"},
		[]File{{"nginx.yaml", nginx}, {"nginx.conf", "a\r\n"}})
	if len(mistakes) > 0 || len(got.Configs) != 2 || got.Configs[0].Parsed.SHA256 != got.Configs[1].Parsed.SHA256 || len(got.Notes) != 1 {
		t.Fatalf("import = %+v, %+v", got, mistakes)
	}
	if got.Configs[0].Parsed == got.Configs[1].Parsed {
		t.Error("both share one document")
	}
}
