package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/deployments/production"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
)

// The files of a server. Compose reads .env, docker-compose.yml and, when it
// is there, docker-compose.override.yml by itself, so that afterwards a plain
// `docker compose` in the folder does the same as this command.
const (
	composeFile    = "docker-compose.yml"
	overrideFile   = "docker-compose.override.yml"
	firstStartFile = "first-start.yml"
	settingsFile   = "server.env"
	secretsFile    = ".env"
	// ownerFile holds the first owner's password until the owner can sign in.
	// It also marks a folder that `init` has not finished.
	ownerFile     = "first-start.env"
	authorityFile = "ca.crt"
	// answersFile is what --advanced saves and --file reads.
	answersFile = "server.yaml"
)

// Names in secretsFile and ownerFile.
const (
	keyVersion    = "INSTALL_VERSION"
	keyAddress    = "INSTALL_ADDRESS"
	keyPort       = "INSTALL_PORT"
	keyTLS        = "INSTALL_TLS"
	keySession    = "INSTALL_SESSION_SIGNING_KEY"
	keyEncryption = "INSTALL_ENCRYPTION_SECRET" // #nosec G101 -- a name, not a secret
	keyOwner      = "INSTALL_OWNER_PASSWORD"    // #nosec G101 -- a name, not a secret
	keyOwnerName  = "INSTALL_OWNER_USERNAME"
	keyOwnerEmail = "INSTALL_OWNER_EMAIL"
	// keyChosen says that the person knows the owner's password already.
	keyChosen = "INSTALL_OWNER_CHOSEN"
	// keyProxyPort is where the person's own proxy finds the server.
	keyProxyPort = "INSTALL_PROXY_PORT"
	keyStarted   = "INSTALL_STARTED"
)

// Values of keyStarted: how far an earlier try got.
const (
	// startedCheck: this folder's server made the volumes.
	startedCheck = "check"
	// startedUp: it ran, so there may be data that needs its secret.
	startedUp = "yes"
)

// Values of keyTLS, a line of the Caddyfile.
const (
	tlsInternal = "tls internal"
	tlsFiles    = "tls /run/secrets/" + tlsCert + " /run/secrets/" + tlsKey
)

// plan is one server: what the files say.
type plan struct {
	version string
	site    site
	// The secrets. A dry run has placeholders here.
	sessionKey, encryptionSecret, ownerPassword string
	ownerName, ownerEmail                       string
	ownerChosen                                 bool
	// settings go into server.env.
	settings map[string]string
	// secrets of settings, and of the proxy, by their name in the container.
	secrets map[string]string
	// Ports besides that of the server; 0 for none.
	metricsPort, agentPort int
	// answers is the text of server.yaml when the person wants to keep it.
	answers string
	// started is how far an earlier try got; "" when it did not start anything.
	started string
}

type file struct {
	name    string
	content string
}

// files renders the server. ownerFile is the last one: a folder without it was
// not written completely.
func (p plan) files() ([]file, error) {
	var files []file
	for _, name := range []string{composeFile, firstStartFile, settingsFile} {
		data, err := production.Files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		content := string(data)
		if name == settingsFile && len(p.settings) > 0 {
			content = renderSettings(content, p.settings)
		}
		files = append(files, file{name, content})
	}
	override, err := p.override()
	if err != nil {
		return nil, err
	}
	if override != "" {
		files = append(files, file{overrideFile, override})
	}
	if p.answers != "" {
		files = append(files, file{answersFile, p.answers})
	}

	var env strings.Builder
	env.WriteString("# Made by `machinarchy server init`. Keep a copy in a safe place, away from the\n" +
		"# backups: without INSTALL_ENCRYPTION_SECRET every stored password and key is\n" +
		"# lost. Never replace it.\n")
	set := func(name, value string) { env.WriteString(name + "=" + quoteEnv(value) + "\n") }
	set(keyVersion, p.version)
	set(keyAddress, p.site.address)
	if p.site.local() {
		set(keyPort, strconv.Itoa(p.site.port))
	}
	switch p.site.https {
	case httpsOwn:
		set(keyTLS, tlsInternal)
	case httpsCertificate:
		set(keyTLS, tlsFiles)
	}
	set(keySession, p.sessionKey)
	set(keyEncryption, p.encryptionSecret)
	for _, id := range sortedKeys(p.secrets) {
		set(secretKey(id), p.secrets[id])
	}

	return append(files, file{secretsFile, env.String()}, file{ownerFile, p.ownerEnv()}), nil
}

func (p plan) ownerEnv() string {
	text := "# The first owner's password. `machinarchy server init` deletes this file and\n" +
		"# first-start.yml once the owner can sign in.\n"
	set := func(name, value string) {
		if value != "" {
			text += name + "=" + quoteEnv(value) + "\n"
		}
	}
	set(keyOwner, p.ownerPassword)
	if p.ownerName != owner {
		set(keyOwnerName, p.ownerName)
	}
	set(keyOwnerEmail, p.ownerEmail)
	if p.ownerChosen {
		set(keyChosen, "yes")
	}
	if p.site.https == httpsProxy {
		set(keyProxyPort, strconv.Itoa(p.site.proxyPort))
	}
	set(keyStarted, p.started)

	return text
}

// folderState is what `init` finds in the folder.
type folderState int

const (
	folderEmpty folderState = iota
	// folderUnfinished: written by `init`, and the owner cannot sign in yet.
	folderUnfinished
	folderServer
	folderOther
)

func inspectFolder(dir string) (folderState, error) {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return folderEmpty, nil
	case err != nil:
		return folderOther, clierr.Usage(fmt.Errorf("look at the folder: %w", err))
	case len(entries) == 0:
		return folderEmpty, nil
	}
	has := map[string]bool{}
	for _, entry := range entries {
		has[entry.Name()] = entry.Type().IsRegular()
	}
	switch {
	case !has[secretsFile] || !has[composeFile]:
		return folderOther, nil
	case has[ownerFile] && has[firstStartFile] && has[settingsFile]:
		return folderUnfinished, nil
	}

	return folderServer, nil
}

// readPlan reads back the files of an unfinished folder.
func readPlan(dir string) (plan, error) {
	values := map[string]string{}
	for _, name := range []string{secretsFile, ownerFile} {
		data, err := readSmall(filepath.Join(dir, name))
		if err != nil {
			return plan{}, clierr.Usage(err)
		}
		readEnv(data, values)
	}
	for _, key := range []string{keyVersion, keyAddress, keySession, keyEncryption, keyOwner} {
		if values[key] == "" {
			return plan{}, clierr.Newf(clierr.ExitUsage,
				"Put the line back. If this server never ran, delete the folder and start again.",
				"%s has no value in %s", key, shared.ShellQuote(dir))
		}
	}
	// Both are printed and are part of commands, so they follow the same rules
	// as an answer.
	if address, err := parseAddress(values[keyAddress]); err != nil || address != values[keyAddress] || !release.MatchString(values[keyVersion]) {
		return plan{}, clierr.Newf(clierr.ExitUsage, "Correct it. If this server never ran, delete the folder and start again.",
			"%s or %s in %s has a value that cannot be", keyVersion, keyAddress, shared.ShellQuote(filepath.Join(dir, secretsFile)))
	}
	p := plan{
		version: values[keyVersion], sessionKey: values[keySession], encryptionSecret: values[keyEncryption],
		ownerPassword: values[keyOwner], ownerName: values[keyOwnerName], ownerEmail: values[keyOwnerEmail],
		ownerChosen: values[keyChosen] != "", started: values[keyStarted],
		site: site{address: values[keyAddress]}, secrets: map[string]string{},
	}
	if p.ownerName == "" {
		p.ownerName = owner
	}
	settings, err := readSmall(filepath.Join(dir, settingsFile))
	if err != nil {
		return plan{}, clierr.Usage(err)
	}
	chosen := map[string]string{}
	readEnv(settings, chosen)
	if port, found := agentPort(chosen[setAgentAddr]); found && isOn(chosen[setAgents]) {
		p.agentPort = port
	}
	for key, port := range map[string]*int{keyPort: &p.site.port, keyProxyPort: &p.site.proxyPort} {
		if values[key] == "" {
			continue
		}
		n, err := strconv.Atoi(values[key])
		if err != nil || !isPort(n) {
			return plan{}, clierr.Usagef("%s in %s is not a port", key, shared.ShellQuote(dir))
		}
		*port = n
	}
	switch {
	case p.site.local():
	case p.site.proxyPort != 0:
		p.site.https = httpsProxy
	case values[keyTLS] == tlsInternal:
		p.site.https = httpsOwn
	case values[keyTLS] == tlsFiles:
		p.site.https = httpsCertificate
		p.secrets[tlsCert] = values[secretKey(tlsCert)]
	default:
		p.site.https = httpsPublic
	}

	return p, nil
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of the folder the person chose
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// writeFiles writes a new server into an empty folder that only the person can
// open. It never replaces a file, and takes back what it wrote when it fails.
func writeFiles(dir string, files []file) (err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("make the folder: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil { // #nosec G302 -- a folder needs the execute bit
		return fmt.Errorf("make the folder private: %w", err)
	}
	var written []string
	defer func() {
		if err != nil {
			for _, path := range written {
				_ = os.Remove(path)
			}
		}
	}()
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- fixed names in the chosen folder
		if err != nil {
			return fmt.Errorf("write the files: %w", err)
		}
		written = append(written, path)
		_, err = out.WriteString(f.content)
		if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
			return fmt.Errorf("write the files: %w", err)
		}
	}

	return nil
}

// rewriteFiles renders an unfinished folder again, for --file. The names are
// this command's own, so nothing of the person's is replaced.
func rewriteFiles(dir string, files []file) error {
	hasOverride := false
	for _, f := range files {
		hasOverride = hasOverride || f.name == overrideFile
		if err := fsutil.WriteAtomic(filepath.Join(dir, f.name), []byte(f.content), 0o700, 0o600); err != nil {
			return fmt.Errorf("write the files: %w", err)
		}
	}
	if !hasOverride {
		if err := os.Remove(filepath.Join(dir, overrideFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove the old %s: %w", overrideFile, err)
		}
	}

	return nil
}
