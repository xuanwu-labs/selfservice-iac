// Package git defines the GitProvider adapter interface (D7).
//
// The registry module (03) uses this to clone module source repos for
// contract extraction. The default implementation is a noop stub; a
// real go-git implementation lives in gogit.go.
//
// W5 (doc 06 §4a Path A): Clone takes an explicit *CloneAuth so credential
// plaintext is injected per-call rather than via the global GIT_TOKEN env
// (which was race-prone under concurrent registration). A nil *CloneAuth
// means "public repo" / anonymous HTTPS.
package git

import (
	"context"
	"fmt"
)

// CloneAuth carries the plaintext credential for a single Clone call. The
// caller (CredentialResolver) is responsible for zeroing the slices after
// use. nil CloneAuth = anonymous clone (public repo).
type CloneAuth struct {
	Username string  // HTTPS BasicAuth username (e.g. "oauth2" for GitHub/Gitea tokens)
	Password string  // HTTPS BasicAuth password (the token itself) — or app password
	SSHKey   []byte  // optional PEM-encoded private key for SSH URLs
}

// GitProvider abstracts git operations so the platform can swap
// implementations (go-git, shell git, mocked for tests).
type GitProvider interface {
	// Clone fetches a remote repo at the given ref into dest. auth is nil for
	// public repos; non-nil for private repos (HTTPS via BasicAuth, SSH via
	// SSHKey).
	Clone(ctx context.Context, url, ref, dest string, auth *CloneAuth) error
	// Fetch updates the local clone at dir with the latest remote refs.
	Fetch(ctx context.Context, dir string) error
	// CommitSHA returns the resolved commit SHA for the current HEAD of dir.
	CommitSHA(ctx context.Context, dir string) (string, error)
	// ListRefs lists the remote's branch and tag names WITHOUT cloning
	// (in-memory ls-remote). Feeds the registration form's version picker.
	ListRefs(ctx context.Context, url string, auth *CloneAuth) (branches []string, tags []string, err error)
}

// NoopGit is the default stub. It fails loud to surface unconfigured adapters
// at runtime rather than silently degrading.
type NoopGit struct{}

// Clone returns a structured error indicating the adapter is not configured.
func (NoopGit) Clone(_ context.Context, _, _, _ string, _ *CloneAuth) error {
	return fmt.Errorf("git adapter not configured: set adapters.git.impl in config")
}

// Fetch returns a structured error indicating the adapter is not configured.
func (NoopGit) Fetch(_ context.Context, _ string) error {
	return fmt.Errorf("git adapter not configured: set adapters.git.impl in config")
}

// CommitSHA returns a structured error indicating the adapter is not configured.
func (NoopGit) CommitSHA(_ context.Context, _ string) (string, error) {
	return "", fmt.Errorf("git adapter not configured: set adapters.git.impl in config")
}

func (NoopGit) ListRefs(ctx context.Context, url string, auth *CloneAuth) ([]string, []string, error) {
	return nil, nil, fmt.Errorf("git ListRefs: noop provider not configured")
}
