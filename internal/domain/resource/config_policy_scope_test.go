package resource

import (
	"strings"
	"testing"
)

const scopedRules = "rules:\n  - {id: etc, check: forbidden_path, paths: [/etc]}\n"

func TestConfigPolicyScopeDocument(t *testing.T) {
	for name, scope := range map[string]string{
		"empty":          "scope: {}\n",
		"both empty":     "scope: {environments: [], hosts: []}\n",
		"unknown field":  "scope: {labels: [a]}\n",
		"wrong case":     "scope: {Hosts: [a]}\n",
		"empty name":     "scope: {hosts: ['']}\n",
		"repeated":       "scope: {environments: [a, a]}\n",
		"long name":      "scope: {hosts: [" + strings.Repeat("a", 257) + "]}\n",
		"too many hosts": "scope: {hosts: [" + strings.Repeat("a,", 33) + "b]}\n",
	} {
		if _, err := ParseConfigPolicyDocument([]byte(scope + scopedRules)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	parsed, err := ParseConfigPolicyDocument([]byte("scope: {hosts: [web-1]}\n" + scopedRules))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := parsed.WithScope(ConfigPolicyScope{Environments: []string{"3"}, Hosts: []string{"id-1"}})
	if err != nil {
		t.Fatal(err)
	}
	if stored.SHA256 == parsed.SHA256 || !strings.Contains(string(stored.Canonical), `"id-1"`) || strings.Contains(string(stored.Canonical), "web-1") {
		t.Fatalf("stored = %s", stored.Canonical)
	}
}

func TestConfigPolicyRevisionCovers(t *testing.T) {
	host := func(id ID, environment int) Host {
		return Host{Metadata: HostMetadata{ID: id, EnvironmentID: environment}}
	}
	hosts := []Host{host("a", 1), host("b", 2)}
	for name, c := range map[string]struct {
		document string
		want     bool
	}{
		"no scope":          {scopedRules, true},
		"a listed host":     {"scope: {hosts: [b]}\n" + scopedRules, true},
		"an environment":    {"scope: {environments: ['1']}\n" + scopedRules, true},
		"either of the two": {"scope: {environments: ['9'], hosts: [a]}\n" + scopedRules, true},
		"neither":           {"scope: {environments: ['9'], hosts: [z]}\n" + scopedRules, false},
		"unreadable":        {"rules: []\n", true},
	} {
		revision := &ConfigPolicyRevision{Document: []byte(c.document)}
		if got := revision.Covers(hosts); got != c.want {
			t.Errorf("%s: covers = %v, want %v", name, got, c.want)
		}
	}
}
