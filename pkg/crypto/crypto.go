// Package crypto provides cryptographic utilities for Machinarchy.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"

	"golang.org/x/crypto/hkdf"
)

// EncryptBytes seals binary data with AES-256-GCM and caller supplied
// additional authenticated data. The returned value stores nonce || ciphertext.
func EncryptBytes(plaintext, key, additionalData []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("AES-256-GCM key must be exactly 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, additionalData), nil
}

// DecryptBytes opens nonce || ciphertext using AES-256-GCM and verifies the
// caller supplied additional authenticated data before returning plaintext.
func DecryptBytes(sealed, key, additionalData []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("AES-256-GCM key must be exactly 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("malformed encrypted payload")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], additionalData)
}

// ErrInvalidKey indicates that a cryptographic key does not meet the minimum length requirement.
var ErrInvalidKey = errors.New("cryptographic key must be at least 32 bytes")

// DeriveKey creates a purpose-specific AES-256 key from a high-entropy master
// secret. The purpose string provides domain separation between consumers.
func DeriveKey(secret, purpose string) ([]byte, error) {
	if len([]byte(secret)) < 32 {
		return nil, ErrInvalidKey
	}
	if purpose == "" {
		return nil, errors.New("key derivation purpose is required")
	}

	reader := hkdf.New(sha256.New, []byte(secret), []byte("machinarchy/key-derivation/v1"), []byte(purpose))
	key := make([]byte, 32)
	if _, err := io.ReadFull(reader, key); err != nil {
		return nil, err
	}
	return key, nil
}
