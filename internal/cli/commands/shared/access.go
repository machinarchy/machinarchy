package shared

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
)

func AccessClient(ctx context.Context, f *cli.Factory) (api.Client, api.AccessClient, error) {
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return nil, nil, err
	}
	access, ok := client.(api.AccessClient)
	if !ok {
		return nil, nil, errors.New("API client does not support Access Profiles and tokens")
	}
	return client, access, nil
}

// printList prints a collection in the chosen format.
func PrintList(command *cobra.Command, f *cli.Factory, document any, ids []string, headers []string, rows [][]string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(document)
	}
	if f.Config().Quiet() {
		return printer.IDs(ids)
	}
	if len(rows) == 0 {
		return PrintMessage(command, f, msg.Get("list.empty"))
	}
	return printer.Table(headers, rows)
}

func OrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
