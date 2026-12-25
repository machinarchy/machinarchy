package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// completionPlan is what `completion install` writes, and what is left to do
// by hand.
type completionPlan struct {
	shell string
	path  string
	note  string // what makes the shell read the file
	lines []string
	rc    string // where the lines go
}

// newCompletionInstallCommand installs the completion script for the person's
// shell (docs/reference/cli-spec/02-commands.md section 3.13).
func newCompletionInstallCommand(f *Factory) *cobra.Command {
	var shell string
	command := &cobra.Command{
		Use:   "install",
		Short: "Turn on Tab: write the completion script where your shell looks for it",
		Long: "Finds your shell, shows the one file it will write, and asks. It never changes ~/.zshrc or another startup\n" +
			"file; when zsh needs lines there, it prints them.\n" +
			"For PowerShell see: machinarchy completion powershell --help",
		Example: "  machinarchy completion install\n  machinarchy completion install --dry-run\n" +
			"  machinarchy completion install --shell bash --yes",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, _ []string) error {
			return f.installCompletion(command, shell)
		},
	}
	command.Flags().StringVar(&shell, "shell", "", "bash, zsh or fish (default: the shell of $SHELL)")
	if err := command.RegisterFlagCompletionFunc("shell", cobra.FixedCompletions([]string{"bash", "zsh", "fish"}, cobra.ShellCompDirectiveNoFileComp)); err != nil {
		panic(err.Error()) // the flag was defined just above
	}

	return command
}

func (f *Factory) installCompletion(command *cobra.Command, shell string) error {
	plan, err := f.planCompletion(shell)
	if err != nil {
		return err
	}
	var script bytes.Buffer
	switch plan.shell {
	case "bash":
		err = command.Root().GenBashCompletionV2(&script, true)
	case "zsh":
		err = command.Root().GenZshCompletion(&script)
	default:
		err = command.Root().GenFishCompletion(&script, true)
	}
	if err != nil {
		return err
	}

	out := command.OutOrStdout()
	var text strings.Builder
	fmt.Fprintf(&text, "Shell: %s\nThis will write:   %s\n%s\n", plan.shell, tilde(plan.path), plan.note)
	existing, err := os.ReadFile(plan.path)
	installed := err == nil && bytes.Equal(existing, script.Bytes())
	switch {
	case installed:
		text.WriteString("The file is there already and up to date.\n")
	case err == nil:
		text.WriteString("It replaces the file that is there.\n")
	}
	if _, err := fmt.Fprint(out, text.String()); err != nil {
		return err
	}
	if f.DryRun() {
		_, err := fmt.Fprint(out, plan.byHand()+"Dry run: nothing was written.\n")

		return err
	}
	if !installed {
		if err := f.RequireConfirmation("Install?"); err != nil {
			return err
		}
		if err := fsutil.WriteAtomic(plan.path, script.Bytes(), 0o755, 0o644); err != nil {
			return clierr.Detailed(clierr.ExitFailure, errors.New("the completion script could not be written"), err.Error(),
				"machinarchy completion "+plan.shell+" > FILE   (a file your shell reads)")
		}
	}
	done := f.StyleFor(out).Marker(ui.SymOK) + " Installed. "
	if len(plan.lines) == 0 {
		done += "Open a new terminal, then try:  machinarchy h<TAB>"
	}
	_, err = fmt.Fprint(out, strings.TrimSpace(done)+"\n"+plan.byHand())

	return err
}

// byHand is what the person has to add to a startup file, or "".
func (p completionPlan) byHand() string {
	if len(p.lines) == 0 {
		return ""
	}

	return fmt.Sprintf("Add these two lines to %s, unless they are there, then open a new terminal:\n  %s\n", p.rc, strings.Join(p.lines, "\n  "))
}

// planCompletion works out the shell and the file.
func (f *Factory) planCompletion(shell string) (completionPlan, error) {
	program := f.getenv("SHELL")
	if shell == "" {
		shell = strings.TrimSuffix(filepath.Base(program), ".exe")
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return completionPlan{}, clierr.Newf(clierr.ExitFailure, "machinarchy completion --help", "your home folder is not known")
	}
	// The XDG rules say that a relative path is to be ignored.
	folder := func(variable string, or ...string) string {
		if set := f.getenv(variable); filepath.IsAbs(set) {
			return set
		}

		return filepath.Join(append([]string{home}, or...)...)
	}

	switch shell {
	case "bash":
		return completionPlan{shell: shell, path: filepath.Join(folder("XDG_DATA_HOME", ".local", "share"), "bash-completion", "completions", "machinarchy"),
			note: "bash reads it by itself when the package bash-completion (version 2) is installed and on."}, nil
	case "fish":
		return completionPlan{shell: shell, path: filepath.Join(folder("XDG_CONFIG_HOME", ".config"), "fish", "completions", "machinarchy.fish"),
			note: "fish reads it by itself."}, nil
	case "zsh":
		return zshPlan(f.getenv("FPATH"), home, filepath.Join(folder("ZDOTDIR"), ".zshrc")), nil
	}
	const next = "machinarchy completion install --shell zsh"
	if shell == "powershell" || shell == "pwsh" {
		return completionPlan{}, clierr.Newf(clierr.ExitUsage, "machinarchy completion powershell --help", "PowerShell has no folder for completions; add a line to its profile")
	}
	if program == "" {
		return completionPlan{}, clierr.Newf(clierr.ExitUsage, next, "your shell is not known ($SHELL is not set); say bash, zsh or fish with --shell")
	}

	return completionPlan{}, clierr.Newf(clierr.ExitUsage, next, "%q is not supported; the shells are bash, zsh and fish", sanitize.Line(shell))
}

// zshPlan picks a folder that zsh already searches and only this person can
// change, or ~/.zsh/completions with the lines that make zsh search it. zsh
// says where it searches in FPATH, when that is exported; the CLI does not
// start zsh to ask (ADR-120 names the only programs it starts). The folder is
// in the home folder: a person may also own the one of Homebrew, which belongs
// to its packages and to everybody on the computer.
func zshPlan(fpath, home, rc string) completionPlan {
	const start = "autoload -Uz compinit && compinit"
	folder := ""
	for _, candidate := range filepath.SplitList(fpath) {
		if !inside(home, candidate) || sanitize.Line(candidate) != candidate || !ownFolder(candidate) {
			continue
		}
		// Plugin managers put a folder for each plugin on fpath: one that is
		// meant for completions is better than the first.
		name := filepath.Base(candidate)
		meant := name == "completions" || name == "site-functions"
		if folder == "" || meant {
			folder = candidate
		}
		if meant {
			break
		}
	}
	plan := completionPlan{shell: "zsh", rc: tilde(rc)}
	if folder == "" {
		folder = filepath.Join(home, ".zsh", "completions")
		plan.path = filepath.Join(folder, "_machinarchy")
		plan.note = "zsh must look in that folder; the lines for that are below."
		plan.lines = []string{"fpath=(" + zshPath(folder) + " $fpath)", start}

		return plan
	}
	plan.path = filepath.Join(folder, "_machinarchy")
	plan.note = "zsh must look in that folder. It already does (it is on your fpath)."

	return plan
}

// inside says that path is a folder below home, also when links are followed.
func inside(home, path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	home, homeErr := filepath.EvalSymlinks(home)
	path, pathErr := filepath.EvalSymlinks(path)
	if homeErr != nil || pathErr != nil {
		return false
	}

	return strings.HasPrefix(path, home+string(filepath.Separator))
}

// tilde shows a path under the home folder as ~/....
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err == nil {
		if rest, found := strings.CutPrefix(path, home+string(filepath.Separator)); found {
			path = "~" + string(filepath.Separator) + rest
		}
	}

	return sanitize.Line(path)
}

// zshPath is a path to paste into a zsh startup file.
func zshPath(path string) string {
	if rest, found := strings.CutPrefix(tilde(path), "~/"); found {
		return "~/" + shellQuote(rest)
	}

	return shellQuote(path)
}
