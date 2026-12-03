package hostaccess

import (
	"bytes"
	"encoding/base64"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	// minMaskedForm: shorter forms are common enough to be left alone.
	minMaskedForm = 6
	// minMaskedLine: the shortest line of a multi-line value matched alone.
	minMaskedLine = 16
)

// newOutputMasker builds the forms ADR-072 §2 matches: the credential, its
// base64 encodings and, for a multi-line value such as a private key, each of
// its longer lines.
func newOutputMasker(credential []byte) *resource.OutputMasker {
	var forms [][]byte
	add := func(form []byte) {
		if len(form) < minMaskedForm {
			return
		}
		for _, existing := range forms {
			if bytes.Equal(existing, form) {
				return
			}
		}
		forms = append(forms, bytes.Clone(form))
	}
	add(credential)
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		encoded := encoding.AppendEncode(nil, credential)
		add(encoded)
		wipe(encoded)
	}
	// A value too long to mask is withheld whatever its lines are.
	if len(credential) <= resource.MaxMaskedFormBytes && bytes.ContainsRune(bytes.TrimRight(credential, "\r\n"), '\n') {
		for _, line := range bytes.Split(credential, []byte("\n")) {
			line = bytes.TrimRight(line, "\r")
			if len(line) >= minMaskedLine && !bytes.HasPrefix(line, []byte("-----BEGIN")) && !bytes.HasPrefix(line, []byte("-----END")) {
				add(line)
			}
		}
	}
	return resource.NewOutputMasker(forms)
}
