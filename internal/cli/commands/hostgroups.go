package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// The `hosts groups` commands manage Host Groups (ADR-071).

// groupFlags are the definition flags of create and update.
type groupFlags struct {
	selector, description   string
	includes                []string
	noSelector, noInclusion bool
}

func (o *groupFlags) register(command *cobra.Command, f *cli.Factory) {
	flags := command.Flags()
	flags.StringVar(&o.selector, "tagged", "", "Members: hosts with these tags or facts, for example tier=web")
	flags.StringArrayVar(&o.includes, "include", nil, "Members: also everything in this group (repeatable)")
	flags.StringVar(&o.description, "description", "", "What the group is for")
	registerGroupFlagCompletion(command, f, "include")
}

// check refuses empty and malformed values, so an unset shell variable never
// silently changes what a group selects.
func (o *groupFlags) check(command *cobra.Command) error {
	flags := command.Flags()
	if flags.Changed("tagged") && strings.TrimSpace(o.selector) == "" {
		return clierr.Usagef("--tagged needs a value, for example --tagged tier=web")
	}
	for _, ref := range o.includes {
		if !target.GroupRef(ref) {
			return clierr.Usagef("--include takes a group name or ID (got %q)", sanitize.Line(ref))
		}
	}

	return nil
}

func groupClient(command *cobra.Command, f *cli.Factory) (api.GroupClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}

	return asGroupClient(client)
}

func asGroupClient(client api.Client) (api.GroupClient, error) {
	groups, ok := client.(api.GroupClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with host groups")
	}

	return groups, nil
}

// findGroup reads one group by name or ID.
func findGroup(ctx context.Context, client api.GroupClient, ref string) (*api.HostGroup, error) {
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a group name or ID", sanitize.Line(ref))
	}
	group, err := client.GetHostGroup(ctx, ref)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy hosts groups",
			"no group %q (a server older than host groups answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read group: %w", err)
	}

	return group, nil
}

func allGroups(ctx context.Context, client api.GroupClient) ([]api.HostGroup, error) {
	groups, err := collect(func(cursor string) (api.Page[api.HostGroup], error) {
		return client.ListHostGroups(ctx, cursor)
	})
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	slices.SortFunc(groups, func(a, b api.HostGroup) int { return strings.Compare(a.Name, b.Name) })

	return groups, nil
}

// includedNames turns the stored include IDs into names where they are known.
func includedNames(group api.HostGroup, all []api.HostGroup) string {
	names := make([]string, 0, len(group.Includes))
	for _, id := range group.Includes {
		name := id
		if i := slices.IndexFunc(all, func(g api.HostGroup) bool { return g.ID == id }); i >= 0 {
			name = all[i].Name
		}
		names = append(names, sanitize.Line(name))
	}
	slices.Sort(names)

	return strings.Join(names, ",")
}

func newHostsGroupsCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "groups",
		Short: "List, show, create, update and delete host groups",
		Long: "A group is a saved selection of hosts: tags, other groups, or both. Its members are worked out\n" +
			"every time it is used. Run on a group with: machinarchy run --group NAME -- uptime",
		Example: "  machinarchy hosts groups\n  machinarchy hosts groups create web --tagged tier=web\n  machinarchy hosts groups create front --include web --include lb",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return listGroups(command, f)
		},
	}
	command.AddCommand(newGroupShowCommand(f), newGroupCreateCommand(f), newGroupUpdateCommand(f), newGroupDeleteCommand(f))
	completeChildren(command, completeGroupNames(f), "show", "update", "delete")

	return command
}

func listGroups(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := groupClient(command, f)
	if err != nil {
		return err
	}
	groups, err := allGroups(command.Context(), client)
	if err != nil {
		return err
	}
	if printer.Format() == output.FormatTable && f.Config().Quiet() {
		names := make([]string, len(groups))
		for i, group := range groups {
			names[i] = sanitize.Line(group.Name)
		}

		return printer.IDs(names)
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(groups)
	}
	if len(groups) == 0 {
		writeLine(command.OutOrStdout(), "No groups yet. Create one with: machinarchy hosts groups create web --tagged tier=web")

		return nil
	}
	rows := make([][]string, len(groups))
	for i, group := range groups {
		rows[i] = []string{sanitize.Line(group.Name), valueOrDash(sanitize.Line(group.Selector)),
			valueOrDash(includedNames(group, groups)), valueOrDash(sanitize.Line(group.Description))}
	}

	return printer.Table([]string{"NAME", "TAGS", "INCLUDES", "DESCRIPTION"}, rows)
}

// printGroup prints one group: the document with -o, else message.
func printGroup(command *cobra.Command, f *cli.Factory, group *api.HostGroup, message string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(group)
	}
	writeLine(command.OutOrStdout(), message)

	return nil
}

func newGroupShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a host group",
		Example: "  machinarchy hosts groups show web\n  machinarchy hosts groups show web -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := groupClient(command, f)
			if err != nil {
				return err
			}
			group, err := findGroup(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(group)
			}
			var all []api.HostGroup
			if len(group.Includes) > 0 {
				if all, err = allGroups(command.Context(), client); err != nil {
					return err
				}
			}
			name := sanitize.Line(group.Name)
			_, err = fmt.Fprintf(command.OutOrStdout(),
				"Name         %s\nID           %s\nDescription  %s\nTags         %s\nIncludes     %s\nRevision     %d\n\nHosts:  machinarchy hosts --group %s\n",
				name, sanitize.Line(group.ID), valueOrDash(sanitize.Line(group.Description)), valueOrDash(sanitize.Line(group.Selector)),
				valueOrDash(includedNames(*group, all)), group.Revision, name)

			return err
		},
	}
}

func newGroupCreateCommand(f *cli.Factory) *cobra.Command {
	var o groupFlags
	command := &cobra.Command{
		Use:     "create NAME [--tagged TAGS] [--include GROUP]...",
		Short:   "Create a host group",
		Example: "  machinarchy hosts groups create web --tagged tier=web\n  machinarchy hosts groups create front --include web --description 'public side'",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := o.check(command); err != nil {
				return err
			}
			if o.selector == "" && len(o.includes) == 0 {
				return clierr.Usagef("a group needs --tagged, --include or both")
			}
			client, err := groupClient(command, f)
			if err != nil {
				return err
			}
			group, err := client.CreateHostGroup(command.Context(), args[0],
				api.HostGroupSpec{Description: o.description, Selector: o.selector, Includes: o.includes})
			if err != nil {
				return fmt.Errorf("create group: %w", err)
			}

			return printGroup(command, f, group, "Created group "+sanitize.Line(group.Name)+".")
		},
	}
	o.register(command, f)

	return command
}

func newGroupUpdateCommand(f *cli.Factory) *cobra.Command {
	var o groupFlags
	command := &cobra.Command{
		Use:   "update NAME",
		Short: "Change a host group; what you do not name stays as it is",
		Long: "Changes a group's tags, included groups or description; the name cannot change. --include replaces the\n" +
			"whole list of included groups. Others who run on this group, or on a group that includes it, get the new members.",
		Example: "  machinarchy hosts groups update web --tagged 'tier=web,!canary'\n  machinarchy hosts groups update front --no-include --tagged tier=lb",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			flags := command.Flags()
			if err := o.check(command); err != nil {
				return err
			}
			switch {
			case o.noSelector && flags.Changed("tagged"):
				return clierr.Usagef("--tagged and --no-tags cannot be used together")
			case o.noInclusion && flags.Changed("include"):
				return clierr.Usagef("--include and --no-include cannot be used together")
			case !o.noSelector && !o.noInclusion && !flags.Changed("tagged") && !flags.Changed("include") && !flags.Changed("description"):
				return clierr.Usagef("say what to change: --tagged, --include, --description, --no-tags or --no-include")
			}
			client, err := groupClient(command, f)
			if err != nil {
				return err
			}
			current, err := findGroup(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			spec := api.HostGroupSpec{Description: current.Description, Selector: current.Selector, Includes: current.Includes}
			if flags.Changed("description") {
				spec.Description = o.description
			}
			if flags.Changed("tagged") || o.noSelector {
				spec.Selector = o.selector
			}
			if flags.Changed("include") || o.noInclusion {
				spec.Includes = o.includes
			}
			group, err := client.UpdateHostGroup(command.Context(), current.ID, current.Revision, spec)
			if err != nil {
				return fmt.Errorf("update group: %w", err)
			}

			return printGroup(command, f, group, "Updated group "+sanitize.Line(group.Name)+".")
		},
	}
	o.register(command, f)
	command.Flags().BoolVar(&o.noSelector, "no-tags", false, "Remove the tag selection")
	command.Flags().BoolVar(&o.noInclusion, "no-include", false, "Remove every included group")

	return command
}

func newGroupDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete a host group (the hosts stay)",
		Example: "  machinarchy hosts groups delete web\n  machinarchy hosts groups delete web --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, err := groupClient(command, f)
			if err != nil {
				return err
			}
			group, err := findGroup(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			if err := f.RequireConfirmation("Delete group " + sanitize.Line(group.Name) + "? The hosts stay."); err != nil {
				return err
			}
			if err := client.DeleteHostGroup(command.Context(), group.ID, group.Revision); err != nil {
				return fmt.Errorf("delete group: %w", err)
			}

			return printGroup(command, f, group, "Deleted group "+sanitize.Line(group.Name)+". No host was changed.")
		},
	}
}

// completeGroupNames completes the NAME argument of the group commands.
func completeGroupNames(f *cli.Factory) cobra.CompletionFunc {
	complete := completeGroupFlag(f)

	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		return complete(command, args, toComplete)
	}
}

// completeGroupFlag completes a flag that takes a group name.
func completeGroupFlag(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if groups, ok := client.(api.GroupClient); ok {
			if all, err := allGroups(ctx, groups); err == nil {
				for _, group := range all {
					names = append(names, group.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func registerGroupFlagCompletion(command *cobra.Command, f *cli.Factory, flag string) {
	if err := command.RegisterFlagCompletionFunc(flag, completeGroupFlag(f)); err != nil {
		panic(err.Error()) // the flag is defined by the caller
	}
}
