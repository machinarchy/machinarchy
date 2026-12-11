package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// RevisionDigestPrefix starts a revision named by the digest of its document
// instead of its number (ADR-094 §4).
const RevisionDigestPrefix = "sha256:"

// ErrConfigurationRevisionDigest refuses a revision whose stored document no
// longer has the digest stored with it.
var ErrConfigurationRevisionDigest = errors.New("the stored document of this revision does not match its digest")

// ParseRevisionDigest returns the digest of "sha256:" followed by 64 lowercase
// hexadecimal characters. A shortened digest is refused. The error does not
// quote the input.
func ParseRevisionDigest(ref string) (string, error) {
	digest, found := strings.CutPrefix(ref, RevisionDigestPrefix)
	if !found || len(digest) != 2*sha256.Size || strings.Trim(digest, "0123456789abcdef") != "" {
		return "", fmt.Errorf("%w: a revision digest is %q and 64 lowercase hexadecimal characters", domain.ErrInvalidInput, RevisionDigestPrefix)
	}
	return digest, nil
}

// VerifyDigest computes the digest of the document and compares it with SHA256.
func (r *ConfigurationRevision) VerifyDigest() error {
	sum := sha256.Sum256(r.Document)
	if hex.EncodeToString(sum[:]) != r.SHA256 {
		return ErrConfigurationRevisionDigest
	}
	return nil
}
