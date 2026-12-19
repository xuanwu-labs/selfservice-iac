// Package connect implements Connect-RPC handlers for Aether's business APIs.
//
// entitlement.go implements EntitlementService — the D23 server-side view of
// "which cloud accounts can THIS team request resources in". It replaces the
// request form's old admin-wide account list (listCloudAccounts) so the
// dropdown the user sees is the governed set, derived from team_cloud_grants.
package connect

import (
	"context"
	"strconv"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	cloudv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/cloud"
	cloudv1connect "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/cloud/cloudv1connect"
	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
)

// EntitlementHandler implements the EntitlementService Connect RPC.
type EntitlementHandler struct {
	cloudv1connect.UnimplementedEntitlementServiceHandler
	pool *pgxpool.Pool
}

// Compile-time check.
var _ cloudv1connect.EntitlementServiceHandler = (*EntitlementHandler)(nil)

// NewEntitlementHandler returns an EntitlementHandler. The pool is required.
func NewEntitlementHandler(pool *pgxpool.Pool) *EntitlementHandler {
	return &EntitlementHandler{pool: pool}
}

type requestableAccountRow struct {
	ID        int64  `db:"id"`
	Name      string `db:"name"`
	Status    string `db:"status"`
	AccountID string `db:"account_id"`
}

// ListRequestableCloudAccounts returns the cloud accounts the given team is
// entitled to request in: active grants (team_cloud_grants) joined to active
// cloud_accounts. Empty team_id or no grants → empty list (the frontend shows
// "当前团队无可用云账号" — honest governance, no silent fallback to all).
func (h *EntitlementHandler) ListRequestableCloudAccounts(
	ctx context.Context,
	req *connect.Request[cloudv1.ListRequestableCloudAccountsRequest],
) (*connect.Response[cloudv1.ListRequestableCloudAccountsResponse], error) {
	if h.pool == nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"entitlement handler has no db pool configured")
	}
	teamID, err := strconv.ParseInt(req.Msg.GetTeamId(), 10, 64)
	if err != nil || teamID <= 0 {
		return connect.NewResponse(&cloudv1.ListRequestableCloudAccountsResponse{}), nil
	}
	rows, err := h.pool.Query(ctx,
		`SELECT DISTINCT ca.id, ca.name, ca.status, COALESCE(ca.account_id, '') AS account_id
		 FROM team_cloud_grants g
		 JOIN cloud_accounts ca ON ca.id = g.cloud_account_id
		 WHERE g.team_id = $1 AND g.enabled = TRUE AND ca.status = 'active'
		 ORDER BY ca.name`, teamID)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list requestable cloud accounts: %v", err)
	}
	defer rows.Close()
	accts, err := pgx.CollectRows(rows, pgx.RowToStructByName[requestableAccountRow])
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"collect requestable cloud accounts: %v", err)
	}
	out := make([]*cloudv1.CloudAccount, 0, len(accts))
	for _, a := range accts {
		out = append(out, &cloudv1.CloudAccount{
			Id:        strconv.FormatInt(a.ID, 10),
			Name:      a.Name,
			Status:    commonv1.CloudAccountStatus_CLOUD_ACCOUNT_STATUS_ACTIVE,
			AccountId: a.AccountID,
		})
	}
	return connect.NewResponse(&cloudv1.ListRequestableCloudAccountsResponse{Accounts: out}), nil
}
