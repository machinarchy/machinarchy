package importfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
	"go.yaml.in/yaml/v3"
)

// Written is an import as a file (ADR-128 §6).
type Written struct {
	File File
	// Files are the normal files that contentFile names (ADR-132 §1).
	Files   []File
	LeftOut []LeftOut
}

// LeftOut is a thing that the file cannot say, with the reason.
type LeftOut struct {
	// Section is one of the lists of the file, such as "hosts".
	Section string
	Name    string
	Env     string
	Why     string
}

// Write makes the file of an import; with folder the texts of its files go to
// files of their own. Each entry is read back before it is taken, so whatever
// stands in the file means what the server has.
func Write(in Import, folder bool) *Written {
	w := &writer{out: &Written{}, name: in.Name, folder: folder, taken: map[string]bool{}, sections: map[string]*yaml.Node{}}
	w.out.File.Name = in.Name + ".yaml"
	for _, env := range in.Envs {
		e := newMapping("name", env.Name)
		e.text("description", env.Description)
		e.flag("protected", env.Protected)
		w.add("envs", env.Name, "", e, nil, func(got *Import) bool { return got.Envs[0].Description == env.Description })
	}
	for _, host := range in.Hosts {
		e := newMapping("name", host.Name)
		e.text("address", host.Address)
		e.text("env", host.Env)
		e.text("access", host.Access)
		e.put("tags", tagsNode(host.Tags))
		w.add("hosts", host.Name, host.Env, e, nil, func(got *Import) bool {
			return got.Hosts[0].Address == host.Address && maps.Equal(got.Hosts[0].Tags, host.Tags)
		})
	}
	for _, template := range in.Templates {
		w.template(template)
	}
	for _, config := range in.Configs {
		w.config(config)
	}
	for _, assignment := range in.Assignments {
		w.assignment(assignment)
	}
	w.out.File.Text = encode(w.document())
	return w.out
}

type writer struct {
	out      *Written
	name     string
	folder   bool
	taken    map[string]bool // the names of files, in lower case
	sections map[string]*yaml.Node
}

func (w *writer) document() *yaml.Node {
	root := newMapping("name", w.name)
	for _, section := range sections {
		root.put(section, w.sections[section])
	}
	return root.node
}

// add takes an entry when it reads back as the same thing.
func (w *writer) add(section, name, env string, e *mapping, files []File, same func(*Import) bool) {
	why := "it cannot be written so that it reads back as the same"
	// Some texts do not survive the form that is easiest to read, so the second
	// try puts them in quotes.
	for _, quoted := range []bool{false, true} {
		if quoted {
			quoteAll(e.node)
		}
		alone := &writer{name: "x", sections: map[string]*yaml.Node{section: list(e.node)}}
		got, mistakes := Parse(File{Name: "x.yaml", Text: encode(alone.document())}, files)
		if len(mistakes) > 0 {
			why = mistakes[0].Message
			continue
		}
		if !same(got) {
			continue
		}
		if w.sections[section] == nil {
			w.sections[section] = list()
		}
		w.sections[section].Content = append(w.sections[section].Content, e.node)
		w.out.Files = append(w.out.Files, files...)
		for _, file := range files {
			w.taken[strings.ToLower(file.Name)] = true
		}
		return
	}
	w.leave(section, name, env, why)
}

func (w *writer) leave(section, name, env, why string) {
	w.out.LeftOut = append(w.out.LeftOut, LeftOut{Section: section, Name: name, Env: env, Why: why})
}

func (w *writer) template(template Template) {
	spec := template.Spec
	e := newMapping("name", template.Name)
	e.text("description", spec.Description)
	e.text("program", spec.Program)
	if len(spec.Args) > 0 {
		args := list()
		for _, arg := range spec.Args {
			if arg.Param == nil {
				args.Content = append(args.Content, textNode(*arg.Value))
				continue
			}
			param := newMapping("name", arg.Param.Name)
			param.text("label", arg.Param.Label)
			param.text("type", arg.Param.Type)
			param.text("default", arg.Param.Default)
			param.texts("allowed", arg.Param.Allowed)
			args.Content = append(args.Content, (&mapping{}).put("param", param.node).node)
		}
		e.put("args", args)
	}
	if spec.Targets != nil {
		targets := &mapping{}
		targets.text("selector", spec.Targets.Selector)
		targets.texts("include", spec.Targets.Include)
		targets.texts("exclude", spec.Targets.Exclude)
		targets.flag("all", spec.Targets.All)
		targets.texts("groups", spec.Targets.Groups)
		e.put("targets", targets.node)
	}
	e.number("timeoutSeconds", spec.TimeoutSeconds)
	e.number("concurrency", spec.Concurrency)
	if spec.Retry != nil {
		retry := &mapping{}
		retry.number("maxAttempts", spec.Retry.MaxAttempts)
		retry.number("backoffSeconds", spec.Retry.BackoffSeconds)
		e.put("retry", retry.node)
	}
	w.add("templates", template.Name, "", e, nil, func(got *Import) bool {
		before, err := json.Marshal(spec)
		after, err2 := json.Marshal(got.Templates[0].Spec)
		return err == nil && err2 == nil && bytes.Equal(before, after)
	})
}

func (w *writer) config(config Config) {
	raw, err := json.Marshal(config.Parsed.Document.Items)
	if err != nil {
		w.leave("configs", config.Name, "", "its items cannot be read")
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	items, err := jsonNode(decoder)
	if err != nil {
		w.leave("configs", config.Name, "", "its items cannot be read")
		return
	}
	var files []File
	for _, item := range items.Content {
		if spec := child(item, "spec"); spec != nil && value(item, "type") == configv1.TypeFile {
			files = w.contentLast(config.Name, spec, files)
		}
	}
	e := newMapping("name", config.Name)
	e.put("items", items)
	w.add("configs", config.Name, "", e, files, func(got *Import) bool { return got.Configs[0].Parsed.SHA256 == config.Parsed.SHA256 })
}

// contentLast puts the text of a file at the end of its item, and into a file of
// its own when a folder is written.
func (w *writer) contentLast(config string, spec *yaml.Node, files []File) []File {
	for i := 0; i+1 < len(spec.Content); i += 2 {
		if spec.Content[i].Value != "content" {
			continue
		}
		key, text := spec.Content[i], spec.Content[i+1]
		spec.Content = append(slices.Delete(spec.Content, i, i+2), key, text)
		if !w.folder || text.Value == "" || len(w.out.Files)+len(files) >= maxFiles {
			return files
		}
		name := w.freeName(config, path.Base(value(spec, "path")), files)
		files = append(files, File{Name: name, Text: text.Value})
		key.Value, *text = contentFile, *textNode(name)
		return files
	}
	return files
}

// freeName is a name for the file at path on a server: in a folder of its
// configuration, with letters that every system takes. It does not start with a
// dot, so that no text of a configuration becomes a file that Git obeys.
func (w *writer) freeName(config, base string, files []File) string {
	base = strings.TrimLeft(strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-", c) {
			return c
		}
		return '_'
	}, base), ".")
	if base == "" {
		base = "file"
	}
	if len(base) > 100 {
		base = base[:100]
	}
	ending := path.Ext(base)
	for number := 1; ; number++ {
		name := config + "/" + base
		if number > 1 {
			name = config + "/" + strings.TrimSuffix(base, ending) + "-" + strconv.Itoa(number) + ending
		}
		used := func(file File) bool { return strings.EqualFold(file.Name, name) }
		if !w.taken[strings.ToLower(name)] && !slices.ContainsFunc(files, used) {
			return name
		}
	}
}

func (w *writer) assignment(assignment Assignment) {
	e := newMapping("name", assignment.Name)
	e.text("config", assignment.Config)
	if assignment.Revision > 0 {
		e.put("revision", numberNode(strconv.FormatUint(assignment.Revision, 10)))
	}
	e.text("env", assignment.Env)
	e.text("targets", assignment.Targets.Text())
	e.text("except", strings.Join(assignment.Except, ","))
	e.number("maxTargets", assignment.MaxTargets)
	e.text("mode", assignment.Mode)
	e.number("maxBatchSize", assignment.MaxBatchSize)
	e.flag("localConvergence", assignment.LocalConvergence)
	e.number("localIntervalSeconds", assignment.LocalIntervalSeconds)
	e.number("localWindowSeconds", assignment.LocalWindowSeconds)
	w.add("assignments", assignment.Name, assignment.Env, e, nil, func(got *Import) bool {
		return reflect.DeepEqual(got.Assignments[0].Targets, assignment.Targets) && slices.Equal(got.Assignments[0].Except, assignment.Except)
	})
}

// Text writes the targets as ParseTargets reads them.
func (t Targets) Text() string {
	if t.All {
		return "all"
	}
	return strings.Join(append(slices.Clone(t.Names), t.Terms...), ",")
}

// mapping is a mapping node that is filled field by field. What is empty is not
// written: the file says only what there is.
type mapping struct{ node *yaml.Node }

func newMapping(field, text string) *mapping {
	return (&mapping{}).put(field, textNode(text))
}

func (m *mapping) put(field string, value *yaml.Node) *mapping {
	if m.node == nil {
		m.node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	if value != nil {
		m.node.Content = append(m.node.Content, textNode(field), value)
	}
	return m
}

func (m *mapping) text(field, text string) {
	if text != "" {
		m.put(field, textNode(text))
	}
}

func (m *mapping) texts(field string, texts []string) {
	if len(texts) == 0 {
		return
	}
	node := list()
	for _, text := range texts {
		node.Content = append(node.Content, textNode(text))
	}
	m.put(field, node)
}

func (m *mapping) number(field string, number int) {
	if number != 0 {
		m.put(field, numberNode(strconv.Itoa(number)))
	}
}

func (m *mapping) flag(field string, on bool) {
	if on {
		m.put(field, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	}
}

func tagsNode(tags map[string]string) *yaml.Node {
	if len(tags) == 0 {
		return nil
	}
	node := &mapping{}
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		node.put(key, textNode(tags[key]))
	}
	return node.node
}

func textNode(text string) *yaml.Node {
	node := &yaml.Node{}
	node.SetString(text)
	return node
}

func numberNode(number string) *yaml.Node {
	tag := "!!int"
	if strings.ContainsAny(number, ".eE") {
		tag = "!!float"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: number}
}

func list(nodes ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: nodes}
}

// jsonNode reads the next JSON value and keeps the order of its fields.
func jsonNode(decoder *json.Decoder) (*yaml.Node, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token := token.(type) {
	case json.Delim:
		node := list()
		if token == '{' {
			node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		for decoder.More() {
			next, err := jsonNode(decoder)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, next)
		}
		_, err := decoder.Token()
		return node, err
	case string:
		return textNode(token), nil
	case json.Number:
		return numberNode(token.String()), nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(token)}, nil
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	return nil, fmt.Errorf("unknown JSON token %T", token)
}

func quoteAll(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" {
		node.Style = yaml.DoubleQuotedStyle
	}
	for i, below := range node.Content {
		if node.Kind != yaml.MappingNode || i%2 == 1 {
			quoteAll(below)
		}
	}
}

// encode writes a document. An error leaves the text short, and then it does
// not read back as the same.
func encode(node *yaml.Node) string {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(node), encoder.Close()); err != nil {
		return ""
	}
	return out.String()
}
