package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// newTestBox returns a Box bound to a SecretStore built from a fresh pinned
// key (independent of the host environment).
func newTestBox(t *testing.T) *Box {
	t.Helper()
	withPinnedKey(t)
	s, err := NewSecretStore(zap.NewNop(), false)
	if err != nil {
		t.Fatalf("NewSecretStore: %v", err)
	}
	return NewBox(s)
}

// secondBoxWithDifferentKey builds a Box whose store uses a DIFFERENT key —
// used to prove sealed values do not decrypt under the wrong key.
func secondBoxWithDifferentKey(t *testing.T) *Box {
	t.Helper()
	key := make([]byte, keyLen)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	prev, hadPrev := os.LookupEnv(envSecretKey)
	os.Setenv(envSecretKey, base64.StdEncoding.EncodeToString(key))
	t.Cleanup(func() {
		if hadPrev {
			os.Setenv(envSecretKey, prev)
		} else {
			os.Unsetenv(envSecretKey)
		}
	})
	s, err := NewSecretStore(zap.NewNop(), false)
	if err != nil {
		t.Fatalf("NewSecretStore: %v", err)
	}
	return NewBox(s)
}

func TestBoxSealOpenRoundTrip(t *testing.T) {
	box := newTestBox(t)
	cases := []struct {
		name    string
		varName string
		plain   string
	}{
		{"ecs password", "password", "Passw0rd!-fake-值"},
		{"empty value", "password", ""},
		{"unicode", "token", "秘密-🔑-not-a-real-secret"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			sealed, err := box.Seal(c.varName, c.plain)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			if !IsSealed(sealed) {
				t.Fatalf("Seal output %q does not carry the sealed prefix", sealed)
			}
			if sealed == c.plain {
				t.Fatal("Seal returned the plaintext verbatim")
			}
			got, err := box.Open(c.varName, sealed)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if got != c.plain {
				t.Errorf("round-trip mismatch: got %q want %q", got, c.plain)
			}
		})
	}
}

func TestBoxSealedPrefix(t *testing.T) {
	box := newTestBox(t)
	sealed, err := box.Seal("password", "fake")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if !strings.HasPrefix(sealed, "secbox:v1:") {
		t.Fatalf("sealed value %q must start with secbox:v1:", sealed)
	}
	// Prefix check ONLY — a garbage string with the prefix is "sealed" but
	// will fail at Open time; anything else is not sealed.
	if !IsSealed("secbox:v1:not-even-base64") {
		t.Error("IsSealed must be a prefix check only")
	}
	for _, s := range []string{"", "plain", "secbox:v2:xyz", "secbox:v1"} {
		if IsSealed(s) {
			t.Errorf("IsSealed(%q) = true, want false", s)
		}
	}
}

func TestBoxTamperedSealedValueFails(t *testing.T) {
	box := newTestBox(t)
	sealed, err := box.Seal("password", "fake-secret")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Strip the prefix, flip the last base64 char, put it back — the GCM tag
	// must fail verification.
	body := strings.TrimPrefix(sealed, "secbox:v1:")
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		t.Fatalf("sealed body is not base64: %v", err)
	}
	raw[len(raw)-1] ^= 0xff
	tampered := "secbox:v1:" + base64.StdEncoding.EncodeToString(raw)
	if _, err := box.Open("password", tampered); err == nil {
		t.Fatal("Open of tampered sealed value succeeded — integrity broken")
	}
}

func TestBoxVarNameBinding(t *testing.T) {
	box := newTestBox(t)
	sealed, err := box.Seal("password", "fake-secret")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// Reopening under a DIFFERENT variable name must fail: the AAD binds the
	// ciphertext to its variable, so a value cannot be transplanted into
	// another variable's slot.
	if _, err := box.Open("private_key", sealed); err == nil {
		t.Fatal("Open with mismatched variable name succeeded — AAD binding broken")
	}
}

func TestBoxWrongKeyFails(t *testing.T) {
	box := newTestBox(t)
	sealed, err := box.Seal("password", "fake-secret")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	other := secondBoxWithDifferentKey(t)
	if _, err := other.Open("password", sealed); err == nil {
		t.Fatal("Open under a different key succeeded")
	}
}

func TestBoxOpenRejectsUnsealedInput(t *testing.T) {
	box := newTestBox(t)
	if _, err := box.Open("password", "plaintext-not-sealed"); err == nil {
		t.Fatal("Open of a value without the sealed prefix must fail")
	}
	if _, err := box.Open("password", ""); err == nil {
		t.Fatal("Open of an empty string must fail")
	}
}
