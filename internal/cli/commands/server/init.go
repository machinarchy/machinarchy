package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

const (
	owner       = "admin"
	defaultDir  = "machinarchy-server"
	neededSpace = 1 << 30
	// hidden stands for a secret in a dry run.
	hidden = "***"
)

type initOptions struct {
	dir     string
	address string
	port    int
	noStart bool
	// advanced and file are the two other ways to answer.
	advanced bool
	file     string
}

// initializer is one run of the command.
type initializer struct {
	command *cobra.Command
	factory *cli.Factory
	pc      computer
	options initOptions
	// dir is the absolute path of the folder.
	dir    string
	docker docker
}

func newInitCommand(factory *cli.Factory, pc computer) *cobra.Command {
	var o initOptions
	command := &cobra.Command{
		Use:   "init",
		Short: "Set up and start a server with Docker",
		Long: "Set up a Machinarchy server on this computer with Docker, and start it.\n\n" +
			"It asks one question: where you will open the server. Everything else is chosen for you, " +
			"and you can change it later in the files it writes. Your password and the secrets are made at random.\n\n" +
			"--advanced asks for everything that people often choose: HTTPS, the owner, networks, commands, " +
			"approvals, the database, agents, mail, logs and secrets. --file reads the answers from a file and asks nothing.\n\n" +
			"It never replaces a server that is there. If the start fails, run the same command again: it goes on with the same files.",
		Args: cobra.NoArgs,
		// It works before any server is saved, and with a damaged config file.
		Annotations: map[string]string{cli.AnnotationSkipConfig: "true", cli.AnnotationDryRun: "true"},
		Example: "  machinarchy server init\n" +
			"  machinarchy server init --dry-run --address localhost\n" +
			"  machinarchy server init --address machinarchy.example.com --yes\n" +
			"  machinarchy server init --advanced\n" +
			"  machinarchy server init --file server.yaml",
		RunE: func(command *cobra.Command, _ []string) error {
			return (&initializer{command: command, factory: factory, pc: pc, options: o}).run(command.Context())
		},
	}
	flags := command.Flags()
	flags.StringVar(&o.dir, "dir", defaultDir, "Folder for the files of the server")
	if err := command.MarkFlagDirname("dir"); err != nil {
		panic(err.Error()) // the flag was defined just above
	}
	flags.StringVar(&o.address, "address", "", "Where you open the server: localhost, or its name or IP address for other computers")
	flags.IntVar(&o.port, "port", defaultPort, "Port on this computer, only with localhost")
	flags.BoolVar(&o.noStart, "no-start", false, "Write the files and do not start the server")
	flags.BoolVar(&o.advanced, "advanced", false, "Ask group by group; Enter keeps what the server does by itself")
	flags.StringVarP(&o.file, "file", "f", "", "Take the answers from a YAML file and ask nothing")
	command.MarkFlagsMutuallyExclusive("file", "advanced")
	command.MarkFlagsMutuallyExclusive("file", "address")
	command.MarkFlagsMutuallyExclusive("file", "port")
	command.MarkFlagsMutuallyExclusive("advanced", "port")

	return command
}

func (i *initializer) say(format string, args ...any) {
	_, _ = fmt.Fprintf(i.factory.Streams.ErrOut, format+"\n", args...)
}

// again is the command that goes on where this one stopped.
func (i *initializer) again() string {
	command := "machinarchy server init"
	if i.options.dir != defaultDir {
		command += " --dir " + shared.ShellQuote(i.options.dir)
	}
	if i.options.file != "" {
		command += " --file " + shared.ShellQuote(i.options.file)
	}

	return command
}

var release = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)$`)

func (i *initializer) run(ctx context.Context) error {
	if i.pc.goos != "linux" && i.pc.goos != "darwin" {
		return clierr.Newf(clierr.ExitFailure, "Run it on Linux or macOS. The CLI on this computer can use that server.",
			"server init does not work on this system yet; nothing was changed")
	}
	match := release.FindStringSubmatch(i.pc.version)
	if match == nil {
		return clierr.Newf(clierr.ExitFailure, "Use a released CLI: https://github.com/machinarchy/machinarchy/releases/latest",
			"this CLI is a development build (%s), and there is no server image for it", sanitize.Line(i.pc.version))
	}
	format, err := i.factory.OutputFormat(output.FormatTable)
	if err != nil {
		return err
	}
	if i.dir, err = filepath.Abs(i.options.dir); err != nil {
		return clierr.Usage(err)
	}

	state, err := inspectFolder(i.dir)
	if err != nil {
		return err
	}
	switch state {
	case folderServer:
		return clierr.Newf(clierr.ExitConflict, "To start it: cd "+shared.ShellQuote(i.dir)+" && docker compose up --detach --wait",
			"there is a server in %s already; nothing was changed", i.dir)
	case folderOther:
		return clierr.Newf(clierr.ExitConflict, "Choose an empty or new folder with --dir.",
			"%s holds other files; nothing was changed", i.dir)
	case folderEmpty, folderUnfinished:
	}
	unfinished := state == folderUnfinished
	fromFile := i.options.file != ""
	if unfinished && i.options.advanced {
		return clierr.Newf(clierr.ExitConflict, i.again(), "%s has the answers of an earlier try; go on with them, or choose another folder with --dir", i.dir)
	}

	if !i.factory.DryRun() {
		if i.docker, err = findDocker(i.dir, i.factory.Streams.ErrOut); err != nil {
			return err
		}
		if err := i.docker.ready(ctx); err != nil {
			return err
		}
	}

	p, err := i.choose(ctx, match[1], unfinished)
	if err != nil {
		return err
	}
	if i.factory.DryRun() {
		if unfinished && !fromFile {
			i.say("Dry run: it would start the server with the files that are there.")

			return nil
		}

		return i.show(p)
	}
	if err := i.check(ctx, p); err != nil {
		return err
	}

	start, err := i.wantsStart()
	if err != nil {
		return err
	}
	if !unfinished || fromFile {
		files, err := p.files()
		if err != nil {
			return err
		}
		write := writeFiles
		if unfinished {
			write = rewriteFiles
		}
		if err := write(i.dir, files); err != nil {
			return clierr.Usage(err)
		}
		i.say("The files are in %s.", i.dir)
	}
	if !start {
		i.say("The server is not started. To start it: %s", i.again())

		return nil
	}

	return i.start(ctx, p, format)
}

// choose gets the answers in the way that the person asked for.
func (i *initializer) choose(ctx context.Context, version string, unfinished bool) (plan, error) {
	switch {
	case i.options.file != "":
		return i.fromFile(ctx, version, unfinished)
	case unfinished:
		return i.goOn()
	case i.options.advanced:
		return i.advanced(ctx, version)
	}

	return i.easy(ctx, version)
}

// goOn reads the server that an earlier run wrote. Its files decide; flags that
// say otherwise are refused, not ignored.
func (i *initializer) goOn() (plan, error) {
	p, err := readPlan(i.dir)
	if err != nil {
		return plan{}, err
	}
	i.say("Going on with the files in %s, for %s.", i.dir, p.site.url())
	differs := i.command.Flags().Changed("port") && i.options.port != p.site.port
	if i.options.address != "" {
		address, err := parseAddress(i.options.address)
		if err != nil {
			return plan{}, err
		}
		differs = differs || address != p.site.address
	}
	if differs {
		return plan{}, clierr.Newf(clierr.ExitConflict, i.again(), "the files in %s are for %s; run it without --address and --port to go on with them", i.dir, p.site.url())
	}

	return p, nil
}

// easy asks the one question and chooses the rest.
func (i *initializer) easy(ctx context.Context, version string) (plan, error) {
	address, err := i.askAddress()
	if err != nil {
		return plan{}, err
	}
	a := answers{Address: address}
	if address == loopback {
		if !isPort(i.options.port) {
			return plan{}, clierr.Usagef("--port must be a number from 1 to 65535")
		}
		a.Port = i.options.port
	} else if i.command.Flags().Changed("port") {
		return plan{}, clierr.Usagef("--port is only for a server that this computer alone can open; for other computers it is 443")
	}
	p, err := build(version, a)
	if err != nil {
		return plan{}, err
	}

	return i.finish(ctx, p, nil)
}

// fromFile takes every answer from server.yaml. In a folder that is not
// finished it replaces the answers and keeps the secrets made at random.
func (i *initializer) fromFile(ctx context.Context, version string, unfinished bool) (plan, error) {
	a, err := readAnswers(i.options.file)
	if err != nil {
		return plan{}, err
	}
	var earlier *plan
	if unfinished {
		found, err := readPlan(i.dir)
		if err != nil {
			return plan{}, err
		}
		earlier = &found
		// The folder keeps its version of the server. An older one may not
		// start with agents on and no certificate for them, so they stay off.
		if _, said := a.Settings[setAgents]; !said && found.version != version && found.agentPort == 0 {
			a.set(setAgents, "false", "")
		}
	}
	p, err := build(version, a)
	if err != nil {
		return plan{}, err
	}

	return i.finish(ctx, p, earlier)
}

// finish decides what the answers left open.
func (i *initializer) finish(ctx context.Context, p plan, earlier *plan) (plan, error) {
	if !p.site.local() {
		i.chooseHTTPS(ctx, &p.site)
		i.sayPorts(p)
	}
	random := i.pc.random
	if i.factory.DryRun() {
		random = func(int) string { return hidden }
	}

	return p, p.complete(earlier, random)
}

func (i *initializer) askAddress() (string, error) {
	if i.options.address != "" {
		return parseAddress(i.options.address)
	}
	prompter := i.factory.Prompter()
	choice, err := prompter.Choice("Where will you open the server?", []string{"only on this computer", "from other computers"}, 0)
	if errors.Is(err, ui.ErrNoInput) {
		return "", shared.InputRequired("--address", "machinarchy server init --address localhost --yes")
	}
	if err != nil {
		return "", stopped(err)
	}
	if choice == 0 {
		return loopback, nil
	}
	for {
		answer, err := prompter.Line("The name or IP address of this computer, as others reach it", i.pc.ownAddress())
		if err != nil {
			return "", stopped(err)
		}
		address, err := parseAddress(answer)
		if err == nil && address == loopback {
			err = errors.New("other computers cannot use that address: it always means the computer itself")
		}
		if err == nil {
			return address, nil
		}
		i.say("%s", sanitize.Line(err.Error()))
	}
}

// stopped turns "back" and the end of the input into a plain ending.
func stopped(err error) error {
	if errors.Is(err, ui.ErrBack) || errors.Is(err, ui.ErrAborted) {
		return clierr.Newf(clierr.ExitFailure, "", "stopped; nothing was changed")
	}

	return err
}

// chooseHTTPS finds out who can sign the certificate, unless the person said
// it, and says what follows from it, before anything is started.
func (i *initializer) chooseHTTPS(ctx context.Context, s *site) {
	unknown := false
	if s.https == "" {
		var own bool
		own, unknown = needsOwnAuthority(ctx, i.pc, s.address)
		s.https = httpsPublic
		if own {
			s.https = httpsOwn
		}
	}
	switch {
	case s.https == httpsOwn:
		i.say("HTTPS: the server makes its own certificate for %s. Browsers warn until you trust it.", s.address)
	case s.https == httpsCertificate:
		i.say("HTTPS: your certificate for %s. Nothing renews it by itself.", s.address)
	case s.https == httpsProxy && s.proxyAddress == "":
		i.say("HTTPS: your proxy on this computer. Let it pass https://%s on to http://%s:%d.", s.address, loopback, s.proxyPort)
	case s.https == httpsProxy:
		i.say("HTTPS: your proxy at %s. Let it pass https://%s on to port %d of this computer. That way is not encrypted, and everybody who reaches the port can open it.", s.proxyAddress, s.address, s.proxyPort)
	case unknown:
		i.say("HTTPS: a public certificate for %s. The name leads nowhere yet: it must point to this computer, and ports 80 and 443 must be open to the internet.", s.address)
	default:
		i.say("HTTPS: a public certificate for %s. Ports 80 and 443 must be open to the internet.", s.address)
	}
}

// sayPorts names the ports that others reach, all in one place, because a
// firewall has to know them.
func (i *initializer) sayPorts(p plan) {
	var open []string
	switch {
	case p.site.https != httpsProxy:
		open = []string{"80", "443"}
	case p.site.proxyAddress != "":
		open = []string{strconv.Itoa(p.site.proxyPort)}
	}
	if p.agentPort != 0 {
		port := strconv.Itoa(p.agentPort)
		open = append(open, port)
		i.say("Agents: hosts can connect with the agent, on port %s. A firewall in front of this computer has to let them through.", port)
		if p.site.proxyAddress != "" && p.settings[setAgentURL] == "" {
			i.say("They are told to connect to the name that leads to your proxy: let it pass port %s on as it is (TCP), or give their address as %s.", port, setAgentURL)
		}
	}
	switch last := len(open) - 1; {
	case last == 0:
		i.say("Docker opens port %s itself; a firewall such as ufw on this computer may not hold it back.", open[0])
	case last > 0:
		i.say("Docker opens ports %s and %s itself; a firewall such as ufw on this computer may not hold them back.", strings.Join(open[:last], ", "), open[last])
	}
}

// check looks at the computer before anything is written or started.
func (i *initializer) check(ctx context.Context, p plan) error {
	if p.started != "" {
		return nil // the volumes and ports are this server's own
	}
	volume, err := i.docker.existingVolume(ctx)
	if err != nil {
		return err
	}
	if volume != "" {
		return clierr.Detailed(clierr.ExitConflict, fmt.Errorf("another Machinarchy server has its data here (volume %s)", volume),
			"a new server has a new encryption secret and could not read the passwords and keys that are stored there",
			"Start that server from its own folder with `docker compose up --detach --wait`.\nTo set it up again from a backup: https://github.com/machinarchy/machinarchy/blob/main/docs/operator/install.md#restore")
	}
	next := "Stop that program, then run the same command again."
	switch {
	case i.options.file != "":
		next = "Stop that program, or choose another port in " + i.options.file + " if it is not 80 or 443."
	case p.site.local():
		next = "Choose another port, for example: machinarchy server init --address localhost --port " + fmt.Sprint(p.site.port%65535+1)
	}
	for _, port := range p.ports() {
		if i.pc.portTaken(ctx, port) {
			if port == p.agentPort && i.options.file == "" {
				next = "Stop that program, then run the same command again. Or choose another port for agents, or none, with --advanced."
			}

			return clierr.Newf(clierr.ExitConflict, next, "another program uses port %d on this computer", port)
		}
	}
	// Where Docker keeps images on Linux; elsewhere it is inside Docker's own
	// machine, on the disk of the folder.
	for _, path := range []string{existingParent(i.dir), "/var/lib/docker"} {
		if free := i.pc.freeSpace(path); free > 0 && free < neededSpace {
			return clierr.Newf(clierr.ExitFailure, "Make room, then run the same command again.",
				"only %d MB are free in %s; the server needs 1 GB", free>>20, path)
		}
	}

	return nil
}

func existingParent(path string) string {
	for {
		if _, err := os.Stat(path); err == nil || path == filepath.Dir(path) {
			return path
		}
		path = filepath.Dir(path)
	}
}

func (i *initializer) wantsStart() (bool, error) {
	if i.options.noStart {
		return false, nil
	}
	if i.factory.Yes() || i.options.file != "" { // the file is the answer to every question
		return true, nil
	}
	yes, err := i.factory.Prompter().YesNo("Start it?", true)
	if errors.Is(err, ui.ErrNoInput) {
		return false, clierr.Newf(clierr.ExitUsage, i.again()+" --yes", "say whether to start the server: --yes or --no-start")
	}

	return yes, stopped(err)
}

// show prints the files of a dry run. The secrets in them were never made.
func (i *initializer) show(p plan) error {
	p.hide()
	files, err := p.files()
	if err != nil {
		return err
	}
	out := i.command.OutOrStdout()
	for _, f := range files {
		if _, err := fmt.Fprintf(out, "==> %s <==\n%s\n", filepath.Join(i.dir, f.name), f.content); err != nil {
			return err
		}
	}
	i.say("Dry run: nothing was written or started.")

	return nil
}

// summary is what the person needs after the start, and the document of
// -o json and yaml.
type summary struct {
	URL      string `json:"url" yaml:"url"`
	Username string `json:"username" yaml:"username"`
	// Password is empty when the person chose it.
	Password  string `json:"password,omitempty" yaml:"password,omitempty"`
	Directory string `json:"directory" yaml:"directory"`
	// CAFile is set when this computer does not trust the certificate by itself.
	CAFile string `json:"caFile,omitempty" yaml:"caFile,omitempty"`
	// CAFingerprint is set when the server has an authority of its own
	// (ADR-136 §6).
	CAFingerprint string `json:"caFingerprint,omitempty" yaml:"caFingerprint,omitempty"`
	// Reached is false when the server runs, but its address does not lead to
	// it from this computer.
	Reached bool `json:"reached" yaml:"reached"`
	// handsOut says that other computers get the authority from the server.
	handsOut bool
}

func (s summary) print(w io.Writer, style ui.Style) error {
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s The server runs.\n", style.Marker(ui.SymOK))
	fmt.Fprintf(&b, "  Address   %s\n", s.URL)
	if s.Password == "" {
		fmt.Fprintf(&b, "  Sign in   %s, with the password you chose\n", s.Username)
	} else {
		fmt.Fprintf(&b, "  Sign in   %s / %s  (shown only now; you can change it after you sign in)\n", s.Username, s.Password)
	}
	fmt.Fprintf(&b, "  Files     %s\n", s.Directory)
	if s.CAFingerprint != "" {
		fmt.Fprintf(&b, "  Authority %s\n", s.CAFingerprint)
	}
	fmt.Fprintf(&b, "Copy %s to a safe place now: without it every stored password and key is lost.\n", filepath.Join(s.Directory, secretsFile))
	login, where := "machinarchy login "+s.URL, ""
	switch {
	case s.CAFingerprint != "" && s.handsOut:
		login += " --ca-fingerprint " + s.CAFingerprint
		where = ", on this or another computer,"
		fmt.Fprintf(&b, "Browsers warn until their computer trusts %s.\n", s.CAFile)
	case s.CAFile != "":
		login += " --ca-file " + shared.ShellQuote(s.CAFile)
		fmt.Fprintf(&b, "Other computers that do not trust it yet need %s, for the CLI and to end the browser's warning.\n", s.CAFile)
	}
	fmt.Fprintf(&b, "Next, sign in%s and add your first host:\n  %s\n  machinarchy hosts add\n", where, login)
	_, err := io.WriteString(w, b.String())

	return err
}

// endSession signs out the session of the sign-in check.
func (i *initializer) endSession(ctx context.Context, e api.Endpoint, token string) {
	client, err := i.factory.ClientFor(profile.Target{Server: e.URL, Token: token, CAFile: e.CAFile})
	if err == nil {
		if auth, ok := client.(api.AuthClient); ok {
			err = auth.Logout(ctx)
		}
	}
	if err != nil { // the session ends by itself after a day
		i.factory.Logger.Debug("the session of the sign-in check was not ended", "error", err)
	}
}
