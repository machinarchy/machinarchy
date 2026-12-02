package domain

import "testing"

func TestRunApprovalPolicyRequired(t *testing.T) {
	for _, tc := range []struct {
		name    string
		policy  RunApprovalPolicy
		argv    []string
		targets int
		want    bool
	}{
		{"off by default", RunApprovalPolicy{}, []string{"rm", "-rf", "/"}, 200, false},
		{"over the target limit", RunApprovalPolicy{MinTargets: 10}, []string{"uptime"}, 11, true},
		{"at the target limit", RunApprovalPolicy{MinTargets: 10}, []string{"uptime"}, 10, false},
		{"listed program", RunApprovalPolicy{Programs: []string{"systemctl"}}, []string{"systemctl", "stop", "x"}, 1, true},
		{"listed program by path", RunApprovalPolicy{Programs: []string{"reboot"}}, []string{"/usr/sbin/reboot"}, 1, true},
		{"other program", RunApprovalPolicy{Programs: []string{"systemctl"}}, []string{"uptime"}, 1, false},
		{"similar name is not a match", RunApprovalPolicy{Programs: []string{"rm"}}, []string{"rmdir", "x"}, 1, false},
		{"empty argv", RunApprovalPolicy{Programs: []string{"rm"}}, nil, 1, false},
	} {
		if got := tc.policy.Required(tc.argv, tc.targets); got != tc.want {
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

func TestCapabilityApprovalRule(t *testing.T) {
	byCount := RunApprovalPolicy{MinTargets: 2}
	byName := RunApprovalPolicy{Programs: []string{"service.status", "control"}}
	for _, tc := range []struct {
		policy  RunApprovalPolicy
		name    string
		targets int
		want    bool
	}{
		{RunApprovalPolicy{}, "service.control", 100, false},
		{byCount, "service.control", 3, true},
		{byCount, "service.control", 2, false},
		{byCount, "future.thing", 3, true},
		{byCount, "runtime.info", 100, false},
		{byCount, "system.facts", 100, false},
		{byCount, "system.packages", 100, false},
		{byCount, "service.status", 100, false},
		{byName, "service.status", 1, true},
		{byName, "service.control", 100, false}, // exact name only
	} {
		if got := tc.policy.RequiredForCapability(tc.name, tc.targets); got != tc.want {
			t.Errorf("%+v %s on %d = %v, want %v", tc.policy, tc.name, tc.targets, got, tc.want)
		}
	}
}
