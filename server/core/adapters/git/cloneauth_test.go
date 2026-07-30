package git

import (
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApplyCredentials verifies the W5 credential injection path (doc 06 §4a)
// produces the right CloneOptions.Auth for each (URL scheme, CloneAuth) combo.
func TestApplyCredentials(t *testing.T) {
	g := &GoGitProvider{}

	t.Run("nil auth leaves opts untouched", func(t *testing.T) {
		opts := &git.CloneOptions{}
		g.applyCredentials(opts, "https://example.com/x.git", nil)
		assert.Nil(t, opts.Auth, "nil CloneAuth → no Auth on CloneOptions")
	})

	t.Run("https + auth sets BasicAuth with default username", func(t *testing.T) {
		opts := &git.CloneOptions{}
		auth := &CloneAuth{Password: "ghp_token"}
		g.applyCredentials(opts, "https://example.com/x.git", auth)
		ba, ok := opts.Auth.(*http.BasicAuth)
		require.True(t, ok, "expected *http.BasicAuth")
		// Default username is "oauth2" (GitHub/Gitea token-auth convention).
		assert.Equal(t, "oauth2", ba.Username)
		assert.NotEmpty(t, ba.Password, "password must be set")
	})

	t.Run("https + auth with explicit username", func(t *testing.T) {
		opts := &git.CloneOptions{}
		auth := &CloneAuth{Username: "alice", Password: "secret"}
		g.applyCredentials(opts, "https://example.com/x.git", auth)
		ba, ok := opts.Auth.(*http.BasicAuth)
		require.True(t, ok)
		assert.Equal(t, "alice", ba.Username)
	})

	t.Run("ssh url does NOT set BasicAuth", func(t *testing.T) {
		opts := &git.CloneOptions{}
		auth := &CloneAuth{Username: "git", Password: "ignored-for-ssh"}
		g.applyCredentials(opts, "git@example.com:org/repo.git", auth)
		assert.Nil(t, opts.Auth, "SSH URLs do not use BasicAuth (Phase 2 wires SSHKey)")
	})

	t.Run("nil auth on https = public repo (no BasicAuth)", func(t *testing.T) {
		opts := &git.CloneOptions{}
		g.applyCredentials(opts, "https://example.com/x.git", nil)
		assert.Nil(t, opts.Auth, "public repo: no Auth")
	})
}
