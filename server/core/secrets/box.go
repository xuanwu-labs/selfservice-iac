// Package secrets: box.go — the sealed box for request form values (D51).
//
// Sensitive variable values submitted with a request are stored in
// requests.form_values_json as SEALED strings ("secbox:v1:<base64>") instead
// of plaintext. The sealed value is an AES-256-GCM blob produced by the same
// SecretStore used for cloud credentials (platform master key from
// AETHER_SECRET_KEY), with additional authenticated data binding the ciphertext
// to its variable name: a sealed value cannot be replayed into a different
// variable's slot, and ciphertext tampering fails GCM verification.
//
// The runner (step 2 wiring) calls Open with the variable name to recover the
// plaintext just before spawning terraform; the plaintext never reaches the
// database or the generated HCL.
package secrets

import (
	"errors"
	"fmt"
	"strings"
)

// SealedPrefix marks a sealed request variable value (versioned envelope).
// Version 1 = AES-256-GCM via SecretStore, AAD = MakeAAD("request-var", varName).
const SealedPrefix = "secbox:v1:"

// ScrubbedPlaceholder is what migration 025 wrote over the plaintext value
// of sensitive request variables stored before sealing existed. The
// migration (both copies), the API and the unsealing step agree on this
// spelling; a test checks the SQL against this constant.
const ScrubbedPlaceholder = "<scrubbed>"

// requestVarAADKind is the AAD kind binding sealed values to request
// variables. Distinct from the credentials-table kinds ("git", "state", ...)
// so a sealed form value cannot decrypt as a credential blob or vice versa.
const requestVarAADKind = "request-var"

// ErrNotSealed is returned by Box.Open when the input does not carry the
// sealed envelope prefix.
var ErrNotSealed = errors.New("secrets: value is not a sealed box value")

// Box seals and opens sensitive request-variable values on top of the shared
// SecretStore. It holds no per-variable state: the variable name travels
// through the method arguments so it can double as the GCM AAD.
type Box struct {
	store *SecretStore
}

// NewBox returns a Box that seals values with the given SecretStore (the
// platform master key).
func NewBox(store *SecretStore) *Box {
	return &Box{store: store}
}

// Seal encrypts plaintext for the given variable name and returns the
// versioned sealed string ("secbox:v1:..."). Two calls with the same input
// produce different ciphertexts (random nonce) but both decrypt to plaintext.
func (b *Box) Seal(varName, plaintext string) (string, error) {
	blob, err := b.store.Encrypt(plaintext, MakeAAD(requestVarAADKind, varName))
	if err != nil {
		return "", fmt.Errorf("secrets: seal var %q: %w", varName, err)
	}
	return SealedPrefix + blob, nil
}

// Open reverses Seal. The variable name MUST match the one used at Seal time
// (GCM AAD binding), and the key must be the same platform master key.
// Returns ErrNotSealed for values without the envelope prefix.
func (b *Box) Open(varName, sealed string) (string, error) {
	if !IsSealed(sealed) {
		return "", ErrNotSealed
	}
	plain, err := b.store.Decrypt(strings.TrimPrefix(sealed, SealedPrefix), MakeAAD(requestVarAADKind, varName))
	if err != nil {
		return "", fmt.Errorf("secrets: open var %q: %w", varName, err)
	}
	return plain, nil
}

// IsSealed reports whether s carries the sealed envelope prefix. It is a
// prefix check ONLY — it does not validate the ciphertext; a garbage string
// with the prefix passes IsSealed and fails at Open time.
func IsSealed(s string) bool {
	return strings.HasPrefix(s, SealedPrefix)
}
