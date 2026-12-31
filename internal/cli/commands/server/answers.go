package server

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// answers are everything a person can choose. The easy way fills in the
// address, --advanced asks for them, and --file reads them from server.yaml.
// All three go through build, so they lead to the same files.
type answers struct {
	Address string `yaml:"address"`
	Port    int    `yaml:"port,omitempty"`
	HTTPS   string `yaml:"https,omitempty"`
	// Files on this computer.
	CertificateFile    string `yaml:"certificateFile,omitempty"`
	CertificateKeyFile string `yaml:"certificateKeyFile,omitempty"`
	ProxyAddress       string `yaml:"proxyAddress,omitempty"`
	ProxyPort          int    `yaml:"proxyPort,omitempty"`
	MetricsPort        int    `yaml:"metricsPort,omitempty"`
	DatabaseCAFile     string `yaml:"databaseCAFile,omitempty"`
	// Settings of the server by name. NAME_FILE is a file on this computer.
	Settings map[string]string `yaml:"settings,omitempty"`

	// typed are the secrets that a person typed, by NAME_FILE. They are never
	// written to server.yaml.
	typed map[string]string
	// base is the folder that relative paths start from.
	base string
}

const answersHead = "# Answers for `machinarchy server init --file`. No secret stands here: each\n" +
	"# NAME_FILE is the path of a file on this computer that holds one. Secrets that\n" +
	"# are not named here are made at random.\n"

func readAnswers(path string) (answers, error) {
	fail := func(err error) (answers, error) {
		message := strings.ReplaceAll(err.Error(), " in type server.answers", "")

		return answers{}, clierr.Usagef("%s cannot be used: %s", sanitize.Line(path), sanitize.Bounded(sanitize.Line(message), 300))
	}
	f, err := os.Open(path) // #nosec G304 -- the file the person named
	if err != nil {
		return fail(err)
	}
	defer func() { _ = f.Close() }()
	decoder := yaml.NewDecoder(io.LimitReader(f, 1<<20))
	decoder.KnownFields(true)
	var a answers
	if err := decoder.Decode(&a); err != nil {
		if errors.Is(err, io.EOF) {
			err = errors.New("it is empty")
		}

		return fail(err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return fail(errors.New("it holds more than one document"))
	}
	if a.Address == "" {
		return fail(errors.New("address is missing, for example address: localhost"))
	}
	if a.base, err = filepath.Abs(filepath.Dir(path)); err != nil {
		return fail(err)
	}

	return a, nil
}

// text is the answers as server.yaml.
func (a answers) text() (string, error) {
	text, err := yaml.Marshal(a)

	return answersHead + string(text), err
}

// set keeps an answer that differs from what the server does by itself.
func (a *answers) set(name, value, usual string) {
	delete(a.Settings, name)
	if value != usual {
		if a.Settings == nil {
			a.Settings = map[string]string{}
		}
		a.Settings[name] = value
	}
}

// setTyped keeps a secret that was typed. server.yaml gets its name without a
// path, so using the file again asks for one.
func (a *answers) setTyped(name, secret string) {
	if a.typed == nil {
		a.typed = map[string]string{}
	}
	a.set(name, "", "-")
	a.typed[name] = secret
}

func (a answers) path(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(a.base, path)
	}

	return path
}

const maxSecret = 64 << 10

// readFile returns the content of a file that the person named for a setting,
// without the line break at its end.
func (a answers) readFile(name, path string) (string, error) {
	path = a.path(path)
	refuse := func(why string) (string, error) {
		return "", clierr.Usagef("%s: %s %s", name, sanitize.Line(path), why)
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return refuse("does not exist")
	case err != nil:
		return refuse("cannot be read")
	case !info.Mode().IsRegular():
		return refuse("is not a file")
	case info.Size() > maxSecret:
		return refuse("is larger than 64 KiB")
	}
	data, err := readSmall(path)
	if err != nil {
		return refuse("cannot be read")
	}
	text := strings.TrimRight(string(data), "\r\n")
	if strings.TrimSpace(text) == "" {
		return refuse("is empty")
	}
	if strings.ContainsRune(text, 0) || len(text) > maxSecret {
		return refuse("is not a text file")
	}

	return text, nil
}

func (a answers) secret(name string) (string, error) {
	if typed, found := a.typed[name]; found {
		return typed, nil
	}

	return a.readFile(name, a.Settings[name])
}

// build turns the answers into a server. It reads the files they name, and
// changes and says nothing. Whether a value is right is the server's to say
// (`check-config`); build refuses only what would not reach the server, or
// what the containers around it cannot do.
func build(version string, a answers) (plan, error) {
	p := plan{version: version, settings: map[string]string{}, secrets: map[string]string{}, metricsPort: a.MetricsPort}
	if err := p.setSite(a); err != nil {
		return plan{}, err
	}
	for _, name := range sortedKeys(a.Settings) {
		value := a.Settings[name]
		if _, typed := a.typed[name]; !typed {
			if err := checkSetting(name, value); err != nil {
				return plan{}, err
			}
		}
		if namesHostFile(name) {
			secret, err := a.secret(name)
			if err != nil {
				return plan{}, err
			}
			p.setSecret(name, secret)

			continue
		}
		switch name {
		case setOwnerName:
			p.ownerName = strings.ToLower(value) // as the server does
		case setOwnerEmail:
			p.ownerEmail = value
		default:
			p.settings[name] = value
		}
	}
	if err := p.setDatabase(a); err != nil {
		return plan{}, err
	}

	p.turnAgentsOn()

	return p, p.setPorts()
}

// turnAgentsOn is what happens without an answer (ADR-135 §2): agents are on
// where other computers open the server, and off on a laptop. The server makes
// the certificate of their port itself.
func (p *plan) turnAgentsOn() {
	if _, said := p.settings[setAgents]; !said && !p.site.local() {
		p.settings[setAgents] = "true"
	}
	if _, said := p.settings[setAgentAddr]; !said && isOn(p.settings[setAgents]) {
		p.settings[setAgentAddr] = ":" + usualAgentPort
	}
}

func isOn(value string) bool {
	on, err := strconv.ParseBool(strings.TrimSpace(value))

	return err == nil && on
}

func (p *plan) setSecret(name, secret string) {
	switch strings.TrimSuffix(name, "_FILE") {
	case setSessionKey:
		p.sessionKey = secret
	case setEncryption:
		p.encryptionSecret = secret
	case setOwnerPassword:
		p.ownerPassword, p.ownerChosen = secret, true
	default:
		p.secrets[secretID(name)] = secret
	}
}

func isPort(n int) bool { return n >= 1 && n <= 65535 }

func (p *plan) setSite(a answers) error {
	address, err := parseAddress(a.Address)
	if err != nil {
		return err
	}
	p.site = site{address: address, https: a.HTTPS}
	unused := func(what string, given bool, when string) error {
		if given {
			return clierr.Usagef("%s is only for %s", what, when)
		}

		return nil
	}
	const forOthers = "a server that other computers can open"
	if address == loopback {
		p.site.port = a.Port
		if a.Port == 0 {
			p.site.port = defaultPort
		}
		if !isPort(p.site.port) {
			return clierr.Usagef("port must be a number from 1 to 65535")
		}

		return errors.Join(unused("https", a.HTTPS != "", forOthers),
			unused("certificateFile", a.CertificateFile != "" || a.CertificateKeyFile != "", "https: "+httpsCertificate),
			unused("proxyAddress or proxyPort", a.ProxyAddress != "" || a.ProxyPort != 0, "https: "+httpsProxy))
	}
	if err := errors.Join(
		unused("port", a.Port != 0, "a server that this computer alone can open; for other computers it is 443"),
		unused("certificateFile", a.HTTPS != httpsCertificate && (a.CertificateFile != "" || a.CertificateKeyFile != ""), "https: "+httpsCertificate),
		unused("proxyAddress or proxyPort", a.HTTPS != httpsProxy && (a.ProxyAddress != "" || a.ProxyPort != 0), "https: "+httpsProxy)); err != nil {
		return err
	}
	switch a.HTTPS {
	case "", httpsOwn:
	case httpsPublic:
		if profile.IsInner(address) {
			return clierr.Usagef("https: %s is not possible for %s: no public authority signs a certificate for it", httpsPublic, address)
		}
	case httpsCertificate:
		return p.setCertificate(a)
	case httpsProxy:
		return p.setProxy(a)
	default:
		return clierr.Usagef("https must be %s, %s, %s or %s, not %q", httpsPublic, httpsOwn, httpsCertificate, httpsProxy, sanitize.Bounded(sanitize.Line(a.HTTPS), 40))
	}

	return nil
}

// setCertificate takes the person's own certificate. One that does not belong
// to its key or to the address would stop only the proxy, after the start.
func (p *plan) setCertificate(a answers) error {
	if a.CertificateFile == "" || a.CertificateKeyFile == "" {
		return clierr.Usagef("https: %s needs certificateFile and certificateKeyFile", httpsCertificate)
	}
	cert, err := a.readFile("certificateFile", a.CertificateFile)
	if err != nil {
		return err
	}
	key, err := a.readFile("certificateKeyFile", a.CertificateKeyFile)
	if err != nil {
		return err
	}
	// Only the certificate is copied for others to trust, so a file that also
	// holds the key is refused.
	for rest := []byte(cert); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return clierr.Usagef("certificateFile must hold certificates only, and it holds a %s", sanitize.Bounded(sanitize.Line(block.Type), 40))
		}
	}
	pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
	if err != nil {
		return clierr.Usagef("certificateFile and certificateKeyFile cannot be used: %s", strings.TrimPrefix(err.Error(), "tls: "))
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return clierr.Usagef("certificateFile cannot be read: %v", err)
	}
	if err := leaf.VerifyHostname(p.site.address); err != nil {
		return clierr.Usagef("certificateFile is not for %s: %s", p.site.address, sanitize.Bounded(sanitize.Line(err.Error()), 200))
	}
	p.secrets[tlsCert], p.secrets[tlsKey] = cert, key

	return nil
}

func (p *plan) setProxy(a answers) error {
	p.site.proxyPort = a.ProxyPort
	if a.ProxyPort == 0 {
		p.site.proxyPort = defaultPort
	}
	if !isPort(p.site.proxyPort) {
		return clierr.Usagef("proxyPort must be a number from 1 to 65535")
	}
	if a.ProxyAddress == "" || a.ProxyAddress == "localhost" {
		return nil
	}
	ip, err := netip.ParseAddr(a.ProxyAddress)
	if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() {
		return clierr.Usagef("proxyAddress must be the IPv4 address that the proxy connects from; leave it out for a proxy on this computer")
	}
	if !ip.IsLoopback() {
		p.site.proxyAddress = ip.String()
	}

	return nil
}

// isThisComputer reports whether a host in a setting means the computer
// itself. Inside a container that is the container.
func isThisComputer(host string) bool {
	ip, err := netip.ParseAddr(host)

	return strings.EqualFold(host, "localhost") || err == nil && ip.IsLoopback()
}

const notInContainer = "the server runs in a container, where %s is the container itself; give the address that other computers use"

func (p *plan) setDatabase(a answers) error {
	id := secretID(setDatabaseURL)
	raw, given := p.secrets[id]
	postgres := strings.EqualFold(p.settings[setDatabaseEngine], "postgres")
	switch {
	case given && !postgres:
		return clierr.Usagef("%s_FILE is given, so set %s: postgres too", setDatabaseURL, setDatabaseEngine)
	case !given && a.DatabaseCAFile != "":
		return clierr.Usagef("databaseCAFile needs %s_FILE", setDatabaseURL)
	case !given:
		return nil
	}
	// The error of url.Parse repeats the URL with the password in it.
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return clierr.Usagef("%s_FILE does not hold a URL such as postgres://NAME:PASSWORD@db.example.com/machinarchy?sslmode=verify-full; a special character in the password is written as %%XX", setDatabaseURL)
	}
	if isThisComputer(parsed.Hostname()) {
		return clierr.Usagef("%s_FILE: "+notInContainer, setDatabaseURL, parsed.Hostname())
	}
	query := parsed.Query()
	if path := query.Get("sslrootcert"); path != "" && path != "system" {
		return clierr.Usagef("%s_FILE names a file in sslrootcert that is not in the container; take it out and give the file as databaseCAFile", setDatabaseURL)
	}
	if a.DatabaseCAFile == "" {
		return nil
	}
	ca, err := a.readFile("databaseCAFile", a.DatabaseCAFile)
	if err != nil {
		return err
	}
	p.secrets[databaseCA] = ca
	query.Set("sslrootcert", inContainer(databaseCA))
	parsed.RawQuery = query.Encode()
	p.secrets[id] = parsed.String()

	return nil
}

// setPorts finds the ports to publish besides that of the server, and refuses
// two uses of one.
func (p *plan) setPorts() error {
	if host := p.settings[prefix+"SMTP_HOST"]; isThisComputer(host) {
		return clierr.Usagef("%sSMTP_HOST: "+notInContainer, prefix, host)
	}
	if p.metricsPort != 0 && !isPort(p.metricsPort) {
		return clierr.Usagef("metricsPort must be a number from 1 to 65535")
	}
	if isOn(p.settings[setAgents]) && p.settings[setAgentAddr] != "" {
		port, found := agentPort(p.settings[setAgentAddr])
		if !found {
			return clierr.Usagef("%s must be a colon and a port, for example :%s; the server runs in a container and has no other address there", setAgentAddr, usualAgentPort)
		}
		if text := strconv.Itoa(port); text == containerPort || text == metricsPort {
			return clierr.Usagef("%s: the server itself uses ports %s and %s", setAgentAddr, containerPort, metricsPort)
		}
		p.agentPort = port
	}
	seen := map[int]bool{}
	for _, port := range p.ports() {
		if seen[port] && port == p.agentPort {
			return clierr.Usagef("port %d is chosen for two things, and one is the port for agents; choose another there with %s", port, setAgentAddr)
		}
		if seen[port] {
			return clierr.Usagef("port %d is chosen for two things", port)
		}
		seen[port] = true
	}

	return nil
}

// agentPort is the port in a listen address such as :9443. Another address than
// all of the container's would reach nobody.
func agentPort(address string) (int, bool) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	number, numberErr := strconv.Atoi(port)

	return number, err == nil && numberErr == nil && isPort(number) && (host == "" || host == "0.0.0.0")
}

// ports are what the server takes on this computer.
func (p plan) ports() []int {
	ports := []int{80, 443}
	switch {
	case p.site.local():
		ports = []int{p.site.port}
	case p.site.https == httpsProxy:
		ports = []int{p.site.proxyPort}
	}
	for _, port := range []int{p.metricsPort, p.agentPort} {
		if port != 0 {
			ports = append(ports, port)
		}
	}

	return ports
}

// complete fills in what the person left open: from an earlier try, or new.
func (p *plan) complete(earlier *plan, random func(n int) string) error {
	if p.ownerName == "" {
		p.ownerName = owner
	}
	if earlier == nil {
		if p.sessionKey == "" {
			p.sessionKey = random(32)
		}
		if p.encryptionSecret == "" {
			p.encryptionSecret = random(32)
		}
		if p.ownerPassword == "" {
			p.ownerPassword = random(12)
		}

		return nil
	}
	if p.encryptionSecret != "" && p.encryptionSecret != earlier.encryptionSecret && earlier.started == startedUp {
		return clierr.Newf(clierr.ExitConflict, "Leave "+setEncryption+"_FILE out to go on with the secret that is there.",
			"this server started before with another encryption secret, and could not read what it stored")
	}
	p.version, p.started = earlier.version, earlier.started
	if p.sessionKey == "" {
		p.sessionKey = earlier.sessionKey
	}
	if p.encryptionSecret == "" {
		p.encryptionSecret = earlier.encryptionSecret
	}
	if p.ownerPassword == "" {
		p.ownerPassword, p.ownerChosen = earlier.ownerPassword, earlier.ownerChosen
	}

	return nil
}

// hide replaces every secret, for a dry run.
func (p *plan) hide() {
	p.sessionKey, p.encryptionSecret, p.ownerPassword = hidden, hidden, hidden
	for id := range p.secrets {
		p.secrets[id] = hidden
	}
}
