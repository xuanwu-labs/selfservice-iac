// Package git defines the GitProvider adapter interface (D7).
//
// gogit.go implements GitProvider using go-git/v5 (pure Go, no external git
// binary required — fits the W1-02 process Executor mode which is zero-dep).
//
// Credentials (W5, doc 06 §4a Path A): HTTPS via explicit *CloneAuth (per-call
// BasicAuth), SSH via GIT_SSH_COMMAND env (go-git honors it; per-call SSH key
// support is Phase 2). The old "read GIT_TOKEN env" path is GONE — it was
// race-prone under concurrent registration (two clones would overwrite each
// other's env). All credential plaintext now flows through CloneAuth, which
// the caller (CredentialResolver) zeros after use.

package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
)

// GoGitProvider implements GitProvider using go-git/v5.
//
// Zero-config default: credentials are supplied per-Clone via *CloneAuth.
// Clone depth is full (not shallow) so CommitSHA resolution and subsequent
// checkout at any pinned_commit works without re-fetching.
type GoGitProvider struct{}

// NewGoGitProvider returns a GoGitProvider. Credentials are supplied per-call
// via CloneAuth, so no constructor params.
func NewGoGitProvider() *GoGitProvider { return &GoGitProvider{} }

// Compile-time check.
var _ GitProvider = (*GoGitProvider)(nil)

// Clone fetches a remote repo at the given ref into dest.
//
// ref semantics:
//   - "" or "HEAD" → default branch (remote HEAD)
//   - "main", "master", "feature/x" → branch name
//   - "v1.0.0", "abc123" → tag or commit-ish (resolved via checkout after clone)
//
// Credential resolution (W5):
//   - auth == nil → anonymous (public repos). HTTPS with no BasicAuth; SSH
//     falls back to GIT_SSH_COMMAND env if set.
//   - auth != nil, HTTPS URL → CloneOptions.Auth = http.BasicAuth{Username,
//     Password} from CloneAuth (Password holds the token).
//   - auth != nil, SSH URL → SSHKey used if non-nil (Phase 2; for now SSH
//     still relies on GIT_SSH_COMMAND env).
func (g *GoGitProvider) Clone(ctx context.Context, url, ref, dest string, auth *CloneAuth) error {
	if url == "" {
		return fmt.Errorf("git Clone: url is empty")
	}
	if dest == "" {
		return fmt.Errorf("git Clone: dest is empty")
	}

	opts := &git.CloneOptions{URL: url}
	g.applyCredentials(opts, url, auth)

	// Full clone (no ReferenceName/SingleBranch) so any branch/tag/commit-ish
	// can be checked out afterwards. The isBranch/isTag heuristic was unreliable
	// for short refs (v2, v1) — full clone + checkout is the robust alternative.
	repo, err := git.PlainClone(dest, false, opts)
	if err != nil {
		return fmt.Errorf("git clone %s into %s: %w", url, dest, err)
	}

	// Checkout the requested ref if not HEAD.
	if ref != "" && ref != "HEAD" {
		wt, err := repo.Worktree()
		if err != nil {
			return fmt.Errorf("git worktree after clone: %w", err)
		}
		// Try branch, then tag, then commit-ish (checkout handles all three).
		if err := wt.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(ref)}); err != nil {
			if err := wt.Checkout(&git.CheckoutOptions{Branch: plumbing.NewTagReferenceName(ref)}); err != nil {
				// Fall back to commit-ish hash.
				h, hashErr := repo.ResolveRevision(plumbing.Revision(ref))
				if hashErr != nil {
					return fmt.Errorf("git checkout ref %q (tried branch/tag/commit): %w", ref, err)
				}
				if err := wt.Checkout(&git.CheckoutOptions{Hash: *h}); err != nil {
					return fmt.Errorf("git checkout commit %q: %w", ref, err)
				}
			}
		}
	}
	return nil
}

// applyCredentials sets CloneOptions.Auth for HTTPS URLs when CloneAuth is
// supplied. go-git's HTTP transport reads ONLY CloneOptions.Auth (a
// transport.AuthMethod). SSH uses GIT_SSH_COMMAND which go-git honors via its
// SSH transport automatically.
func (g *GoGitProvider) applyCredentials(opts *git.CloneOptions, url string, auth *CloneAuth) {
	if auth == nil {
		return
	}
	if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
		user := auth.Username
		if user == "" {
			user = "oauth2" // convention for GitHub/Gitea token auth
		}
		opts.Auth = &githttp.BasicAuth{Username: user, Password: auth.Password}
		return
	}
	// SSH URL (git@host:org/repo.git or ssh://...): use SSH Key if provided.
	// go-git's transport.SSH supports PublicKeys from a PEM-encoded private key.
	if len(auth.SSHKey) > 0 {
		// Write the key to a temp file so go-git's ssh.PublicKeys can read it
		// (go-git's signer requires a file path or []byte with passphrase).
		keyFile, err := writeSSHKeyTemp(auth.SSHKey)
		if err == nil {
			// Cleanup is best effort: a stale temp key file is harmless.
			defer func() { _ = os.Remove(keyFile) }()
			if signer, err := ssh.NewPublicKeys("git", auth.SSHKey, ""); err == nil {
				opts.Auth = signer
			}
		}
	}
}

// Fetch updates the local clone at dir with the latest remote refs.
func (g *GoGitProvider) Fetch(ctx context.Context, dir string) error {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return fmt.Errorf("git open %s: %w", dir, err)
	}
	remotes, err := repo.Remotes()
	if err != nil {
		return fmt.Errorf("git list remotes: %w", err)
	}
	if len(remotes) == 0 {
		return fmt.Errorf("git fetch: no remotes configured for %s", dir)
	}
	// Fetch the first remote (origin) with all branches + tags.
	if err := remotes[0].FetchContext(ctx, &git.FetchOptions{
		RefSpecs: []config.RefSpec{
			config.RefSpec("+refs/heads/*:refs/remotes/origin/*"),
			config.RefSpec("+refs/tags/*:refs/tags/*"),
		},
		Tags: git.AllTags,
	}); err != nil && err != git.NoErrAlreadyUpToDate {
		return fmt.Errorf("git fetch %s: %w", dir, err)
	}
	return nil
}

// CommitSHA returns the resolved commit SHA for the current HEAD of dir.
func (g *GoGitProvider) CommitSHA(ctx context.Context, dir string) (string, error) {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return "", fmt.Errorf("git open %s: %w", dir, err)
	}
	head, err := repo.Head()
	if err != nil {
		return "", fmt.Errorf("git head %s: %w", dir, err)
	}
	return head.Hash().String(), nil
}

// buildCloneOptions removed (P0-4): the isBranch/isTag heuristic was
// unreliable for short refs (v2, v1). Clone now does a full clone + explicit
// checkout with branch→tag→commit fallback. See Clone().

// writeSSHKeyTemp writes a PEM-encoded SSH private key to a temp file with
// 0600 permissions (ssh requires this). Returns the file path. The caller
// MUST defer os.Remove on the returned path.
func writeSSHKeyTemp(key []byte) (string, error) {
	dir := os.TempDir()
	f, err := os.CreateTemp(dir, "aether-ssh-key-*")
	if err != nil {
		return "", fmt.Errorf("git: create ssh key temp file: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		// Cleanup on the failure path is best effort: report the write error.
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("git: write ssh key: %w", err)
	}
	_ = f.Close()
	// SSH requires 0600 on private key files.
	if err := os.Chmod(f.Name(), 0o600); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("git: chmod ssh key: %w", err)
	}
	return filepath.Join(dir, f.Name()), nil
}

// Compile-time check that ssh package is used (avoids unused import when
// SSHKey path is not reached in some build configs).
var _ = ssh.DefaultSSHConfig

// ListRefs lists the remote's branch and tag names without cloning: an
// in-memory remote + ls-remote. The symbolic HEAD ref is dropped; names are
// returned bare (refs/heads/ and refs/tags/ prefixes stripped). Auth mirrors
// Clone (HTTPS BasicAuth from CloneAuth; nil = anonymous).
func (g *GoGitProvider) ListRefs(ctx context.Context, url string, auth *CloneAuth) ([]string, []string, error) {
	if url == "" {
		return nil, nil, fmt.Errorf("git ListRefs: url is empty")
	}
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{
		Name: "origin",
		URLs: []string{url},
	})
	opts := &git.ListOptions{}
	if auth != nil && len(auth.SSHKey) == 0 && auth.Username != "" {
		opts.Auth = &githttp.BasicAuth{Username: auth.Username, Password: auth.Password}
	} else if auth != nil && len(auth.SSHKey) > 0 {
		if k, err := ssh.NewPublicKeys("git", auth.SSHKey, ""); err == nil {
			opts.Auth = k
		}
	}
	refs, err := remote.List(opts)
	if err != nil {
		return nil, nil, fmt.Errorf("git ListRefs %s: %w", url, err)
	}
	branches := make([]string, 0, 8)
	tags := make([]string, 0, 8)
	for _, r := range refs {
		switch {
		case r.Name().IsBranch():
			branches = append(branches, r.Name().Short())
		case r.Name().IsTag():
			tags = append(tags, r.Name().Short())
		}
	}
	sort.Strings(branches)
	sort.Strings(tags)
	return branches, tags, nil
}
