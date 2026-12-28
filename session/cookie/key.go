package cookie

import (
	"crypto/sha256"
	"encoding/base64"
	"io"

	"aidanwoods.dev/go-paseto"
	"github.com/go-playground/errors/v5"
	"golang.org/x/crypto/hkdf"
)

// MinKeyBytes is the least number of bytes a cookie key decodes to.
const MinKeyBytes = 32

// keyIs says what a cookie key is, the end of every refusal of one.
const keyIs = "a cookie key is Base64 of at least 32 random bytes"

// CheckKey reports whether keyBase64 is a cookie key: standard Base64 of at least
// MinKeyBytes bytes. The refusal never quotes the key.
func CheckKey(keyBase64 string) error {
	if keyBase64 == "" {
		return errors.New("the cookie key is empty: " + keyIs)
	}
	keyMaterial, err := base64.StdEncoding.DecodeString(keyBase64)
	if err != nil {
		return errors.New("the cookie key is not Base64: " + keyIs)
	}
	if len(keyMaterial) < MinKeyBytes {
		return errors.Newf("the cookie key is %d bytes long: %s", len(keyMaterial), keyIs)
	}

	return nil
}

// createPasetoKey returns a v4 local symmetric key.
func createPasetoKey(keyBase64 string) (paseto.V4SymmetricKey, error) {
	if err := CheckKey(keyBase64); err != nil {
		return paseto.V4SymmetricKey{}, err
	}
	keyMaterial, err := base64.StdEncoding.DecodeString(keyBase64)
	if err != nil {
		return paseto.V4SymmetricKey{}, errors.Wrap(err, "base64.StdEncoding.DecodeString()")
	}

	// Use HKDF to derive a 32-byte key for PASETO v4 (XChaCha20).
	// This ensures the derived key is the correct length whatever the input's.
	// Changing the salt or info will invalidate all existing cookies (don't do that).
	salt := []byte("paseto-hkdf-salt-v1")
	info := []byte("paseto-hkdf-info-v1")
	hkdfReader := hkdf.New(sha256.New, keyMaterial, salt, info)
	derivedKey := make([]byte, 32)
	if _, err := io.ReadFull(hkdfReader, derivedKey); err != nil {
		return paseto.V4SymmetricKey{}, errors.Wrap(err, "failed to derive key using HKDF")
	}

	key, err := paseto.V4SymmetricKeyFromBytes(derivedKey)
	if err != nil {
		return paseto.V4SymmetricKey{}, errors.Wrap(err, "paseto.V4SymmetricKeyFromBytes()")
	}

	return key, nil
}
