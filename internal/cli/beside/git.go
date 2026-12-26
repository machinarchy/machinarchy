package beside

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// Commit is a folder as a Git commit holds it, never the working tree. Only
// this machine runs git; the server never contacts it.
type Commit struct {
	ctx    context.Context
	dir    string
	prefix string
	// Hash is the full ID of the commit.
	Hash string
}

// OpenCommit finds the commit that rev names in the checkout that dir is in.
// Its errors are messages for people.
func OpenCommit(ctx context.Context, dir, rev string) (*Commit, error) {
	c := &Commit{ctx: ctx, dir: dir}
	prefix, err := c.git("rev-parse", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("%s is not in a Git checkout: %w", sanitize.Line(dir), err)
	}
	c.prefix = strings.TrimSuffix(prefix, "\n")
	hash, err := c.git("rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("%q is not a commit of this repository", sanitize.Line(rev))
	}
	c.Hash = strings.TrimSpace(hash)

	return c, nil
}

// Path is the name of a file in the repository.
func (c *Commit) Path(name string) string { return c.prefix + name }

// Source says where a file comes from (ADR-090 §2).
type Source struct{ Repository, Commit, Path string }

// Source is that of a file of the commit. Without a repository it is the origin
// remote. What may hold a token is taken out of the address.
func (c *Commit) Source(repository, name string) (*Source, error) {
	if repository == "" {
		origin, err := c.git("remote", "get-url", "origin")
		if err != nil {
			return nil, errors.New("this checkout has no origin remote; name the repository with --git-repository")
		}
		repository = strings.TrimSpace(origin)
	}

	return &Source{Repository: withoutCredentials(repository), Commit: c.Hash, Path: c.Path(name)}, nil
}

// Close has nothing to close.
func (*Commit) Close() error { return nil }

// Read returns a file as the commit holds it. Git keeps a link as a text with
// the name it leads to, so a link is no file here.
func (c *Commit) Read(name string, limit int) (string, error) {
	path := c.Path(name)
	// "<mode> <type> <object>\t<path>\x00", or nothing for a missing path.
	entry, err := c.git("ls-tree", "-z", "--full-tree", c.Hash, "--", path)
	if err != nil {
		return "", fmt.Errorf("read commit %.12s: %w", c.Hash, err)
	}
	fields := strings.Fields(entry)
	if len(fields) < 3 || fields[1] != "blob" || !strings.HasPrefix(fields[0], "100") {
		kind := ""
		if len(fields) > 0 && fields[0] == "120000" {
			kind = "; it is a link there, and a link is not followed"
		}

		return "", fmt.Errorf("commit %.12s holds no file %s%s", c.Hash, sanitize.Line(path), kind)
	}
	object := fields[2]
	said, err := c.git("cat-file", "-s", object)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", sanitize.Line(path), err)
	}
	size, err := strconv.ParseInt(strings.TrimSpace(said), 10, 64)
	if err != nil {
		return "", fmt.Errorf("read %s: git did not say how large it is", sanitize.Line(path))
	}
	if size > int64(limit) {
		return "", TooLarge(name, size, limit)
	}
	text, err := c.git("cat-file", "blob", object)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", sanitize.Line(path), err)
	}

	return text, nil
}

// git runs git in the folder. Replacement refs are ignored, so that what is
// read is what the commit ID names.
func (c *Commit) git(args ...string) (string, error) {
	// #nosec G204 -- git with arguments, no shell; revisions follow --end-of-options and paths follow --.
	command := exec.CommandContext(c.ctx, "git", append([]string{"-C", c.dir, "--no-replace-objects", "--literal-pathspecs"}, args...)...)
	var out, stderr bytes.Buffer
	command.Stdout, command.Stderr = &out, &stderr
	if err := command.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("the git program is not installed")
		}
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return "", errors.New(sanitize.Line(message))
		}

		return "", err
	}

	return out.String(), nil
}

// withoutCredentials removes user information, a query and a fragment from a
// repository address, any of which may hold a token. The server refuses an
// address that still has them.
func withoutCredentials(repository string) string {
	if strings.Contains(repository, "://") {
		parsed, err := url.Parse(repository)
		if err != nil {
			return "" // unreadable: send nothing, and let the server refuse it
		}
		parsed.User, parsed.RawQuery, parsed.ForceQuery, parsed.Fragment, parsed.RawFragment = nil, "", false, "", ""

		return parsed.String()
	}
	// The short SSH form "user@host:path".
	host, rest, found := strings.Cut(repository, "/")
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if found {
		host += "/" + rest
	}
	address, _, _ := strings.Cut(host, "?")
	address, _, _ = strings.Cut(address, "#")

	return address
}
