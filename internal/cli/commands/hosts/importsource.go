package hosts

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// Formats of `hosts import --format`.
const (
	formatYAML    = "yaml"
	formatCSV     = "csv"
	formatSSH     = "ssh-config"
	formatAnsible = "ansible"
)

// maxNamedHosts bounds the work on a hostile file. One import takes far fewer.
const maxNamedHosts = 1000

// source is what a file made for another program says about hosts: what can be
// imported, and what is left out and why. Unlike in our own formats, an entry
// that cannot be used does not stop the rest; damage that makes the file
// unclear does.
type source struct {
	records []importRecord
	// notes say what was not read. They hold names and line numbers, never a
	// value that could be a secret.
	notes []string
	keys  keyHints
	names int
}

// parseForeignImport reads the hosts of a file that was made for ssh or
// Ansible. path is "" for standard input.
func parseForeignImport(data []byte, format, path string) (source, error) {
	if len(data) > maxImportFile {
		return source{}, clierr.Usagef("the file is larger than %d bytes", maxImportFile)
	}
	if err := refuseSecretFile(data); err != nil {
		return source{}, err
	}
	var s source
	var err error
	if format == formatSSH {
		s, err = parseSSHFile(data, path)
	} else {
		s, err = parseAnsible(data, path)
	}
	if err != nil {
		return source{}, err
	}
	switch {
	case len(s.records) > 0:
		return s, checkImportSize(len(s.records))
	case len(s.notes) > 0:
		return source{}, clierr.Detailed(clierr.ExitUsage, errors.New("no host in the file can be imported:\n  "+strings.Join(firstNotes(s.notes), "\n  ")),
			"", "machinarchy hosts add NAME ADDRESS")
	}

	return source{}, clierr.Usagef("the file lists no hosts")
}

func parseSSHFile(data []byte, path string) (source, error) {
	if path == "" {
		return parseSSHConfig(data, "")
	}
	// The real folder, so that a linked file finds its neighbours.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return source{}, clierr.Usage(err)
	}

	return parseSSHConfig(data, dir)
}

func checkImportSize(hosts int) error {
	if hosts <= api.MaxHostBatch {
		return nil
	}

	return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("the file lists %d hosts; one import takes at most %d", hosts, api.MaxHostBatch),
		"the server registers hosts in batches of 100", "split the file and import each part")
}

// firstNotes keeps a long list readable.
func firstNotes(notes []string) []string {
	const shown = 20
	if len(notes) <= shown {
		return notes
	}

	return append(slices.Clone(notes[:shown]), fmt.Sprintf("... and %d more", len(notes)-shown))
}

func (s *source) note(where, format string, args ...any) {
	text := sanitize.Line(fmt.Sprintf(format, args...))
	if where != "" {
		text = where + ": " + text
	}
	s.notes = append(s.notes, text)
}

func (s *source) noteOnce(format string, args ...any) {
	if text := sanitize.Line(fmt.Sprintf(format, args...)); !slices.Contains(s.notes, text) {
		s.notes = append(s.notes, text)
	}
}

// add checks one host like an entry of our own formats, and reports whether it
// can be imported. port "" is 22.
func (s *source) add(r importRecord, host, port string) bool {
	// checkImportRecord drops the spaces around a name, but these programs do
	// not: without them it could be the name of another host in the file.
	if r.Name != strings.TrimSpace(r.Name) {
		s.note(r.Where, "%s is left out: its name begins or ends with a space", shorten(strings.TrimSpace(r.Name)))

		return false
	}
	r.Address = host
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		r.Address = "[" + host + "]"
	}
	if port != "" {
		r.Address += ":" + port
	}
	if err := checkImportRecord(&r); err != nil {
		s.note(r.Where, "%s is left out: %s", shorten(r.Name), err)

		return false
	}
	s.records = append(s.records, r)

	return true
}

// count refuses a file that names more hosts than anybody imports.
func (s *source) count(where string, hosts int) error {
	s.names += hosts
	if s.names > maxNamedHosts {
		return lineError(where, "the file names more than %d hosts; import a part of it", maxNamedHosts)
	}

	return nil
}

// keyHints are the private keys that a file names, with the hosts that use
// them. The keys are never opened.
type keyHints struct {
	paths []string
	hosts map[string][]string
}

func (k *keyHints) add(path, host string) {
	if path == "" || strings.EqualFold(path, "none") {
		return
	}
	if k.hosts == nil {
		k.hosts = map[string][]string{}
	}
	if k.hosts[path] == nil {
		k.paths = append(k.paths, path)
	}
	k.hosts[path] = append(k.hosts[path], host)
}

func shorten(text string) string { return shortenTo(text, 80) }

func shortenTo(text string, limit int) string { return sanitize.Bounded(sanitize.Line(text), limit) }

// lineError is damage at a place in the file. It never repeats the line, which
// could hold a password.
func lineError(where, format string, args ...any) error {
	return clierr.Usagef("%s: %s", where, sanitize.Line(fmt.Sprintf(format, args...)))
}

// atPlace adds the place to an error that has none yet.
func atPlace(where string, err error) error {
	if clierr.ExitCode(err) == clierr.ExitUsage {
		return err
	}

	return lineError(where, "%s", err)
}

func atLine(file string, line int) string {
	if file != "" {
		return sanitize.Line(file) + " line " + strconv.Itoa(line)
	}

	return "line " + strconv.Itoa(line)
}

// refuseSecretFile stops at a file that is itself a secret.
func refuseSecretFile(data []byte) error {
	head := string(data[:min(len(data), 200)])
	switch {
	case strings.Contains(head, "PRIVATE KEY-----"):
		return clierr.Usagef("this is a private key, not a list of hosts; it was not used")
	case strings.HasPrefix(head, "$ANSIBLE_VAULT;"):
		return clierr.Usagef("the file is encrypted with Ansible Vault and was not read; import a file that is not")
	}

	return nil
}

func parsePort(raw string) (string, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("the port must be a number from 1 to 65535")
	}

	return strconv.Itoa(n), nil
}

// userName is a login that can be shown as it is.
var userName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@$\\-]{0,63}$`)

// splitWords splits a line at spaces. Quotes keep spaces, and a # at the start
// of a word begins a comment. ok is false for a quote without its end.
func splitWords(line string) (words []string, ok bool) {
	var word strings.Builder
	started := false
	var quote rune
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '"' && r == '\\' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\'):
			i++
			word.WriteRune(runes[i])
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, started = r, true
		case r == '#' && !started:
			return words, true
		case r != ' ' && r != '\t' && r != '\r' && r != '\f':
			word.WriteRune(r)
			started = true
		case started:
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}
	if started {
		words = append(words, word.String())
	}

	return words, quote == 0
}

// lines splits a file and drops a byte order mark.
func lines(data []byte) []string {
	return strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
}
