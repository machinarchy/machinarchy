package resource

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

// maxConfigPolicyScopeRefLen bounds one name or ID of a scope.
const maxConfigPolicyScopeRefLen = 256

// ConfigPolicyScope limits a revision to some Hosts (ADR-092 §1): those in one
// of Environments or named in Hosts. A revision without a scope covers every
// Host. A caller writes names or IDs; a stored revision holds only IDs, so that
// renaming a Host does not move it out of scope.
type ConfigPolicyScope struct {
	Environments []string `json:"environments,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
}

func (s ConfigPolicyScope) validate() error {
	if len(s.Environments) == 0 && len(s.Hosts) == 0 {
		return fmt.Errorf("it names environments, hosts or both")
	}
	for name, values := range map[string][]string{"environments": s.Environments, "hosts": s.Hosts} {
		if len(values) == 0 {
			continue
		}
		valid := func(value string) bool { return value != "" && len(value) <= maxConfigPolicyScopeRefLen }
		if err := validateRuleValues(name, values, valid, "a name or ID"); err != nil {
			return err
		}
	}
	return nil
}

// Holds says whether the scope covers a Host in an environment. A nil scope
// covers every Host.
func (s *ConfigPolicyScope) Holds(host ID, environmentID int) bool {
	return s == nil || slices.Contains(s.Hosts, string(host)) || slices.Contains(s.Environments, strconv.Itoa(environmentID))
}

// WithScope is the parsed document with its scope replaced, in canonical form.
// It is how names a caller wrote become the IDs a revision stores.
func (p *ParsedConfigPolicy) WithScope(scope ConfigPolicyScope) (*ParsedConfigPolicy, error) {
	document := p.Document
	document.Scope = &scope
	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode the config policy: %w", err)
	}
	return ParseConfigPolicyDocument(data)
}

// Covers says whether the revision's scope covers any of the Hosts. A revision
// that cannot be read covers them, so that it is reported as not evaluated
// rather than dropped.
func (r *ConfigPolicyRevision) Covers(hosts []Host) bool {
	parsed, err := ParseConfigPolicyDocument(r.Document)
	if err != nil || parsed.Document.Scope == nil {
		return true
	}
	return slices.ContainsFunc(hosts, func(h Host) bool {
		return parsed.Document.Scope.Holds(h.Metadata.ID, h.Metadata.EnvironmentID)
	})
}
