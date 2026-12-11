package commands

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/platform/buildinfo"
)

// versionInfo is the document printed by `machinarchy version -o json|yaml`.
type versionInfo struct {
	Version   string `json:"version" yaml:"version"`
	Commit    string `json:"commit" yaml:"commit"`
	BuildTime string `json:"buildTime" yaml:"buildTime"`
	GoVersion string `json:"goVersion" yaml:"goVersion"`
	Platform  string `json:"platform" yaml:"platform"`
	// Server is set only by --remote.
	Server *serverInfo `json:"server,omitempty" yaml:"server,omitempty"`
}

// serverInfo is the server's release and the API generations it serves.
type serverInfo struct {
	Version string `json:"version" yaml:"version"`
	APIMin  *int   `json:"apiMin,omitempty" yaml:"apiMin,omitempty"`
	APIMax  *int   `json:"apiMax,omitempty" yaml:"apiMax,omitempty"`
}

// versionReader is what an API client offers when it can read the server's
// public version endpoint.
type versionReader interface {
	ServerVersion(context.Context) (*api.ServerVersion, error)
}

// NewVersionCommand prints the CLI build information. It needs no config file
// or server, so it works on a fresh or damaged installation. --remote also
// asks the selected server for its release.
func NewVersionCommand(factory *cli.Factory) *cobra.Command {
	var remote bool
	command := &cobra.Command{
		Use:         "version",
		Short:       "Print the CLI version",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{cli.AnnotationSkipConfig: "true"},
		Example:     "  machinarchy version\n  machinarchy version -o json\n  machinarchy version --remote",
		RunE: func(command *cobra.Command, _ []string) error {
			printer, err := factory.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}

			info := versionInfo{
				Version:   buildinfo.Version,
				Commit:    buildinfo.Commit,
				BuildTime: buildinfo.BuildTime,
				GoVersion: runtime.Version(),
				Platform:  runtime.GOOS + "/" + runtime.GOARCH,
			}

			if remote {
				if info.Server, err = fetchServerInfo(command, factory); err != nil {
					return err
				}
			}

			if printer.Format() != output.FormatTable {
				return printer.Document(info)
			}

			out := command.OutOrStdout()
			if _, err = fmt.Fprintf(out,
				factory.Logotype(out)+"machinarchy %s\ncommit:     %s\nbuilt:      %s\ngo:         %s\nplatform:   %s\n",
				info.Version, info.Commit, info.BuildTime, info.GoVersion, info.Platform); err != nil {
				return err
			}
			if info.Server != nil {
				_, err = fmt.Fprintf(out, "server:     %s\napi:        %s\n", info.Server.Version, apiRangeText(info.Server))
			}

			return err
		},
	}
	command.Flags().BoolVar(&remote, "remote", false, "Also print the server's release and API range (needs a saved server)")

	return command
}

// fetchServerInfo reads the config the command skipped, then the server's
// public version endpoint.
func fetchServerInfo(command *cobra.Command, factory *cli.Factory) (*serverInfo, error) {
	flags := command.Root().PersistentFlags()
	path, err := flags.GetString("config")
	if err != nil {
		return nil, err
	}
	if err := factory.LoadConfig(path, flags); err != nil {
		return nil, err
	}
	client, err := factory.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}
	reader, ok := client.(versionReader)
	if !ok {
		return nil, errors.New("this API client cannot read the server version")
	}
	got, err := reader.ServerVersion(command.Context())
	if err != nil {
		return nil, fmt.Errorf("read the server version: %w", err)
	}

	return &serverInfo{Version: got.Version, APIMin: got.APIMin, APIMax: got.APIMax}, nil
}

func apiRangeText(s *serverInfo) string {
	switch {
	case s.APIMin == nil || s.APIMax == nil:
		return "not reported"
	case *s.APIMin == *s.APIMax:
		return fmt.Sprint(*s.APIMin)
	default:
		return fmt.Sprintf("%d-%d", *s.APIMin, *s.APIMax)
	}
}
