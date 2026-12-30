package resource

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Refusals the controller adds to those of the protocol (ADR-076 rule 5,
// ADR-077 §2).
const (
	CodeAnchorNotAllowed   configv1.Code = "anchor_not_allowed"
	CodeMergeKeyNotAllowed configv1.Code = "merge_key_not_allowed"
	CodeTagNotAllowed      configv1.Code = "tag_not_allowed"
	CodeMultipleDocuments  configv1.Code = "multiple_documents"
	CodeTargetConflict     configv1.Code = "target_conflict"
)

// configurationHints say what to write instead.
var configurationHints = map[configv1.Code]string{
	CodeAnchorNotAllowed:     "write each value out instead of using anchors and aliases",
	CodeMergeKeyNotAllowed:   "write each key out instead of using '<<'",
	CodeTagNotAllowed:        "remove the tag; quote a value that must be a string",
	CodeMultipleDocuments:    "submit one document without a '---' separator after it",
	CodeTargetConflict:       "two items may not manage the same target",
	configv1.CodeInvalidType: "quote a value that must be a string",
}

// ConfigurationError is the refusal of a submitted document. It names items,
// fields and codes, and never holds a submitted value.
type ConfigurationError struct{ Errors configv1.Errors }

func (e *ConfigurationError) Error() string {
	message := e.Errors.Error()
	if slices.ContainsFunc(e.Errors, func(refusal configv1.FieldError) bool { return refusal.Field == "/apiVersion" }) {
		message += "; apiVersion must be " + configv1.APIVersion
	}
	said := map[configv1.Code]bool{}
	for _, refusal := range e.Errors {
		if hint := configurationHints[refusal.Code]; hint != "" && !said[refusal.Code] {
			said[refusal.Code] = true
			message += "; " + hint
		}
	}
	return message
}

// Unwrap marks the refusal as invalid input.
func (e *ConfigurationError) Unwrap() []error { return []error{domain.ErrInvalidInput, e.Errors} }

func refuseConfiguration(field string, code configv1.Code) error {
	return &ConfigurationError{Errors: configv1.Errors{{Field: field, Code: code}}}
}

// ParsedConfiguration is an accepted document.
type ParsedConfiguration struct {
	Document configv1.Document
	// Canonical is the document as RFC 8785 JSON with defaults not filled in,
	// and SHA256 its digest in hexadecimal (ADR-077 §4).
	Canonical []byte
	SHA256    string
	// SecretRefs are the secret versions the items refer to, in item order.
	SecretRefs []configv1.SecretRef
	// Review is that of the stored revision the document was read from, for the
	// Config Policy check that asks for one. A parsed document has none.
	Review *ConfigReview
}

// ParseConfigurationDocument reads one YAML or JSON document strictly,
// validates it and returns its canonical form (ADR-076, ADR-077). The error is
// a *ConfigurationError.
func ParseConfigurationDocument(data []byte) (*ParsedConfiguration, error) {
	if len(data) > configv1.MaxSubmittedBytes {
		return nil, refuseConfiguration("", configv1.CodeTooLarge)
	}
	if !utf8.Valid(data) {
		return nil, refuseConfiguration("", configv1.CodeInvalidDocument)
	}
	// JSON goes to the protocol decoder as it is: YAML readers differ from
	// JSON in places, such as escaped surrogate pairs.
	converted := &yamlConverter{}
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(data) {
		converted.out.Write(data)
	} else if err := converted.read(data); err != nil {
		return nil, err
	}
	return converted.parse()
}

// ParseConfigurationNode is ParseConfigurationDocument for a document that was
// read as YAML already, for example because files were put in their place.
func ParseConfigurationNode(root *yaml.Node) (*ParsedConfiguration, error) {
	converted := &yamlConverter{}
	if err := converted.write(root, "", configv1.MaxDepth); err != nil {
		return nil, err
	}
	return converted.parse()
}

// parse validates the converted document.
func (c *yamlConverter) parse() (*ParsedConfiguration, error) {
	text := c.out.Bytes()
	document, err := configv1.DecodeDocument(text)
	if err == nil {
		err = document.Validate()
	}
	if err != nil {
		var refused configv1.Errors
		if !errors.As(err, &refused) {
			return nil, refuseConfiguration("", configv1.CodeInvalidDocument)
		}
		return nil, &ConfigurationError{Errors: refused}
	}
	// No field takes such a value today. A later one must not receive the
	// stand-in instead of what was written.
	if c.standIn {
		return nil, refuseConfiguration("", configv1.CodeInvalidValue)
	}

	parsed := &ParsedConfiguration{Document: document}
	if err := parsed.checkTargets(); err != nil {
		return nil, err
	}
	if parsed.Canonical, err = canonicalJSON(text); err != nil {
		return nil, refuseConfiguration("", configv1.CodeInvalidValue)
	}
	if len(parsed.Canonical) > configv1.MaxCanonicalBytes {
		return nil, refuseConfiguration("", configv1.CodeTooLarge)
	}
	digest := sha256.Sum256(parsed.Canonical)
	parsed.SHA256 = hex.EncodeToString(digest[:])
	return parsed, nil
}

// checkTargets refuses two items with one target key and collects the secret
// references.
func (p *ParsedConfiguration) checkTargets() error {
	var refused configv1.Errors
	seen := map[[2]string]bool{}
	for i, item := range p.Document.Items {
		namespace, key, err := configv1.TargetKey(item)
		if err != nil {
			return refuseConfiguration("/items/"+strconv.Itoa(i), configv1.CodeUnsupportedItem)
		}
		target := [2]string{namespace, key}
		if seen[target] && len(refused) < configv1.MaxErrors {
			refused = append(refused, configv1.FieldError{ItemID: item.ID, Field: "/items/" + strconv.Itoa(i) + "/spec", Code: CodeTargetConflict})
		}
		seen[target] = true
		if item.Type == configv1.TypeFile {
			spec, err := configv1.ParseFileSpec(item.Spec)
			if err != nil {
				return refuseConfiguration("/items/"+strconv.Itoa(i), configv1.CodeInvalidValue)
			}
			if spec.ContentFrom != nil {
				p.SecretRefs = append(p.SecretRefs, spec.ContentFrom.Secret)
			}
		}
	}
	if len(refused) > 0 {
		return &ConfigurationError{Errors: refused}
	}
	return nil
}

// yamlConverter rewrites one YAML document as JSON, refusing what ADR-077 §2
// excludes.
type yamlConverter struct {
	out bytes.Buffer
	// standIn records that a value without a JSON spelling was replaced.
	standIn bool
}

func (c *yamlConverter) read(data []byte) error {
	// The library's messages quote the input, so they are never passed on.
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, extra yaml.Node
	if err := decoder.Decode(&document); err != nil || document.Kind != yaml.DocumentNode || len(document.Content) != 1 {
		return refuseConfiguration("", configv1.CodeInvalidDocument)
	}
	switch err := decoder.Decode(&extra); {
	case err == nil:
		return refuseConfiguration("", CodeMultipleDocuments)
	case !errors.Is(err, io.EOF):
		return refuseConfiguration("", configv1.CodeInvalidDocument)
	}
	return c.write(document.Content[0], "", configv1.MaxDepth)
}

// yamlFieldName is the shape of a submitted key that may appear in an error.
var yamlFieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

// write emits node; depth is the number of containers it may still open.
func (c *yamlConverter) write(node *yaml.Node, pointer string, depth int) error {
	switch {
	case node.Kind == yaml.AliasNode || node.Anchor != "":
		return refuseConfiguration(pointer, CodeAnchorNotAllowed)
	case node.Style&yaml.TaggedStyle != 0:
		return refuseConfiguration(pointer, CodeTagNotAllowed)
	}
	switch node.Kind {
	case yaml.ScalarNode:
		return c.scalar(node, pointer)
	case yaml.SequenceNode, yaml.MappingNode:
		if depth <= 0 {
			return refuseConfiguration("", configv1.CodeTooDeep)
		}
	default:
		return refuseConfiguration(pointer, configv1.CodeInvalidDocument)
	}
	if node.Kind == yaml.SequenceNode {
		c.out.WriteByte('[')
		for i, child := range node.Content {
			if i > 0 {
				c.out.WriteByte(',')
			}
			if err := c.write(child, pointer+"/"+strconv.Itoa(i), depth-1); err != nil {
				return err
			}
		}
		c.out.WriteByte(']')
		return nil
	}
	c.out.WriteByte('{')
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		switch {
		case key.Tag == "!!merge":
			return refuseConfiguration(pointer, CodeMergeKeyNotAllowed)
		case key.Kind == yaml.AliasNode || key.Anchor != "":
			return refuseConfiguration(pointer, CodeAnchorNotAllowed)
		case key.Style&yaml.TaggedStyle != 0:
			return refuseConfiguration(pointer, CodeTagNotAllowed)
		case key.Kind != yaml.ScalarNode || key.Tag != "!!str":
			return refuseConfiguration(pointer, configv1.CodeInvalidType)
		case seen[key.Value]:
			return refuseConfiguration(pointer, configv1.CodeDuplicateKey)
		}
		seen[key.Value] = true
		if i > 0 {
			c.out.WriteByte(',')
		}
		if err := writeJSONString(&c.out, key.Value); err != nil {
			return refuseConfiguration(pointer, configv1.CodeInvalidDocument)
		}
		c.out.WriteByte(':')
		child := pointer
		if yamlFieldName.MatchString(key.Value) {
			child += "/" + key.Value
		}
		if err := c.write(node.Content[i+1], child, depth-1); err != nil {
			return err
		}
	}
	c.out.WriteByte('}')
	return nil
}

func (c *yamlConverter) scalar(node *yaml.Node, pointer string) error {
	switch node.Tag {
	case "!!str":
		if err := writeJSONString(&c.out, node.Value); err != nil {
			return refuseConfiguration(pointer, configv1.CodeInvalidDocument)
		}
		return nil
	case "!!null":
		c.out.WriteString("null")
		return nil
	case "!!bool":
		c.out.WriteString(strings.ToLower(node.Value))
		return nil
	case "!!int", "!!float":
		if json.Valid([]byte(node.Value)) {
			c.out.WriteString(node.Value)
			return nil
		}
	}
	// A number spelled in a way JSON lacks (0644, 0x1f, .inf) or a type JSON
	// lacks (a date). Converting it would change what was written, so it
	// becomes a fraction, which every field refuses with its item and name.
	c.standIn = true
	c.out.WriteString("0.5")
	return nil
}

func writeJSONString(out *bytes.Buffer, value string) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	out.Truncate(out.Len() - 1) // Encode appends a newline
	return nil
}

// canonicalJSON rewrites valid JSON as RFC 8785 describes. Numbers are limited
// to integers, the only kind a configuration holds.
func canonicalJSON(data []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := writeCanonical(&out, value); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeCanonical(out *bytes.Buffer, value any) error {
	switch typed := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		out.WriteString(strconv.FormatBool(typed))
	case string:
		writeCanonicalString(out, typed)
	case json.Number:
		number, err := strconv.ParseInt(string(typed), 10, 64)
		if err != nil || number > configv1.MaxSecretVersion || number < -configv1.MaxSecretVersion {
			return errors.New("not an exact integer")
		}
		out.WriteString(strconv.FormatInt(number, 10))
	case []any:
		out.WriteByte('[')
		for i, element := range typed {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeCanonical(out, element); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		// RFC 8785 orders keys by their UTF-16 code units, not by bytes.
		keys := slices.SortedFunc(maps.Keys(typed), func(a, b string) int {
			return cmp.Or(slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))), cmp.Compare(a, b))
		})
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			writeCanonicalString(out, key)
			out.WriteByte(':')
			if err := writeCanonical(out, typed[key]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return errors.New("unsupported JSON value")
	}
	return nil
}

func writeCanonicalString(out *bytes.Buffer, value string) {
	const hexDigits = "0123456789abcdef"
	short := map[rune]byte{'\b': 'b', '\t': 't', '\n': 'n', '\f': 'f', '\r': 'r', '"': '"', '\\': '\\'}
	out.WriteByte('"')
	for _, r := range value {
		switch escape, ok := short[r]; {
		case ok:
			out.Write([]byte{'\\', escape})
		case r < 0x20:
			out.WriteString(`\u00`)
			out.Write([]byte{hexDigits[r>>4], hexDigits[r&0xf]})
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
}
