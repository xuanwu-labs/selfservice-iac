// Package tenancy: ownership.go — resource ownership resolution (D5).
//
// DEPRECATED (W9): ResolveOwnerKind and dbaOwnedComponents were W1-era
// hardcoded heuristics. The real ownership flow is now dynamic:
//
//   1. Admin publishes a module to catalog → picks owner_team_id (any team)
//   2. User creates a request → team_id from their identity
//   3. Pipeline applies → stacks.owner_team_id = catalog_items.owner_team_id
//
// No hardcoded component→team mapping is needed. This file is kept for
// reference but the functions are no longer called by any production code
// (verified by grep). Phase 2 may add a DB-backed ownership policy engine.
package tenancy

// ResolveOwnerKind is DEPRECATED. Ownership is resolved dynamically via
// catalog_items.owner_team_id → stacks.owner_team_id. This function is
// retained only for backward compatibility with any test that references it.
//
// Deprecated: use catalog_items.owner_team_id for team ownership.
func ResolveOwnerKind(layer, component string) string {
	switch layer {
	case "global":
		return "platform"
	case "middleware":
		return "middleware"
	case "application":
		return "business"
	default:
		return "business"
	}
}
