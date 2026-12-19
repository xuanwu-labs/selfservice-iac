// admin_statebackend_test.go: pins the SaveStateBackend UPDATE-path contract.
//
// Regression: the UPDATE branch shadowed `err` (`id, err := ...` declared a
// new inner err), so Scan errors were discarded — a nonexistent-id update
// committed the "clear all defaults" side effect and silently succeeded,
// leaving the platform with ZERO default backends (codegen then renders an
// empty backend). See review W13 finding B3.
package connect

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	adminv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/admin"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

func newAdminHandlerForBackendTest(t *testing.T) *AdminHandler {
	t.Helper()
	pool := db.New(t)
	// SaveStateBackend mints ids with snowflake.
	if err := utils.Init(0, 0); err != nil {
		t.Fatalf("snowflake init: %v", err)
	}
	return NewAdminHandler(pool, nil, nil, nil)
}

func saveBackend(t *testing.T, h *AdminHandler, in *adminv1.SaveStateBackendRequest) error {
	t.Helper()
	_, err := h.SaveStateBackend(context.Background(), connect.NewRequest(in))
	return err
}

// Updating an existing backend (keeping it default) must succeed and leave
// exactly one default row with the new values.
func TestSaveStateBackend_UpdateExisting(t *testing.T) {
	h := newAdminHandlerForBackendTest(t)
	ctx := context.Background()

	created := mustSaveBackend(t, h, &adminv1.SaveStateBackendRequest{
		Name: "minio", Kind: "s3", Bucket: "b1", Region: "r", IsDefault: true, Encrypt: true,
	})

	err := saveBackend(t, h, &adminv1.SaveStateBackendRequest{
		Id: created, Name: "minio", Kind: "s3", Bucket: "b2", Region: "r2", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("update existing backend failed: %v", err)
	}

	var bucket string
	var defaults int
	_ = h.pool.QueryRow(ctx, `SELECT bucket FROM state_backends WHERE id = $1`, created).Scan(&bucket)
	if bucket != "b2" {
		t.Errorf("update did not persist: bucket=%q want b2", bucket)
	}
	_ = h.pool.QueryRow(ctx, `SELECT count(*) FROM state_backends WHERE is_default`).Scan(&defaults)
	if defaults != 1 {
		t.Errorf("defaults after update = %d, want 1", defaults)
	}
}

// Updating a NONEXISTENT id must (a) return an error and (b) roll back the
// "clear all defaults" side effect — the pre-existing default must survive.
// This is the exact regression: shadowed err made this commit silently.
func TestSaveStateBackend_UpdateNonexistentPreservesDefaults(t *testing.T) {
	h := newAdminHandlerForBackendTest(t)
	ctx := context.Background()

	mustSaveBackend(t, h, &adminv1.SaveStateBackendRequest{
		Name: "keepme", Kind: "local", Bucket: "k", IsDefault: true,
	})

	err := saveBackend(t, h, &adminv1.SaveStateBackendRequest{
		Id: "999999999999", Name: "ghost", Kind: "s3", Bucket: "g", IsDefault: true,
	})
	if err == nil {
		t.Fatal("updating a nonexistent backend must fail, got nil")
	}

	var defaults int
	_ = h.pool.QueryRow(ctx, `SELECT count(*) FROM state_backends WHERE is_default`).Scan(&defaults)
	if defaults != 1 {
		t.Fatalf("nonexistent-id update wiped defaults (got %d, want 1) — the clearing UPDATE was not rolled back", defaults)
	}
}

// FK violation (bad credential_id) must surface as an error, not as the
// opaque "commit unexpectedly resulted in rollback".
func TestSaveStateBackend_BadCredentialReturnsError(t *testing.T) {
	h := newAdminHandlerForBackendTest(t)

	err := saveBackend(t, h, &adminv1.SaveStateBackendRequest{
		Name: "badcred", Kind: "s3", Bucket: "b", IsDefault: false,
		AccessStyle: "aksk", CredentialId: "123456789",
	})
	if err == nil {
		t.Fatal("bad credential_id must fail")
	}
}

// An omitted access_style means oidc, and oidc must not carry a credential.
// The default used to be applied after validation, so this combination was
// accepted and stored as oidc WITH the credential, against the contract the
// handler documents.
func TestSaveStateBackend_OmittedAccessStyleWithCredentialIsRejected(t *testing.T) {
	h := newAdminHandlerForBackendTest(t)
	ctx := context.Background()

	err := saveBackend(t, h, &adminv1.SaveStateBackendRequest{
		Name: "creds-without-style", Kind: "s3", Bucket: "b", CredentialId: "123",
	})
	if err == nil {
		t.Fatal("an omitted access_style with a credential_id must be rejected, got nil")
	}
	if code := connect.CodeOf(err); code != connect.CodeInvalidArgument {
		t.Errorf("want invalid_argument, got %v (%v)", code, err)
	}
	var rows int
	_ = h.pool.QueryRow(ctx, `SELECT count(*) FROM state_backends WHERE name = $1`, "creds-without-style").Scan(&rows)
	if rows != 0 {
		t.Errorf("no row may be stored for a rejected request, found %d", rows)
	}
}

// An omitted access_style without a credential is stored as oidc, the
// column's documented default.
func TestSaveStateBackend_OmittedAccessStyleDefaultsToOidc(t *testing.T) {
	h := newAdminHandlerForBackendTest(t)
	ctx := context.Background()

	id := mustSaveBackend(t, h, &adminv1.SaveStateBackendRequest{Name: "implicit-oidc", Kind: "s3", Bucket: "b"})

	var style string
	if err := h.pool.QueryRow(ctx, `SELECT access_style FROM state_backends WHERE id = $1`, id).Scan(&style); err != nil {
		t.Fatalf("read stored backend: %v", err)
	}
	if style != "oidc" {
		t.Errorf("access_style = %q, want oidc", style)
	}
}

func mustSaveBackend(t *testing.T, h *AdminHandler, in *adminv1.SaveStateBackendRequest) string {
	t.Helper()
	resp, err := h.SaveStateBackend(context.Background(), connect.NewRequest(in))
	if err != nil {
		t.Fatalf("save backend %q: %v", in.Name, err)
	}
	return resp.Msg.StateBackend.Id
}
