package cli

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// completionTimeout bounds how long a tab press waits for the server.
const completionTimeout = 3 * time.Second

// CompletionClient prepares the API client a shell-completion request uses.
// Completion never prints errors and never prompts: when the configuration,
// the credential or the server is not usable it returns nil and the shell
// simply offers nothing. The returned context ends after completionTimeout.
func (f *Factory) CompletionClient(command *cobra.Command) (context.Context, context.CancelFunc, api.Client) {
	parent := command.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, completionTimeout)

	flags := command.Root().PersistentFlags()
	path, err := flags.GetString("config")
	if err == nil {
		err = f.LoadConfig(path, flags)
	}
	if err != nil {
		return ctx, cancel, nil
	}
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return ctx, cancel, nil
	}

	return ctx, cancel, client
}

// Choice is one candidate, with what a shell shows beside it.
type Choice struct{ Name, About string }

// CompletionChoices turns what the server or the configuration names into
// candidates for what the user has typed. A name with a character outside a
// small set is dropped: it could not be typed back safely and must not reach
// the shell. So is a description, and then the name stands alone
// (docs/reference/cli-spec/02-commands.md section 3.13.2, rule 4).
func CompletionChoices(choices []Choice, prefix string) []string {
	seen := make(map[string]bool, len(choices))
	found := make([]string, 0, len(choices))
	for _, choice := range choices {
		if choice.Name == "" || seen[choice.Name] || !strings.HasPrefix(choice.Name, prefix) || !plainText(choice.Name, "") {
			continue
		}
		seen[choice.Name] = true
		if choice.About != "" && plainText(choice.About, " ") {
			choice.Name += "\t" + choice.About
		}
		found = append(found, choice.Name)
	}

	return found
}

// CompletionNames is CompletionChoices without descriptions.
func CompletionNames(names []string, prefix string) []string {
	choices := make([]Choice, len(names))
	for i, name := range names {
		choices[i].Name = name
	}

	return CompletionChoices(choices, prefix)
}

func plainText(text, also string) bool {
	return sanitize.Line(text) == text && strings.IndexFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-:/=@,+~%"+also, r)
	}) < 0
}

// CompleteFixed completes a value that is one of a few words.
func CompleteFixed(words ...string) cobra.CompletionFunc {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return CompletionNames(words, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

// CompleteFlag sets the completion of a flag the caller has defined.
func CompleteFlag(command *cobra.Command, flag string, complete cobra.CompletionFunc) {
	if err := command.RegisterFlagCompletionFunc(flag, complete); err != nil {
		panic(err.Error()) // the flag is defined by the caller
	}
}

// CompleteServers completes the name of a saved server. It reads the
// configuration and asks no server.
func CompleteServers(f *Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return CompletionChoices(f.savedServers(command), toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func (f *Factory) savedServers(command *cobra.Command) []Choice {
	flags := command.Root().PersistentFlags()
	path, err := flags.GetString("config")
	if err != nil || f.LoadConfig(path, flags) != nil {
		return nil
	}
	var choices []Choice
	for _, name := range f.Config().ServerNames() {
		if server, found := f.Config().Server(name); found {
			choices = append(choices, Choice{Name: name, About: server.URL})
		}
	}

	return choices
}

// CompleteFirst completes the first argument only.
func CompleteFirst(complete cobra.CompletionFunc) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		return complete(command, args, toComplete)
	}
}

// fileFlags take the path of a file.
var fileFlags = map[string]bool{"config": true, "file": true, "key-file": true, "ca-file": true, "out": true,
	"token-out": true, "export": true, "archive": true, "anchors": true}

// finishCompletion says for every argument and flag without a completion that
// there is nothing to offer, because a shell offers file names otherwise. A
// flag that takes a file keeps them.
func finishCompletion(command *cobra.Command) {
	if command.ValidArgsFunction == nil && len(command.ValidArgs) == 0 {
		command.ValidArgsFunction = cobra.NoFileCompletions
	}
	finish := func(flag *pflag.Flag) {
		_, completes := command.GetFlagCompletionFunc(flag.Name)
		_, file := flag.Annotations[cobra.BashCompFilenameExt]
		_, folder := flag.Annotations[cobra.BashCompSubdirsInDir]
		switch {
		case completes || file || folder || flag.NoOptDefVal != "":
		case fileFlags[flag.Name]:
			if flag.Annotations == nil {
				flag.Annotations = map[string][]string{}
			}
			flag.Annotations[cobra.BashCompFilenameExt] = nil // any extension
		default:
			CompleteFlag(command, flag.Name, cobra.NoFileCompletions)
		}
	}
	command.LocalNonPersistentFlags().VisitAll(finish)
	command.PersistentFlags().VisitAll(finish)
	for _, child := range command.Commands() {
		finishCompletion(child)
	}
}

// CompleteEnvNames completes an env name; extra names (such as "any") are
// always offered. It serves --env (firstArgOnly false) and the env argument of
// the envs commands (firstArgOnly true).
func CompleteEnvNames(f *Factory, firstArgOnly bool, extra ...string) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if firstArgOnly && len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		names := append([]string(nil), extra...)
		if client != nil {
			if environments, err := client.ListEnvironments(ctx); err == nil {
				for _, environment := range environments {
					names = append(names, environment.Name)
				}
			}
		}

		return CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}
