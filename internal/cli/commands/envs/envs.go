package envs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// anyEnv is the name `envs use` accepts to clear the active env.
const anyEnv = "any"

// NewEnvsCommand lists, creates, changes, selects and removes environments.
func NewEnvsCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "envs",
		Short: "List, create, change, choose and remove environments",
		Long: "An environment (env) groups hosts, such as production or staging. The active env is the one commands work on\n" +
			"unless --env says otherwise. A protected env asks you to type its name before it is changed.",
		Example: "  machinarchy envs\n  machinarchy envs add production --protected\n  machinarchy envs use staging\n  machinarchy envs update staging --access deploy\n  machinarchy envs remove old-lab",
		Args:    cobra.NoArgs,
		RunE:    listEnvs(f),
	}
	command.AddCommand(newEnvsAddCommand(f), newEnvsUpdateCommand(f), newEnvsUseCommand(f), newEnvsRemoveCommand(f))
	shared.CompleteChildren(command, cli.CompleteEnvNames(f, true), "remove", "update")
	shared.CompleteChildren(command, cli.CompleteEnvNames(f, true, anyEnv), "use")

	return command
}

// envClients returns the environment and inventory halves of the API client.
func envClients(ctx context.Context, f *cli.Factory) (api.Client, api.InventoryClient, error) {
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return nil, nil, err
	}
	inventory, ok := client.(api.InventoryClient)
	if !ok {
		return nil, nil, errors.New("API client does not support environments")
	}

	return client, inventory, nil
}

// envRow is one environment as `envs -o json` prints it.
type envRow struct {
	api.Environment `yaml:",inline"`
	Hosts           int  `json:"hosts" yaml:"hosts"`
	Protected       bool `json:"protectedLocal" yaml:"protectedLocal"`
	Active          bool `json:"active" yaml:"active"`
	// Access is the name of the access entry that new hosts get.
	Access string `json:"access,omitempty" yaml:"access,omitempty"`
}

func listEnvs(f *cli.Factory) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, _ []string) error {
		client, err := f.NewAPIClient(command.Context())
		if err != nil {
			return err
		}
		environments, err := client.ListEnvironments(command.Context())
		if err != nil {
			return fmt.Errorf("list environments: %w", err)
		}
		hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
		if err != nil {
			return fmt.Errorf("list hosts: %w", err)
		}
		counts := make(map[int]int)
		for _, host := range hosts {
			counts[host.Metadata.EnvironmentID]++
		}

		access, err := accessNames(command, client, environments)
		if err != nil {
			return err
		}

		store := f.Config()
		active := store.Environment()
		documents := make([]envRow, 0, len(environments))
		rows := make([][]string, 0, len(environments))
		names := make([]string, 0, len(environments))
		for _, environment := range environments {
			row := envRow{Environment: environment, Hosts: counts[environment.ID], Protected: store.LocalProtected(environment.Name),
				Active: isActiveEnv(active, environment), Access: access[environment.AccessProfileID]}
			serverHeld := environment.ServerProtected()
			documents = append(documents, row)
			names = append(names, environment.Name)
			rows = append(rows, []string{sanitize.Line(environment.Name), strconv.Itoa(row.Hosts), protectedText(serverHeld, row.Protected), activeText(row.Active), sanitize.Line(row.Access)})
		}

		return shared.PrintList(command, f, documents, names, []string{"ENV", "HOSTS", "PROTECTED", "ACTIVE", "ACCESS OF NEW HOSTS"}, rows)
	}
}

// accessNames are the access entries of the environments, by ID. Most servers
// have no environment with one; those are not asked.
func accessNames(command *cobra.Command, client api.Client, environments []api.Environment) (map[string]string, error) {
	names := make(map[string]string)
	if !slices.ContainsFunc(environments, func(e api.Environment) bool { return e.AccessProfileID != "" }) {
		return names, nil
	}
	profiles, err := shared.Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
		return client.ListAccessProfiles(command.Context(), cursor)
	})
	if err != nil {
		return nil, fmt.Errorf("list access entries: %w", err)
	}
	for _, profile := range profiles {
		names[profile.ID] = profile.Name
	}

	return names, nil
}

// protectedText says who holds the guard: the server (enforced for every
// client) or only this computer's local guard.
func protectedText(server, local bool) string {
	switch {
	case server:
		return "yes"
	case local:
		return "yes (local)"
	}

	return "no"
}

func activeText(active bool) string {
	if active {
		return "yes"
	}

	return ""
}

// isActiveEnv reports whether the saved or flagged env value names environment.
func isActiveEnv(active string, environment api.Environment) bool {
	active = strings.TrimSpace(active)
	if active == "" {
		return false
	}
	if id, err := strconv.Atoi(active); err == nil {
		return id == environment.ID
	}

	return strings.EqualFold(active, environment.Name)
}

// findEnv returns the one environment called name (any letter case).
func findEnv(environments []api.Environment, name string) (api.Environment, error) {
	for _, environment := range environments {
		if strings.EqualFold(environment.Name, name) {
			return environment, nil
		}
	}

	return api.Environment{}, clierr.Detailed(clierr.ExitNotFound, fmt.Errorf("there is no environment called %q", sanitize.Line(name)), "", "machinarchy envs")
}

func newEnvsAddCommand(f *cli.Factory) *cobra.Command {
	var description, access string
	var protected bool
	command := &cobra.Command{
		Use:   "add NAME [--description TEXT] [--protected] [--access ENTRY]",
		Short: "Create an environment",
		Long: "Creates an environment. --protected makes the server refuse host changes and runs in it unless the caller confirms\n" +
			"its name, for every client. A server that predates this keeps a guard on this computer only, which protects you\n" +
			"from your own typing mistakes, not from other people, computers or tools.\n" + accessHelp,
		Example: "  machinarchy envs add staging\n  machinarchy envs add lab --access deploy\n  machinarchy envs add production --protected --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" || strings.EqualFold(name, anyEnv) {
				return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("%q cannot be the name of an environment", name),
					`"any" means every env`, "machinarchy envs add NAME")
			}
			if access != "" {
				f.RequireOwner()
			}
			client, inventory, err := envClients(command.Context(), f)
			if err != nil {
				return err
			}
			environment := api.Environment{Name: name, Description: description}
			if environment.AccessProfileID, err = accessID(command, client, access); err != nil {
				return err
			}
			existing, err := client.ListEnvironments(command.Context())
			if err != nil {
				return fmt.Errorf("list environments: %w", err)
			}
			serverHolds := api.ServerEnforcesProtection(existing)

			// Only a local guard needs an answer first: ask before anything is
			// created, so a refusal leaves nothing behind.
			if protected && !serverHolds {
				if err := f.RequireConfirmation("This server cannot enforce protected environments. Add a local guard on this computer only?\n" +
					"It protects you from your own typing mistakes, not from other people or other computers."); err != nil {
					return err
				}
			}
			if held := protected && serverHolds; held {
				environment.Protected = &held
			}
			created, err := inventory.CreateEnvironment(command.Context(), environment)
			if err != nil {
				return fmt.Errorf("create environment: %w", err)
			}
			id := "env.created"
			if protected && created.ServerProtected() {
				id = "env.created_protected_server"
			} else if protected {
				if err := f.Config().SetLocalProtected(name, true); err != nil {
					return err
				}
				id = "env.created_protected"
			}

			return shared.PrintMessage(command, f, msg.Get(id).With(msg.Vars{"env": sanitize.Line(name)}))
		},
	}
	command.Flags().StringVar(&description, "description", "", "What the environment is for")
	command.Flags().BoolVar(&protected, "protected", false, "Make host changes and runs in the env need its name (held by the server; local guard on an older server)")
	addAccessFlag(command, f, &access)

	return command
}

// accessHelp says what the access entry of an environment does.
const accessHelp = "--access names the access entry (never one with a password) that a new host of the environment gets when an import names\n" +
	"none for it. Only the workspace owner chooses it, in a login session. Hosts that exist stay as they are."

// accessID finds the access entry called name; "" when there is no name.
func accessID(command *cobra.Command, client api.Client, name string) (string, error) {
	if name == "" {
		return "", nil
	}

	return shared.ResolveProfile(command, client, name)
}

func addAccessFlag(command *cobra.Command, f *cli.Factory, access *string) {
	command.Flags().StringVar(access, "access", "", "The access entry of new hosts that an import brings without one (owner)")
	if err := command.RegisterFlagCompletionFunc("access", shared.CompleteAccessNames(f, false)); err != nil {
		panic(err) // the flag was added in the line above
	}
}

func newEnvsUpdateCommand(f *cli.Factory) *cobra.Command {
	var access string
	var none bool
	command := &cobra.Command{
		Use:     "update NAME --access ENTRY | --no-access",
		Short:   "Choose the access entry that new hosts of an environment get (owner)",
		Long:    "Changes what an environment gives its new hosts. " + accessHelp + "\nA line of a file with  access: none  leaves it out for that host.",
		Example: "  machinarchy envs update staging --access deploy\n  machinarchy envs update staging --no-access",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if none == (access != "") {
				return clierr.Detailed(clierr.ExitUsage, errors.New("say either --access ENTRY or --no-access"), "", "machinarchy envs update NAME --access ENTRY")
			}
			client, inventory, err := envClients(command.Context(), f)
			if err != nil {
				return err
			}
			environments, err := client.ListEnvironments(command.Context())
			if err != nil {
				return fmt.Errorf("list environments: %w", err)
			}
			environment, err := findEnv(environments, strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			id, err := accessID(command, client, access)
			if err != nil {
				return err
			}
			message := "env.access_set"
			if none {
				message = "env.access_cleared"
			}
			if _, err := inventory.SetEnvironmentAccess(command.Context(), environment, id); err != nil {
				return fmt.Errorf("change environment: %w", err)
			}

			return shared.PrintMessage(command, f, msg.Get(message).With(msg.Vars{"env": sanitize.Line(environment.Name), "access": sanitize.Line(access)}))
		},
	}
	addAccessFlag(command, f, &access)
	command.Flags().BoolVar(&none, "no-access", false, "New hosts get no access entry by themselves")

	return command
}

func newEnvsUseCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "use NAME",
		Short:   "Choose the active environment (any clears it)",
		Long:    "Makes an environment the active one for this server. Nothing is changed on the server. `envs use any` clears it.",
		Example: "  machinarchy envs use staging\n  machinarchy envs use any",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if strings.EqualFold(name, anyEnv) {
				if err := f.Config().SetEnv(""); err != nil {
					return err
				}

				return shared.PrintMessage(command, f, msg.Get("env.cleared"))
			}

			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			environments, err := client.ListEnvironments(command.Context())
			if err != nil {
				return fmt.Errorf("list environments: %w", err)
			}
			environment, err := findEnv(environments, name)
			if err != nil {
				return err
			}
			if err := f.Config().SetEnv(environment.Name); err != nil {
				return err
			}
			server := f.Config().ResolveServerName()

			return shared.PrintMessage(command, f, msg.Get("env.used").With(msg.Vars{"env": sanitize.Line(environment.Name), "server": server}))
		},
	}
}

func newEnvsRemoveCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "remove NAME",
		Short: "Remove an environment",
		Long: "Removes an environment from the server. You confirm by typing its name (in a script: --confirm NAME); --yes is not\n" +
			"enough. A protected env also needs --confirm-env NAME in a script. No host is deleted by this command.",
		Example: "  machinarchy envs remove old-lab\n  machinarchy envs remove old-lab --confirm old-lab",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, inventory, err := envClients(command.Context(), f)
			if err != nil {
				return err
			}
			environments, err := client.ListEnvironments(command.Context())
			if err != nil {
				return fmt.Errorf("list environments: %w", err)
			}
			environment, err := findEnv(environments, strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{EnvironmentID: environment.ID})
			if err != nil {
				return fmt.Errorf("list hosts: %w", err)
			}

			store := f.Config()
			protected := environment.ServerProtected() || store.LocalProtected(environment.Name)
			if err := shared.CheckProtectedConfirmation(f, environment.Name, protected); err != nil {
				return err
			}
			what := fmt.Sprintf("Remove environment %q on server %s? It holds %d host(s); this command deletes none of them.",
				sanitize.Line(environment.Name), store.ResolveServerName(), len(hosts))
			if err := f.ConfirmTyped(what, environment.Name); err != nil {
				return err
			}
			if err := inventory.DeleteEnvironment(command.Context(), environment.ID); err != nil {
				return fmt.Errorf("remove environment: %w", err)
			}

			if store.LocalProtected(environment.Name) {
				if err := store.SetLocalProtected(environment.Name, false); err != nil {
					return err
				}
			}
			if isActiveEnv(store.Environment(), environment) {
				if err := store.SetEnv(""); err != nil {
					return err
				}
			}

			return shared.PrintMessage(command, f, msg.Get("env.removed").With(msg.Vars{"env": sanitize.Line(environment.Name)}))
		},
	}
}
