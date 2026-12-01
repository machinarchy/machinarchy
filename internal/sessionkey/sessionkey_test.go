package sessionkey

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const (
	secretA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	secretB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sid     = "0123456789abcdef0123456789abcdef"
	life    = time.Hour
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func claims() *domain.JWTCustomClaims {
	return &domain.JWTCustomClaims{
		UserID: 1, WorkspaceID: 2, Username: "alice", SessionID: sid,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "machinarchy",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(life)),
		},
	}
}

func mustRing(t *testing.T, cur string, prev ...string) *Keyring {
	t.Helper()
	k, err := New(cur, prev)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNewValidatesSecrets(t *testing.T) {
	for _, s := range []string{"", "short", strings.Repeat("a", 31), strings.Repeat("a", 16) + " " + strings.Repeat("a", 20)} {
		if _, err := New(s, nil); err == nil {
			t.Errorf("current %q accepted", s)
		}
	}
	if _, err := New(secretA, []string{"short"}); err == nil {
		t.Error("short previous key accepted")
	}
	if _, err := New(secretA, []string{"  ", ""}); err != nil {
		t.Errorf("blank previous keys should be skipped: %v", err)
	}
}

func TestKeyIDDoesNotRevealSecret(t *testing.T) {
	id := KeyID(secretA)
	if strings.Contains(id, "aaaa") || id == KeyID(secretB) || len(id) != 16 {
		t.Fatalf("unexpected key id %q", id)
	}
	if mustRing(t, secretA).CurrentKeyID() != id {
		t.Fatal("current key id mismatch")
	}
}

func TestSignParseRoundTrip(t *testing.T) {
	k := mustRing(t, secretA)
	tok, err := k.Sign(claims())
	if err != nil {
		t.Fatal(err)
	}
	got, err := k.Parse(tok, life, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != 1 || got.WorkspaceID != 2 || got.Username != "alice" || got.SessionID != sid {
		t.Fatalf("claims = %+v", got)
	}
}

func TestRotationAcceptsPreviousKeyOnly(t *testing.T) {
	old := mustRing(t, secretA)
	tok, _ := old.Sign(claims())
	rotated := mustRing(t, secretB, secretA)
	if _, err := rotated.Parse(tok, life, now); err != nil {
		t.Fatalf("previous key must verify: %v", err)
	}
	fresh, _ := rotated.Sign(claims())
	if _, err := old.Parse(fresh, life, now); err == nil {
		t.Fatal("ring without the new key must reject")
	}
	dropped := mustRing(t, secretB)
	if _, err := dropped.Parse(tok, life, now); err == nil {
		t.Fatal("dropped key must be rejected")
	}
}

func TestParseRejectsBadTokens(t *testing.T) {
	k := mustRing(t, secretA)
	sign := func(mut func(*domain.JWTCustomClaims)) string {
		c := claims()
		mut(c)
		tok, err := k.Sign(c)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	cases := map[string]string{
		"wrong issuer":     sign(func(c *domain.JWTCustomClaims) { c.Issuer = "evil" }),
		"no expiry":        sign(func(c *domain.JWTCustomClaims) { c.ExpiresAt = nil }),
		"no issued at":     sign(func(c *domain.JWTCustomClaims) { c.IssuedAt = nil }),
		"expired":          sign(func(c *domain.JWTCustomClaims) { c.ExpiresAt = jwt.NewNumericDate(now.Add(-2 * time.Minute)) }),
		"issued in future": sign(func(c *domain.JWTCustomClaims) { c.IssuedAt = jwt.NewNumericDate(now.Add(10 * time.Minute)) }),
		"too old": sign(func(c *domain.JWTCustomClaims) {
			c.IssuedAt = jwt.NewNumericDate(now.Add(-2 * life))
			c.ExpiresAt = jwt.NewNumericDate(now.Add(time.Hour))
		}),
		"window too long": sign(func(c *domain.JWTCustomClaims) { c.ExpiresAt = jwt.NewNumericDate(now.Add(2 * life)) }),
		"no user":         sign(func(c *domain.JWTCustomClaims) { c.UserID = 0 }),
		"no workspace":    sign(func(c *domain.JWTCustomClaims) { c.WorkspaceID = 0 }),
		"blank username":  sign(func(c *domain.JWTCustomClaims) { c.Username = "  " }),
		"bad session id":  sign(func(c *domain.JWTCustomClaims) { c.SessionID = "short" }),
		"empty":           "",
		"garbage":         "not.a.jwt",
	}
	for name, tok := range cases {
		if _, err := k.Parse(tok, life, now); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestParseRejectsForeignSigning(t *testing.T) {
	k := mustRing(t, secretA)
	// Unknown key: signed with a secret the ring never held, kid forged to current.
	forged := jwt.NewWithClaims(jwt.SigningMethodHS256, claims())
	forged.Header["kid"] = k.CurrentKeyID()
	s, _ := forged.SignedString([]byte(secretB))
	if _, err := k.Parse(s, life, now); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("forged signature: %v", err)
	}
	// Missing kid.
	nokid := jwt.NewWithClaims(jwt.SigningMethodHS256, claims())
	s, _ = nokid.SignedString([]byte(secretA))
	if _, err := k.Parse(s, life, now); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("missing kid: %v", err)
	}
	// alg=none and other HMAC variants.
	none := jwt.NewWithClaims(jwt.SigningMethodNone, claims())
	none.Header["kid"] = k.CurrentKeyID()
	s, _ = none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := k.Parse(s, life, now); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("alg none: %v", err)
	}
	hs512 := jwt.NewWithClaims(jwt.SigningMethodHS512, claims())
	hs512.Header["kid"] = k.CurrentKeyID()
	s, _ = hs512.SignedString([]byte(secretA))
	if _, err := k.Parse(s, life, now); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("HS512: %v", err)
	}
	if _, err := k.Keyfunc(&jwt.Token{Method: jwt.SigningMethodHS512, Header: map[string]any{"kid": k.CurrentKeyID()}}); err == nil {
		t.Error("Keyfunc accepted HS512")
	}
	if _, err := k.Keyfunc(&jwt.Token{Method: jwt.SigningMethodHS256, Header: map[string]any{"kid": "nope"}}); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("unknown kid: %v", err)
	}
}
