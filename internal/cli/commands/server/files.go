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
	// keyStarted says that this folder's server made the volumes.
	keyStarted = "INSTALL_STARTED"
)

// plan is one server: what the files say.
type plan struct {
	version string
	site    site
	// The secrets. A dry run has placeholders here.
	sessionKey, encryptionSecret, ownerPassword string
	// started: an earlier try got as far as making the volumes.
	started bool
}

type file struct {
	name    string
	content string
}

// files renders the server. ownerFile is the last one: a folder without it was
// not written completely.
func (p plan) files() ([]file, error) {
	names := []string{composeFile, firstStartFile, settingsFile}
	if p.site.local() {
		names = append(names, "this-computer.yml")
	}
	var files []file
	for _, name := range names {
		content, err := production.Files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if name == "this-computer.yml" {
			name = overrideFile
		}
		files = append(files, file{name, string(content)})
	}

	var env strings.Builder
	env.WriteString("# Made by `machinarchy server init`. Keep a copy in a safe place, away from the\n" +
		"# backups: without INSTALL_ENCRYPTION_SECRET every stored password and key is\n" +
		"# lost. Never replace it.\n")
	set := func(name, value string) { env.WriteString(name + "=" + value + "\n") }
	set(keyVersion, p.version)
	set(keyAddress, p.site.address)
	if p.site.local() {
		set(keyPort, strconv.Itoa(p.site.port))
	}
	if p.site.ownAuthority {
		set(keyTLS, "tls internal")
	}
	set(keySession, p.sessionKey)
	set(keyEncryption, p.encryptionSecret)

	return append(files, file{secretsFile, env.String()}, file{ownerFile, p.ownerEnv()}), nil
}

func (p plan) ownerEnv() string {
	text := "# The first owner's password. `machinarchy server init` deletes this file and\n" +
		"# first-start.yml once the owner can sign in.\n" + keyOwner + "=" + p.ownerPassword + "\n"
	if p.started {
		text += keyStarted + "=yes\n"
	}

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
		for _, line := range strings.Split(string(data), "\n") {
			if key, value, found := strings.Cut(strings.TrimSpace(line), "="); found && !strings.HasPrefix(key, "#") {
				values[key] = value
			}
		}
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
		ownerPassword: values[keyOwner], started: values[keyStarted] != "",
		site: site{address: values[keyAddress], ownAuthority: values[keyTLS] != ""},
	}
	if port := values[keyPort]; port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return plan{}, clierr.Usagef("%s in %s is not a port", keyPort, secretsFile)
		}
		p.site.port = n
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
