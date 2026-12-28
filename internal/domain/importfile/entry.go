package importfile

import (
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// entry is one mapping of a file with the names that may stand in it.
type entry struct {
	Place
	r     *reader
	nodes map[string]*yaml.Node
}

// document reads one YAML or JSON text; nil after a mistake.
func (r *reader) document(file File) *yaml.Node {
	at := func(line int, message string) *yaml.Node {
		r.add(Mistake{File: shown(file.Name), Line: line, Message: message})
		return nil
	}
	text := file.Text
	if isJSON(text) {
		text = joinSurrogates(text)
	}
	decoder := yaml.NewDecoder(strings.NewReader(text))
	var root, extra yaml.Node
	if err := decoder.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return at(0, "the file is empty")
		}
		return at(syntaxProblem(text, err))
	}
	if err := decoder.Decode(&extra); err == nil {
		return at(extra.Line, "a second document starts here; put everything into one, without  ---")
	} else if !errors.Is(err, io.EOF) {
		return at(syntaxProblem(text, err))
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return at(1, "the file is empty")
	}
	if !r.plain(root.Content[0], Place{File: shown(file.Name)}, 0) {
		return nil
	}
	return root.Content[0]
}

// maxDepth is more than any right file needs.
const maxDepth = 12

// plain refuses what ADR-077 §2 leaves out of YAML, everywhere in the file.
func (r *reader) plain(node *yaml.Node, place Place, depth int) bool {
	place.Line = node.Line
	switch {
	case depth > maxDepth:
		r.add(place.Mistake("", "this is nested too deeply"))
		return false
	case node.Kind == yaml.AliasNode || node.Anchor != "":
		r.add(place.Mistake("", "write the value out: anchors (&name) and aliases (*name) are not used here; a text that starts with & or * needs quotes"))
		return false
	case node.Tag == "!!merge":
		r.add(place.Mistake("", "write each field out instead of  <<"))
		return false
	case node.Style&yaml.TaggedStyle != 0:
		r.add(place.Mistake("", "remove the tag that starts with !; a text that starts with ! needs quotes"))
		return false
	}
	ok := true
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 && child.Kind != yaml.ScalarNode {
			r.add(Place{File: place.File, Line: child.Line}.Mistake("", "the name of a field must be one word"))
			return false
		}
		ok = r.plain(child, place, depth+1) && ok
	}
	return ok
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

// syntaxProblem says what is wrong with a text that is no YAML. The words of
// the library quote its own state and are not passed on.
func syntaxProblem(text string, err error) (int, string) {
	for i, line := range strings.Split(text, "\n") {
		if indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]; strings.Contains(indent, "\t") && strings.TrimSpace(line) != "" {
			return i + 1, "this line starts with a tab; use spaces"
		}
	}
	line := 0
	if found := yamlLine.FindStringSubmatch(err.Error()); found != nil {
		if at, err := strconv.Atoi(found[1]); err == nil {
			line = at
		}
	}
	line = max(line, 1)
	what := err.Error()
	if strings.Contains(what, "did not find expected") {
		line++ // its parser counts from 0, its scanner from 1
	}
	for _, known := range []struct{ part, message string }{
		{"did not find expected ',' or ']'", "a bracket [ is not closed, or a comma is missing"},
		{"did not find expected ',' or '}'", "a bracket { is not closed, or a comma is missing"},
		{"unexpected end of stream", "a quote is not closed"},
		{"mapping values are not allowed", "a colon cannot stand here; put a text with a colon in quotes, and check the spaces at the start of the line"},
		{"could not find expected ':'", "a colon is missing after the name of a field, as in  name: shop"},
		{"did not find expected key", "the spaces at the start of this line, or of the one below it, do not fit"},
		{"did not find expected '-' indicator", "the spaces at the start of this line, or of the one below it, do not fit"},
		{"control characters are not allowed", "there is a character that cannot be printed"},
		{"cannot start any token", "this character cannot start a value; put the text in quotes"},
	} {
		if strings.Contains(what, known.part) {
			return line, known.message
		}
	}
	return line, "this is not valid YAML; check the spaces at the start of the line, the quotes and the brackets"
}

// entry reads a mapping. Every name that is not in allowed is a mistake; a nil
// allowed takes any.
func (r *reader) entry(node *yaml.Node, place Place, allowed []string) *entry {
	place.Line = node.Line
	if node.Kind != yaml.MappingNode {
		if len(allowed) > 0 {
			r.add(place.Mistake("", "this must be written as  %s: …, one field in each line", allowed[0]))
		}
		return nil
	}
	e := &entry{Place: place, r: r, nodes: map[string]*yaml.Node{}}
	e.fields = map[string]int{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if place.Line == 0 || i == 0 {
			e.Line = key.Line
		}
		at := Place{File: place.File, Line: key.Line, Thing: place.Thing}
		switch {
		case allowed != nil && !slices.Contains(allowed, key.Value):
			r.add(at.Mistake("", "%s", unknownWord(key.Value, allowed)))
			if near := nearest(key.Value, allowed); near != "" && !e.Has(near) {
				e.fields[near] = key.Line // so it is not called missing as well
			}
		case e.nodes[key.Value] != nil:
			r.add(at.Mistake("", "%q stands here twice", shown(key.Value)))
		case value.Tag == "!!null" && value.Kind == yaml.ScalarNode:
			r.add(at.Mistake("", "%s has no value; write one or remove the line", shown(key.Value)))
			e.fields[key.Value] = key.Line
		default:
			e.nodes[key.Value], e.fields[key.Value] = value, key.Line
		}
	}
	return e
}

func (e *entry) wrong(field, format string, args ...any) { e.r.add(e.Mistake(field, format, args...)) }

func (e *entry) check(field string, err error) {
	if err != nil {
		e.wrong(field, "%s", Plain(err))
	}
}

// Plain is a refusal of the domain without its class.
func Plain(err error) string {
	text := err.Error()
	for _, class := range []error{domain.ErrInvalidInput, resource.ErrInvalidResource} {
		text = strings.TrimPrefix(text, class.Error()+": ")
	}
	return shownLong(text)
}

func shownLong(text string) string {
	if len(text) > 300 {
		text = strings.ToValidUTF8(text[:300], "") + "…"
	}
	return text
}

// text is a string field; missing says what to write when it must be there.
func (e *entry) text(field string, needed bool, missing string) string {
	node := e.nodes[field]
	if node == nil {
		if needed && !e.Has(field) {
			if missing == "" {
				missing = "every entry has one"
			}
			e.wrong(field, "%s is missing: %s", field, missing)
		}
		return ""
	}
	return e.r.scalar(node, Place{File: e.File, Line: node.Line, Thing: e.Thing}, field)
}

func (r *reader) scalar(node *yaml.Node, at Place, field string) string {
	switch {
	case node.Kind != yaml.ScalarNode:
		r.add(at.Mistake("", "%s must be one text", shown(field)))
	case node.Tag != "!!str":
		r.add(at.Mistake("", "%s must be in quotes:  %s: \"%s\"", shown(field), shown(field), shown(node.Value)))
	case strings.TrimSpace(node.Value) == "":
		r.add(at.Mistake("", "%s is empty; write a value or remove the line", shown(field)))
	default:
		return node.Value
	}
	return ""
}

func (e *entry) number(field string) int {
	node := e.nodes[field]
	if node == nil {
		return 0
	}
	number, err := strconv.Atoi(node.Value)
	if node.Kind != yaml.ScalarNode || node.Tag != "!!int" || err != nil {
		e.wrong(field, "%s must be a whole number", field)
		if node.Kind == yaml.ScalarNode {
			node.Tag = "!!wrong" // said once
		}
		return 0
	}
	return number
}

func (e *entry) flag(field string) bool {
	node := e.nodes[field]
	if node == nil {
		return false
	}
	if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		e.wrong(field, "%s must be true or false", field)
	}
	return strings.EqualFold(node.Value, "true")
}

func (e *entry) list(field string) []*yaml.Node {
	node := e.nodes[field]
	if node == nil {
		return nil
	}
	if node.Kind != yaml.SequenceNode {
		e.wrong(field, "%s is a list: each entry starts with  - ", field)
		return nil
	}
	return node.Content
}

// otherWords are words of other programs, and what they are called here.
var otherWords = map[string]string{
	"environment": "env", "environments": "envs", "namespace": "env", "server": "hosts", "servers": "hosts", "host": "hosts",
	"configuration": "config", "configurations": "configs", "configs": "config", "config": "configs", "template": "templates",
	"assignment": "assignments", "ip": "address", "hostname": "address", "labels": "tags", "label": "tags", "tag": "tags",
	"command": "program", "cmd": "program", "arguments": "args", "arg": "args", "profile": "access", "credential": "access",
	"selector": "targets", "on": "targets", "hosts": "targets", "target": "targets", "timeout": "timeoutSeconds",
	"max": "maxTargets", "fingerprint": "hostKey", "depends_on": "requires", "dependsOn": "requires", "source": "contentFile",
	"src": "contentFile", "dest": "path", "permissions": "mode", "user": "owner", "env": "envs", "ensure": "state", "status": "state",
}

// unknownWord answers a name that is not known here, by the nearest one.
func unknownWord(word string, allowed []string) string {
	if near := nearest(word, allowed); near != "" {
		return "there is no \"" + shown(word) + "\" here. Did you mean \"" + near + "\"?"
	}
	return "there is no \"" + shown(word) + "\" here. Allowed: " + strings.Join(allowed, ", ")
}

func nearest(word string, allowed []string) string {
	if other := otherWords[strings.ToLower(word)]; slices.Contains(allowed, other) {
		return other
	}
	return Nearest(word, allowed)
}

// Nearest is the one of the words that was probably meant, or "".
func Nearest(word string, words []string) string {
	best, distance := "", 3
	if len(word) < 5 {
		distance = 2
	}
	if len(word) > 80 {
		return ""
	}
	for _, candidate := range words {
		if d := editDistance(strings.ToLower(word), strings.ToLower(candidate)); d < distance {
			best, distance = candidate, d
		}
	}
	return best
}

// farApart is what editDistance says of words that are not alike.
const farApart = 4

// editDistance counts inserted, removed, changed and swapped characters, as
// long as there are fewer than farApart. A cell further than that from the
// diagonal cannot lead to such a number, so it is not looked at.
func editDistance(a, b string) int {
	if len(a)-len(b) >= farApart || len(b)-len(a) >= farApart {
		return farApart
	}
	width := len(b) + 1
	before, last, row := make([]int, width), make([]int, width), make([]int, width)
	for j := range last {
		last[j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := range row {
			row[j] = farApart
		}
		row[0] = min(i, farApart)
		for j := max(1, i-farApart+1); j <= min(len(b), i+farApart-1); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			row[j] = min(last[j]+1, row[j-1]+1, last[j-1]+cost, farApart)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, last, row = last, row, before
	}
	return min(last[len(b)], farApart)
}

// joinSurrogates writes the escaped surrogate pairs of a JSON text out, which
// a YAML reader takes apart. The number of lines stays the same.
func joinSurrogates(text string) string {
	if !strings.Contains(text, `\u`) {
		return text
	}
	unit := func(at int) (rune, bool) {
		if at+6 > len(text) || text[at] != '\\' || text[at+1] != 'u' {
			return 0, false
		}
		value, err := strconv.ParseUint(text[at+2:at+6], 16, 16)
		return rune(value), err == nil //nolint:gosec // 16 bits
	}
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			out.WriteByte(text[i])
			continue
		}
		if high, ok := unit(i); ok {
			if low, ok := unit(i + 6); ok && utf16.IsSurrogate(high) && utf16.IsSurrogate(low) {
				out.WriteRune(utf16.DecodeRune(high, low))
				i += 11
				continue
			}
		}
		out.WriteByte(text[i])
		if i++; i < len(text) {
			out.WriteByte(text[i])
		}
	}
	return out.String()
}
