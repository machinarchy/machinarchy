package hosts

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func relationshipClient(client api.Client) (api.RelationshipClient, error) {
	relationships, ok := client.(api.RelationshipClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with host relationships")
	}

	return relationships, nil
}

func newHostsRelationshipsCommand(f *cli.Factory) *cobra.Command {
	var host string
	command := &cobra.Command{
		Use:   "relationships [--host NAME]",
		Short: "List, create and delete declared dependencies between hosts",
		Long: "A relationship says that one host depends on another, optionally naming a service at either end.\n" +
			"Only what you declare is listed: nothing is discovered. It changes nothing about runs or applies.",
		Example: "  machinarchy hosts relationships\n  machinarchy hosts relationships --host db-1\n  machinarchy hosts relationships create web-1 db-1 --service shop.service",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if command.Flags().Changed("host") && host == "" {
				return clierr.Usagef("--host needs a host name or ID")
			}

			return listRelationships(command, f, host)
		},
	}
	command.Flags().StringVar(&host, "host", "", "Only those naming this host, at either end")
	if err := command.RegisterFlagCompletionFunc("host", shared.CompleteHostNames(f)); err != nil {
		panic(err.Error()) // the flag is defined above
	}
	command.AddCommand(newRelationshipCreateCommand(f), newRelationshipDeleteCommand(f))

	return command
}

func listRelationships(command *cobra.Command, f *cli.Factory, host string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return err
	}
	relationships, err := relationshipClient(client)
	if err != nil {
		return err
	}
	found, err := shared.Collect(func(cursor string) (api.Page[api.HostRelationship], error) {
		return relationships.ListHostRelationships(command.Context(), host, cursor)
	})
	if err != nil {
		return fmt.Errorf("list host relationships: %w", err)
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(found)
	}
	if f.Config().Quiet() {
		ids := make([]string, len(found))
		for i, relationship := range found {
			ids[i] = sanitize.Line(relationship.ID)
		}

		return printer.IDs(ids)
	}
	if len(found) == 0 {
		shared.WriteLine(command.OutOrStdout(), "No relationships declared. Declare one with: machinarchy hosts relationships create web-1 db-1")

		return nil
	}
	hosts, err := shared.ListAllHosts(command.Context(), client, api.HostQuery{})
	if err != nil {
		return fmt.Errorf("list hosts: %w", err)
	}
	names := make(map[string]string, len(hosts))
	for _, h := range hosts {
		names[h.Metadata.ID] = h.Metadata.Name
	}
	end := func(e api.HostRelationshipEnd) string {
		name, ok := names[e.HostID]
		if !ok {
			name = e.HostID
		}
		if e.Service != "" {
			name += " (" + e.Service + ")"
		}

		return sanitize.Line(name)
	}
	rows := make([][]string, len(found))
	for i, relationship := range found {
		rows[i] = []string{sanitize.Line(relationship.ID), end(relationship.From), end(relationship.To)}
	}

	return printer.Table([]string{"ID", "FROM", "DEPENDS ON"}, rows)
}

func newRelationshipCreateCommand(f *cli.Factory) *cobra.Command {
	var from, to api.HostRelationshipEndSpec
	command := &cobra.Command{
		Use:     "create HOST DEPENDS-ON-HOST",
		Short:   "Declare that one host depends on another",
		Example: "  machinarchy hosts relationships create web-1 db-1\n  machinarchy hosts relationships create web-1 db-1 --service shop.service --on-service postgresql.service",
		Args:    cobra.ExactArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			flags := command.Flags()
			if (flags.Changed("service") && from.Service == "") || (flags.Changed("on-service") && to.Service == "") {
				return clierr.Usagef("--service and --on-service need a unit name")
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			relationships, err := relationshipClient(client)
			if err != nil {
				return err
			}
			from.Host, to.Host = args[0], args[1]
			created, err := relationships.CreateHostRelationship(command.Context(), from, to)
			if err != nil {
				return fmt.Errorf("create host relationship: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(created)
			}
			shared.WriteLine(command.OutOrStdout(), fmt.Sprintf("Declared that %s depends on %s (%s).",
				sanitize.Line(from.Host), sanitize.Line(to.Host), sanitize.Line(created.ID)))

			return nil
		},
	}
	command.Flags().StringVar(&from.Service, "service", "", "The service of HOST that depends")
	command.Flags().StringVar(&to.Service, "on-service", "", "The service of DEPENDS-ON-HOST it depends on")
	command.ValidArgsFunction = func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		return shared.CompleteHostNames(f)(command, nil, toComplete)
	}

	return command
}

func newRelationshipDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete ID",
		Short:   "Delete a host relationship (the hosts stay)",
		Example: "  machinarchy hosts relationships delete ID\n  machinarchy hosts relationships delete ID --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			relationships, err := relationshipClient(client)
			if err != nil {
				return err
			}
			id := sanitize.Line(args[0])
			if err := f.RequireConfirmation("Delete host relationship " + id + "? The hosts stay."); err != nil {
				return err
			}
			if err := relationships.DeleteHostRelationship(command.Context(), args[0]); err != nil {
				return fmt.Errorf("delete host relationship: %w", err)
			}
			shared.WriteLine(command.ErrOrStderr(), "Deleted host relationship "+id+".")

			return nil
		},
	}
}
