// Package importfile reads the file of `machinarchy import` (ADR-128 §2). It
// knows the words and the shape of the file and nothing about what the server
// has. Every mistake comes at once, each with its file, line, thing and the
// right word, or the words that are allowed (ADR-128 §9).
package importfile

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Bounds of one import (ADR-128 §2).
const (
	MaxBytes  = 1 << 20 // the file and every file that it names
	MaxHosts  = 100
	MaxOthers = 100
	maxFiles  = 100
	// MaxMistakes bounds what one answer lists.
	MaxMistakes = 50
	maxFileName = 255
)

// File is one text with the name it has beside the import. The name is only a
// name: nothing here or on the server opens it.
type File struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Mistake is one thing to fix. It may quote a word of the file.
type Mistake struct {
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	// Thing says what it is about, such as "hosts, web-01".
	Thing   string `json:"thing,omitempty"`
	Message string `json:"message"`
}

// Place is where a part of the file stands.
type Place struct {
	File string
	Line int
	// Thing is as in Mistake; fields holds the line of each field.
	Thing  string
	fields map[string]int
}

// Mistake returns one about the field, or about the whole entry when the field
// is not there.
func (p Place) Mistake(field, format string, args ...any) Mistake {
	line := p.Line
	if at, ok := p.fields[field]; ok {
		line = at
	}
	return Mistake{File: p.File, Line: line, Thing: p.Thing, Message: fmt.Sprintf(format, args...)}
}

// Has reports whether the entry says something about the field.
func (p Place) Has(field string) bool { _, ok := p.fields[field]; return ok }

// Import is a file that can be compared with the server.
type Import struct {
	Place
	Name        string
	Envs        []Env
	Hosts       []Host
	Templates   []Template
	Configs     []Config
	Assignments []Assignment
	// Notes are worth saying and no mistakes, such as line ends of Windows.
	Notes []string
}

// Env is one environment. It is only made, never changed.
type Env struct {
	Place
	Name        string
	Description string
	Protected   bool
}

// NoAccess is the access of a host that shall have no access entry.
const NoAccess = "none"

// Host is one server. What the file does not say, Has reports as absent.
type Host struct {
	Place
	Name string
	// Address is HOST:PORT.
	Address string
	Env     string
	Access  string
	Tags    map[string]string
	HostKey string
}

// Template is a run template.
type Template struct {
	Place
	Name string
	Spec resource.RunTemplateSpec
}

// Config is a configuration, with the files it names put in their place.
type Config struct {
	Place
	Name   string
	Parsed *resource.ParsedConfiguration
}

// Assignment brings a configuration to servers.
type Assignment struct {
	Place
	Name   string
	Config string
	// Revision 0 is the one that this import has or stores.
	Revision uint64
	Env      string
	Targets  Targets
	Except   []string
	// The rest is what stays as it is on the server when Has says it is absent.
	MaxTargets           int
	Mode                 string
	MaxBatchSize         int
	LocalConvergence     bool
	LocalIntervalSeconds int
	LocalWindowSeconds   int
}

// Sections are the lists of the file, in the order they are saved.
var sections = []string{"envs", "hosts", "templates", "configs", "assignments"}

type reader struct {
	files map[string]string
	used  map[string]bool
	// documents and texts are what the named files were found to be, so that
	// each is read once, however often it is named. A nil document has a mistake.
	documents map[string]*resource.ParsedConfiguration
	texts     map[string]string
	// contentBytes counts the content of the configuration that is read.
	contentBytes int
	// searches counts how often an id like an unknown one was looked for.
	searches int
	// stopped says that a part over a bound was not read, so that a file it
	// may name is not called superfluous.
	stopped  bool
	out      Import
	mistakes []Mistake
}

func newReader() *reader {
	return &reader{files: map[string]string{}, used: map[string]bool{}, documents: map[string]*resource.ParsedConfiguration{}, texts: map[string]string{}}
}

// Parse reads the file and the files that it names. The import is only
// complete without mistakes.
func Parse(main File, others []File) (*Import, []Mistake) {
	r := newReader()
	r.out.Place = Place{File: shown(main.Name), Line: 1}
	r.takeFiles(main, others)
	if len(r.mistakes) == 0 {
		if root := r.document(main); root != nil {
			r.read(root, main.Name)
		}
		for _, name := range slices.Sorted(keysOf(r.files)) {
			if !r.used[name] && !r.stopped {
				r.add(Mistake{File: shown(name), Message: "this file was sent, but nothing in the import names it"})
			}
		}
	}
	return &r.out, Sorted(r.mistakes)
}

// Sorted orders mistakes by file and line and drops what is over the bound.
func Sorted(mistakes []Mistake) []Mistake {
	slices.SortStableFunc(mistakes, func(a, b Mistake) int { return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line)) })
	mistakes = slices.Compact(mistakes)
	if len(mistakes) > MaxMistakes {
		more := len(mistakes) - MaxMistakes
		mistakes = append(mistakes[:MaxMistakes:MaxMistakes], Mistake{File: mistakes[0].File, Message: fmt.Sprintf("and %d more", more)})
	}
	return mistakes
}

func keysOf[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for key := range m {
			if !yield(key) {
				return
			}
		}
	}
}

func (r *reader) add(m Mistake) { r.mistakes = append(r.mistakes, m) }

func (r *reader) takeFiles(main File, others []File) {
	total := len(main.Text)
	if len(others) > maxFiles {
		r.add(Mistake{File: shown(main.Name), Message: fmt.Sprintf("at most %d files can be named", maxFiles)})
		return
	}
	for _, file := range others {
		total += len(file.Text)
		name, ok := fileName("", file.Name)
		switch {
		case !ok || name != file.Name:
			r.add(Mistake{File: shown(file.Name), Message: "the name of a file must lead to the folder of the file you gave or below it, such as conf/nginx.conf"})
		case r.files[name] != "" || r.used[name]:
			r.add(Mistake{File: shown(name), Message: "this file was sent twice"})
		default:
			r.files[name] = file.Text
		}
	}
	if total > MaxBytes {
		r.add(Mistake{File: shown(main.Name), Message: "the file and the files that it names are together larger than 1 MiB"})
	}
}

// fileName is the name that from means when it names another file. It must stay
// in the folder of the import or below it.
func fileName(from, name string) (string, bool) {
	if name == "" || len(name) > maxFileName || path.IsAbs(name) || strings.ContainsAny(name, "\\:") || strings.ContainsFunc(name, unicode.IsControl) {
		return "", false
	}
	name = path.Join(path.Dir(from), name)
	return name, name != "." && name != ".." && !strings.HasPrefix(name, "../")
}

func (r *reader) read(root *yaml.Node, file string) {
	top := r.entry(root, Place{File: shown(file), Line: 1}, append([]string{"name"}, sections...))
	if top == nil {
		return
	}
	r.out.Place = top.Place
	if r.out.Name = top.text("name", true, "a name for the import, for example  name: shop"); r.out.Name != "" {
		top.check("name", resource.ValidateConfigurationName(r.out.Name))
	}
	lists, hosts, others := map[string][]*yaml.Node{}, 0, 0
	for _, section := range sections {
		lists[section] = top.list(section)
		if section == "hosts" {
			hosts = len(lists[section])
		} else {
			others += len(lists[section])
		}
	}
	if hosts > MaxHosts {
		r.add(top.Mistake("hosts", "there are %d hosts; an import takes at most %d. Split the file, each part with its own name", hosts, MaxHosts))
	}
	if others > MaxOthers {
		r.add(top.Mistake("", "there are %d other things; an import takes at most %d. Split the file, each part with its own name", others, MaxOthers))
	}
	if hosts > MaxHosts || others > MaxOthers {
		r.stopped = true
		return
	}
	for _, section := range sections {
		seen := map[string]int{}
		for i, node := range lists[section] {
			r.readEntry(section, i, node, file, seen)
		}
	}
}

var entryFields = map[string][]string{
	"envs":      {"name", "description", "protected"},
	"hosts":     {"name", "address", "env", "access", "tags", "hostKey"},
	"templates": {"name", "description", "program", "args", "targets", "timeoutSeconds", "concurrency", "retry"},
	"configs":   {"name", "items", "file"},
	"assignments": {"name", "config", "revision", "env", "targets", "except", "maxTargets", "mode", "maxBatchSize",
		"localConvergence", "localIntervalSeconds", "localWindowSeconds"},
}

func (r *reader) readEntry(section string, index int, node *yaml.Node, file string, seen map[string]int) {
	place := Place{File: shown(file), Line: node.Line, Thing: fmt.Sprintf("%s, entry %d", section, index+1)}
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if value := node.Content[i+1]; node.Content[i].Value == "name" && value.Kind == yaml.ScalarNode && value.Value != "" {
				place.Thing = section + ", " + shown(value.Value)
			}
		}
	}
	e := r.entry(node, place, entryFields[section])
	if e == nil {
		return
	}
	name := e.text("name", true, "")
	if name == "" {
		return
	}
	key := name
	switch section {
	case "envs":
		key = strings.ToLower(name)
		if !safeEnv(name) {
			e.wrong("name", "the name of an environment has letters, digits, '.', '_' and '-', and starts with a letter or digit")
		}
		r.out.Envs = append(r.out.Envs, Env{Place: e.Place, Name: name, Description: e.text("description", false, ""), Protected: e.flag("protected")})
	case "hosts":
		host := r.host(e, name)
		key = strings.ToLower(host.Env + "/" + name)
		r.out.Hosts = append(r.out.Hosts, host)
	case "templates":
		e.check("name", resource.ValidateConfigurationName(name))
		r.out.Templates = append(r.out.Templates, Template{Place: e.Place, Name: name, Spec: r.template(e)})
	case "configs":
		e.check("name", resource.ValidateConfigurationName(name))
		r.out.Configs = append(r.out.Configs, Config{Place: e.Place, Name: name, Parsed: r.config(e, file)})
	case "assignments":
		e.check("name", resource.ValidateConfigurationName(name))
		r.out.Assignments = append(r.out.Assignments, r.assignment(e, name))
	}
	if first, twice := seen[key]; twice {
		e.wrong("name", "this name is already used in line %d", first)
		return
	}
	seen[key] = e.fields["name"]
}

func (r *reader) host(e *entry, name string) Host {
	host := Host{Place: e.Place, Name: name}
	if len(name) > 253 || strings.ContainsFunc(name, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
		e.wrong("name", "the name of a host has 1 to 253 characters and no spaces")
	}
	if address := e.text("address", true, "for example  address: 10.0.1.11"); address != "" {
		var ok bool
		if host.Address, ok = Address(address); !ok {
			e.wrong("address", "an address is HOST or HOST:PORT, for example 10.0.0.5 or web.example.com:2222")
		}
	}
	host.Env = e.text("env", true, "the environment of the host, for example  env: staging")
	host.Access = e.text("access", false, "")
	if host.HostKey = e.text("hostKey", false, ""); host.HostKey != "" && !fingerprint.MatchString(host.HostKey) {
		e.wrong("hostKey", "a host key is the fingerprint that  ssh-keygen -lf FILE  prints, such as SHA256:Qm8k…")
	}
	node := e.nodes["tags"]
	if node == nil {
		return host
	}
	if node.Kind != yaml.MappingNode {
		e.wrong("tags", "tags are written as  tags: {tier: web, zone: a}")
		return host
	}
	host.Tags = map[string]string{}
	if len(node.Content) == 0 {
		return host
	}
	tags := r.entry(node, Place{File: e.File, Line: node.Line, Thing: e.Thing + ", tags"}, nil)
	for key := range tags.nodes {
		host.Tags[key] = tags.text(key, false, "")
		if err := domain.ValidateLabels(map[string]string{key: host.Tags[key]}); err != nil {
			if domain.ValidateLabelKey(key) != nil && reservedTag(key) {
				tags.wrong(key, "%q cannot be a tag: machinarchy uses this word itself, for example in  targets: %s=...", key, strings.ToLower(key))
			} else {
				tags.check(key, err)
			}
		} else if domain.IsFactSelectorKey(key) {
			tags.wrong(key, "a tag cannot start with %q: that is what a host says about itself", domain.FactSelectorPrefix)
		}
	}
	if len(host.Tags) > domain.MaxLabels {
		e.wrong("tags", "a host has at most %d tags", domain.MaxLabels)
	}
	return host
}

func reservedTag(key string) bool {
	return key != "" && domain.ValidateLabelKey(key+"x") == nil && domain.ValidateLabelKey(key) != nil
}

func (r *reader) assignment(e *entry, name string) Assignment {
	out := Assignment{Place: e.Place, Name: name,
		Config: e.text("config", true, "which configuration it brings, for example  config: nginx"),
		Env:    e.text("env", true, "the environment of its servers, for example  env: staging"), Mode: e.text("mode", false, "")}
	if out.Env != "" && !safeEnv(out.Env) {
		e.wrong("env", "the name of an environment has letters, digits, '.', '_' and '-'")
	}
	if targets := e.text("targets", true, "which servers of the environment it is for, for example  targets: tier=web  or  targets: all"); targets != "" {
		var problem string
		if out.Targets, problem = ParseTargets(targets); problem != "" {
			e.wrong("targets", "%s", problem)
		}
	}
	if except := e.text("except", false, ""); except != "" {
		parsed, problem := ParseTargets(except)
		if problem != "" || len(parsed.Terms) > 0 || parsed.All {
			e.wrong("except", "except takes names of hosts, such as web-02,web-03")
		}
		out.Except = parsed.Names
	}
	if out.Mode != "" && out.Mode != resource.ModeDetect && out.Mode != resource.ModeEnforce {
		e.wrong("mode", "mode cannot be %q. Allowed: %s, %s", shown(out.Mode), resource.ModeDetect, resource.ModeEnforce)
	}
	switch out.MaxTargets = e.number("maxTargets"); {
	case !e.Has("maxTargets"):
		e.wrong("maxTargets", "say how many servers it may reach at most, for example  maxTargets: 10")
	case e.nodes["maxTargets"].Tag == "!!int" && (out.MaxTargets < 1 || out.MaxTargets > resource.MaxOperationTargets):
		e.wrong("maxTargets", "maxTargets must be 1 to %d", resource.MaxOperationTargets)
	}
	out.Revision = uint64(max(e.number("revision"), 0)) //nolint:gosec // not negative
	if e.Has("revision") && e.nodes["revision"].Tag == "!!int" && out.Revision == 0 {
		e.wrong("revision", "a revision is a number from 1; leave the line out for the one of this import")
	}
	out.MaxBatchSize, out.LocalIntervalSeconds, out.LocalWindowSeconds = e.number("maxBatchSize"), e.number("localIntervalSeconds"), e.number("localWindowSeconds")
	out.LocalConvergence = e.flag("localConvergence")
	return out
}

// shown makes a word of the file safe to repeat: printable and short.
func shown(text string) string {
	text = strings.Map(func(c rune) rune {
		if c == utf8.RuneError || !unicode.IsPrint(c) {
			return '?'
		}
		return c
	}, text)
	if runes := []rune(text); len(runes) > 60 {
		return string(runes[:60]) + "…"
	}
	return text
}

func safeEnv(env string) bool {
	for i, c := range env {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return env != "" && len(env) <= 63
}

// isJSON reports whether the text is JSON, which is read as YAML too.
func isJSON(text string) bool {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	return strings.HasPrefix(trimmed, "{") && json.Valid([]byte(text))
}
