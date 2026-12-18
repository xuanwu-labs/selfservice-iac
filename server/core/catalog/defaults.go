// Package catalog: defaults.go — best-practice catalog defaults generator
// (W1-03 task 4.2).
//
// catalog_items.defaults_json is the S2 stage of the doc-08 parameter pipeline:
// the catalog's opinionated defaults for a module, applied AFTER the form
// schema (S1) but BEFORE envtenant injection (S3-S5). The user can still
// override these via the form.
//
// MVP scope: a hardcoded best-practice table keyed by a substring match on the
// module name (case-insensitive). Only keys that actually exist on the
// contract are emitted — we never inject a variable the module doesn't
// declare. When no rule matches, or the matching rule has no overlap with the
// contract, the result is `{}`.
//
// This is intentionally a free function of (moduleName, contract) so it stays
// trivially testable and side-effect free. W2 may swap the table for a
// per-module DSL stored in the DB without changing the call sites.

package catalog

import (
	"encoding/json"
	"strings"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
)

// defaultsRule is one best-practice entry: if moduleName matches `match` (as a
// case-insensitive substring), the listed defaults are candidates. A single
// module name may match several rules (they are unioned, later wins on clash).
type defaultsRule struct {
	match    string
	defaults map[string]any
}

// moduleDefaults is the MVP best-practice table. Keys are common Terraform
// variable names; values are the recommended cloud-side defaults.
//
// W9: these are intentionally conservative SEED values for dev/testing.
// In production, the operator should override via catalog_items.defaults_json
// (set per-catalog-item in the Admin UI). The hardcoded table is a fallback
// for modules that have no catalog-level defaults configured.
//
// Phase 2: this table moves to a DB-backed per-module defaults config,
// configurable from the Admin UI (AdminService.SaveCatalogItemDefaults).
var moduleDefaults = []defaultsRule{
	{
		match: "rds",
		defaults: map[string]any{
			"instance_type": "rds.mysql.s2.large",
			"storage_size":  100,
		},
	},
	{
		match: "redis",
		defaults: map[string]any{
			"instance_type": "redis.master.small.default",
		},
	},
	{
		match: "slb",
		defaults: map[string]any{
			"spec": "slb.s1.small",
		},
	},
	{
		match: "ecs",
		defaults: map[string]any{
			// ecs.hfc6.large is sold in the Alicloud test zone (cn-hangzhou-h),
			// accepts ESSD disks and the current public images, and passes the
			// ECS module's instance_type validation. Instance type
			// availability is zone- and account-specific: override it per
			// catalog item wherever those differ.
			"instance_type": "ecs.hfc6.large",
		},
	},
}

// ApplyDefaults computes catalog_items.defaults_json for a module (W1-03 4.2).
//
// Precedence (W13 R2): caller-supplied defaults (the registrar's explicit
// S2 configuration, proto PublishCatalogItemRequest.default_values) win
// VERBATIM; the best-practice table only fills contract-declared variables
// the caller did not set. Previously the heuristic silently overrode (or
// supplied) wrong-sized values (e.g. rds.mysql.s2.large) as the persisted
// baseline, contradicting doc 08 S2 ("catalog defaults are
// registrar-configured").
//
// The output only ever references keys the module actually declares. Returns
// `{}` when nothing matches. The returned RawMessage is always a non-nil
// JSON object.
func ApplyDefaults(moduleName string, contract *registry.Contract, callerDefaults map[string]string) (json.RawMessage, error) {
	out := make(map[string]any)

	// Fast path: nothing to match against.
	if contract == nil || len(contract.Variables) == 0 {
		// Still honor caller defaults? No — without a contract we cannot
		// verify the keys are declared; emitting them would risk injecting
		// variables the module doesn't accept.
		return json.Marshal(out)
	}

	// Build the set of declared variable names for O(1) membership tests.
	declared := make(map[string]struct{}, len(contract.Variables))
	for _, v := range contract.Variables {
		declared[v.Name] = struct{}{}
	}

	// 1. Best-practice table (fallback).
	name := strings.ToLower(moduleName)
	for _, rule := range moduleDefaults {
		if !strings.Contains(name, rule.match) {
			continue
		}
		for k, v := range rule.defaults {
			if _, ok := declared[k]; !ok {
				// Don't inject a variable the module doesn't declare.
				continue
			}
			out[k] = v
		}
	}

	// 2. Caller defaults override the table on every key they set — the
	// registrar's explicit configuration is the authority (W13 R2).
	for k, v := range callerDefaults {
		if _, ok := declared[k]; !ok {
			// Same declared-only guarantee as the table.
			continue
		}
		out[k] = v
	}

	buf, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return buf, nil
}
