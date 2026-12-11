package bootconfig

import (
	"reflect"
	"testing"
	"time"
)

func TestLoadRunApproval(t *testing.T) {
	load := func(env map[string]string) (any, error) {
		return loadRunApproval(func(key string, _ ...string) string { return env[key] })
	}
	policy, err := loadRunApproval(func(string, ...string) string { return "" })
	if err != nil || policy.Enabled() || policy.TTL != time.Hour {
		t.Fatalf("defaults = %+v, %v; want off with a 1h TTL", policy, err)
	}
	policy, err = loadRunApproval(func(key string, _ ...string) string {
		return map[string]string{"MACHINARCHY_RUN_APPROVAL_MIN_TARGETS": "20", "MACHINARCHY_RUN_APPROVAL_PROGRAMS": " reboot, /usr/bin/rm ,",
			"MACHINARCHY_RUN_APPROVAL_TTL": "30m"}[key]
	})
	if err != nil || policy.MinTargets != 20 || !reflect.DeepEqual(policy.Programs, []string{"reboot", "/usr/bin/rm"}) || policy.TTL != 30*time.Minute {
		t.Fatalf("policy = %+v, %v", policy, err)
	}
	for name, env := range map[string]map[string]string{
		"negative targets": {"MACHINARCHY_RUN_APPROVAL_MIN_TARGETS": "-1"},
		"too many targets": {"MACHINARCHY_RUN_APPROVAL_MIN_TARGETS": "201"},
		"not a number":     {"MACHINARCHY_RUN_APPROVAL_MIN_TARGETS": "many"},
		"program space":    {"MACHINARCHY_RUN_APPROVAL_PROGRAMS": "rm -rf"},
		"program wildcard": {"MACHINARCHY_RUN_APPROVAL_PROGRAMS": "rm*"},
		"short ttl":        {"MACHINARCHY_RUN_APPROVAL_TTL": "10s"},
		"long ttl":         {"MACHINARCHY_RUN_APPROVAL_TTL": "800h"},
		"bad ttl":          {"MACHINARCHY_RUN_APPROVAL_TTL": "later"},
	} {
		if _, err := load(env); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
