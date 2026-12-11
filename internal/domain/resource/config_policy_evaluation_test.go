package resource

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

func evaluateRule(rule string, items []configv1.Item, assignment ConfigAssignmentSpec) *ConfigPolicyResult {
	result := NewConfigPolicyResult()
	result.Evaluate(&ConfigPolicy{ID: "p", Name: "limits"},
		&ConfigPolicyRevision{Number: 3, Document: json.RawMessage(`{"rules":[` + rule + `]}`)}, items, nil, assignment)
	return result
}

func TestConfigPolicyEvaluate(t *testing.T) {
	item := func(id, itemType, spec string) configv1.Item {
		return configv1.Item{ID: id, Type: itemType, Spec: json.RawMessage(spec)}
	}
	items := []configv1.Item{
		item("sshd", configv1.TypeFile, `{"path":"/etc/ssh/sshd_config","mode":"0644"}`),
		item("dir", configv1.TypeDirectory, `{"path":"/etc/ssh","state":"absent"}`),
		item("near", configv1.TypeFile, `{"path":"/etc/sshd","mode":"0666"}`),
		item("shared", configv1.TypeDirectory, `{"path":"/srv/shared","mode":"0777"}`),
		item("nginx", configv1.TypePackage, `{"name":"nginx"}`),
	}
	for name, c := range map[string]struct {
		rule       string
		assignment ConfigAssignmentSpec
		want       []string // item IDs; "" is the assignment
	}{
		"item type":            {`{"id":"r","check":"forbidden_item_type","types":["package","user"]}`, ConfigAssignmentSpec{}, []string{"nginx"}},
		"path by segments":     {`{"id":"r","check":"forbidden_path","paths":["/etc/ssh"]}`, ConfigAssignmentSpec{}, []string{"sshd", "dir"}},
		"root covers all":      {`{"id":"r","check":"forbidden_path","paths":["/"]}`, ConfigAssignmentSpec{}, []string{"sshd", "dir", "near", "shared"}},
		"world writable":       {`{"id":"r","check":"no_world_writable"}`, ConfigAssignmentSpec{}, []string{"near", "shared"}},
		"targets at limit":     {`{"id":"r","check":"max_targets","limit":5}`, ConfigAssignmentSpec{MaxTargets: 5}, nil},
		"targets above limit":  {`{"id":"r","check":"max_targets","limit":5}`, ConfigAssignmentSpec{MaxTargets: 6}, []string{""}},
		"batch unset":          {`{"id":"r","check":"max_batch_size","limit":5}`, ConfigAssignmentSpec{}, []string{""}},
		"batch at limit":       {`{"id":"r","check":"max_batch_size","limit":5}`, ConfigAssignmentSpec{MaxBatchSize: 5}, nil},
		"batch above limit":    {`{"id":"r","check":"max_batch_size","limit":5}`, ConfigAssignmentSpec{MaxBatchSize: 6}, []string{""}},
		"enforce":              {`{"id":"r","check":"no_enforce"}`, ConfigAssignmentSpec{Mode: ModeEnforce}, []string{""}},
		"detect is no enforce": {`{"id":"r","check":"no_enforce"}`, ConfigAssignmentSpec{Mode: ModeDetect}, nil},
	} {
		result := evaluateRule(c.rule, items, c.assignment)
		var got []string
		for _, v := range result.Violations {
			if v.PolicyID != "p" || v.Name != "limits" || v.Revision != 3 || v.RuleID != "r" || v.Check == "" {
				t.Errorf("%s: violation = %+v", name, v)
			}
			got = append(got, v.ItemID)
		}
		if !slices.Equal(got, c.want) || result.TotalViolations != len(c.want) || len(result.Policies) != 1 || result.Policies[0].NotEvaluated {
			t.Errorf("%s: violations of %q, want %q (%+v)", name, got, c.want, result)
		}
	}
}

func TestConfigPolicyEvaluateBoundsAndUnreadable(t *testing.T) {
	var items []configv1.Item
	for i := range MaxConfigPolicyViolations + 5 {
		items = append(items, configv1.Item{ID: fmt.Sprint("i", i), Type: configv1.TypePackage})
	}
	result := evaluateRule(`{"id":"r","check":"forbidden_item_type","types":["package"]}`, items, ConfigAssignmentSpec{})
	if len(result.Violations) != MaxConfigPolicyViolations || result.TotalViolations != len(items) {
		t.Errorf("kept %d of %d", len(result.Violations), result.TotalViolations)
	}

	unknown := evaluateRule(`{"id":"r","check":"from_a_newer_version"}`, items, ConfigAssignmentSpec{})
	if len(unknown.Policies) != 1 || !unknown.Policies[0].NotEvaluated || unknown.TotalViolations != 0 {
		t.Errorf("unreadable revision = %+v", unknown)
	}
}

func TestConfigPolicyReviewedRevision(t *testing.T) {
	one := &ConfigReview{Approvers: []string{"alice"}}
	two := &ConfigReview{Approvers: []string{"alice", "bob"}}
	for name, c := range map[string]struct {
		parameter string
		review    *ConfigReview
		want      int
	}{
		"no review":        {"", nil, 1},
		"one is enough":    {"", one, 0},
		"too few":          {`,"minApprovers":2`, one, 1},
		"as many as asked": {`,"minApprovers":2`, two, 0},
	} {
		result := NewConfigPolicyResult()
		result.Evaluate(&ConfigPolicy{}, &ConfigPolicyRevision{
			Document: json.RawMessage(`{"rules":[{"id":"r","check":"reviewed_revision"` + c.parameter + `}]}`)}, nil, c.review, ConfigAssignmentSpec{})
		if result.TotalViolations != c.want || result.Policies[0].NotEvaluated {
			t.Errorf("%s: %+v", name, result)
		}
	}
}
