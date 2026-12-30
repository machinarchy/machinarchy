package commands

import (
	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands/access"
	"github.com/machinarchy/machinarchy/internal/cli/commands/account"
	"github.com/machinarchy/machinarchy/internal/cli/commands/assignments"
	"github.com/machinarchy/machinarchy/internal/cli/commands/audit"
	"github.com/machinarchy/machinarchy/internal/cli/commands/compliance"
	"github.com/machinarchy/machinarchy/internal/cli/commands/configs"
	"github.com/machinarchy/machinarchy/internal/cli/commands/envs"
	"github.com/machinarchy/machinarchy/internal/cli/commands/explain"
	"github.com/machinarchy/machinarchy/internal/cli/commands/files"
	"github.com/machinarchy/machinarchy/internal/cli/commands/home"
	"github.com/machinarchy/machinarchy/internal/cli/commands/hosts"
	"github.com/machinarchy/machinarchy/internal/cli/commands/imports"
	"github.com/machinarchy/machinarchy/internal/cli/commands/management"
	"github.com/machinarchy/machinarchy/internal/cli/commands/members"
	"github.com/machinarchy/machinarchy/internal/cli/commands/policies"
	"github.com/machinarchy/machinarchy/internal/cli/commands/rights"
	"github.com/machinarchy/machinarchy/internal/cli/commands/runs"
	"github.com/machinarchy/machinarchy/internal/cli/commands/schedules"
	"github.com/machinarchy/machinarchy/internal/cli/commands/server"
	"github.com/machinarchy/machinarchy/internal/cli/commands/settings"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/commands/templates"
	"github.com/machinarchy/machinarchy/internal/cli/commands/tokens"
	"github.com/machinarchy/machinarchy/internal/cli/commands/trace"
	"github.com/machinarchy/machinarchy/internal/cli/commands/version"
	"github.com/machinarchy/machinarchy/internal/cli/commands/workflows"
)

// DefaultGroups registers the built-in command packages. Applications may
// append further groups without changing the root command implementation.
func DefaultGroups() []cli.CommandGroup {
	return []cli.CommandGroup{
		{
			ID:    "start",
			Title: "Get started",
			Commands: []cli.CommandBuilder{
				account.NewLoginCommand,
				owner(hosts.NewHostsCommand, "add", "move", "trust", "enroll", "agent-tokens", "revoke-agent", "join-tokens"),
				imports.NewImportCommand(assignments.Plan),
				runs.NewRunCommand,
				server.NewServerCommand,
			},
		},
		{
			ID:    "everyday",
			Title: "Everyday",
			Commands: []cli.CommandBuilder{
				owner(access.NewAccessCommand, "add", "remove"),
				schedules.NewSchedulesCommand,
				templates.NewTemplatesCommand,
				configs.NewConfigsCommand,
				files.NewFilesCommand,
				assignments.NewAssignmentsCommand,
				owner(policies.NewPoliciesCommand, "create", "publish", "delete"),
				compliance.NewComplianceCommand,
				explain.NewExplainCommand,
				trace.NewTraceCommand,
				workflows.NewWorkflowsCommand,
				imports.NewImportsCommand(assignments.Plan),
				imports.NewExportCommand,
				owner(envs.NewEnvsCommand, "update"),
				tokens.NewTokensCommand,
				members.NewMembersCommand,
				audit.NewAuditCommand,
			},
		},
		{
			ID:    "account",
			Title: "Account",
			Commands: []cli.CommandBuilder{
				account.NewWhoamiCommand,
				rights.NewRightsCommand,
				account.NewSwitchCommand,
				account.NewPasswordCommand,
				account.NewSessionsCommand,
				account.NewLogoutCommand,
			},
		},
		{
			ID:    "advanced",
			Title: "Advanced",
			Commands: []cli.CommandBuilder{
				settings.NewConfigCommand,
				owner(management.NewRuntimeConfigCommand),
				owner(management.NewSecretCommand),
				version.NewVersionCommand,
			},
		},
	}
}

// owner marks a command, or only the named subcommands of a group, as acting
// as the workspace owner. Such a command runs with the saved login session
// and never with an API token (cli.AnnotationOwner).
func owner(build cli.CommandBuilder, subcommands ...string) cli.CommandBuilder {
	return func(factory *cli.Factory) *cobra.Command {
		command := build(factory)
		if command == nil {
			return nil
		}
		if len(subcommands) == 0 {
			shared.MarkOwner(command)

			return command
		}

		for _, name := range subcommands {
			for _, child := range command.Commands() {
				if child.Name() == name {
					shared.MarkOwner(child)
				}
			}
		}

		return command
	}
}

// Home shows the home screen of a bare `machinarchy`.
func Home(f *cli.Factory, command *cobra.Command) error {
	return home.Home(f, command)
}
