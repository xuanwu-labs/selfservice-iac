// Package tenancy_test: ownership_test.go — covers ResolveOwnerKind (D5).
//
// W9: dbaOwnedComponents hardcoded map was REMOVED. Ownership is now dynamic
// via catalog_items.owner_team_id. These tests verify the simplified
// ResolveOwnerKind which no longer has component-specific logic — all
// middleware components return "middleware" (not "dba" for datastores).
package tenancy_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/xuanwu-labs/selfservice-iac/server/core/tenancy"
)

func TestResolveOwnerKind_Global(t *testing.T) {
	// Global layer is always platform-owned, regardless of component.
	assert.Equal(t, "platform", tenancy.ResolveOwnerKind("global", "vpc"))
	assert.Equal(t, "platform", tenancy.ResolveOwnerKind("global", "iam"))
	assert.Equal(t, "platform", tenancy.ResolveOwnerKind("global", ""))
}

func TestResolveOwnerKind_Middleware(t *testing.T) {
	// W9: ALL middleware components now return "middleware" — the DBA-specific
	// hardcoding was removed. Ownership is dynamic via catalog_items.owner_team_id.
	for _, comp := range []string{"rds", "redis", "mongodb", "kafka", "nlb"} {
		assert.Equal(t, "middleware", tenancy.ResolveOwnerKind("middleware", comp),
			"component %q should be middleware-owned (no more dba hardcode)", comp)
	}
}

func TestResolveOwnerKind_Application(t *testing.T) {
	// Application layer is always business-team-owned.
	assert.Equal(t, "business", tenancy.ResolveOwnerKind("application", "ecs"))
	assert.Equal(t, "business", tenancy.ResolveOwnerKind("application", "orders-api"))
}

func TestResolveOwnerKind_UnknownLayer(t *testing.T) {
	// Unknown / empty layer defaults to business.
	assert.Equal(t, "business", tenancy.ResolveOwnerKind("unknown", "anything"))
	assert.Equal(t, "business", tenancy.ResolveOwnerKind("", "anything"))
}
