package resource

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The items of ADR-093 §1, as canonical type and spec.
func TestCompliancePackDocuments(t *testing.T) {
	want := map[string]map[string][]string{
		"debian-base": {
			"no-telnet-server": {`package {"name":"telnetd","state":"absent"}`},
			"audit-logging": {
				`package {"name":"auditd","state":"present"}`,
				`service {"enabled":true,"name":"auditd.service","state":"running"}`,
			},
		},
		"debian-ssh": {
			"ssh-no-root-login":     {`file {"content":"PermitRootLogin no\n","group":"root","mode":"0644","owner":"root","path":"/etc/ssh/sshd_config.d/00-machinarchy-root-login.conf"}`},
			"ssh-no-password-login": {`file {"content":"PasswordAuthentication no\n","group":"root","mode":"0644","owner":"root","path":"/etc/ssh/sshd_config.d/00-machinarchy-password-login.conf"}`},
		},
	}
	packs := CompliancePacks()
	if len(packs) != len(want) {
		t.Fatalf("packs = %d, want %d", len(packs), len(want))
	}
	for _, pack := range packs {
		parsed, err := ParseConfigurationDocument([]byte(pack.Document))
		if err != nil {
			t.Fatalf("%s: %v\n%s", pack.Name, err, pack.Document)
		}
		got := map[string]string{}
		for _, item := range parsed.Document.Items {
			var spec map[string]any
			if err := json.Unmarshal(item.Spec, &spec); err != nil {
				t.Fatal(err)
			}
			canonical, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			got[item.ID] = item.Type + " " + string(canonical)
		}
		checks := map[string][]string{}
		for _, check := range pack.Checks {
			if check.Title == "" || check.DoesNotProve == "" {
				t.Errorf("%s/%s: no title or limit", pack.Name, check.ID)
			}
			for _, item := range check.Items {
				checks[check.ID] = append(checks[check.ID], got[item.ID])
				delete(got, item.ID)
			}
		}
		if !reflect.DeepEqual(checks, want[pack.Name]) || len(got) != 0 {
			t.Errorf("%s: checks = %q, items outside a check = %q", pack.Name, checks, got)
		}
	}
}
