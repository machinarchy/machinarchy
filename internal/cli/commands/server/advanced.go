package server

import (
	"context"
	"errors"
	"maps"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// What the server does by itself; the questions show it in brackets.
// TestAdvancedKnowsTheFiles compares the first three with server.env.
const (
	usualNetworks  = "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	usualPorts     = "22"
	usualPrograms  = "uptime,df -h,free -m,uname -a"
	usualAgentPort = "9443"
)

// questions asks the groups of --advanced. The first failure ends a group:
// every later question then returns at once.
type questions struct {
	*ui.Prompter
	i   *initializer
	a   answers
	err error
}

type group struct {
	title string
	// usual is what happens without an answer.
	usual string
	ask   func(*questions)
}

// advanced asks for the address like the easy way, then offers every group.
// Without a change it ends with the same files.
func (i *initializer) advanced(ctx context.Context, version string) (plan, error) {
	if !i.factory.Prompter().Interactive {
		return plan{}, clierr.Newf(clierr.ExitUsage, "machinarchy server init --file server.yaml", "--advanced asks questions and needs a terminal; without one, give the answers with --file")
	}
	i.say("Enter keeps what stands in brackets. \"back\" starts a group again.\n")
	address, err := i.askAddress()
	if err != nil {
		return plan{}, err
	}
	q := &questions{Prompter: i.factory.Prompter(), i: i, a: answers{Address: address}}
	if q.a.base, err = filepath.Abs("."); err != nil {
		return plan{}, clierr.Usage(err)
	}
	if address == loopback {
		q.a.Port = defaultPort
	}
	var p plan
	for _, g := range groups(address == loopback) {
		if p, err = q.group(version, g); err != nil {
			return plan{}, stopped(err)
		}
	}
	i.say("")
	save, err := q.YesNo("Save the answers as "+answersFile+", without the secrets, to use them again?", false)
	if err != nil {
		return plan{}, stopped(err)
	}
	if save {
		if p.answers, err = q.a.text(); err != nil {
			return plan{}, err
		}
	}

	return i.finish(ctx, p, nil)
}

// group offers one group and asks it again when its answers cannot be used, so
// that a wrong path does not lose the rest.
func (q *questions) group(version string, g group) (plan, error) {
	before := q.a
	for {
		q.a, q.err = before, nil
		q.a.Settings, q.a.typed = maps.Clone(before.Settings), maps.Clone(before.typed)
		q.i.say("\n%s: %s.", g.title, g.usual)
		change, err := q.YesNo("Change it?", false)
		if errors.Is(err, ui.ErrBack) {
			continue
		}
		if err != nil {
			return plan{}, err
		}
		if change {
			g.ask(q)
		}
		if errors.Is(q.err, ui.ErrBack) {
			continue
		}
		if q.err != nil {
			return plan{}, q.err
		}
		p, err := build(version, q.a)
		if err == nil {
			return p, nil
		}
		q.i.say("%s", sanitize.Text(err.Error()))
	}
}

func groups(local bool) []group {
	first := group{"HTTPS", "chosen for the address, a public certificate or the server's own", (*questions).https}
	if local {
		first = group{"Port", strconv.Itoa(defaultPort) + " on this computer", func(q *questions) {
			q.number("Port on this computer", &q.a.Port, defaultPort)
		}}
	}

	agents := "on, at port " + usualAgentPort + ", for hosts that the server does not reach over SSH"
	if local {
		agents = "off, the server reaches hosts over SSH only"
	}

	return []group{
		first,
		{"Owner", owner + ", with a random password that is shown at the end", (*questions).owner},
		{"Hosts", "private networks, port " + usualPorts, func(q *questions) {
			q.setting("Networks the server may reach over SSH, separated by commas", "SSH_ALLOWED_CIDRS", usualNetworks)
			q.setting("Networks it may never reach (- for none)", "SSH_DENIED_CIDRS", "-")
			q.setting("Ports", "SSH_ALLOWED_PORTS", usualPorts)
		}},
		{"Commands", strings.ReplaceAll(usualPrograms, ",", ", "), func(q *questions) {
			q.i.say("Each entry is a command and its arguments; {unit}, {path} and {word} stand for one argument, * for any.")
			if q.yes("May the server run commands on hosts?", true) {
				q.setting("Commands it may run, separated by commas", "EXECUTION_ALLOWED_PROGRAMS", usualPrograms)
			} else {
				q.set("EXECUTION_ENABLED", "false", "true")
			}
		}},
		{"Approvals", "no run waits for a second person", func(q *questions) {
			q.setting("A run on more hosts than this waits for approval (0 for never)", "RUN_APPROVAL_MIN_TARGETS", "0")
			q.setting("Programs that always wait for approval, separated by commas (- for none)", "RUN_APPROVAL_PROGRAMS", "-")
			q.setting("How long an approval may take", "RUN_APPROVAL_TTL", "1h")
			if q.yes("May people who may only look ask an owner to run a command?", false) {
				q.set("RUN_REQUESTS_ENABLED", "true", "")
			}
		}},
		{"Database", "SQLite, on a volume of this computer", (*questions).database},
		{"Agents", agents, (*questions).agents},
		{"Mail", "off", (*questions).mail},
		{"Logs and metrics", "level info, no port for metrics, command output is kept for 30 days", func(q *questions) {
			q.setting("Log level: debug, info, warn or error", "LOG_LEVEL", "info")
			q.number("Port on this computer for metrics (0 for none)", &q.a.MetricsPort, 0)
			// Always written: without the setting, the server's default depends
			// on the age of the database (ADR-119).
			q.set("RUN_OUTPUT_RETENTION", q.line("How long command output is kept, for example 720h (0 for as long as the run)", "720h"), "")
		}},
		{"Secrets", "made at random", func(q *questions) {
			q.i.say("Give your own only to set up a server again that had them.")
			if q.yes("Give the encryption secret?", false) {
				q.secret("The encryption secret", setEncryption)
			}
			if q.yes("Give the key that signs sessions?", false) {
				q.secret("The key that signs sessions", setSessionKey)
			}
		}},
	}
}

func (q *questions) https() {
	ways := []string{"", httpsPublic, httpsOwn, httpsCertificate, httpsProxy}
	way := q.choice("Who provides HTTPS?", []string{
		"chosen for the address", "a public certificate, fetched and renewed by the server",
		"the server's own certificate; browsers warn until they trust it", "a certificate that you have", "a proxy that is there already",
	})
	q.a.HTTPS = ways[way]
	switch q.a.HTTPS {
	case httpsCertificate:
		q.a.CertificateFile = q.file("Path of the certificate, with the ones between it and its authority (PEM)")
		q.a.CertificateKeyFile = q.file("Path of its key (PEM, without a password)")
	case httpsProxy:
		if q.choice("Where is the proxy?", []string{"on this computer", "on another computer"}) == 1 {
			q.a.ProxyAddress = q.line("Its IP address, as this computer sees it", "")
		}
		q.number("Port on this computer where the proxy finds the server", &q.a.ProxyPort, defaultPort)
	}
}

func (q *questions) owner() {
	q.setting("Name", "BOOTSTRAP_ADMIN_USERNAME", owner)
	q.setting("Email address (- for none)", "BOOTSTRAP_ADMIN_EMAIL", "-")
	if q.yes("Choose the password yourself?", false) {
		q.secret("The password, 12 characters or more", setOwnerPassword)
	}
}

func (q *questions) database() {
	if q.choice("Which database?", []string{"SQLite, on a volume of this computer", "a PostgreSQL that is there already"}) == 0 {
		return
	}
	q.set("DATABASE_ENGINE", "postgres", "sqlite")
	q.i.say("An empty database, and a URL such as postgres://NAME:PASSWORD@db.example.com/machinarchy?sslmode=verify-full")
	q.secret("The URL", setDatabaseURL)
	if q.yes("Is its certificate signed by an authority of your own?", false) {
		q.a.DatabaseCAFile = q.file("Path of that authority's certificate (PEM)")
	}
}

func (q *questions) agents() {
	on := q.yes("May hosts connect with the agent?", true)
	q.set("AGENT_GATEWAY_ENABLED", strconv.FormatBool(on), strconv.FormatBool(q.a.Port == 0))
	if on {
		q.set("AGENT_GATEWAY_GRPC_ADDR", net.JoinHostPort("", q.line("Port for agents", usualAgentPort)), ":"+usualAgentPort)
	}
}

func (q *questions) mail() {
	q.set("SMTP_HOST", q.line("Mail server", ""), "")
	q.setting("Encryption: starttls or tls", "SMTP_TLS", "starttls")
	port := "587"
	if q.a.Settings[prefix+"SMTP_TLS"] == "tls" {
		port = "465"
	}
	q.setting("Port", "SMTP_PORT", port)
	if user := q.line("User name (- for none)", "-"); user != "-" && q.err == nil {
		q.set("SMTP_USERNAME", user, "")
		q.secret("The password", prefix+"SMTP_PASSWORD")
	}
	q.set("SMTP_FROM", q.line("Address that mail comes from", ""), "")
	address := site{address: q.a.Address, port: q.a.Port}.url()
	q.set("PUBLIC_URL", q.line("Address of this server in mails", address), "")
}

// ask keeps the first failure and skips every question after it.
func ask[T any](q *questions, question func() (T, error)) T {
	var none T
	if q.err != nil {
		return none
	}
	answer, err := question()
	if err != nil {
		q.err = err

		return none
	}

	return answer
}

// line needs an answer when there is nothing in brackets.
func (q *questions) line(question, usual string) string {
	return ask(q, func() (string, error) {
		for {
			answer, err := q.Line(question, usual)
			if err != nil || answer != "" {
				return answer, err
			}
			q.i.say("This needs an answer; \"back\" starts the group again.")
		}
	})
}

func (q *questions) yes(question string, usual bool) bool {
	return ask(q, func() (bool, error) { return q.YesNo(question, usual) })
}

func (q *questions) choice(question string, options []string) int {
	return ask(q, func() (int, error) { return q.Choice(question, options, 0) })
}

func (q *questions) number(question string, target *int, usual int) {
	*target = ask(q, func() (int, error) {
		for {
			answer, err := q.Line(question, strconv.Itoa(usual))
			if err != nil {
				return 0, err
			}
			n, err := strconv.Atoi(answer)
			if err == nil && (n == usual || isPort(n)) {
				return n, nil
			}
			q.i.say("Type a number from 1 to 65535.")
		}
	})
}

func (q *questions) file(question string) string {
	path := q.line(question, "")
	if q.err != nil {
		return ""
	}

	return q.a.path(path) // whole, so that server.yaml works from everywhere
}

func (q *questions) set(name, value, usual string) {
	if q.err == nil {
		q.a.set(prefix+name, value, usual)
	}
}

func (q *questions) setting(question, name, usual string) {
	q.set(name, q.line(question, usual), usual)
}

// secret takes a path, or the secret itself without showing it.
func (q *questions) secret(what, setting string) {
	path := ask(q, func() (string, error) {
		return q.Line(what+": path of a file that holds it (Enter to type it, hidden)", "")
	})
	if q.err != nil {
		return
	}
	if path != "" {
		q.a.set(setting+"_FILE", q.a.path(path), "")

		return
	}
	typed := ask(q, func() (string, error) {
		for {
			answer, err := q.Secret(what)
			if err != nil || strings.TrimSpace(answer) != "" {
				return answer, err
			}
			q.i.say("This needs an answer.")
		}
	})
	if q.err == nil {
		q.a.setTyped(setting+"_FILE", typed)
	}
}
