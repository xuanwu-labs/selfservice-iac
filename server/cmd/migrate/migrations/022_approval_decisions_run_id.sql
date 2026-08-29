-- 022_approval_decisions_run_id.sql: align approval_decisions with the
-- W8-A decision-recording path (review W13 finding B4).
--
-- RecordApprovalDecision (data/repo/lifecycle.go) records decisions at the
-- RUN level (approval_runs.id) with no node granularity, but 007 only
-- created node_run_id NOT NULL. During E2E the columns were hand-patched via
-- ALTER TABLE; this migration codifies that for fresh deployments:
--   1. run_id BIGINT NULL REFERENCES approval_runs(id) — the decided run.
--   2. node_run_id DROP NOT NULL — node-level decisions are Phase 2; the
--      run-level path does not populate it.
--   3. Index for run-level lookups (ListDecisions by run).

-- +goose Up

ALTER TABLE approval_decisions
    ADD COLUMN IF NOT EXISTS run_id BIGINT REFERENCES approval_runs(id) ON DELETE RESTRICT;

ALTER TABLE approval_decisions
    ALTER COLUMN node_run_id DROP NOT NULL;

CREATE INDEX IF NOT EXISTS ix_approval_decisions_run_id ON approval_decisions(run_id);

COMMENT ON COLUMN approval_decisions.run_id IS 'Decided approval run. FK approval_runs(id). Populated by the run-level decision path (ApprovalService.Decide).';
COMMENT ON COLUMN approval_decisions.node_run_id IS 'Node decided on (Phase 2 node-level decisions). Nullable: the MVP run-level path records run_id only.';

-- +goose Down

DROP INDEX IF EXISTS ix_approval_decisions_run_id;
ALTER TABLE approval_decisions ALTER COLUMN node_run_id SET NOT NULL;
ALTER TABLE approval_decisions DROP COLUMN IF EXISTS run_id;
