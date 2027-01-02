package bootconfig

import (
	"reflect"
	"testing"
	"time"
)

func TestLoadRunApproval(t *testing.T) {
	// A setting that is not set reads as its fallback, as in Load.
	read := func(env map[string]string) getter {
		return func(key string, fallback ...string) string {
			if value := env[key]; value != "" || len(fallback) == 0 {
				return value
			}
			return fallback[0]
		}
	}
	load := func(env map[string]string) (any, error) { return loadRunApproval(read(env)) }
	policy, err := loadRunApproval(read(nil))
	if err != nil || policy.Enabled() || policy.Requests || policy.TTL != time.Hour {
		t.Fatalf("defaults = %+v, %v; want off with a 1h TTL", policy, err)
	}
	// Requests are no rule: with them alone nothing is held that could run.
	if policy, err = loadRunApproval(read(map[string]string{"MACHINARCHY_RUN_REQUESTS_ENABLED": "true"})); err != nil || !policy.Requests || policy.Enabled() {
		t.Fatalf("requests = %+v, %v", policy, err)
	}
	policy, err = loadRunApproval(read(map[string]string{"MACHINARCHY_RUN_APPROVAL_MIN_TARGETS": "20", "MACHINARCHY_RUN_APPROVAL_PROGRAMS": " reboot, /usr/bin/rm ,",
		"MACHINARCHY_RUN_APPROVAL_TTL": "30m"}))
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
		"bad requests":     {"MACHINARCHY_RUN_REQUESTS_ENABLED": "maybe"},
	} {
		if _, err := load(env); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
