package importfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// config reads the items of a configuration, in place or from a file, and puts
// the files that they name in their place. Nil after a mistake.
func (r *reader) config(e *entry, file string) *resource.ParsedConfiguration {
	switch {
	case e.Has("items") == e.Has("file"):
		e.wrong("file", "a configuration has either its  items:  here or a  file:  with them")
		return nil
	case e.Has("items"):
		if e.nodes["items"] == nil {
			return nil
		}
		return r.items(&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: e.Line, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "apiVersion", Line: e.Line}, {Kind: yaml.ScalarNode, Tag: "!!str", Value: configv1.APIVersion, Line: e.Line},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "items", Line: e.Line}, e.nodes["items"]}}, e.Place, file)
	}
	written := e.text("file", true, "")
	if written == "" {
		return nil
	}
	name, text, ok := r.named(e, "file", file, written)
	if !ok {
		return nil
	}
	parsed, read := r.documents[name]
	if !read {
		switch {
		case len(text) > configv1.MaxSubmittedBytes:
			r.stopped = true
			e.wrong("file", "%q has %d KiB; a list of items has at most %d KiB", shown(written), (len(text)+1023)/1024, configv1.MaxSubmittedBytes/1024)
		case text != "" && !itemsWord.MatchString(text):
			e.wrong("file", "%q is not a list of items. Did you mean  contentFile  in an item?", shown(written))
		default:
			parsed = r.configDocument(File{Name: name, Text: text}, e.Thing)
		}
		r.documents[name] = parsed
	}
	if parsed == nil {
		return nil // said once
	}
	own := *parsed
	return &own
}

// itemsWord finds the word that every configuration has, also one with a
// mistake in its form, which gets its line.
var itemsWord = regexp.MustCompile(`(?m)(^|[{,"'\s])items["']?\s*:`)

func (r *reader) configDocument(file File, thing string) *resource.ParsedConfiguration {
	if len(file.Text) > configv1.MaxSubmittedBytes {
		r.stopped = true
		r.add(Mistake{File: shown(file.Name), Thing: thing, Message: refusalText(configv1.FieldError{Code: configv1.CodeTooLarge})})
		return nil
	}
	root := r.document(file)
	if root == nil {
		return nil
	}
	return r.items(root, Place{File: shown(file.Name), Line: root.Line, Thing: thing}, file.Name)
}

// ParseConfiguration reads one configuration document with the files that its
// items name, as `configs create` sends them.
func ParseConfiguration(document File, others []File) (*resource.ParsedConfiguration, []Mistake) {
	r := newReader()
	r.takeFiles(document, others)
	var parsed *resource.ParsedConfiguration
	if len(r.mistakes) == 0 {
		parsed = r.configDocument(document, "")
		for _, name := range slices.Sorted(maps.Keys(r.files)) {
			if !r.used[name] && !r.stopped {
				r.add(Mistake{File: shown(name), Message: "this file was sent, but nothing in the configuration names it"})
			}
		}
	}
	if len(r.mistakes) > 0 {
		return nil, Sorted(r.mistakes)
	}
	return parsed, nil
}

// named finds a file that a field of the entry names, beside the file it
// stands in.
func (r *reader) named(e *entry, field, from, written string) (name, text string, ok bool) {
	name, ok = fileName(from, written)
	if !ok {
		e.wrong(field, "%q must be in the folder of the file you gave or below it, written with / and without ..", shown(written))
		return "", "", false
	}
	text, ok = r.files[name]
	if !ok {
		e.wrong(field, "there is no file %q beside %s", shown(written), e.File)
		return "", "", false
	}
	r.used[name] = true
	return name, text, true
}

var privateKey = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|(?m)^PuTTY-User-Key-File-\d`)

// items checks every item, names the right words, and gives what is left to
// the reader of every other configuration, which has the last word.
func (r *reader) items(root *yaml.Node, place Place, file string) *resource.ParsedConfiguration {
	before := len(r.mistakes)
	r.contentBytes = 0
	refuse := func(line int, code configv1.Code) *resource.ParsedConfiguration {
		r.stopped = true
		r.add(Place{File: place.File, Line: line, Thing: place.Thing}.Mistake("", "%s", refusalText(configv1.FieldError{Code: code})))
		return nil
	}
	if root.Kind == yaml.MappingNode {
		var list *yaml.Node
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "items" {
				list = root.Content[i+1]
			}
		}
		if list != nil && list.Kind == yaml.SequenceNode {
			if len(list.Content) > configv1.MaxItems {
				return refuse(list.Line, configv1.CodeTooManyItems)
			}
			ids, edges := idsAndRequires(list.Content)
			if edges > configv1.MaxEdges {
				return refuse(list.Line, configv1.CodeTooManyDependencies)
			}
			for i, item := range list.Content {
				r.item(item, Place{File: place.File, Line: item.Line, Thing: join(place.Thing, itemName(item, i))}, ids, file)
			}
		}
	}
	switch {
	case len(r.mistakes) > before:
		return nil
	case r.contentBytes > configv1.MaxCanonicalBytes: // more than the whole document may have
		return refuse(place.Line, configv1.CodeTooLarge)
	}
	parsed, err := resource.ParseConfigurationNode(root)
	if err == nil {
		return parsed
	}
	var refused *resource.ConfigurationError
	if !errors.As(err, &refused) {
		r.add(place.Mistake("", "the items cannot be read"))
		return nil
	}
	for _, refusal := range refused.Errors {
		at, thing := lineAt(root, refusal.Field), place.Thing
		if refusal.ItemID != "" {
			thing = join(thing, "item "+refusal.ItemID)
		}
		r.add(Place{File: place.File, Line: at, Thing: thing}.Mistake("", "%s", refusalText(refusal)))
	}
	return nil
}

// idsAndRequires are the ids of the items, and how many entries they have under
// requires in all.
func idsAndRequires(items []*yaml.Node) (map[string]bool, int) {
	ids, edges := map[string]bool{}, 0
	for _, item := range items {
		ids[value(item, "id")] = true
		if requires := child(item, "requires"); requires != nil {
			edges += len(requires.Content)
		}
	}
	return ids, edges
}

func join(thing, more string) string {
	if thing == "" {
		return more
	}
	return thing + ", " + more
}

func itemName(item *yaml.Node, index int) string {
	if id := value(item, "id"); id != "" {
		return "item " + shown(id)
	}
	return fmt.Sprintf("item %d", index+1)
}

// value is the text of a field of a mapping, or "".
func value(node *yaml.Node, field string) string {
	if found := child(node, field); found != nil && found.Kind == yaml.ScalarNode {
		return found.Value
	}
	return ""
}

func child(node *yaml.Node, field string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == field {
			return node.Content[i+1]
		}
	}
	return nil
}

// lineAt is the line of a JSON pointer, or of the nearest thing around it.
func lineAt(node *yaml.Node, pointer string) int {
	line := node.Line
	for _, step := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		var next *yaml.Node
		if index, err := strconv.Atoi(step); err == nil && node.Kind == yaml.SequenceNode && index < len(node.Content) {
			next = node.Content[index]
		} else {
			next = child(node, step)
		}
		if next == nil {
			return line
		}
		node, line = next, next.Line
	}
	return line
}

// refusalText is a code of the protocol in words.
func refusalText(refusal configv1.FieldError) string {
	field := refusal.Field[strings.LastIndex(refusal.Field, "/")+1:]
	if field == "" {
		field = "the document"
	}
	words := map[configv1.Code]string{
		configv1.CodeRequired: "%s is missing", configv1.CodeInvalidType: "%s has the wrong kind of value; a text needs quotes",
		configv1.CodeInvalidValue: "the value of %s is not allowed", configv1.CodeFieldNotAllowed: "%s cannot stand here together with the other fields",
		configv1.CodeDuplicateID: "another item has the same %s", configv1.CodeDependencyCycle: "the items wait for each other: look at  requires",
		configv1.CodeTooLarge: "the configuration is too large: at most 48 KiB in all, and 32 KiB for one file", configv1.CodeTooManyItems: "at most 100 items",
		configv1.CodeTooManyDependencies: "too many entries under  requires", resource.CodeTargetConflict: "another item already manages the same thing",
		configv1.CodeUnsupportedItem: "%s is not known here; the first line of the file is  apiVersion: " + configv1.APIVersion,
		configv1.CodeDuplicateKey:    "a field stands here twice", configv1.CodeTooDeep: "this is nested too deeply",
	}[refusal.Code]
	if words == "" {
		return "the document cannot be read"
	}
	if strings.Contains(words, "%s") {
		return fmt.Sprintf(words, field)
	}
	return words
}

// property is what a schema of the protocol says about a field.
type property struct {
	Type    string `json:"type"`
	Enum    []string
	Pattern string `json:"pattern"`
}

type itemSchema struct {
	Required   []string            `json:"required"`
	Properties map[string]property `json:"properties"`
}

// itemSchemas are the schemas of the items (ADR-077 §3), so that a new field or
// value needs no text here.
var itemSchemas = sync.OnceValue(func() map[string]itemSchema {
	out := map[string]itemSchema{}
	for kind, raw := range map[string][]byte{configv1.TypeFile: configv1.FileSchema(), configv1.TypeDirectory: configv1.DirectorySchema(),
		configv1.TypePackage: configv1.PackageSchema(), configv1.TypeService: configv1.ServiceSchema(), configv1.TypeUser: configv1.UserSchema(),
		configv1.TypeGroup: configv1.GroupSchema()} {
		var schema itemSchema
		if err := json.Unmarshal(raw, &schema); err != nil {
			panic("the schema of " + kind + " cannot be read: " + err.Error())
		}
		out[kind] = schema
	}
	return out
})

// itemTypes in the order that people look for them.
var itemTypes = []string{configv1.TypeFile, configv1.TypeDirectory, configv1.TypePackage, configv1.TypeService, configv1.TypeUser, configv1.TypeGroup}

func (r *reader) item(node *yaml.Node, place Place, ids map[string]bool, file string) {
	e := r.entry(node, place, []string{"id", "type", "spec", "requires"})
	if e == nil {
		return
	}
	e.text("id", true, "a short name for the item, for example  id: conf")
	kind := e.text("type", true, "one of "+strings.Join(itemTypes, ", "))
	schema, known := itemSchemas()[kind]
	if kind != "" && !known {
		message := fmt.Sprintf("there is no type %q. Allowed: %s", shown(kind), strings.Join(itemTypes, ", "))
		if near := Nearest(kind, itemTypes); near != "" {
			message = fmt.Sprintf("there is no type %q. Did you mean %q?", shown(kind), near)
		}
		e.wrong("type", "%s", message)
	}
	requires := e.list("requires")
	if len(requires) > configv1.MaxRequires {
		e.wrong("requires", "there are %d entries under  requires; at most %d", len(requires), configv1.MaxRequires)
		requires = nil
	}
	for _, needed := range requires {
		if id := r.scalar(needed, Place{File: place.File, Line: needed.Line, Thing: place.Thing}, "requires"); id != "" && !ids[id] {
			r.add(Place{File: place.File, Line: needed.Line, Thing: place.Thing}.Mistake("", "requires names %q, but no item of this configuration has that id%s", shown(id),
				r.meant(id, ids)))
		}
	}
	spec := e.nodes["spec"]
	if !known {
		return
	}
	if spec == nil {
		if !e.Has("spec") {
			e.wrong("", "spec is missing: what the %s should be, for example  spec: {%s: …}", kind, schema.Required[0])
		}
		return
	}
	r.spec(spec, Place{File: place.File, Line: spec.Line, Thing: place.Thing}, kind, schema, file)
}

// meant looks for the id that was probably meant, for the first mistakes of the
// file only: more are not listed, and each search looks at every id.
func (r *reader) meant(word string, ids map[string]bool) string {
	if r.searches++; r.searches > MaxMistakes {
		return ""
	}
	if near := Nearest(word, slices.Sorted(maps.Keys(ids))); near != "" {
		return fmt.Sprintf(". Did you mean %q?", near)
	}
	return ""
}

const contentFile = "contentFile"

func (r *reader) spec(node *yaml.Node, place Place, kind string, schema itemSchema, file string) {
	allowed := slices.Clone(schema.Required)
	for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
		if !slices.Contains(allowed, name) {
			allowed = append(allowed, name)
		}
	}
	if kind == configv1.TypeFile {
		allowed = append(allowed, contentFile)
	}
	e := r.entry(node, place, allowed)
	if e == nil {
		return
	}
	for _, name := range schema.Required {
		if !e.Has(name) {
			e.wrong("", "%s is missing", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(e.nodes)) {
		if rule, ok := schema.Properties[name]; ok {
			r.property(e, name, rule, kind)
		}
	}
	if kind == configv1.TypeFile {
		r.content(e, node, file)
	}
}

func (r *reader) property(e *entry, name string, rule property, kind string) {
	node := e.nodes[name]
	at := Place{File: e.File, Line: node.Line, Thing: e.Thing}
	say := func(format string, args ...any) { r.add(at.Mistake("", format, args...)) }
	scalar := node.Kind == yaml.ScalarNode
	switch {
	case len(rule.Enum) > 0:
		if !scalar || !slices.Contains(rule.Enum, node.Value) {
			say("%s cannot be %q. Allowed: %s", name, shown(node.Value), strings.Join(rule.Enum, ", "))
		}
	case rule.Type == "boolean":
		if !scalar || node.Tag != "!!bool" {
			say("%s must be true or false", name)
		}
	case rule.Type == "integer":
		if !scalar || node.Tag != "!!int" {
			say("%s must be a whole number", name)
		}
	case rule.Type == "string" && !scalar:
		say("%s must be one text", name)
	case rule.Type == "string" && node.Tag != "!!str":
		example := shown(node.Value)
		if name == "mode" && !strings.HasPrefix(example, "0") {
			example = "0" + example
		}
		say("%s must be in quotes:  %s: \"%s\"", name, name, example)
	case rule.Pattern != "":
		if pattern, err := regexp.Compile(rule.Pattern); err != nil || pattern.MatchString(node.Value) {
			return
		}
		switch {
		case kind == configv1.TypeService && name == "name" && !strings.HasSuffix(node.Value, ".service"):
			say("the name of a service ends in .service:  name: %s.service", shown(node.Value))
		case name == "mode":
			say("mode is four digits that start with 0, for example  mode: \"0644\"")
		case name == "path" || name == "home" || name == "shell":
			say("%s must be a whole path from the root, such as /etc/motd", name)
		default:
			say("%s cannot be %q; it has letters, digits, '-' and '_'", name, shown(node.Value))
		}
	}
}

// content puts the text of contentFile in the place of content, and refuses
// what must not be stored as a text.
func (r *reader) content(e *entry, spec *yaml.Node, file string) {
	if !e.Has(contentFile) {
		if text := e.nodes["content"]; text != nil && text.Kind == yaml.ScalarNode {
			if problem := textProblem(text.Value); problem != "" {
				e.wrong("content", "%s", problem)
			}
			r.contentBytes += len(text.Value)
		}
		return
	}
	if e.Has("content") || e.Has("contentFrom") {
		e.wrong(contentFile, "a file has only one of  content, contentFile  and  contentFrom")
		return
	}
	written := e.text(contentFile, true, "")
	if written == "" {
		return
	}
	name, text, ok := r.named(e, contentFile, file, written)
	if !ok {
		return
	}
	problem, read := r.texts[name]
	if !read {
		if problem = textProblem(text); problem == "" && strings.Contains(text, "\r\n") {
			r.out.Notes = append(r.out.Notes, shown(written)+" has the line ends of Windows; it is stored as it is")
		}
		r.texts[name] = problem
	}
	if problem != "" {
		e.wrong(contentFile, "%s", problem)
		return
	}
	r.contentBytes += len(text)
	for i := 0; i+1 < len(spec.Content); i += 2 {
		if key := spec.Content[i]; key.Value == contentFile {
			key.Value = "content"
			spec.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: text, Line: key.Line}
		}
	}
}

// textProblem says why a text must not be stored as content, or "". The length
// comes first: a text that is too long is not searched.
func textProblem(text string) string {
	switch {
	case len(text) > configv1.MaxContentBytes:
		return fmt.Sprintf("the text has %d KiB; at most %d KiB fit", (len(text)+1023)/1024, configv1.MaxContentBytes/1024)
	case privateKey.MatchString(text):
		return "this text holds a private key. Store it as a secret (machinarchy secret create NAME --value-stdin --purpose configuration-item) and name that with  contentFrom"
	case strings.ContainsRune(text, 0):
		return "the text holds a zero byte; only text can be stored, no program and no picture"
	}
	return ""
}
