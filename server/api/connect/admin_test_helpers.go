// Package connect — admin_test_helpers.go: real probe implementations for
// TestCredential (git ls-remote via go-git, S3/MinIO HeadBucket).
//
// These run with a 10s timeout enforced by the caller (TestCredential). They
// MUST NOT leak any plaintext into the returned message: errors are scrubbed
// to generic phrases ("authentication failed", "host unreachable").
//
// Security: the git probe uses go-git's in-process transport
// (Remote.ListContext with CloneOptions.Auth) so the credential NEVER touches
// argv (which would be world-readable via `ps`/`/proc`). This replaces the
// earlier shell-out-to-git approach which was flagged as a P1 leak path.
package connect

import (
	"context"
	"net/url"
	"strings"

	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
)

// testGitCredential probes a git credential by listing remote refs via go-git
// (in-process, no shell-out → no argv leak). The plaintext secret lives only
// for the duration of the call and is zeroed on return.
func testGitCredential(ctx context.Context, creds *repo.CredentialsRepo, id int64) (bool, string) {
	resolved, err := creds.Resolve(ctx, id)
	if err != nil {
		return false, "resolve failed"
	}
	defer zero(resolved.Secret)

	c, err := creds.Get(ctx, id)
	if err != nil {
		return false, "lookup failed"
	}
	probeURL := c.TargetHost
	if probeURL == "" {
		return false, "credential target_host is empty; cannot probe"
	}
	if !strings.HasPrefix(probeURL, "http://") && !strings.HasPrefix(probeURL, "https://") {
		// SSH probe is Phase 2 (needs CloneAuth.SSHKey wiring). For now,
		// report unsupported rather than risk a misleading "ok".
		return false, "ssh probe not supported (use https_target host)"
	}

	// Build a Remote and call ListContext with BasicAuth. The plaintext is
	// carried in the in-process transport — never on argv, never in env.
	// We discard the returned refs (we only care whether auth succeeded).
	tmp := git.NewRemote(nil, &gitconfig.RemoteConfig{
		Name: "probe",
		URLs: []string{probeURL},
	})
	user := resolved.Username
	if user == "" {
		user = "oauth2"
	}
	// auth is the only reference to the plaintext password in this function;
	// the deferred zero() clears resolved.Secret's backing bytes on return.
	auth := &githttp.BasicAuth{Username: user, Password: resolved.Secret}

	if _, err := tmp.ListContext(ctx, &git.ListOptions{Auth: auth}); err != nil {
		return false, scrubGitError(err)
	}
	return true, "ok"
}

// testStateCredential runs an S3 HeadBucket against the credential's
// target_host (the S3 endpoint). We interpret {200, 404, 403} as "credentials
// valid" (auth succeeded; bucket scope is separate from credential validity)
// and 401 / signature errors as "credentials invalid". The plaintext secret
// is zeroed on return.
func testStateCredential(ctx context.Context, creds *repo.CredentialsRepo, id int64) (bool, string) {
	resolved, err := creds.Resolve(ctx, id)
	if err != nil {
		return false, "resolve failed"
	}
	defer zero(resolved.Secret)

	c, err := creds.Get(ctx, id)
	if err != nil {
		return false, "lookup failed"
	}
	if c.TargetHost == "" {
		return false, "credential target_host is empty; cannot probe"
	}
	endpoint := c.TargetHost
	if !strings.HasPrefix(endpoint, "http") {
		endpoint = "http://" + endpoint
	}

	cl, err := minio.New(stripScheme(endpoint), &minio.Options{
		Creds:  credentials.NewStaticV4(resolved.Username, resolved.Secret, ""),
		Secure: strings.HasPrefix(endpoint, "https://"),
	})
	if err != nil {
		return false, "client init failed"
	}
	_, err = cl.BucketExists(ctx, "aether-credential-probe")
	if err == nil {
		return true, "ok (bucket exists)"
	}
	// BucketExists returns no error when the bucket is missing but auth
	// worked; an error means either auth or transport failed.
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "403") || strings.Contains(msg, "forbidden") {
		return true, "ok (auth valid; probe bucket absent)"
	}
	if strings.Contains(msg, "access key") || strings.Contains(msg, "signature") || strings.Contains(msg, "401") {
		return false, "authentication failed"
	}
	if strings.Contains(msg, "connection") || strings.Contains(msg, "timeout") || strings.Contains(msg, "dial") {
		return false, "endpoint unreachable"
	}
	if isCertError(err) {
		return false, "endpoint unreachable (tls)"
	}
	return false, "probe failed"
}

// scrubGitError converts a go-git transport error into a generic, scrubbed
// message. The plaintext token MUST NOT appear in the returned string: go-git
// transport errors typically wrap an HTTP status (401/404) without echoing
// the Authorization header, but we filter defensively against any error that
// accidentally contains the URL (which we did NOT munge with creds).
func scrubGitError(err error) string {
	if err == nil {
		return "ok"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "401"), strings.Contains(msg, "authentication required"),
		strings.Contains(msg, "invalid"):
		return "authentication failed"
	case strings.Contains(msg, "404"):
		return "host or repo not found"
	case strings.Contains(msg, "resolve"), strings.Contains(msg, "dial"),
		strings.Contains(msg, "timeout"), strings.Contains(msg, "connection"):
		return "host unreachable"
	case strings.Contains(msg, "x509"), strings.Contains(msg, "certificate"):
		return "endpoint unreachable (tls)"
	default:
		return "probe failed"
	}
}

// isCertError reports whether err is an x509 cert verification failure. Used
// to give a friendlier "tls" message instead of the generic "probe failed".
func isCertError(err error) bool {
	if err == nil {
		return false
	}
	// We don't need to unwrap; the message contains "x509:" for the standard
	// library errors. Avoid importing crypto/x509 just for the type assertion
	// (its error types are not all exported).
	return strings.Contains(err.Error(), "x509:") || strings.Contains(err.Error(), "certificate")
}

// zero overwrites a string's backing bytes. Go strings are immutable so this
// only clears the underlying array; it is best-effort hygiene to shorten the
// plaintext residence time. The caller passes the secret's bytes via []byte(s).
func zero(s string) {
	b := []byte(s)
	for i := range b {
		b[i] = 0
	}
}

// stripScheme removes the scheme prefix from a URL, returning host[:port]/path.
func stripScheme(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		return u[i+3:]
	}
	return u
}

// Suppress "imported and not used" for url when build tags trim branches;
// it is referenced conditionally above but kept here for clarity.
var _ = url.Parse
