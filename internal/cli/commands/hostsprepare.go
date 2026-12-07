package commands

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const (
	taskExecutorPrepare   = "executor.prepare"
	prepareTimeoutSeconds = 300
)

func newHostsPrepareCommand(f *cli.Factory) *cobra.Command {
	var access, selector string
	var allow []string
	var remove bool
	command := &cobra.Command{
		Use:   "prepare [NAME...] [-l TAGS] --access NAME (--allow TASK,... | --remove)",
		Short: "Install the root executor service on SSH hosts (owner only, needs approval)",
		Long: "Installs, updates or removes the root executor service on SSH hosts, without the agent.\n" +
			"It logs in once with --access, a separate access entry whose login can run sudo without a password,\n" +
			"and lets each host's normal login use the service.\n" +
			"--allow replaces the list of tasks the service may run; --allow '' allows nothing.\n" +
			"exec.run and executor.upgrade give whoever holds the controller signing key full root.\n" +
			"Nothing runs until another owner approves it: machinarchy run ID --approve.",
		Example: "  machinarchy hosts prepare web-01 --access sudo-admin --allow executor.probe\n" +
			"  machinarchy hosts prepare -l tier=web --access sudo-admin --allow executor.probe,system.facts\n" +
			"  machinarchy hosts prepare web-01 --access sudo-admin --remove",
		RunE: func(command *cobra.Command, args []string) error {
			switch {
			case (len(args) > 0) == (selector != ""):
				return clierr.Usagef("give host names, or -l TAGS")
			case access == "":
				return clierr.Usagef("--access is required: the access entry whose login can use sudo")
			case remove == command.Flags().Changed("allow"):
				return clierr.Usagef("give either --allow or --remove")
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			profileID, err := resolveProfile(command, client, access)
			if err != nil {
				return err
			}
			input := struct {
				Profile string   `json:"profile"`
				Allow   []string `json:"allow"`
				Remove  bool     `json:"remove,omitempty"`
			}{Profile: profileID, Allow: []string{}, Remove: remove}
			for _, name := range allow {
				if name = strings.TrimSpace(name); name != "" {
					input.Allow = append(input.Allow, name)
				}
			}
			raw, err := json.Marshal(input)
			if err != nil {
				return fmt.Errorf("encode the task input: %w", err)
			}
			renv, err := newRunEnv(command.Context(), f, client)
			if err != nil {
				return err
			}
			// Hosts named or tagged here are not narrowed to the active env.
			renv.scope.env = ""
			rule := api.TargetRule{Include: args, Selector: selector}
			set, err := previewRule(command.Context(), client, rule)
			if err != nil {
				return err
			}
			request := &runRequest{rule: rule, title: "Prepare", note: "(needs another owner's approval)",
				do: &api.TaskSpec{Name: taskExecutorPrepare, Input: raw, TimeoutSeconds: prepareTimeoutSeconds}}

			return runPrepared(command, f, client, renv, request, set, runOptions{})
		},
	}
	command.Flags().StringVar(&access, "access", "", "Access entry (name or ID) whose login can use sudo")
	if err := command.RegisterFlagCompletionFunc("access", completeAccessNames(f, false)); err != nil {
		panic(err.Error()) // the flag was defined just above
	}
	command.Flags().StringVarP(&selector, "tagged", "l", "", "Prepare the hosts with these tags, for example tier=web")
	command.Flags().StringSliceVar(&allow, "allow", nil, "Tasks the root executor may run, replacing its list")
	command.Flags().BoolVar(&remove, "remove", false, "Uninstall the root executor")

	return command
}
