package resource

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Bounds of a review (ADR-094 §1).
const (
	MaxConfigReviewers    = 16
	maxConfigReviewerName = 128
)

// ConfigReview is who the publisher says reviewed a revision (ADR-094). The
// server checks its form only: nothing here was verified against a Git host.
type ConfigReview struct {
	// URL is where the review is, such as a pull request: https, without user
	// information, query or fragment.
	URL string `json:"url"`
	// Approvers are who approved it, as the Git host names them.
	Approvers []string `json:"approvers"`
}

// Validate refuses a review that is incomplete or whose URL could hold a
// credential. The messages never quote the input.
func (r ConfigReview) Validate() error {
	refuse := func(rule string) error { return fmt.Errorf("%w: %s", domain.ErrInvalidInput, rule) }
	parsed, err := url.Parse(r.URL)
	if err != nil || !sourceText(r.URL) || parsed.Scheme != "https" || parsed.Hostname() == "" ||
		parsed.User != nil || strings.ContainsAny(r.URL, "?#") {
		return refuse("review url must be an https URL of at most 512 bytes without user information, a query or a fragment")
	}
	if len(r.Approvers) < 1 || len(r.Approvers) > MaxConfigReviewers {
		return refuse(fmt.Sprintf("a review has 1 to %d approvers", MaxConfigReviewers))
	}
	seen := map[string]bool{}
	for _, name := range r.Approvers {
		if strings.TrimSpace(name) == "" || len(name) > maxConfigReviewerName || !utf8.ValidString(name) ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || seen[name] {
			return refuse("each approver is a name of at most 128 bytes without control characters, named once")
		}
		seen[name] = true
	}
	return nil
}
