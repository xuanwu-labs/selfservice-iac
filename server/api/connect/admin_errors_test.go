package connect

// admin_errors_test.go pins that the cloud-account and team-grant handlers
// report a failed query. Both assigned the error of a pool call to a variable
// that an earlier := had shadowed inside the same block, so the check after
// the block always saw nil: ListCloudAccounts answered an empty list and
// SaveTeamGrant answered a zero-value grant, each as if nothing had failed.

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"

	adminv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/admin"
)

// A pool on a closed port makes the first query fail without any database.
func TestAdminHandler_ListCloudAccounts_QueryFailureIsAnError(t *testing.T) {
	h := NewAdminHandler(unreachablePool(t), nil, nil, nil)

	_, err := h.ListCloudAccounts(context.Background(),
		connect.NewRequest(&adminv1.ListCloudAccountsRequest{TeamId: "123"}))

	assert.Error(t, err, "the team-filtered branch must report the failed query")
}

func TestAdminHandler_SaveTeamGrant_UpdateFailureIsAnError(t *testing.T) {
	h := NewAdminHandler(unreachablePool(t), nil, nil, nil)

	_, err := h.SaveTeamGrant(context.Background(),
		connect.NewRequest(&adminv1.SaveTeamGrantRequest{Id: "123", TeamId: "456", CloudAccountId: "789"}))

	assert.Error(t, err, "the update branch must report the failed query")
}
