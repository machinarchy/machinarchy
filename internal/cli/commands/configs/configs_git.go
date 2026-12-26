package configs

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/beside"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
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

// read returns the document with the files that it names and, with --git, where
// it came from. Files that cannot be sent are shown, and nothing is sent.
func (d *documentFlags) read(command *cobra.Command, f *cli.Factory) (api.ConfigurationText, *api.ConfigSource, error) {
	if !d.git {
		if command.Flags().Changed("git-rev") || command.Flags().Changed("git-repository") {
			return api.ConfigurationText{}, nil, clierr.Usagef("--git-rev and --git-repository need --git")
		}
		document, err := readConfiguration(command, f, d.file)

		return document, nil, err
	}
	if d.file == "" || d.file == "-" {
		return api.ConfigurationText{}, nil, clierr.Usagef("--git reads a file of the repository: give it with --file FILE")
	}

	return d.readCommitted(command.Context(), f)
}

// readConfiguration reads a document and the files beside it that it names.
func readConfiguration(command *cobra.Command, f *cli.Factory, file string) (api.ConfigurationText, error) {
	text, err := shared.ReadDocument(command, file)
	if err != nil {
		return api.ConfigurationText{}, err
	}
	main := beside.File{Name: "standard input", Text: text}
	if file == "-" {
		return withFiles(f, main, nil)
	}
	path := fsutil.ArgPath(file)
	main.Name = filepath.Base(path)
	folder, err := beside.Open(filepath.Dir(path))
	if err != nil {
		return api.ConfigurationText{}, clierr.Usage(err)
	}
	defer func() { _ = folder.Close() }() // read-only: a close error cannot lose data

	return withFiles(f, main, folder)
}

func withFiles(f *cli.Factory, main beside.File, folder beside.Folder) (api.ConfigurationText, error) {
	files, problems := beside.Configuration(main, folder)
	if len(problems) > 0 {
		mistakes := make([]api.ImportMistake, len(problems))
		for i, one := range problems {
			mistakes[i] = api.ImportMistake(one)
		}

		return api.ConfigurationText{}, shared.FileMistakes(f, mistakes)
	}
	document := api.ConfigurationText{Document: main.Text}
	for _, one := range files {
		// An older server refuses a field that it does not know, so both are
		// sent only when they are needed.
		document.File = main.Name
		document.Files = append(document.Files, api.NamedFile(one))
	}

	return document, nil
}

// readCommitted reads the document and the files that it names as the commit
// holds them. The directory of the file must exist in the checkout.
func (d *documentFlags) readCommitted(ctx context.Context, f *cli.Factory) (none api.ConfigurationText, _ *api.ConfigSource, _ error) {
	file := fsutil.ArgPath(d.file)
	commit, err := beside.OpenCommit(ctx, filepath.Dir(file), d.rev)
	if err != nil {
		return none, nil, clierr.Usagef("--git: %v", err)
	}
	main := beside.File{Name: filepath.Base(file)}
	var large *beside.SizeError
	switch main.Text, err = commit.Read(main.Name, shared.MaxConfigurationDocument); {
	case errors.As(err, &large):
		return none, nil, clierr.Usagef("the document is larger than %d bytes", shared.MaxConfigurationDocument)
	case err != nil:
		return none, nil, clierr.Usagef("--git: %v", err)
	}
	document, err := withFiles(f, main, commit)
	if err != nil {
		return none, nil, err
	}
	repository := d.repository
	if repository == "" {
		if repository, err = commit.Origin(); err != nil {
			return none, nil, clierr.Usagef("--git: this checkout has no origin remote; name the repository with --git-repository")
		}
	}

	return document, &api.ConfigSource{Repository: withoutCredentials(repository), Commit: commit.Hash, Path: commit.Path(main.Name)}, nil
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
