package resource

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestParseConfigPolicyDocument(t *testing.T) {
	yaml := `rules:
  - {id: types, check: forbidden_item_type, types: [user, group]}
  - {id: paths, check: forbidden_path, paths: [/etc/ssh, /]}
  - {id: world, check: no_world_writable}
  - {id: targets, check: max_targets, limit: 20}
  - {id: batch, check: max_batch_size, limit: 1}
  - {id: enforce, check: no_enforce}
  - {id: reviewed, check: reviewed_revision}
  - {id: two, check: reviewed_revision, minApprovers: 16}
`
	parsed, err := ParseConfigPolicyDocument([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Document.Rules) != 8 || len(parsed.SHA256) != 64 {
		t.Fatalf("parsed = %+v", parsed)
	}
	// The canonical form reads back as the same revision.
	again, err := ParseConfigPolicyDocument(parsed.Canonical)
	if err != nil || again.SHA256 != parsed.SHA256 {
		t.Fatalf("canonical = %s, %v", parsed.Canonical, err)
	}
}

func TestParseConfigPolicyDocumentRefuses(t *testing.T) {
	rule := func(fields string) string { return "rules:\n  - {" + fields + "}\n" }
	many := "rules:\n"
	for i := range MaxConfigPolicyRules + 1 {
		many += fmt.Sprintf("  - {id: r%d, check: no_enforce}\n", i)
	}
	paths := make([]string, MaxConfigPolicyValues+1)
	for i := range paths {
		paths[i] = fmt.Sprintf("/p%d", i)
	}
	for name, document := range map[string]string{
		"empty":                "",
		"no rules":             "rules: []\n",
		"too many rules":       many,
		"unknown top field":    "rules:\n  - {id: a, check: no_enforce}\nseverity: high\n",
		"unknown mode":         "rules:\n  - {id: a, check: no_enforce}\nmode: warn\n",
		"unknown rule field":   rule("id: a, check: no_enforce, when: always"),
		"field in other case":  rule("ID: a, check: no_enforce"),
		"unknown check":        rule("id: a, check: rego"),
		"no id":                rule("check: no_enforce"),
		"repeated id":          "rules:\n  - {id: a, check: no_enforce}\n  - {id: a, check: no_enforce}\n",
		"repeated JSON key":    `{"rules":[{"id":"a","check":"no_enforce","check":"no_world_writable"}]}`,
		"repeated YAML key":    rule("id: a, check: no_enforce, check: no_world_writable"),
		"alias":                "rules:\n  - &r {id: a, check: no_enforce}\n  - *r\n",
		"two documents":        rule("id: a, check: no_enforce") + "---\nrules: []\n",
		"missing parameter":    rule("id: a, check: max_targets"),
		"extra parameter":      rule("id: a, check: no_enforce, limit: 1"),
		"extra empty list":     rule("id: a, check: no_enforce, paths: []"),
		"wrong parameter":      rule("id: a, check: forbidden_path, types: [file]"),
		"unknown item type":    rule("id: a, check: forbidden_item_type, types: [cron]"),
		"no types":             rule("id: a, check: forbidden_item_type, types: []"),
		"repeated type":        rule("id: a, check: forbidden_item_type, types: [file, file]"),
		"relative path":        rule("id: a, check: forbidden_path, paths: [etc]"),
		"unclean path":         rule("id: a, check: forbidden_path, paths: [/etc/../root]"),
		"trailing slash":       rule("id: a, check: forbidden_path, paths: [/etc/]"),
		"too many paths":       rule("id: a, check: forbidden_path, paths: [" + strings.Join(paths, ",") + "]"),
		"approvers zero":       rule("id: a, check: reviewed_revision, minApprovers: 0"),
		"approvers above max":  rule("id: a, check: reviewed_revision, minApprovers: 17"),
		"approvers elsewhere":  rule("id: a, check: no_enforce, minApprovers: 1"),
		"review with a limit":  rule("id: a, check: reviewed_revision, limit: 1"),
		"limit zero":           rule("id: a, check: max_targets, limit: 0"),
		"limit above targets":  rule(fmt.Sprintf("id: a, check: max_batch_size, limit: %d", MaxOperationTargets+1)),
		"fraction":             rule("id: a, check: max_targets, limit: 1.5"),
		"too large a document": rule("id: a, check: no_enforce") + "#" + strings.Repeat("x", MaxConfigPolicyBytes),
	} {
		if _, err := ParseConfigPolicyDocument([]byte(document)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: %v, want invalid input", name, err)
		}
	}
	// A refusal does not repeat what was submitted.
	_, err := ParseConfigPolicyDocument([]byte(rule("id: a, check: forbidden_path, paths: [very-private-value]")))
	if err == nil || strings.Contains(err.Error(), "very-private-value") {
		t.Errorf("error = %v", err)
	}
}
