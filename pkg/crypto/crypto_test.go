package crypto

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func key32(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestEncryptBytesRoundTripAndAAD(t *testing.T) {
	key := key32(1)
	sealed, err := EncryptBytes([]byte("secret"), key, []byte("ctx"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secret")) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := DecryptBytes(sealed, key, []byte("ctx"))
	if err != nil || string(got) != "secret" {
		t.Fatalf("round trip = %q, %v", got, err)
	}
	if _, err := DecryptBytes(sealed, key, []byte("other")); err == nil {
		t.Fatal("wrong additional data must fail")
	}
	if _, err := DecryptBytes(sealed, key32(2), []byte("ctx")); err == nil {
		t.Fatal("wrong key must fail")
	}
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := DecryptBytes(tampered, key, []byte("ctx")); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
	if _, err := DecryptBytes(sealed[:5], key, nil); err == nil {
		t.Fatal("short payload must fail")
	}
}

func TestEncryptBytesFreshNonce(t *testing.T) {
	a, _ := EncryptBytes([]byte("x"), key32(1), nil)
	b, _ := EncryptBytes([]byte("x"), key32(1), nil)
	if bytes.Equal(a, b) {
		t.Fatal("nonce reused")
	}
}

func TestKeyLengthRejected(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		k := make([]byte, n)
		if _, err := EncryptBytes([]byte("x"), k, nil); err == nil {
			t.Errorf("EncryptBytes accepted %d-byte key", n)
		}
		if _, err := DecryptBytes(make([]byte, 64), k, nil); err == nil {
			t.Errorf("DecryptBytes accepted %d-byte key", n)
		}
		if _, err := Encrypt("x", k); err == nil {
			t.Errorf("Encrypt accepted %d-byte key", n)
		}
		if _, err := Decrypt("AAAA", k); err == nil {
			t.Errorf("Decrypt accepted %d-byte key", n)
		}
	}
}

func TestStringEncryptRoundTripAndFailures(t *testing.T) {
	key := key32(3)
	enc, err := Encrypt("hello", key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decrypt(enc, key); err != nil || got != "hello" {
		t.Fatalf("round trip = %q, %v", got, err)
	}
	if _, err := Decrypt(enc, key32(4)); err == nil {
		t.Fatal("wrong key must fail")
	}
	if _, err := Decrypt("not base64!!", key); err == nil {
		t.Fatal("bad base64 must fail")
	}
	if _, err := Decrypt("AAAA", key); err == nil {
		t.Fatal("short payload must fail")
	}
	flipped := []byte(enc)
	if flipped[10] == 'A' {
		flipped[10] = 'B'
	} else {
		flipped[10] = 'A'
	}
	if _, err := Decrypt(string(flipped), key); err == nil {
		t.Fatal("tampered payload must fail")
	}
}

func TestDeriveKey(t *testing.T) {
	secret := strings.Repeat("s", 32)
	a, err := DeriveKey(secret, "purpose-a")
	if err != nil || len(a) != 32 {
		t.Fatalf("derive = %d bytes, %v", len(a), err)
	}
	again, _ := DeriveKey(secret, "purpose-a")
	if !bytes.Equal(a, again) {
		t.Fatal("derivation not deterministic")
	}
	b, _ := DeriveKey(secret, "purpose-b")
	if bytes.Equal(a, b) {
		t.Fatal("purposes must be domain separated")
	}
	c, _ := DeriveKey(strings.Repeat("t", 32), "purpose-a")
	if bytes.Equal(a, c) {
		t.Fatal("different secrets must give different keys")
	}
	if _, err := DeriveKey("short", "p"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("short secret error = %v", err)
	}
	if _, err := DeriveKey(secret, ""); err == nil {
		t.Fatal("empty purpose must fail")
	}
}
