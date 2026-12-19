package connect

// admin_category_test.go pins that DeleteCatalogCategory fails closed: a
// category is deleted only after its reference count could be read. Requires
// Docker (DOCKER_HOST); skipped in -short mode.

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	adminv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/admin"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

func TestDeleteCatalogCategory_CountFailureFailsClosed(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping DB-dependent test in -short mode (needs Docker via DOCKER_HOST)")
	}
	ctx := context.Background()
	pool := db.New(t)
	h := NewAdminHandler(pool, nil, nil, nil)

	_, err := pool.Exec(ctx, `INSERT INTO catalog_categories (logical_id, current_display_name) VALUES ('fail-closed-cat', 'Fail closed')`)
	require.NoError(t, err)
	// The reference count reads catalog_items. Taking that read away from the
	// connection leaves the delete itself allowed: exactly the situation in
	// which the handler used to skip the check.
	_, err = pool.Exec(ctx, `REVOKE SELECT ON catalog_items FROM CURRENT_USER`)
	require.NoError(t, err)

	_, err = h.DeleteCatalogCategory(ctx, connect.NewRequest(&adminv1.DeleteCatalogCategoryRequest{LogicalId: "fail-closed-cat"}))
	require.Error(t, err, "an unreadable reference count must refuse the delete")
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))

	var left int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM catalog_categories WHERE logical_id = 'fail-closed-cat'`).Scan(&left))
	assert.Equal(t, 1, left, "the category must survive a refused delete")
}
