package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// withPinnedKey sets AETHER_SECRET_KEY to a fresh random 32-byte key for the
// duration of the test (t.Setenv restores the previous value on cleanup).
// This makes the tests deterministic and independent of the host environment.
func withPinnedKey(t *testing.T) {
	t.Helper()
	key := make([]byte, keyLen)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	t.Setenv(envSecretKey, base64.StdEncoding.EncodeToString(key))
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	withPinnedKey(t)
	s, err := NewSecretStore(zap.NewNop(), false)
	if err != nil {
		t.Fatalf("NewSecretStore: %v", err)
	}
	cases := []struct {
		name  string
		plain string
		aad   string
	}{
		{"empty", "", "git|foo"},
		{"short", "ghp_xxx", "git|foo"},
		{"long", strings.Repeat("a", 4096), "state|minio-default"},
		{"unicode", "秘密-🔑", "registry|private-registry"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			blob, err := s.Encrypt(c.plain, c.aad)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}
			got, err := s.Decrypt(blob, c.aad)
			if err != nil {
				t.Fatalf("Decrypt: %v", err)
			}
			if got != c.plain {
				t.Errorf("round-trip mismatch: got %q want %q", got, c.plain)
			}
		})
	}
}

func TestEncryptNonceRandomness(t *testing.T) {
	withPinnedKey(t)
	s, _ := NewSecretStore(zap.NewNop(), false)
	b1, _ := s.Encrypt("same", "git|x")
	b2, _ := s.Encrypt("same", "git|x")
	if b1 == b2 {
		t.Fatalf("two Encrypt calls of the same plaintext produced identical blobs — nonce is not random (replay risk)")
	}
	// Both must still decrypt to the same plaintext.
	if g, _ := s.Decrypt(b1, "git|x"); g != "same" {
		t.Errorf("b1 decrypt: %q", g)
	}
	if g, _ := s.Decrypt(b2, "git|x"); g != "same" {
		t.Errorf("b2 decrypt: %q", g)
	}
}

func TestDecryptTamperedCiphertextFails(t *testing.T) {
	withPinnedKey(t)
	s, _ := NewSecretStore(zap.NewNop(), false)
	blob, _ := s.Encrypt("secret", "git|foo")
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		t.Fatal(err)
	}
	// Flip the last byte (part of the GCM tag). Must fail verification.
	raw[len(raw)-1] ^= 0xff
	tampered := base64.StdEncoding.EncodeToString(raw)
	if _, err := s.Decrypt(tampered, "git|foo"); err == nil {
		t.Fatalf("Decrypt of tampered blob succeeded — GCM integrity broken")
	}
}

func TestDecryptAADMismatchFails(t *testing.T) {
	withPinnedKey(t)
	s, _ := NewSecretStore(zap.NewNop(), false)
	blob, _ := s.Encrypt("secret", "git|foo")
	// Try to replay with a different AAD — should fail. This is the
	// "clipboard leak" defense: a git-credential blob cannot be pasted into a
	// state-credential row and decrypt.
	if _, err := s.Decrypt(blob, "state|foo"); err == nil {
		t.Fatalf("Decrypt with mismatched AAD succeeded — cross-row replay possible")
	}
}

func TestDecryptWrongKeyFails(t *testing.T) {
	withPinnedKey(t)
	s1, _ := NewSecretStore(zap.NewNop(), false)
	blob, _ := s1.Encrypt("secret", "git|foo")

	// Generate a different key and build a second store.
	key2 := make([]byte, keyLen)
	rand.Read(key2)
	t.Setenv(envSecretKey, base64.StdEncoding.EncodeToString(key2))
	s2, err := NewSecretStore(zap.NewNop(), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Decrypt(blob, "git|foo"); err == nil {
		t.Fatalf("Decrypt with wrong key succeeded")
	}
}

func TestMissingKeyFallbackAllowed(t *testing.T) {
	// The store reads the key with os.Getenv, so an empty value behaves the
	// same as an unset one; t.Setenv("", ...) also restores the env on cleanup.
	t.Setenv(envSecretKey, "")
	s, err := NewSecretStore(zap.NewNop(), true)
	if err != nil {
		t.Fatalf("fallback expected to succeed, got %v", err)
	}
	blob, err := s.Encrypt("x", "git|y")
	if err != nil {
		t.Fatalf("Encrypt under fallback key: %v", err)
	}
	if _, err := s.Decrypt(blob, "git|y"); err != nil {
		t.Errorf("Decrypt under fallback key: %v", err)
	}
}

func TestMissingKeyFallbackDisallowed(t *testing.T) {
	// Empty behaves the same as unset for the Getenv-based lookup above.
	t.Setenv(envSecretKey, "")
	_, err := NewSecretStore(zap.NewNop(), false)
	if err != ErrKeyMissing {
		t.Fatalf("expected ErrKeyMissing, got %v", err)
	}
}

func TestBadKeyLength(t *testing.T) {
	t.Setenv(envSecretKey, base64.StdEncoding.EncodeToString([]byte("too-short")))
	_, err := NewSecretStore(zap.NewNop(), false)
	if err == nil {
		t.Fatalf("expected error for short key")
	}
}

func TestMakeAADFormat(t *testing.T) {
	if got := MakeAAD("git", "foo"); got != "git|foo" {
		t.Errorf("MakeAAD: got %q", got)
	}
}
