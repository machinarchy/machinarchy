package configs

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// documentFlags say where `configs create` and `configs publish` read the
// document: a file, standard input, or a file as a Git commit holds it
// (ADR-090). Only this machine runs git; the server never contacts it.
type documentFlags struct {
	file       string
	git        bool
	rev        string
	repository string
	reviewURL  string
	reviewers  []string
}

func (d *documentFlags) register(command *cobra.Command) {
	flags := command.Flags()
	flags.StringVar(&d.file, "file", "", "YAML or JSON document, or - for standard input")
	flags.BoolVar(&d.git, "git", false, "Read --file from a Git commit and record the commit on the revision")
	flags.StringVar(&d.rev, "git-rev", "HEAD", "Commit to read with --git")
	flags.StringVar(&d.repository, "git-repository", "", "Repository to record with --git (default the origin remote)")
	flags.StringVar(&d.reviewURL, "review-url", "", "With --git, record where the change was reviewed, an https URL")
	flags.StringArrayVar(&d.reviewers, "reviewed-by", nil, "With --git, record who approved it; repeat for each")
}

// review returns the review the flags report, nil for none (ADR-094). The
// server checks its form; nothing is read from the Git host.
func (d *documentFlags) review(command *cobra.Command) (*api.ConfigReview, error) {
	url, by := command.Flags().Changed("review-url"), command.Flags().Changed("reviewed-by")
	switch {
	case !url && !by:
		return nil, nil
	case !d.git:
		return nil, clierr.Usagef("--review-url and --reviewed-by need --git")
	case !url || !by:
		return nil, clierr.Usagef("give --review-url and --reviewed-by together")
	}

	return &api.ConfigReview{URL: d.reviewURL, Approvers: d.reviewers}, nil
}

// read returns the document and, with --git, where it came from.
func (d *documentFlags) read(command *cobra.Command) (string, *api.ConfigSource, error) {
	if !d.git {
		if command.Flags().Changed("git-rev") || command.Flags().Changed("git-repository") {
			return "", nil, clierr.Usagef("--git-rev and --git-repository need --git")
		}
		document, err := shared.ReadDocument(command, d.file)

		return document, nil, err
	}
	if d.file == "" || d.file == "-" {
		return "", nil, clierr.Usagef("--git reads a file of the repository: give it with --file FILE")
	}

	return readCommitted(command.Context(), fsutil.ArgPath(d.file), d.rev, d.repository)
}

// readCommitted reads file as the commit rev names holds it, never from the
// working tree. The directory of file must exist in the checkout.
func readCommitted(ctx context.Context, file, rev, repository string) (string, *api.ConfigSource, error) {
	dir := filepath.Dir(file)
	git := func(args ...string) (string, error) { return runGit(ctx, dir, args...) }

	prefix, err := git("rev-parse", "--show-prefix")
	if err != nil {
		return "", nil, clierr.Usagef("--git: %s is not in a Git checkout: %v", sanitize.Line(dir), err)
	}
	path := strings.TrimSuffix(prefix, "\n") + filepath.Base(file)
	commit, err := git("rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", nil, clierr.Usagef("--git: %q is not a commit of this repository", sanitize.Line(rev))
	}
	commit = strings.TrimSpace(commit)

	// "<mode> <type> <object>\t<path>\x00", or nothing for a missing path.
	entry, err := git("ls-tree", "-z", "--full-tree", commit, "--", path)
	if err != nil {
		return "", nil, clierr.Usagef("--git: read commit %.12s: %v", commit, err)
	}
	fields := strings.Fields(entry)
	// A symbolic link would give its target's name instead of a document.
	if len(fields) < 3 || fields[1] != "blob" || !strings.HasPrefix(fields[0], "100") {
		return "", nil, clierr.Usagef("--git: commit %.12s holds no file %s", commit, sanitize.Line(path))
	}
	object := fields[2]
	size, err := git("cat-file", "-s", object)
	if err != nil {
		return "", nil, clierr.Usagef("--git: read %s: %v", sanitize.Line(path), err)
	}
	if n, err := strconv.Atoi(strings.TrimSpace(size)); err != nil || n > shared.MaxConfigurationDocument {
		return "", nil, clierr.Usagef("the document is larger than %d bytes", shared.MaxConfigurationDocument)
	}
	document, err := git("cat-file", "blob", object)
	if err != nil {
		return "", nil, clierr.Usagef("--git: read %s: %v", sanitize.Line(path), err)
	}

	if repository == "" {
		origin, err := git("remote", "get-url", "origin")
		if err != nil {
			return "", nil, clierr.Usagef("--git: this checkout has no origin remote; name the repository with --git-repository")
		}
		repository = strings.TrimSpace(origin)
	}

	return document, &api.ConfigSource{Repository: withoutCredentials(repository), Commit: commit, Path: path}, nil
}

// runGit runs git in dir. Replacement refs are ignored, so that what is read is
// what the commit ID names.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	// #nosec G204 -- git with arguments, no shell; revisions follow --end-of-options and paths follow --.
	command := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "--no-replace-objects", "--literal-pathspecs"}, args...)...)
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
