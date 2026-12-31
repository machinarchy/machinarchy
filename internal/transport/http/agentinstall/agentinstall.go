// Package agentinstall hands out the agent and its installer (ADR-135 §3,
// ADR-137 §7): the script knows the server's addresses, its public keys and the
// checksums of the packed files, so that a machine needs only a token.
package agentinstall

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Path is where the server serves its files, and ScriptName the installer.
const (
	Path       = "/install/"
	ScriptName = "agent.sh"
)

// Release is one release of the agent, already checked against its pins.
type Release struct {
	Script   []byte
	Archives []Archive
}

// Archive is a packed agent as it was released.
type Archive struct {
	Name, SHA256 string
	Data         []byte
}

// Config is what the script is told about this server.
type Config struct {
	// PublicURL is the address of this server, "" when the operator named none.
	// An address that cannot stand in the script is left out, here and below.
	PublicURL string
	// Origins are the web addresses that may call the API. Other sites can be
	// among them, so one counts only for a request that came to it.
	Origins []string
	// AnyHost also takes the address a caller used, for development, where none
	// has to be configured.
	AnyHost bool
	// AgentURL is the address agents connect to, for a machine that reaches the
	// server at webURL.
	AgentURL func(webURL string) string
	// Keys are the public keys agents must pin.
	Keys func() []string
}

// Installer renders the script of this server.
type Installer struct {
	config   Config
	public   *url.URL
	webURLs  []*url.URL
	script   string
	archives map[string][]byte
}

// Offer is the script for one web address of the server.
type Offer struct {
	URL    string
	Script []byte
	SHA256 string
}

// The shapes the installer itself accepts. None has a character that could end
// a string in the script or in a command line. \z, because $ would do for the
// end of the text only without (?m), and this must not depend on that.
var (
	webURLShape   = regexp.MustCompile(`\Ahttps?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?\z`)
	agentURLShape = regexp.MustCompile(`\Ahttps?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(:[0-9]{1,5})?\z`)
	archiveShape  = regexp.MustCompile(`\Amachinarchy-agent_v[0-9.]+_linux_(amd64|arm64)\.tar\.gz\z`)
	sumShape      = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
)

const maxURLBytes = 512

// New refuses a script that has not exactly the places to fill in.
func New(release Release, config Config) (*Installer, error) {
	if config.AgentURL == nil || config.Keys == nil {
		return nil, errors.New("the agent installer needs the address for agents and the keys")
	}
	installer := &Installer{config: config, script: string(release.Script), archives: map[string][]byte{}}
	var sums []string
	for _, archive := range release.Archives {
		if !archiveShape.MatchString(archive.Name) || !sumShape.MatchString(archive.SHA256) {
			return nil, fmt.Errorf("unexpected file %q in the agent release", archive.Name)
		}
		installer.archives[archive.Name] = archive.Data
		sums = append(sums, archive.SHA256+"  "+archive.Name)
	}
	if len(sums) == 0 {
		return nil, errors.New("the agent release has no packed file")
	}
	for _, name := range []string{"SERVER_BASE", "SERVER_SUMS", "SERVER_AGENT_URL", "SERVER_KEYS"} {
		if strings.Count(installer.script, "@"+name+"@") != 1 || strings.Count(installer.script, assignment(name)) != 1 {
			return nil, fmt.Errorf("the installer of the agent release has no single place for %s", name)
		}
	}
	installer.script = strings.Replace(installer.script, "@SERVER_SUMS@", strings.Join(sums, "\n"), 1)
	for i, raw := range append([]string{config.PublicURL}, config.Origins...) {
		raw = strings.TrimRight(raw, "/")
		if parsed, err := url.Parse(raw); err == nil && fits(webURLShape, raw) {
			installer.webURLs = append(installer.webURLs, parsed)
			if i == 0 {
				installer.public = parsed
			}
		}
	}
	return installer, nil
}

func assignment(name string) string { return "\nreadonly " + name + `="@` + name + "@\"\n" }

func fits(shape *regexp.Regexp, value string) bool {
	return len(value) <= maxURLBytes && shape.MatchString(value)
}

// Archive is the packed agent called name.
func (i *Installer) Archive(name string) ([]byte, bool) {
	data, ok := i.archives[name]
	return data, ok
}

// Offer is the script for a machine that reaches the server where r did, and
// false while there is nothing safe to fill in, such as before the first key.
// The log then names the settings.
func (i *Installer) Offer(r *http.Request) (Offer, bool) {
	offer, ok := i.offer(r)
	if !ok {
		slog.Warn("the agent installer is not handed out: this server has no signing key yet, or knows no address of its own that this request came to",
			"settings", "MACHINARCHY_PUBLIC_URL, MACHINARCHY_AGENT_GATEWAY_URL")
	}
	return offer, ok
}

func (i *Installer) offer(r *http.Request) (Offer, bool) {
	base := i.webURL(r)
	if base == "" {
		return Offer{}, false
	}
	agentURL := i.config.AgentURL(base)
	keys := i.config.Keys()
	if !fits(agentURLShape, agentURL) || len(keys) == 0 {
		return Offer{}, false
	}
	for _, key := range keys {
		// Encoded again, because the decoder passes over line breaks.
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(raw) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(raw) != key {
			return Offer{}, false
		}
	}
	script := strings.NewReplacer("@SERVER_BASE@", base, "@SERVER_AGENT_URL@", agentURL, "@SERVER_KEYS@", strings.Join(keys, ",")).Replace(i.script)
	sum := sha256.Sum256([]byte(script))
	return Offer{URL: base + Path + ScriptName, Script: []byte(script), SHA256: hex.EncodeToString(sum[:])}, true
}

// webURL is the configured address that r was sent to, else the public URL. It
// never guesses: a machine runs as root what that address answers. A machine that fetches the script from the address in Offer.URL so gets the
// script that the checksum was made of.
func (i *Installer) webURL(r *http.Request) string {
	for _, configured := range i.webURLs {
		if sameHost(configured, r.Host) {
			return configured.String()
		}
	}
	if i.config.AnyHost {
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		if asked := scheme + r.Host; fits(agentURLShape, asked) {
			return asked
		}
	}
	if i.public == nil {
		return ""
	}
	return i.public.String()
}

// sameHost compares a Host header, which may name the default port.
func sameHost(configured *url.URL, host string) bool {
	port := map[string]string{"http": "80", "https": "443"}[configured.Scheme]
	if name, given, err := net.SplitHostPort(host); err == nil && given == port {
		host = name
		if strings.Contains(name, ":") {
			host = "[" + name + "]"
		}
	}
	want := configured.Host
	if configured.Port() == port {
		want = strings.TrimSuffix(want, ":"+port)
	}
	return strings.EqualFold(want, host)
}
