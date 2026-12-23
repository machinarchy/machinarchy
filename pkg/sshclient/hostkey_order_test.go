package sshclient

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

var keyTypes = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoRSA}

func threeKeyServer(t *testing.T) *sshtest.Server {
	t.Helper()
	return sshtest.Start(t, sshtest.Options{Password: serverPassword, ExtraECDSAHostKey: true, ExtraRSAHostKey: true})
}

func trusting(s *sshtest.Server, fingerprints, types []string) DialParams {
	params := passwordParams(s)
	params.ExpectedFingerprint, params.TrustedFingerprints, params.TrustedKeyTypes = "", fingerprints, types
	return params
}

// Any one key of a server with three is enough, whether or not its type is
// known. Knowing it saves the connections that ask for the others.
func TestOneTrustedKeyOfSeveralIsEnough(t *testing.T) {
	for i, keyType := range keyTypes {
		t.Run(keyType, func(t *testing.T) {
			server := threeKeyServer(t)
			fingerprints := server.Fingerprints[i : i+1]
			if err := TestConnection(timeout(t, 10*time.Second), trusting(server, fingerprints, nil)); err != nil {
				t.Fatalf("type unknown: %v", err)
			}
			if server.Accepted() != i+1 || server.AuthAttempts() != 1 {
				t.Fatalf("type unknown: %d connections and %d logins, want %d and 1", server.Accepted(), server.AuthAttempts(), i+1)
			}
			if err := TestConnection(timeout(t, 10*time.Second), trusting(server, fingerprints, []string{keyType})); err != nil {
				t.Fatalf("type known: %v", err)
			}
			if server.Accepted() != i+2 || server.AuthAttempts() != 2 {
				t.Fatalf("type known: %d connections and %d logins, want one more of each", server.Accepted(), server.AuthAttempts())
			}
		})
	}
}

func TestNoTrustedKeyMeansNoLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		types       []string
		connections int
	}{
		// The fourth connection asks for a key of the newest type, which this
		// server does not have.
		"type unknown":              {nil, 4},
		"the type shows another":    {[]string{ssh.KeyAlgoED25519}, 1},
		"another type, asked first": {[]string{ssh.KeyAlgoRSA}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			server := threeKeyServer(t)
			var unknown *domain.ErrHostKeyUnknown
			err := TestConnection(timeout(t, 10*time.Second), trusting(server, []string{"SHA256:gone"}, tc.types))
			if !errors.As(err, &unknown) {
				t.Fatalf("error = %v, want ErrHostKeyUnknown", err)
			}
			if server.AuthAttempts() != 0 || server.Accepted() != tc.connections {
				t.Fatalf("%d logins on %d connections, want 0 on %d", server.AuthAttempts(), server.Accepted(), tc.connections)
			}
		})
	}
	t.Run("a server with one key", func(t *testing.T) {
		server := sshtest.Start(t, sshtest.Options{Password: serverPassword})
		var unknown *domain.ErrHostKeyUnknown
		err := TestConnection(timeout(t, 10*time.Second), trusting(server, []string{"SHA256:gone"}, nil))
		if !errors.As(err, &unknown) || unknown.Fingerprint != server.Fingerprint || server.AuthAttempts() != 0 {
			t.Fatalf("error = %v, logins = %d", err, server.AuthAttempts())
		}
	})
}

// A changed key is reported even though a second trusted key would match.
func TestAChangedKeyIsNotHiddenByAnotherTrustedKey(t *testing.T) {
	server := threeKeyServer(t)
	trust := []string{"SHA256:old-ed25519", server.Fingerprints[1]}
	var unknown *domain.ErrHostKeyUnknown
	err := TestConnection(timeout(t, 10*time.Second), trusting(server, trust, []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256}))
	if !errors.As(err, &unknown) || unknown.Fingerprint != server.Fingerprints[0] {
		t.Fatalf("error = %v, want the new Ed25519 key reported", err)
	}
	if server.AuthAttempts() != 0 || server.Accepted() != 1 {
		t.Fatalf("%d logins on %d connections, want 0 on 1", server.AuthAttempts(), server.Accepted())
	}
}

// With a certificate authority nothing changes: one connection, the library's
// own order, no search for other keys.
func TestACertificateAuthorityKeepsItsOwnOrder(t *testing.T) {
	server := threeKeyServer(t)
	params := trusting(server, server.Fingerprints[2:], nil)
	params.HostCertAuthorities = []ssh.PublicKey{newCA(t).PublicKey()}
	var unknown *domain.ErrHostKeyUnknown
	if err := TestConnection(timeout(t, 10*time.Second), params); !errors.As(err, &unknown) || server.Accepted() != 1 {
		t.Fatalf("error = %v on %d connections", err, server.Accepted())
	}
}

// Every algorithm that the library accepts by default belongs to one family,
// so no server that worked before is refused.
func TestEveryHostKeyAlgorithmHasAFamily(t *testing.T) {
	families := map[string]int{}
	for _, family := range hostKeyFamilies {
		for _, algorithm := range family {
			families[algorithm]++
		}
	}
	for _, algorithm := range ssh.SupportedAlgorithms().HostKeys {
		if families[algorithm] != 1 {
			t.Errorf("%s is in %d families, want 1", algorithm, families[algorithm])
		}
	}
}
