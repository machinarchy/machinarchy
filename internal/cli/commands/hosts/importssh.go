package hosts

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
)

// sshBlock is a Host line with the settings under it. The settings before the
// first Host line are a block for every host.
type sshBlock struct {
	where    string
	patterns []string
	options  map[string]sshOption
}

type sshOption struct{ where, value string }

type sshAlias struct {
	name  string
	block *sshBlock
}

type sshConfig struct {
	source
	// dir is the folder that Include may read; "" for standard input.
	dir    string
	blocks []*sshBlock
	// known are the plain names, in the order of the file.
	known []sshAlias
	files int
	size  int
	// found keeps what lookup worked out: a host asks more than once.
	found map[[2]string]sshOption
}

const (
	maxSSHIncludes = 50
	maxSSHDepth    = 5
	maxSSHPattern  = 1024
	maxSSHBlocks   = 5000
)

// The options that say where and how a host is reached.
var sshOptions = map[string]bool{
	"hostname": true, "port": true, "user": true, "identityfile": true, "proxyjump": true, "proxycommand": true,
}

// parseSSHConfig reads the hosts of an OpenSSH client configuration. It follows
// ssh: for each host the first value counts, over every block that matches its
// name.
func parseSSHConfig(data []byte, dir string) (source, error) {
	c := sshConfig{dir: dir, found: map[[2]string]sshOption{}}
	if err := c.read(data, "", 0); err != nil {
		return source{}, err
	}
	for _, alias := range c.known {
		c.host(alias)
	}

	return c.source, nil
}

// everyHost begins a block for the settings outside a Host line.
func (c *sshConfig) everyHost() *sshBlock {
	block := &sshBlock{patterns: []string{"*"}, options: map[string]sshOption{}}
	c.blocks = append(c.blocks, block)

	return block
}

func (c *sshConfig) read(data []byte, file string, depth int) error {
	block := c.everyHost()
	top, skipping := true, false
	for i, line := range lines(data) {
		where := atLine(file, i+1)
		key, args, err := sshLine(line)
		if err != nil {
			return lineError(where, "%s", err)
		}
		switch {
		case key == "host":
			top, skipping = false, false
			if block, err = c.startBlock(where, args); err != nil {
				return err
			}
		case key == "match":
			top, skipping = false, true
			c.note(where, "a Match block is not read; neither are the settings in it")
		case skipping:
		case key == "include" && !top:
			c.note(where, "an Include inside a Host block is not read")
		case key == "include":
			for _, pattern := range args {
				if err := c.include(where, pattern, depth); err != nil {
					return err
				}
			}
			block = c.everyHost() // what follows counts after the included files
		case sshOptions[key]:
			if _, set := block.options[key]; !set {
				block.options[key] = sshOption{where, strings.Join(args, " ")}
			}
		}
	}

	return nil
}

// sshLine splits a line into its keyword, in small letters, and its values:
// `Key value` or `Key=value`. The keyword is "" for a line that says nothing.
func sshLine(line string) (string, []string, error) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", nil, nil
	}
	end := strings.IndexAny(line, " \t=\"")
	if end < 0 {
		end = len(line)
	}
	key := strings.ToLower(line[:end])
	if !sshOptions[key] && key != "host" && key != "include" {
		return key, nil, nil
	}
	args, ok := splitWords(strings.TrimPrefix(strings.TrimSpace(line[end:]), "="))
	switch {
	case !ok:
		return "", nil, errors.New("a quote has no end")
	case len(args) == 0:
		return "", nil, fmt.Errorf("%s has no value", key)
	}

	return key, args, nil
}

func (c *sshConfig) startBlock(where string, patterns []string) (*sshBlock, error) {
	block := &sshBlock{where: where, patterns: patterns, options: map[string]sshOption{}}
	c.blocks = append(c.blocks, block)
	var names, globs []string
	for _, pattern := range patterns {
		if len(pattern) > maxSSHPattern {
			return nil, lineError(where, "a name is longer than %d characters", maxSSHPattern)
		}
		if strings.ContainsAny(pattern, "*?!") {
			globs = append(globs, pattern)
		} else {
			names = append(names, pattern)
		}
	}
	if len(c.blocks) > maxSSHBlocks {
		return nil, lineError(where, "the file has more than %d Host lines", maxSSHBlocks)
	}
	if err := c.count(where, len(names)); err != nil {
		return nil, err
	}
	if len(globs) > 0 {
		c.note(where, "%s is a pattern and not a host; its settings are used for the hosts of this file that match", shorten(strings.Join(globs, " ")))
	}
	for _, name := range names {
		if !slices.ContainsFunc(c.known, func(a sshAlias) bool { return a.name == name }) {
			c.known = append(c.known, sshAlias{name, block})
		}
	}

	return block, nil
}

// notConfig are files that lie beside a configuration and are not one. A
// private key is never opened, also when an Include names it.
func notConfig(path string) bool {
	name := strings.ToLower(filepath.Base(path))

	return strings.HasPrefix(name, "id_") || strings.HasPrefix(name, "known_hosts") || strings.HasPrefix(name, "authorized_keys") ||
		slices.Contains([]string{".pub", ".pem", ".key", ".ppk"}, filepath.Ext(name))
}

// inside reports whether a path is in the folder of the file or below it.
func (c *sshConfig) inside(path string) bool {
	rest, err := filepath.Rel(c.dir, path)

	return err == nil && rest != ".." && !strings.HasPrefix(rest, ".."+string(filepath.Separator))
}

func (c *sshConfig) include(where, pattern string, depth int) error {
	if c.dir == "" {
		c.note(where, "Include is not read from standard input")

		return nil
	}
	path := fsutil.ExpandHome(pattern)
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.dir, path)
	}
	if !c.inside(path) {
		c.note(where, "Include %s is not read: it is outside the folder of this file. Import it on its own", shorten(pattern))

		return nil
	}
	if depth >= maxSSHDepth {
		return lineError(where, "Include goes deeper than %d files", maxSSHDepth)
	}
	found, err := filepath.Glob(path)
	if err != nil {
		return lineError(where, "Include has a pattern that cannot be read")
	}
	for _, file := range found {
		if err := c.includeFile(where, file, depth); err != nil {
			return err
		}
	}

	return nil
}

func (c *sshConfig) includeFile(where, file string, depth int) error {
	name, err := filepath.Rel(c.dir, file)
	if err != nil {
		name = filepath.Base(file)
	}
	name = filepath.ToSlash(name) // as the Include lines write it
	path, why := c.includable(file)
	if why != "" {
		c.note(where, "%s is not read: %s", shorten(name), why)
	}
	if path == "" {
		return nil
	}
	if c.files++; c.files > maxSSHIncludes {
		return lineError(where, "Include names more than %d files", maxSSHIncludes)
	}
	data, err := readBounded(path, maxImportFile-c.size)
	if err != nil {
		return lineError(where, "Include %s: %s", shorten(name), err)
	}
	c.size += len(data)
	if secret := refuseSecretFile(data); secret != nil {
		c.note(where, "%s is not read: it is a key", shorten(name))

		return nil //nolint:nilerr // the rest of the file still counts
	}

	return c.read(data, name, depth+1)
}

// includable returns the file behind a path when it may be read, or why not. A
// folder that a pattern matches is passed over, as in ssh.
func (c *sshConfig) includable(file string) (path, why string) {
	target, err := filepath.EvalSymlinks(file)
	if err != nil || !c.inside(target) || notConfig(file) || notConfig(target) {
		return "", "it is a key, or outside the folder"
	}
	info, err := os.Stat(target) // #nosec G703 -- inside checked that it is in the folder of the file
	switch {
	case err == nil && info.IsDir():
		return "", ""
	case err != nil || !info.Mode().IsRegular():
		return "", "it is not a plain file"
	}

	return target, ""
}

func readBounded(path string, limit int) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 G703 -- a file in the folder of the one the person named
	if err != nil {
		return nil, errors.New("cannot be opened")
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, errors.New("cannot be read")
	}
	if len(data) > limit {
		return nil, fmt.Errorf("the files are larger than %d bytes together", maxImportFile)
	}

	return data, nil
}

// lookup returns the value that ssh would use for the host.
func (c *sshConfig) lookup(name, key string) sshOption {
	question := [2]string{name, key}
	if option, known := c.found[question]; known {
		return option
	}
	var found sshOption
	for _, block := range c.blocks {
		if option, set := block.options[key]; set && matchesHost(block.patterns, name) {
			found = option

			break
		}
	}
	c.found[question] = found

	return found
}

func matchesHost(patterns []string, name string) bool {
	matched := false
	for _, pattern := range patterns {
		if plain, not := strings.CutPrefix(pattern, "!"); not {
			if glob(plain, name) {
				return false
			}
		} else if glob(pattern, name) {
			matched = true
		}
	}

	return matched
}

// glob matches * and ? against the whole name.
func glob(pattern, name string) bool {
	p, n, star, mark := 0, 0, -1, 0
	for n < len(name) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, n
			p++
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == name[n]):
			p++
			n++
		case star >= 0:
			mark++
			p, n = star+1, mark
		default:
			return false
		}
	}

	return strings.Trim(pattern[p:], "*") == ""
}

// gitServices give a shell to nobody, and most configurations name one.
var gitServices = []string{"github.com", "ssh.github.com", "gitlab.com", "altssh.gitlab.com", "bitbucket.org", "codeberg.org", "ssh.dev.azure.com"}

func (c *sshConfig) host(alias sshAlias) {
	where, name := alias.block.where, alias.name
	leaveOut := func(why string) { c.note(where, "%s is left out: %s", shorten(name), why) }
	for _, jump := range []string{"proxyjump", "proxycommand"} {
		if value := c.lookup(name, jump).value; value != "" && !strings.EqualFold(value, "none") {
			leaveOut("it is reached through another host (ProxyJump or ProxyCommand), which the server cannot do")

			return
		}
	}
	address := name
	if option := c.lookup(name, "hostname"); option.value != "" {
		address = strings.NewReplacer("%%", "%", "%h", name).Replace(option.value)
		if first := c.sameHost(alias, option); first != "" {
			leaveOut("it is another name for " + shorten(first))

			return
		}
	}
	if slices.Contains(gitServices, strings.ToLower(address)) {
		leaveOut("it is a Git service, not a host that runs commands")

		return
	}
	port := ""
	if option := c.lookup(name, "port"); option.value != "" {
		var err error
		if port, err = parsePort(option.value); err != nil {
			leaveOut(err.Error() + " (" + option.where + ")")

			return
		}
	}
	r := importRecord{Where: where, Name: name}
	if user := c.lookup(name, "user").value; userName.MatchString(user) {
		r.User = user
	}
	if c.add(r, address, port) {
		c.keys.add(c.lookup(name, "identityfile").value, name)
	}
}

func (c *sshConfig) imports(name string) bool {
	return slices.ContainsFunc(c.records, func(r importRecord) bool { return r.Name == name })
}

// sameHost returns an earlier name of the same Host line that leads to the same
// HostName, or "".
func (c *sshConfig) sameHost(alias sshAlias, address sshOption) string {
	if strings.Contains(address.value, "%") {
		return ""
	}
	for _, other := range c.known {
		if other.name == alias.name {
			break
		}
		if other.block == alias.block && c.lookup(other.name, "hostname") == address && c.imports(other.name) {
			return other.name
		}
	}

	return ""
}
