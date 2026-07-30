// Package repo — resolver.go: CredentialResolver turns a credential_id
// (from modules.git_credential_id / module_sources.credential_id /
// workspaces.credential_id) into a git.CloneAuth (or state AK/SK pair),
// decrypting on demand and updating last_used_at.
//
// Lives in data/repo (not core/secrets) to avoid an import cycle:
//   core/secrets   → (no deps on repo)
//   data/repo      → core/secrets (for SecretStore), core/adapters/git (for CloneAuth)
// This file composes both, so it must be in repo.
//
// The single injection point consumed by GitProvider.Clone and the state
// backend codegen path. Callers MUST defer-zero the returned plaintext
// (see secrets.ZeroBytes).
package repo

import (
	"context"
	"fmt"

	"github.com/xuanwu-labs/selfservice-iac/server/core/adapters/git"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
)

// CredentialResolver resolves credential IDs into plaintext auth material.
// Implementations MUST decrypt on demand and never cache plaintext.
type CredentialResolver interface {
	// ResolveGit returns a *git.CloneAuth for the given credential_id. Returns
	// (nil, nil) when id == 0 (public repo / no credential attached).
	ResolveGit(ctx context.Context, credentialID int64) (*git.CloneAuth, error)

	// ResolveState returns (accessKey, secretKey) for a state credential.
	// Returns ("", "", nil) when id == 0.
	ResolveState(ctx context.Context, credentialID int64) (accessKey, secretKey string, err error)
}

// LocalResolver is the production CredentialResolver. It composes a
// CredentialsRepo (for Resolve + TouchLastUsed) and is safe for concurrent use
// (each call hits the DB fresh; no shared mutable state).
type LocalResolver struct {
	creds *CredentialsRepo
}

// NewLocalResolver constructs a LocalResolver. creds MAY be nil — ResolveGit/
// ResolveState then treat any id as "no credential" (returns nil/empty). This
// keeps tests and minimal deployments that don't use the credential center
// working without forcing a DB.
func NewLocalResolver(creds *CredentialsRepo) *LocalResolver {
	return &LocalResolver{creds: creds}
}

// ResolveGit decrypts the credential and returns a CloneAuth. The caller MUST
// defer-zero the Password field:
//
//	auth, _ := r.ResolveGit(ctx, id)
//	if auth != nil { defer secrets.ZeroBytes([]byte(auth.Password)) }
func (r *LocalResolver) ResolveGit(ctx context.Context, credentialID int64) (*git.CloneAuth, error) {
	if credentialID == 0 || r.creds == nil {
		return nil, nil
	}
	resolved, err := r.creds.Resolve(ctx, credentialID)
	if err != nil {
		return nil, fmt.Errorf("resolve git credential %d: %w", credentialID, err)
	}
	// Best-effort: stamp last_used_at for rotation hints. Ignore error.
	_ = r.creds.TouchLastUsed(ctx, credentialID)
	return &git.CloneAuth{
		Username: resolved.Username,
		Password: resolved.Secret,
	}, nil
}

// ResolveState returns the AK/SK pair for a state credential. The caller MUST
// defer-zero secretKey.
func (r *LocalResolver) ResolveState(ctx context.Context, credentialID int64) (string, string, error) {
	if credentialID == 0 || r.creds == nil {
		return "", "", nil
	}
	resolved, err := r.creds.Resolve(ctx, credentialID)
	if err != nil {
		return "", "", fmt.Errorf("resolve state credential %d: %w", credentialID, err)
	}
	_ = r.creds.TouchLastUsed(ctx, credentialID)
	return resolved.Username, resolved.Secret, nil
}

// Compile-time check.
var _ CredentialResolver = (*LocalResolver)(nil)

// secretsZero is an alias so callers can `defer repo.secretsZero(...)` without
// importing the secrets package directly. Kept here for ergonomics.
func secretsZero(b []byte) { secrets.ZeroBytes(b) }