package nats

import "github.com/machinarchy/machinarchy-agent/protocol/agentv1"

// ControllerPermissions are the NATS permissions of the controller's user, the
// only user of the broker (ADR-082): publish commands, use the JetStream API
// and read replies under ControllerInboxPrefix. The user also needs "allow
// responses" to acknowledge the messages it fetches.
// deployments/nats/generate creates the controller user with exactly these
// permissions.
func ControllerPermissions() agentv1.Permissions {
	return agentv1.Permissions{
		Publish:   []string{agentv1.SubjectRoot + ".>", "$JS.API.>"},
		Subscribe: []string{agentv1.ControllerInboxPrefix + ".>"},
	}
}
