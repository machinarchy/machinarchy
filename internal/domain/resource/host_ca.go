package resource

import (
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// ParseHostCertificateAuthorities parses CA public keys in authorized_keys
// format ("ssh-ed25519 AAAA… comment").
func ParseHostCertificateAuthorities(lines []string) ([]ssh.PublicKey, error) {
	keys := make([]ssh.PublicKey, 0, len(lines))
	for _, line := range lines {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
		if err != nil {
			return nil, fmt.Errorf("%w: host certificate authority is not an SSH public key", domain.ErrInvalidInput)
		}
		if _, isCert := key.(*ssh.Certificate); isCert {
			return nil, fmt.Errorf("%w: a host certificate authority must be a public key, not a certificate", domain.ErrInvalidInput)
		}
		keys = append(keys, key)
	}
	return keys, nil
}
