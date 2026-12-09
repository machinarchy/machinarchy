package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const motdYAML = `# comments are not kept
apiVersion: machinarchy.io/config/v1
items:
  - id: motd
    type: file
    spec:
      path: /etc/motd
      content: "Managed by Machinarchy\n"
      mode: "0644"
`

func configurationRefusals(t *testing.T, data []byte) configv1.Errors {
	t.Helper()
	parsed, err := ParseConfigurationDocument(data)
	var refused *ConfigurationError
	if parsed != nil || !errors.As(err, &refused) || !errors.Is(err, domain.ErrInvalidInput) || len(refused.Errors) == 0 {
		t.Fatalf("not refused: %v", err)
	}
	return refused.Errors
}

// configDocument wraps file specs, written as YAML flow mappings, in a document.
func configDocument(specs ...string) []byte {
	var b strings.Builder
	b.WriteString("apiVersion: machinarchy.io/config/v1\nitems:\n")
	for i, spec := range specs {
		fmt.Fprintf(&b, "  - id: item%d\n    type: file\n    spec: %s\n", i, spec)
	}
	return []byte(b.String())
}

func TestParseConfigurationCanonicalForm(t *testing.T) {
	parsed, err := ParseConfigurationDocument([]byte(motdYAML))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"apiVersion":"machinarchy.io/config/v1","items":[{"id":"motd","spec":{"content":"Managed by Machinarchy\n","mode":"0644","path":"/etc/motd"},"type":"file"}]}`
	if string(parsed.Canonical) != want {
		t.Fatalf("canonical = %s", parsed.Canonical)
	}
	digest := sha256.Sum256([]byte(want))
	if parsed.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("sha256 = %s", parsed.SHA256)
	}
	// The same document as JSON, as a block scalar and as canonical input.
	for _, other := range []string{
		want,
		`{ "items": [ {"type":"file","id":"motd","spec":{"path":"/etc/motd","mode":"0644","content":"Managed by Machinarchy\u000a"}} ], "apiVersion": "machinarchy.io/config/v1" }`,
		strings.Replace(motdYAML, `"Managed by Machinarchy\n"`, "|\n        Managed by Machinarchy", 1),
	} {
		again, err := ParseConfigurationDocument([]byte(other))
		if err != nil || again.SHA256 != parsed.SHA256 {
			t.Fatalf("%s: %v", other, err)
		}
	}
}

func TestCanonicalJSON(t *testing.T) {
	// U+1F600 sorts before U+FB33 in UTF-16 and after it in bytes.
	got, err := canonicalJSON([]byte(`{"\ufb33":"<>&\u2028\u001f\b\"\\","\ud83d\ude00":[true,null,-0,3]}`))
	want := "{\"\U0001F600\":[true,null,0,3],\"\ufb33\":\"<>&\u2028\\u001f\\b\\\"\\\\\"}"
	if err != nil || string(got) != want {
		t.Fatalf("canonical = %q, %v", got, err)
	}
	for _, refused := range []string{`1.5`, `1e3`, `9007199254740992`} {
		if _, err := canonicalJSON([]byte(refused)); err == nil {
			t.Errorf("%s accepted", refused)
		}
	}
}

func TestParseConfigurationRefusals(t *testing.T) {
	ok := `{path: /etc/a, content: x}`
	for name, tc := range map[string]struct {
		data []byte
		code configv1.Code
	}{
		"empty":            {nil, configv1.CodeInvalidDocument},
		"only a comment":   {[]byte("# nothing\n"), configv1.CodeInvalidDocument},
		"not utf-8":        {[]byte("a: \xff"), configv1.CodeInvalidDocument},
		"utf-16":           {[]byte("\xff\xfea\x00"), configv1.CodeInvalidDocument},
		"broken yaml":      {[]byte("a: [\n"), configv1.CodeInvalidDocument},
		"scalar":           {[]byte("hello"), configv1.CodeInvalidType},
		"second document":  {append(configDocument(ok), "---\na: 1\n"...), CodeMultipleDocuments},
		"empty second":     {append(configDocument(ok), "---\n"...), CodeMultipleDocuments},
		"anchor":           {configDocument(`&a {path: /etc/a, content: x}`), CodeAnchorNotAllowed},
		"scalar anchor":    {configDocument(`{path: &p /etc/a, content: x}`), CodeAnchorNotAllowed},
		"alias":            {configDocument(`{path: &p /etc/a, content: *p}`), CodeAnchorNotAllowed},
		"key anchor":       {configDocument(`{&k path: /etc/a, content: x}`), CodeAnchorNotAllowed},
		"merge key":        {configDocument(`{<<: {content: x}, path: /etc/a}`), CodeMergeKeyNotAllowed},
		"custom tag":       {configDocument(`{path: !env HOME, content: x}`), CodeTagNotAllowed},
		"core tag":         {configDocument(`{path: /etc/a, content: !!str 1}`), CodeTagNotAllowed},
		"binary tag":       {configDocument(`{path: /etc/a, content: !!binary aGk=}`), CodeTagNotAllowed},
		"mapping tag":      {configDocument(`!x {path: /etc/a, content: x}`), CodeTagNotAllowed},
		"key tag":          {configDocument(`{!x path: /etc/a, content: x}`), CodeTagNotAllowed},
		"duplicate key":    {configDocument(`{path: /etc/a, path: /etc/b, content: x}`), configv1.CodeDuplicateKey},
		"duplicate json":   {[]byte(`{"apiVersion":"a","apiVersion":"b"}`), configv1.CodeDuplicateKey},
		"number key":       {configDocument(`{1: x}`), configv1.CodeInvalidType},
		"collection key":   {configDocument(`{[a]: x}`), configv1.CodeInvalidType},
		"too deep":         {[]byte("a: " + strings.Repeat("[", 10) + strings.Repeat("]", 10)), configv1.CodeTooDeep},
		"very deep":        {[]byte(strings.Repeat("[", 20000)), configv1.CodeInvalidDocument},
		"submitted size":   {append(configDocument(ok), strings.Repeat("#", configv1.MaxSubmittedBytes)...), configv1.CodeTooLarge},
		"items":            {configDocument(strings.Split(strings.Repeat(ok+";", configv1.MaxItems+1), ";")[:configv1.MaxItems+1]...), configv1.CodeTooManyItems},
		"content":          {configDocument(`{path: /etc/a, content: "` + strings.Repeat("a", configv1.MaxContentBytes+1) + `"}`), configv1.CodeTooLarge},
		"canonical size":   {configDocument(`{path: /etc/a, content: "`+strings.Repeat("a", 30<<10)+`"}`, `{path: /etc/b, content: "`+strings.Repeat("a", 30<<10)+`"}`), configv1.CodeTooLarge},
		"unknown field":    {configDocument(`{path: /etc/a, content: x, contnet: y}`), configv1.CodeUnsupportedItem},
		"unquoted mode":    {configDocument(`{path: /etc/a, content: x, mode: 0644}`), configv1.CodeInvalidType},
		"octal mode":       {configDocument(`{path: /etc/a, content: x, mode: 0o644}`), configv1.CodeInvalidType},
		"date as content":  {configDocument(`{path: /etc/a, content: 2026-01-02}`), configv1.CodeInvalidType},
		"infinite content": {configDocument(`{path: /etc/a, content: .inf}`), configv1.CodeInvalidType},
		"boolean content":  {configDocument(`{path: /etc/a, content: True}`), configv1.CodeInvalidType},
		"null content":     {configDocument(`{path: /etc/a, content: }`), configv1.CodeInvalidType},
		"hex version":      {configDocument(`{path: /etc/a, contentFrom: {secret: {id: 3f1c2b9a-1111-4222-8333-444455556666, version: 0x3}}}`), configv1.CodeInvalidType},
		"same path":        {configDocument(ok, `{path: /etc/a, state: absent}`), CodeTargetConflict},
	} {
		t.Run(name, func(t *testing.T) {
			refused := configurationRefusals(t, tc.data)
			if refused[0].Code != tc.code {
				t.Fatalf("got %+v, want %s", refused, tc.code)
			}
		})
	}
}

func TestParseConfigurationRefusalNamesItemAndFieldOnly(t *testing.T) {
	_, err := ParseConfigurationDocument(configDocument(`{path: /etc/a, content: x, mode: 0644}`))
	var refused *ConfigurationError
	want := configv1.Errors{{ItemID: "item0", Field: "/items/0/spec/mode", Code: configv1.CodeInvalidType}}
	if !errors.As(err, &refused) || !reflect.DeepEqual(refused.Errors, want) || !strings.Contains(err.Error(), "quote") {
		t.Fatalf("error = %v", err)
	}
	conflict := configurationRefusals(t, configDocument(`{path: /etc/s3cr3t, content: a}`, `{path: /etc/s3cr3t, content: b}`))
	if len(conflict) != 1 || conflict[0].ItemID != "item1" || conflict[0].Field != "/items/1/spec" {
		t.Fatalf("conflict = %+v", conflict)
	}
	for _, data := range []string{"a: *s3cr3t", "s3cr3t: [", `{"s3 cr3t": &x s3cr3t}`, "s3cr3t: !s3cr3t s3cr3t"} {
		if _, err := ParseConfigurationDocument([]byte(data)); err == nil || strings.Contains(err.Error(), "s3cr3t:") ||
			strings.Contains(err.Error(), "'s3cr3t'") || strings.Contains(err.Error(), "!s3cr3t") {
			t.Errorf("%s: %v", data, err)
		}
	}
}

// A directory item shares the path namespace of file items (ADR-076 §5).
func TestParseConfigurationDirectory(t *testing.T) {
	document := func(items ...string) []byte {
		return []byte("apiVersion: " + configv1.APIVersion + "\nitems:\n  - " + strings.Join(items, "\n  - ") + "\n")
	}
	directory := `{id: dir, type: directory, spec: {path: /srv/app, mode: "0750"}}`
	parsed, err := ParseConfigurationDocument(document(directory, `{id: conf, type: file, spec: {path: /srv/app/conf, content: x}}`))
	if err != nil || len(parsed.Document.Items) != 2 || len(parsed.SecretRefs) != 0 {
		t.Fatalf("parsed %+v: %v", parsed, err)
	}
	for name, tc := range map[string]struct {
		item string
		code configv1.Code
	}{
		"same path as a file":   {`{id: other, type: file, spec: {path: /srv/app, state: absent}}`, CodeTargetConflict},
		"same path twice":       {`{id: other, type: directory, spec: {path: /srv/app, state: absent}}`, CodeTargetConflict},
		"content":               {`{id: other, type: directory, spec: {path: /srv/b, content: x}}`, configv1.CodeUnsupportedItem},
		"setgid mode":           {`{id: other, type: directory, spec: {path: /srv/b, mode: "2750"}}`, configv1.CodeInvalidValue},
		"mode of an absent one": {`{id: other, type: directory, spec: {path: /srv/b, state: absent, mode: "0750"}}`, configv1.CodeFieldNotAllowed},
		"trailing slash":        {`{id: other, type: directory, spec: {path: /srv/b/}}`, configv1.CodeInvalidValue},
		"unquoted mode":         {`{id: other, type: directory, spec: {path: /srv/b, mode: 0750}}`, configv1.CodeInvalidType},
	} {
		t.Run(name, func(t *testing.T) {
			if refused := configurationRefusals(t, document(directory, tc.item)); refused[0].Code != tc.code {
				t.Fatalf("got %+v, want %s", refused, tc.code)
			}
		})
	}
}

// A package item has a namespace of its own, keyed by its name (ADR-076 §5).
func TestParseConfigurationPackage(t *testing.T) {
	document := func(items ...string) []byte {
		return []byte("apiVersion: " + configv1.APIVersion + "\nitems:\n  - " + strings.Join(items, "\n  - ") + "\n")
	}
	pkg := `{id: web, type: package, spec: {name: nginx}}`
	parsed, err := ParseConfigurationDocument(document(pkg, `{id: tool, type: package, spec: {name: curl, state: absent}}`,
		`{id: conf, type: file, spec: {path: /nginx, content: x}}`))
	if err != nil || len(parsed.Document.Items) != 3 || len(parsed.SecretRefs) != 0 {
		t.Fatalf("parsed %+v: %v", parsed, err)
	}
	for name, tc := range map[string]struct {
		spec string
		code configv1.Code
	}{
		"same name twice": {`{name: nginx, state: absent}`, CodeTargetConflict},
		"no name":         {`{state: present}`, configv1.CodeRequired},
		"version":         {`{name: submitted=1.2}`, configv1.CodeInvalidValue},
		"architecture":    {`{name: "submitted:amd64"}`, configv1.CodeInvalidValue},
		"option":          {`{name: --submitted}`, configv1.CodeInvalidValue},
		"remove suffix":   {`{name: submitted-}`, configv1.CodeInvalidValue},
		"glob":            {`{name: "submitted*"}`, configv1.CodeInvalidValue},
		"path":            {`{name: /tmp/submitted.deb}`, configv1.CodeInvalidValue},
		"latest":          {`{name: curl, state: latest}`, configv1.CodeInvalidValue},
		"version field":   {`{name: curl, version: submitted}`, configv1.CodeUnsupportedItem},
	} {
		t.Run(name, func(t *testing.T) {
			refused := configurationRefusals(t, document(pkg, `{id: other, type: package, spec: `+tc.spec+`}`))
			if refused[0].Code != tc.code || refused[0].ItemID != "other" || strings.Contains(fmt.Sprintf("%+v", refused), "submitted") {
				t.Fatalf("got %+v, want %s for item other, without the value", refused, tc.code)
			}
		})
	}
}

// A service item has a namespace of its own, keyed by its unit name (agent
// ADR-0012 D1).
func TestParseConfigurationService(t *testing.T) {
	document := func(items ...string) []byte {
		return []byte("apiVersion: " + configv1.APIVersion + "\nitems:\n  - " + strings.Join(items, "\n  - ") + "\n")
	}
	service := `{id: web, type: service, spec: {name: nginx.service, state: running}}`
	parsed, err := ParseConfigurationDocument(document(service,
		`{id: instance, type: service, spec: {name: "getty@tty1.service", enabled: false}}`,
		`{id: pkg, type: package, spec: {name: nginx.service}}`))
	if err != nil || len(parsed.Document.Items) != 3 || len(parsed.SecretRefs) != 0 {
		t.Fatalf("parsed %+v: %v", parsed, err)
	}
	for name, tc := range map[string]struct {
		spec string
		code configv1.Code
	}{
		"same unit twice": {`{name: nginx.service, enabled: true}`, CodeTargetConflict},
		"no name":         {`{state: running}`, configv1.CodeRequired},
		"nothing managed": {`{name: app.service}`, configv1.CodeRequired},
		"no suffix":       {`{name: submitted, state: running}`, configv1.CodeInvalidValue},
		"socket":          {`{name: submitted.socket, state: running}`, configv1.CodeInvalidValue},
		"template":        {`{name: "submitted@.service", state: running}`, configv1.CodeInvalidValue},
		"option":          {`{name: --submitted.service, state: running}`, configv1.CodeInvalidValue},
		"glob":            {`{name: "submitted*.service", state: running}`, configv1.CodeInvalidValue},
		"path":            {`{name: /tmp/submitted.service, state: running}`, configv1.CodeInvalidValue},
		"restart":         {`{name: app.service, state: restarted}`, configv1.CodeInvalidValue},
		"enabled string":  {`{name: app.service, enabled: submitted}`, configv1.CodeInvalidType},
		"masked field":    {`{name: app.service, state: running, masked: submitted}`, configv1.CodeUnsupportedItem},
	} {
		t.Run(name, func(t *testing.T) {
			refused := configurationRefusals(t, document(service, `{id: other, type: service, spec: `+tc.spec+`}`))
			if refused[0].Code != tc.code || refused[0].ItemID != "other" || strings.Contains(fmt.Sprintf("%+v", refused), "submitted") {
				t.Fatalf("got %+v, want %s for item other, without the value", refused, tc.code)
			}
		})
	}
}

// User and group items have namespaces of their own, keyed by name (agent
// ADR-0013 D1 and D2): a user and a group may share a name.
func TestParseConfigurationAccounts(t *testing.T) {
	document := func(items ...string) []byte {
		return []byte("apiVersion: " + configv1.APIVersion + "\nitems:\n  - " + strings.Join(items, "\n  - ") + "\n")
	}
	user := `{id: web, type: user, spec: {name: deploy, groups: [docker]}}`
	group := `{id: grp, type: group, spec: {name: deploy}}`
	parsed, err := ParseConfigurationDocument(document(user, group,
		`{id: gone, type: user, spec: {name: olduser, state: absent}}`,
		`{id: svc, type: package, spec: {name: deploy}}`))
	if err != nil || len(parsed.Document.Items) != 4 || len(parsed.SecretRefs) != 0 {
		t.Fatalf("parsed %+v: %v", parsed, err)
	}
	for name, tc := range map[string]struct {
		item string
		code configv1.Code
	}{
		"same user twice":     {`{id: other, type: user, spec: {name: deploy}}`, CodeTargetConflict},
		"same group twice":    {`{id: other, type: group, spec: {name: deploy, gid: 2000}}`, CodeTargetConflict},
		"user no name":        {`{id: other, type: user, spec: {shell: /bin/sh}}`, configv1.CodeRequired},
		"user bad name":       {`{id: other, type: user, spec: {name: Submitted}}`, configv1.CodeInvalidValue},
		"user colon name":     {`{id: other, type: user, spec: {name: "a:b"}}`, configv1.CodeInvalidValue},
		"root uid":            {`{id: other, type: user, spec: {name: other, uid: 0}}`, configv1.CodeInvalidValue},
		"bad state":           {`{id: other, type: user, spec: {name: other, state: locked}}`, configv1.CodeInvalidValue},
		"absent with fields":  {`{id: other, type: user, spec: {name: other, state: absent, shell: /bin/sh}}`, configv1.CodeFieldNotAllowed},
		"primary in groups":   {`{id: other, type: user, spec: {name: other, group: staff, groups: [staff]}}`, configv1.CodeInvalidValue},
		"group twice":         {`{id: other, type: user, spec: {name: other, groups: [staff, staff]}}`, configv1.CodeInvalidValue},
		"home with colon":     {`{id: other, type: user, spec: {name: other, home: "/home/a:b"}}`, configv1.CodeInvalidValue},
		"password field":      {`{id: other, type: user, spec: {name: other, password: submitted}}`, configv1.CodeUnsupportedItem},
		"group no name":       {`{id: other, type: group, spec: {gid: 2000}}`, configv1.CodeRequired},
		"group root gid":      {`{id: other, type: group, spec: {name: other, gid: 0}}`, configv1.CodeInvalidValue},
		"group members field": {`{id: other, type: group, spec: {name: other, members: [submitted]}}`, configv1.CodeUnsupportedItem},
	} {
		t.Run(name, func(t *testing.T) {
			refused := configurationRefusals(t, document(user, group, tc.item))
			if refused[0].Code != tc.code || refused[0].ItemID != "other" || strings.Contains(fmt.Sprintf("%+v", refused), "submitted") {
				t.Fatalf("got %+v, want %s for item other, without the value", refused, tc.code)
			}
		})
	}
}

func TestParseConfigurationSecretReferences(t *testing.T) {
	id := "3f1c2b9a-1111-4222-8333-444455556666"
	parsed, err := ParseConfigurationDocument(configDocument(`{path: /etc/a, content: x}`,
		`{path: /etc/b, contentFrom: {secret: {id: `+id+`, version: 3}}}`))
	if err != nil || !reflect.DeepEqual(parsed.SecretRefs, []configv1.SecretRef{{ID: id, Version: 3}}) {
		t.Fatalf("references = %+v, %v", parsed, err)
	}
}

// protocolFixtures is the corpus the executor is held to (ADR-077 §3).
func protocolFixtures(tb testing.TB) string {
	tb.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/machinarchy/machinarchy-agent/protocol").Output()
	if err != nil {
		tb.Fatalf("locate the protocol module: %v", err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), "configv1", "testdata")
}

func TestParseConfigurationProtocolFixtures(t *testing.T) {
	root := protocolFixtures(t)
	raw, err := os.ReadFile(filepath.Join(root, "invalid", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]struct{ Errors configv1.Errors }
	if err := json.Unmarshal(raw, &expected); err != nil || len(expected) == 0 {
		t.Fatalf("expectations: %v", err)
	}
	for name, want := range expected {
		data, err := os.ReadFile(filepath.Join(root, "invalid", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := configurationRefusals(t, data); !reflect.DeepEqual(got, want.Errors) {
			t.Errorf("%s: got %+v, want %+v", name, got, want.Errors)
		}
	}
	valid, err := filepath.Glob(filepath.Join(root, "valid", "*.json"))
	if err != nil || len(valid) == 0 {
		t.Fatalf("no valid fixtures: %v", err)
	}
	for _, name := range valid {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParseConfigurationDocument(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		again, err := ParseConfigurationDocument(parsed.Canonical)
		if err != nil || again.SHA256 != parsed.SHA256 {
			t.Errorf("%s: canonical form is not stable: %v", name, err)
		}
	}
}

// FuzzParseConfigurationDocument: no input panics, a refusal holds only
// strings of a fixed shape, and an accepted canonical form is stable.
func FuzzParseConfigurationDocument(f *testing.F) {
	f.Add([]byte(motdYAML))
	f.Add([]byte("a: &a [*a]\n---\n<<: !x 0644"))
	seeds, err := filepath.Glob(filepath.Join(protocolFixtures(f), "*", "*.json"))
	if err != nil {
		f.Fatal(err)
	}
	for _, name := range seeds {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	pointer := regexp.MustCompile(`^(/([0-9]+|[A-Za-z][A-Za-z0-9_]{0,31}))*$`)
	f.Fuzz(func(t *testing.T, data []byte) {
		parsed, err := ParseConfigurationDocument(data)
		if err == nil {
			again, err := ParseConfigurationDocument(parsed.Canonical)
			if err != nil || again.SHA256 != parsed.SHA256 {
				t.Fatalf("canonical form is not stable: %q: %v", parsed.Canonical, err)
			}
			return
		}
		var refused *ConfigurationError
		if !errors.As(err, &refused) || len(refused.Errors) == 0 || len(refused.Errors) > configv1.MaxErrors {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, refusal := range refused.Errors {
			if !pointer.MatchString(refusal.Field) || len(refusal.ItemID) > configv1.MaxItemIDLength {
				t.Fatalf("error carries an unbounded string: %+v", refusal)
			}
		}
	})
}

func TestConfigAssignmentSpec(t *testing.T) {
	id, _ := NewResourceID()
	valid := func() ConfigAssignmentSpec {
		return ConfigAssignmentSpec{ConfigurationID: id, Revision: 1, Targets: domain.TargetRule{All: true}, MaxTargets: 1}
	}
	spec := valid()
	if err := spec.Validate(); err != nil || spec.Mode != ModeDetect {
		t.Fatalf("mode %q: %v", spec.Mode, err)
	}
	enforcing := valid()
	enforcing.Mode = ModeEnforce
	if err := enforcing.Validate(); err != nil {
		t.Fatalf("enforce: %v", err)
	}
	for name, change := range map[string]func(*ConfigAssignmentSpec){
		"no configuration": func(s *ConfigAssignmentSpec) { s.ConfigurationID = "" },
		"no revision":      func(s *ConfigAssignmentSpec) { s.Revision = 0 },
		"unknown mode":     func(s *ConfigAssignmentSpec) { s.Mode = "apply" },
		"no bound":         func(s *ConfigAssignmentSpec) { s.MaxTargets = 0 },
		"bound too high":   func(s *ConfigAssignmentSpec) { s.MaxTargets = MaxOperationTargets + 1 },
		"no targets":       func(s *ConfigAssignmentSpec) { s.Targets = domain.TargetRule{} },
	} {
		spec := valid()
		change(&spec)
		if err := spec.Validate(); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"", "-a", "a-", "A", "a b", strings.Repeat("a", 64), string(id)} {
		if err := ValidateConfigurationName(name); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if err := ValidateConfigurationName("web.base_1"); err != nil {
		t.Error(err)
	}
}

// TestParseConfigurationRequires covers ADR-084 §2: edges are checked on write.
func TestParseConfigurationRequires(t *testing.T) {
	item := func(id string, requires string) string {
		return "  - id: " + id + "\n    type: file\n    spec: {path: /etc/" + id + ", content: x}\n" + requires
	}
	header := "apiVersion: machinarchy.io/config/v1\nitems:\n"
	parsed, err := ParseConfigurationDocument([]byte(header + item("a", "") + item("b", "    requires: [a]\n")))
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Document.Items[1].Requires; len(got) != 1 || got[0] != "a" {
		t.Fatalf("requires = %v", got)
	}
	if !strings.Contains(string(parsed.Canonical), `"requires":["a"]`) {
		t.Errorf("canonical form drops the edge: %s", parsed.Canonical)
	}
	for name, document := range map[string]string{
		"cycle":     header + item("a", "    requires: [b]\n") + item("b", "    requires: [a]\n"),
		"self":      header + item("a", "    requires: [a]\n"),
		"unknown":   header + item("a", "    requires: [nothing]\n"),
		"duplicate": header + item("a", "") + item("b", "    requires: [a, a]\n"),
	} {
		refused := configurationRefusals(t, []byte(document))
		if shown := refused.Error(); strings.Contains(shown, "nothing") && name != "unknown" {
			t.Errorf("%s: %s", name, shown)
		}
	}
	// The cycle names its items and nothing else.
	refused := configurationRefusals(t, []byte(header+item("a", "    requires: [b]\n")+item("b", "    requires: [a]\n")))
	if !slices.ContainsFunc(refused, func(e configv1.FieldError) bool { return e.Code == configv1.CodeDependencyCycle && e.ItemID == "a" }) {
		t.Errorf("cycle refusals = %+v", refused)
	}
}
