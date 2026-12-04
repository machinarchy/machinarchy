package domain

import "testing"

func TestRunApprovalPolicyRequired(t *testing.T) {
	for _, tc := range []struct {
		name     string
		policy   RunApprovalPolicy
		names    []string
		targets  int
		readOnly bool
		want     bool
	}{
		{"off by default", RunApprovalPolicy{}, []string{"exec.run", "rm"}, 200, false, false},
		{"over the target limit", RunApprovalPolicy{MinTargets: 10}, []string{"exec.run", "uptime"}, 11, false, true},
		{"at the target limit", RunApprovalPolicy{MinTargets: 10}, []string{"exec.run", "uptime"}, 10, false, false},
		{"read-only skips the target limit", RunApprovalPolicy{MinTargets: 10}, []string{"system.facts"}, 11, true, false},
		{"listed read-only task", RunApprovalPolicy{Programs: []string{"system.facts"}}, []string{"system.facts"}, 1, true, true},
		{"listed name", RunApprovalPolicy{Programs: []string{"systemctl"}}, []string{"exec.run", "systemctl"}, 1, false, true},
		{"other name", RunApprovalPolicy{Programs: []string{"systemctl"}}, []string{"exec.run", "uptime"}, 1, false, false},
		{"similar name is not a match", RunApprovalPolicy{Programs: []string{"rm"}}, []string{"rmdir"}, 1, false, false},
		{"no names", RunApprovalPolicy{Programs: []string{"rm"}}, nil, 1, false, false},
	} {
		if got := tc.policy.Required(tc.names, tc.targets, tc.readOnly); got != tc.want {
			t.Errorf("%s: Required = %v, want %v", tc.name, got, tc.want)
		}
	}
	if (RunApprovalPolicy{}).Enabled() || !(RunApprovalPolicy{MinTargets: 1}).Enabled() || !(RunApprovalPolicy{Programs: []string{"x"}}).Enabled() {
		t.Error("Enabled does not follow the rules")
	}
}

func TestOnlyOwnersApproveRuns(t *testing.T) {
	if !RoleOwner.Allows(PermissionRunsApprove) || RoleOperator.Allows(PermissionRunsApprove) || RoleReader.Allows(PermissionRunsApprove) {
		t.Fatal("runs:approve must be owner-only")
	}
}
