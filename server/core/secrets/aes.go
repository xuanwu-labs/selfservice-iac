// Package secrets implements the AES-256-GCM SecretStore (MVP fallback for
// Vault/KMS) plus the CredentialResolver used by git clone / state backend
// injection paths.
//
// Design (doc 06 §4a lifted to MVP, doc 04 line 388 "embedded secret store"):
//   - Plaintext secrets (git tokens, state SecretKeys) MUST NOT be stored in
//     the DB as-is. The credentials table holds secret_blob = base64(
//     AES-256-GCM(plaintext, key, nonce=12B random, aad=kind|name)).
//   - The 256-bit key comes from AETHER_SECRET_KEY (base64). When absent, a
//     random key is generated at startup and a WARN is logged — this is a
//     dev-only convenience: every restart rotates the key, so previously
//     encrypted blobs become unreadable. Production MUST pin the key.
//   - The AAD binds ciphertext to (kind, name) so a leaked blob cannot be
//     replayed against a different credential row (GCM tag fails to verify).
//
// Phase 2 swaps secret_blob for a secret_ref pointing at Vault/KMS without
// schema change: the SecretStore interface stays, only Resolve() internals
// change.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"

	"go.uber.org/zap"
)

// envSecretKey is the base64-encoded 32-byte AES key. Empty = generate random.
const envSecretKey = "AETHER_SECRET_KEY"

// ErrKeyMissing is returned by NewSecretStore only when no key is available
// AND random fallback is disabled (production guard). With fallback enabled
// (default), a random key is used and a WARN is logged instead.
var ErrKeyMissing = errors.New("secrets: AETHER_SECRET_KEY not set")

// keyLen is the AES-256 key length in bytes.
const keyLen = 32

// nonceLen is the GCM nonce length (standard 12 bytes).
const nonceLen = 12

// SecretStore encrypts/decrypts short strings using AES-256-GCM. The key is
// held in memory for the process lifetime; it is never logged.
type SecretStore struct {
	key []byte
}

// NewSecretStore builds a SecretStore from AETHER_SECRET_KEY (base64). If the
// env var is unset and allowRandomFallback is true, a random key is generated
// and a WARN is logged. If unset and allowRandomFallback is false, returns
// ErrKeyMissing (use this in production startup to refuse to boot without a
// pinned key).
func NewSecretStore(logger *zap.Logger, allowRandomFallback bool) (*SecretStore, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	raw := os.Getenv(envSecretKey)
	if raw == "" {
		if !allowRandomFallback {
			return nil, ErrKeyMissing
		}
		// Dev fallback: random key. Survives only this process — previously
		// encrypted blobs become unreadable after restart.
		randKey := make([]byte, keyLen)
		if _, err := rand.Read(randKey); err != nil {
			return nil, fmt.Errorf("secrets: generate fallback key: %w", err)
		}
		logger.Warn("secrets: AETHER_SECRET_KEY not set — using random fallback key; " +
			"previously encrypted credentials are now unreadable. Set AETHER_SECRET_KEY " +
			"(base64 of 32 random bytes) in production.")
		return &SecretStore{key: randKey}, nil
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("secrets: AETHER_SECRET_KEY is not valid base64: %w", err)
	}
	if len(key) != keyLen {
		return nil, fmt.Errorf("secrets: AETHER_SECRET_KEY must decode to %d bytes (got %d)", keyLen, len(key))
	}
	return &SecretStore{key: key}, nil
}

// Encrypt encrypts plain with AES-256-GCM using a fresh random nonce and the
// provided additional authenticated data (aad). The blob format is:
//
//	base64( nonce(12B) || ciphertext_with_tag )
//
// The aad is NOT included in the blob — it must be supplied verbatim on
// Decrypt. Mismatched aad causes Decrypt to fail (GCM tag verification).
func (s *SecretStore) Encrypt(plain, aad string) (string, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", fmt.Errorf("secrets: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("secrets: new gcm: %w", err)
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secrets: read nonce: %w", err)
	}
	// Seal appends ciphertext+tag to nonce; output = nonce || ciphertext+tag.
	out := gcm.Seal(nonce, nonce, []byte(plain), []byte(aad))
	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt reverses Encrypt. Returns an error if the blob is malformed, the
// key is wrong, or the aad does not match the one used at encryption time.
// The error does not reveal which check failed (constant-time-ish: GCM verify
// is the dominant signal).
func (s *SecretStore) Decrypt(blob, aad string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", fmt.Errorf("secrets: blob base64: %w", err)
	}
	if len(raw) < nonceLen {
		return "", errors.New("secrets: blob too short")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", fmt.Errorf("secrets: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("secrets: new gcm: %w", err)
	}
	nonce := raw[:nonceLen]
	ct := raw[nonceLen:]
	plain, err := gcm.Open(nil, nonce, ct, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("secrets: gcm open (wrong key/aad/tampered): %w", err)
	}
	return string(plain), nil
}

// ZeroBytes overwrites a byte slice with zeros. Use via defer after copying a
// decrypted secret into its consumer, to minimize the plaintext residence
// time in memory. Go does not guarantee the GC will not have copied the
// slice, but this is the standard best-effort hygiene.
//
// Example:
//
//	res, _ := repo.Resolve(ctx, id)
//	defer secrets.ZeroBytes([]byte(res.Secret))
func ZeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// MakeAAD returns the canonical AAD string for a credentials row. Bind to
// (kind, name) so a leaked blob cannot be replayed against a row with a
// different name.
func MakeAAD(kind, name string) string {
	return kind + "|" + name
}
