package domain

import (
	"encoding/base32"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The SHA-1 vectors of RFC 6238, appendix B. The RFC prints 8 digits; 6 digits
// are the last 6 of them.
func TestTOTPVectors(t *testing.T) {
	key := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		now := time.Unix(unix, 0)
		if got := TOTPCode(key, TOTPStep(now)); got != want {
			t.Errorf("code at %d = %s, want %s", unix, got, want)
		}
		if step, ok := MatchTOTP(key, want, now); !ok || step != unix/30 {
			t.Errorf("match at %d = %d, %v", unix, step, ok)
		}
	}
}

func TestMatchTOTPAcceptsOneStepEitherSide(t *testing.T) {
	key, now := []byte("12345678901234567890"), time.Unix(1111111111, 0)
	for offset, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		step, ok := MatchTOTP(key, TOTPCode(key, TOTPStep(now)+offset), now)
		if ok != want || (ok && step != TOTPStep(now)+offset) {
			t.Errorf("step %+d: %d, %v; want %v", offset, step, ok, want)
		}
	}
	for _, code := range []string{"", "50471", "0504710", "05047a", "٠٥٠٤٧١"} {
		if _, ok := MatchTOTP(key, code, now); ok {
			t.Errorf("%q was accepted", code)
		}
	}
	if _, ok := MatchTOTP(nil, TOTPCode(nil, TOTPStep(now)), now); ok {
		t.Error("an empty key was accepted")
	}
}

func TestParseSecondFactorCode(t *testing.T) {
	codes, err := NewRecoveryCodes()
	if err != nil || len(codes) != RecoveryCodeCount {
		t.Fatalf("recovery codes = %d, %v", len(codes), err)
	}
	seen := map[string]bool{}
	for _, code := range codes {
		raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(strings.ReplaceAll(code, "-", "")))
		if err != nil || len(raw)*8 < 80 || seen[code] {
			t.Fatalf("recovery code %d bits, repeated %v, %v; want at least 80", len(raw)*8, seen[code], err)
		}
		seen[code] = true
	}
	// Typed by hand: upper case, without dashes, with spaces.
	typed := " " + strings.ToUpper(strings.ReplaceAll(codes[0], "-", " ")) + "\n"
	got := ParseSecondFactorCode(typed)
	if got.TOTP != "" || got.RecoveryHash != ParseSecondFactorCode(codes[0]).RecoveryHash || got.RecoveryHash == "" {
		t.Errorf("a recovery code typed by hand is another one: %+v", got)
	}
	if strings.Contains(got.RecoveryHash, strings.ReplaceAll(codes[0], "-", "")) {
		t.Error("the hash holds the code")
	}
	if got := ParseSecondFactorCode("123 456"); got.TOTP != "123456" || got.RecoveryHash != "" {
		t.Errorf("123 456 = %+v", got)
	}
	for _, bad := range []string{"", "12345", "1234567", "abcd-efgh", codes[0] + "a", strings.Repeat("9", 100000)} {
		if got := ParseSecondFactorCode(bad); got != (SecondFactorCode{}) {
			t.Errorf("%.20q = %+v, want neither", bad, got)
		}
	}
}

func TestSecondFactorKeyURI(t *testing.T) {
	key, err := NewTOTPKey()
	if err != nil || len(key) != 20 {
		t.Fatalf("key of %d bytes, %v", len(key), err)
	}
	parsed, err := url.Parse(TOTPKeyURI(key, "a user&x=1"))
	if err != nil || parsed.Scheme != "otpauth" || parsed.Host != "totp" || parsed.Path != "/Machinarchy:a user&x=1" {
		t.Fatalf("uri = %v, %v", parsed, err)
	}
	query := parsed.Query()
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(query.Get("secret"))
	if err != nil || string(decoded) != string(key) || query.Get("issuer") != "Machinarchy" ||
		query.Get("algorithm") != "SHA1" || query.Get("digits") != "6" || query.Get("period") != "30" || len(query) != 5 {
		t.Errorf("query = %v, %v", query, err)
	}
}
