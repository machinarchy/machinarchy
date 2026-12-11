package resource

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// ErrCompliancePackNotFound: no built-in pack has the name.
var ErrCompliancePackNotFound = errors.New("there is no such baseline pack")

// CompliancePack is a built-in baseline: checks made of ordinary
// configuration items (ADR-093 §1). It is not a Config Policy.
type CompliancePack struct {
	Name  string `json:"name" yaml:"name"`
	Title string `json:"title" yaml:"title"`
	// Warnings are to be read before the document is used (ADR-093 §6).
	Warnings []string          `json:"warnings,omitempty" yaml:"warnings,omitempty"`
	Checks   []ComplianceCheck `json:"checks" yaml:"checks"`
	// Document is the pack as a configuration document in YAML, ready to
	// publish (ADR-093 §2).
	Document string `json:"document" yaml:"document"`
}

// ComplianceCheck passes only if every one of its items is observed compliant.
type ComplianceCheck struct {
	ID           string           `json:"id" yaml:"id"`
	Title        string           `json:"title" yaml:"title"`
	DoesNotProve string           `json:"doesNotProve" yaml:"doesNotProve"`
	Items        []ComplianceItem `json:"items" yaml:"items"`
}

// ComplianceItem is a configuration item of a check.
type ComplianceItem struct {
	ID       string         `json:"id" yaml:"id"`
	Type     string         `json:"type" yaml:"type"`
	Spec     map[string]any `json:"spec" yaml:"spec"`
	Requires []string       `json:"requires,omitempty" yaml:"requires,omitempty"`
}

// CompliancePacks returns the built-in packs, by name. Each call returns new
// values. Changing an item stops existing assignments from matching it, so a
// release that does must say so (ADR-093).
func CompliancePacks() []CompliancePack {
	packs := []CompliancePack{
		{
			Name:  "debian-base",
			Title: "No telnet server and audit logging on, for Debian and Ubuntu",
			Checks: []ComplianceCheck{
				{
					ID:           "no-telnet-server",
					Title:        "The telnetd package is not installed",
					DoesNotProve: "that no other telnet server is installed or running",
					Items: []ComplianceItem{
						{ID: "no-telnetd", Type: configv1.TypePackage, Spec: map[string]any{"name": "telnetd", "state": "absent"}},
					},
				},
				{
					ID:           "audit-logging",
					Title:        "auditd is installed, running and enabled",
					DoesNotProve: "which events are audited",
					Items: []ComplianceItem{
						{ID: "auditd-package", Type: configv1.TypePackage, Spec: map[string]any{"name": "auditd", "state": "present"}},
						{ID: "auditd-service", Type: configv1.TypeService, Spec: map[string]any{"name": "auditd.service", "state": "running", "enabled": true}, Requires: []string{"auditd-package"}},
					},
				},
			},
		},
		{
			Name:  "debian-ssh",
			Title: "No SSH login as root or by password, for Debian and Ubuntu",
			Warnings: []string{
				"This pack can lock you out. Before applying it, confirm a non-root, key-based login on every target. The controller does not check it.",
				"ssh-no-root-login stops every SSH login as root, including Machinarchy's on a host whose access profile connects as root.",
				"ssh-no-password-login stops every SSH login by password, including Machinarchy's where the access profile uses one.",
				"An apply writes the files but does not reload sshd: the change takes effect at the next reload or reboot, possibly long after the apply.",
			},
			Checks: []ComplianceCheck{
				{
					ID:           "ssh-no-root-login",
					Title:        "sshd is configured to refuse login as root",
					DoesNotProve: "what the running sshd does",
					Items: []ComplianceItem{
						sshdSettingItem("ssh-no-root-login", "00-machinarchy-root-login.conf", "PermitRootLogin no"),
					},
				},
				{
					ID:           "ssh-no-password-login",
					Title:        "sshd is configured to refuse login by password",
					DoesNotProve: "what the running sshd does, or that no other login method asks for a password",
					Items: []ComplianceItem{
						sshdSettingItem("ssh-no-password-login", "00-machinarchy-password-login.conf", "PasswordAuthentication no"),
					},
				},
			},
		},
	}
	for i := range packs {
		packs[i].Document = packs[i].document()
	}
	return packs
}

// MatchItems returns, for each item of the pack that the document holds with
// the same type and the same canonical spec, the document's ID for it (ADR-093
// §3). IDs of the pack and of the document need not agree.
func (p CompliancePack) MatchItems(document configv1.Document) (map[string]string, error) {
	held := make(map[[2]string]string, len(document.Items))
	for _, item := range document.Items {
		spec, err := canonicalJSON(item.Spec)
		if err != nil {
			return nil, fmt.Errorf("read item %s: %w", item.ID, err)
		}
		held[[2]string{item.Type, string(spec)}] = item.ID
	}
	matched := map[string]string{}
	for _, check := range p.Checks {
		for _, item := range check.Items {
			encoded, err := json.Marshal(item.Spec)
			if err != nil {
				return nil, fmt.Errorf("read pack item %s: %w", item.ID, err)
			}
			spec, err := canonicalJSON(encoded)
			if err != nil {
				return nil, fmt.Errorf("read pack item %s: %w", item.ID, err)
			}
			if id, ok := held[[2]string{item.Type, string(spec)}]; ok {
				matched[item.ID] = id
			}
		}
	}
	return matched, nil
}

func sshdSettingItem(id, file, line string) ComplianceItem {
	return ComplianceItem{ID: id, Type: configv1.TypeFile, Spec: map[string]any{
		"path":    "/etc/ssh/sshd_config.d/" + file,
		"content": line + "\n",
		"owner":   "root",
		"group":   "root",
		"mode":    "0644",
	}}
}

func (p CompliancePack) document() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Baseline pack %s: %s.\n# Delete the checks you do not want.\napiVersion: %s\nitems:\n", p.Name, p.Title, configv1.APIVersion)
	for _, check := range p.Checks {
		fmt.Fprintf(&b, "  # Check %s: %s.\n  # Does not prove %s.\n", check.ID, check.Title, check.DoesNotProve)
		for _, item := range check.Items {
			// A JSON object is a YAML mapping. These specs hold only strings
			// and booleans, so encoding them cannot fail.
			spec, err := json.Marshal(item.Spec)
			if err != nil {
				panic(fmt.Sprintf("compliance item %s: %v", item.ID, err))
			}
			fmt.Fprintf(&b, "  - id: %s\n    type: %s\n    spec: %s\n", item.ID, item.Type, spec)
			if len(item.Requires) > 0 {
				fmt.Fprintf(&b, "    requires: [%s]\n", strings.Join(item.Requires, ", "))
			}
		}
	}
	return b.String()
}
