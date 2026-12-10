package resource

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const maxConfigSourceField = 512

var commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// ConfigSource is where a publisher says a revision came from (ADR-090). The
// server checks its form only: nothing here was verified against Git.
type ConfigSource struct {
	// Repository is where the repository is, without user information, query
	// or fragment, so that no credential is stored.
	Repository string `json:"repository"`
	// Commit is the full commit ID in lowercase hexadecimal.
	Commit string `json:"commit"`
	// Path is the document's path inside the repository.
	Path string `json:"path"`
}

// Validate refuses a source that is incomplete or could hold a credential. The
// messages never quote the input.
func (s ConfigSource) Validate() error {
	refuse := func(rule string) error { return fmt.Errorf("%w: %s", domain.ErrInvalidInput, rule) }
	if !commitPattern.MatchString(s.Commit) {
		return refuse("source commit must be a full commit ID: 40 or 64 lowercase hexadecimal characters")
	}
	if !sourceText(s.Path) || strings.HasPrefix(s.Path, "/") {
		return refuse("source path must be a relative path of at most 512 bytes")
	}
	for _, segment := range strings.Split(s.Path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return refuse("source path cannot have an empty, '.' or '..' segment")
		}
	}
	if !sourceText(s.Repository) {
		return refuse("source repository is required, at most 512 bytes without control characters")
	}
	if strings.ContainsAny(s.Repository, "?#") || hasUserInformation(s.Repository) {
		return refuse("source repository cannot hold user information, a query or a fragment")
	}
	return nil
}

func sourceText(value string) bool {
	return value != "" && len(value) <= maxConfigSourceField && utf8.ValidString(value) &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

// hasUserInformation reports a "user@" or "user:password@" in front of the
// host, in a URL or in the short SSH form "user@host:path".
func hasUserInformation(repository string) bool {
	if strings.Contains(repository, "://") {
		parsed, err := url.Parse(repository)
		return err != nil || parsed.User != nil
	}
	first, _, _ := strings.Cut(repository, "/")
	return strings.Contains(first, "@")
}
