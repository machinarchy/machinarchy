package sshclient

import (
	"context"
	"errors"
	"slices"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// hostKeyFamilies are all host key algorithms the client accepts, by key type,
// in the order they are asked for when nothing is known about the trusted
// keys. A server shows its key of the first type it has. Ed25519 is first: it
// is the key people pin by hand.
var hostKeyFamilies = [][]string{
	{ssh.CertAlgoED25519v01, ssh.KeyAlgoED25519},
	{ssh.CertAlgoECDSA256v01, ssh.CertAlgoECDSA384v01, ssh.CertAlgoECDSA521v01,
		ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521},
	{ssh.CertAlgoRSASHA256v01, ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSAv01,
		ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSA},
	{ssh.CertAlgoMLDSA44v01Go, ssh.CertAlgoMLDSA65v01Go, ssh.CertAlgoMLDSA87v01Go, ssh.CertAlgoMLDSA44Ed25519,
		ssh.KeyAlgoMLDSA44, ssh.KeyAlgoMLDSA65, ssh.KeyAlgoMLDSA87, ssh.KeyAlgoMLDSA44Ed25519},
}

// holdsTrustedKey reports whether a trusted key is known to be of this family.
func holdsTrustedKey(family []string, params DialParams) bool {
	return slices.ContainsFunc(params.TrustedKeyTypes, func(keyType string) bool { return slices.Contains(family, keyType) })
}

// hostKeyOrder is the order in which key types are asked for: those of the
// trusted keys first, so that a server with several keys shows one that can
// match. With a certificate authority it is nil, the library's own order,
// which asks for certificates first.
func hostKeyOrder(params DialParams) [][]string {
	if len(params.HostCertAuthorities) > 0 {
		return nil
	}
	var trusted, others [][]string
	for _, family := range hostKeyFamilies {
		if holdsTrustedKey(family, params) {
			trusted = append(trusted, family)
		} else {
			others = append(others, family)
		}
	}
	return append(trusted, others...)
}

// familiesAfter returns the types still worth asking for after the server
// showed an untrusted key. A key of a type that a trusted key has is a changed
// key: then there are none, even if the server might hold a second trusted
// key, because the owner must hear about the change. Otherwise they are the
// types after the shown one; the server has none of those before it.
func familiesAfter(asked [][]string, shown string, params DialParams) [][]string {
	i := slices.IndexFunc(asked, func(family []string) bool { return slices.Contains(family, shown) })
	if i < 0 || holdsTrustedKey(asked[i], params) {
		return nil
	}
	return asked[i+1:]
}

// dialTrusted connects, and while the server shows a key that is not trusted
// asks for its keys of other types. Each of these connections ends before the
// login, so nothing secret is sent before a trusted key was seen.
func dialTrusted(ctx context.Context, params DialParams, addr string, auth []ssh.AuthMethod) (*ssh.Client, func(), error) {
	var first *domain.ErrHostKeyUnknown
	for families := hostKeyOrder(params); ; {
		client, cleanup, err := dialWithRetries(ctx, addr, func() (*ssh.Client, func(), failure, error) {
			return dialOnce(ctx, params, addr, auth, slices.Concat(families...))
		})
		if first != nil && isNoCommonAlgorithm(err) {
			return nil, nil, atStage(StageHostKey, first) // the server has no other key
		}
		var untrusted *domain.ErrHostKeyUnknown
		if !errors.As(err, &untrusted) {
			return client, cleanup, err
		}
		if first == nil {
			first = untrusted
		}
		if families = familiesAfter(families, untrusted.Algorithm, params); len(families) == 0 {
			return nil, nil, atStage(StageHostKey, first)
		}
	}
}
