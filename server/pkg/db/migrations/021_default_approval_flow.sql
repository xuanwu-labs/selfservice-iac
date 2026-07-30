-- 021_default_approval_flow.sql: seed a default approval flow + fix MVP approval wiring.
--
-- approval_runs has FK to approval_flows, but no flow was ever seeded. This
-- creates a single "Default Single Approval" flow that the Pipeline uses when
-- transitioning a request to pending_approval. The flow is intentionally
-- simple (one node, one approver, any team owner) — Phase 2 adds the DSL engine.

-- +goose Up

-- Default approval flow: any team owner can approve (MVP single-approval gate).
INSERT INTO approval_flows (id, name, trigger, dsl_yaml, version, active, created_at, updated_at)
VALUES (
    1,
    'Default Single Approval',
    'gate == "pre_apply"',
    'nodes:\n  - id: approve\n    role: owner\n    action: approve\n',
    1,
    TRUE,
    now(),
    now()
)
ON CONFLICT (id) DO NOTHING;

-- +goose Down
DELETE FROM approval_flows WHERE id = 1;
