package hosts

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// What the server says goes into a command that a person runs as root, so each
// value has one shape that ends no word and no string in a shell.
var (
	installURLShape  = regexp.MustCompile(`\Ahttps?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?/install/agent\.sh\z`)
	installSumShape  = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
	agentTokenShape  = regexp.MustCompile(`\Amae_[A-Za-z0-9_-]{43}\z`)
	maxInstallURLLen = 512
)

// agentInstaller is the installer that the server hands out (ADR-137), checked.
type agentInstaller struct{ url, sha256 string }

// installerOf is nil when the server hands out none, such as an older one.
func installerOf(key *api.ControllerKey) (*agentInstaller, error) {
	if key.InstallURL == "" && key.InstallSHA256 == "" {
		return nil, nil
	}
	if len(key.InstallURL) > maxInstallURLLen || !installURLShape.MatchString(key.InstallURL) || !installSumShape.MatchString(key.InstallSHA256) {
		return nil, clierr.Detailed(clierr.ExitFailure, fmt.Errorf("the server named an installer that no command is made of: %q", sanitize.Line(key.InstallURL)),
			"nothing was changed", "Check MACHINARCHY_PUBLIC_URL on the server.")
	}
	return &agentInstaller{url: key.InstallURL, sha256: key.InstallSHA256}, nil
}

// knownCertificate says whether any machine can be expected to accept the
// certificate of the installer's address (ADR-137 §2).
func (i agentInstaller) knownCertificate(target profile.Target) bool {
	address, err := url.Parse(i.url)
	return err == nil && address.Scheme == "https" && !profile.IsInner(address.Hostname()) &&
		target.CAFile == "" && len(target.Authority) == 0
}

// privateFolder starts each command that saves a script and runs it as root. In
// a folder where another account may write, that account could own the file and
// exchange it before sudo runs it. The parentheses, which the command closes,
// keep the shell of the person where it is, and the folder goes away with them;
// INT is for Ctrl-C at the question of sudo, where zsh and dash run no EXIT trap.
const privateFolder = "(d=$(mktemp -d) && trap 'rm -rf \"$d\"' EXIT INT && cd \"$d\" &&"

// command is what to run on the machine. known is for a certificate that every
// machine knows; without it the script is saved and compared before it runs.
// `curl -k ... | sudo bash` is never made: whoever stands in between could send
// another script. No token means that the script asks for it, or updates.
func (i agentInstaller) command(known bool, token string, allow []string) string {
	var arguments []string
	if token != "" {
		arguments = append(arguments, token)
	}
	for _, line := range allow {
		arguments = append(arguments, "\\\n  --allow "+quoteLine(line))
	}
	rest := strings.Join(arguments, " ")
	address := i.url
	if strings.Contains(address, "[") {
		address = "'" + address + "'" // zsh takes the brackets of an IPv6 address for a pattern
	}
	if known {
		if rest != "" {
			rest = " -s -- " + rest
		}
		return "curl -fsS " + address + " | sudo bash" + rest
	}
	if rest != "" {
		rest = " " + rest
	}
	return privateFolder + "\ncurl -fsSko agent.sh " + address + " &&\necho '" + i.sha256 + "  agent.sh' | sha256sum -c --quiet &&\nsudo bash agent.sh" + rest + ")"
}

// quoteLine is one argument for the shells of Linux machines.
func quoteLine(line string) string {
	return "'" + strings.ReplaceAll(line, "'", `'\''`) + "'"
}

// tryInstaller asks for the script as the machine will, and says what is wrong
// with the address. It also corrects known: a certificate that this computer
// does not know, or another script than the server's, needs the checksum.
func tryInstaller(ctx context.Context, installer agentInstaller, target profile.Target) (known bool, warning string) {
	if sameMachineOnly(installer.url) {
		return false, fmt.Sprintf("Warning: the installer is at %s, which only the machine it runs on can reach.\n"+
			"Set MACHINARCHY_PUBLIC_URL on the server.", sanitize.Line(installer.url))
	}
	known = installer.knownCertificate(target)
	var trust *profile.Target
	if !known {
		trust = &target
	}
	got, err := api.FetchInstaller(ctx, installer.url, trust)
	at := sanitize.Line(installer.url)
	switch {
	case api.CertificateRefused(err):
		// The checksum does what the certificate cannot.
		return false, ""
	case err != nil:
		return known, fmt.Sprintf("Warning: %s did not answer here: %s.\nThe machine has to reach it. The address comes from MACHINARCHY_PUBLIC_URL on the server.",
			at, sanitize.Line(err.Error()))
	case got.RedirectsTo != "":
		return known, fmt.Sprintf("Warning: %s redirects to %s, and the command follows no redirect.\nSet MACHINARCHY_PUBLIC_URL on the server to the address that answers itself.",
			at, sanitize.Line(got.RedirectsTo))
	case got.SHA256 != installer.sha256:
		return false, fmt.Sprintf("Warning: %s gives another script than the server made. Something in between changes it, or the server has just changed.\n"+
			"The command below compares it and stops if it differs.", at)
	}
	return known, ""
}

// printInstallCommand prints the command, and before it, on standard error,
// where to run it and what it does. The token is in the command only.
func printInstallCommand(command *cobra.Command, f *cli.Factory, printer *output.Printer, installer agentInstaller, target profile.Target, document agentIssue, token string, lines *api.HostPermissions) error {
	known, warning := tryInstaller(command.Context(), installer, target)
	if lines != nil {
		document.Allow = lines.Hosts[0].Lines
	}
	document.InstallCommand = installer.command(known, token, lineTexts(document.Allow))
	out := command.ErrOrStderr()
	if warning != "" {
		if _, err := fmt.Fprintf(out, "%s\n\n", warning); err != nil {
			return err
		}
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(document)
	}
	if !f.Config().Quiet() {
		what, why := "this line", ""
		without := "The same line without the token asks for it, so it stays out of the shell's history. On a machine that has joined it updates the agent."
		if !known {
			what = "these lines together"
			why = "-k is right here: the machine may not know the certificate of this server, and the checksum proves the script instead.\n"
			without = "The same lines without the token ask for it, so it stays out of the shell's history. On a machine that has joined they update the agent."
		}
		if _, err := fmt.Fprintf(out, "On %s (Linux with systemd, amd64 or arm64), run %s. The token in it works once, until %s.\n%s%s\nThen: machinarchy hosts show %s\n\n",
			sanitize.Line(document.Host), what, shared.LocalTime(document.ExpiresAt), why, without, shellWord(document.Host)); err != nil {
			return err
		}
		if lines != nil {
			writeLineNotes(out, lines)
			shared.WriteLine(out, "")
		}
	}
	_, err := fmt.Fprintln(command.OutOrStdout(), document.InstallCommand)

	return err
}
