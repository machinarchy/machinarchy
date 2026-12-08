package docs_test

// Checks the links of every tracked Markdown file, so a moved page or a renamed
// heading fails the build instead of leaving a dead link. docs/history/ is
// frozen and not checked.

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

const (
	root    = ".."
	index   = "docs/README.md"
	history = "docs/history/"
)

var (
	fence      = regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	codeSpan   = regexp.MustCompile("``[^`]*(?:`[^`]+)*``|`[^`]*`")
	inlineLink = regexp.MustCompile(`\]\(\s*<?([^()\s>]*(?:\([^()\s]*\)[^()\s>]*)*)>?(?:\s+"[^"]*")?\s*\)`)
	refLink    = regexp.MustCompile(`(?m)^\s{0,3}\[[^\]^]+\]:\s+<?([^\s>]+)>?`)
	htmlLink   = regexp.MustCompile(`\s(?:href|src|srcset)="([^"]+)"`)
	htmlAnchor = regexp.MustCompile(`<a\s+(?:id|name)="([^"]+)"`)
	heading    = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)(?:\s+#+)?\s*$`)
	linkText   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlTag    = regexp.MustCompile(`<[^>]+>`)
	scheme     = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

type page struct {
	links   []string
	anchors map[string]bool
}

// parsePage returns the link targets and the anchors of a Markdown document.
// Code blocks and code spans are not links.
func parsePage(content string) page {
	p := page{anchors: map[string]bool{}}
	var prose strings.Builder
	open := ""
	seen := map[string]int{}
	for line := range strings.Lines(content) {
		line = strings.TrimRight(line, "\r\n")
		if m := fence.FindStringSubmatch(line); m != nil {
			switch {
			case open == "":
				open = m[1]
			case strings.HasPrefix(m[1], open):
				open = ""
			}
			continue
		}
		if open != "" {
			continue
		}
		if m := heading.FindStringSubmatch(line); m != nil {
			slug := slugify(m[1])
			if n := seen[slug]; n > 0 {
				p.anchors[fmt.Sprintf("%s-%d", slug, n)] = true
			} else {
				p.anchors[slug] = true
			}
			seen[slug]++
		}
		prose.WriteString(line + "\n")
	}
	text := codeSpan.ReplaceAllString(prose.String(), "code")
	for _, m := range htmlAnchor.FindAllStringSubmatch(text, -1) {
		p.anchors[m[1]] = true
	}
	for _, re := range []*regexp.Regexp{inlineLink, refLink, htmlLink} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			p.links = append(p.links, m[1])
		}
	}
	return p
}

// slugify builds the anchor GitHub gives a heading.
func slugify(title string) string {
	title = linkText.ReplaceAllString(title, "$1")
	// Tags are markup, but "<name>" inside a code span is part of the title.
	parts := strings.Split(title, "`")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = htmlTag.ReplaceAllString(parts[i], "")
	}
	var b strings.Builder
	for _, r := range strings.ToLower(strings.Join(parts, "")) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// checkLinks reports broken relative links in the given pages, and pages under
// docs/ that cannot be reached from the index. tracked holds every file in the
// repository; pages holds the parsed Markdown among them.
func checkLinks(tracked []string, pages map[string]page) []string {
	files := map[string]bool{}
	dirs := map[string]string{".": ""} // directory to the page it shows
	for _, f := range tracked {
		files[f] = true
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			if _, ok := dirs[d]; !ok {
				dirs[d] = ""
			}
		}
	}
	for _, f := range tracked {
		if strings.EqualFold(path.Base(f), "README.md") {
			dirs[path.Dir(f)] = f
		}
	}

	var problems []string
	edges := map[string][]string{}
	for name, p := range pages {
		for _, link := range p.links {
			if scheme.MatchString(link) || strings.HasPrefix(link, "//") {
				continue
			}
			file, anchor, _ := strings.Cut(link, "#")
			file, _, _ = strings.Cut(file, "?")
			file, err := url.PathUnescape(file)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: malformed link %q", name, link))
				continue
			}
			target := name
			switch {
			case strings.HasPrefix(file, "/"):
				target = path.Clean(strings.TrimPrefix(file, "/"))
			case file != "":
				target = path.Join(path.Dir(name), file)
			}
			if readme, ok := dirs[target]; ok {
				if readme != "" {
					target = readme
				}
			} else if !files[target] {
				problems = append(problems, fmt.Sprintf("%s: broken link %q", name, link))
				continue
			}
			edges[name] = append(edges[name], target)
			if other, ok := pages[target]; ok && anchor != "" && !other.anchors[anchor] {
				problems = append(problems, fmt.Sprintf("%s: broken anchor %q", name, link))
			}
		}
	}

	reached := map[string]bool{index: true}
	for queue := []string{index}; len(queue) > 0; queue = queue[1:] {
		for _, next := range edges[queue[0]] {
			if !reached[next] {
				reached[next] = true
				queue = append(queue, next)
			}
		}
	}
	for name := range pages {
		if strings.HasPrefix(name, "docs/") && !reached[name] {
			problems = append(problems, fmt.Sprintf("%s: not reachable from %s", name, index))
		}
	}
	slices.Sort(problems)
	return problems
}

func TestDocumentationLinks(t *testing.T) {
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Skip("not a git checkout: the list of tracked files is unknown")
	}
	out, err := exec.CommandContext(t.Context(), "git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("list tracked files: %v", err)
	}
	var tracked []string
	pages := map[string]page{}
	for name := range strings.SplitSeq(strings.TrimRight(string(out), "\x00"), "\x00") {
		content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if os.IsNotExist(err) { // deleted but not yet staged
			continue
		}
		tracked = append(tracked, name)
		if !strings.EqualFold(path.Ext(name), ".md") || strings.HasPrefix(name, history) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		pages[name] = parsePage(string(content))
	}
	if _, ok := pages[index]; !ok {
		t.Fatalf("%s is not tracked", index)
	}
	for _, problem := range checkLinks(tracked, pages) {
		t.Error(problem)
	}
}

// The check itself must notice what it claims to notice.
func TestCheckLinks(t *testing.T) {
	sources := map[string]string{
		index: "# Index\n[a](a.md#a-title-with-code-name) [dir](sub/) [web](https://example.com/x.md)\n" +
			"[twice](a.md#again-1) <a href=\"a.md\">a</a> `[not](span.md)`\n" +
			"```\n[not](fenced.md)\n```\n",
		"docs/a.md":          "## A title, with `code <name>`!\n## Again\n## Again\n[gone](gone.md) [bad](#nowhere)\n\n[ref]: missing.png\n",
		"docs/sub/README.md": "[up](../a.md#again)\n",
		"docs/orphan.md":     "[back](README.md)\n",
		"README.md":          "[out](local-only.md)\n",
	}
	var tracked []string
	pages := map[string]page{}
	for name, content := range sources {
		tracked = append(tracked, name)
		pages[name] = parsePage(content)
	}
	want := []string{
		`README.md: broken link "local-only.md"`,
		`docs/a.md: broken anchor "#nowhere"`,
		`docs/a.md: broken link "gone.md"`,
		`docs/a.md: broken link "missing.png"`,
		`docs/orphan.md: not reachable from docs/README.md`,
	}
	if got := checkLinks(tracked, pages); !slices.Equal(got, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
