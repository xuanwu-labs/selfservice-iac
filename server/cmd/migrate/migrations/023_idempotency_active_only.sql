-- 023_idempotency_active_only.sql: idempotency dedup applies to IN-FLIGHT
-- requests only (review W13 finding B5).
--
-- The old full UNIQUE index on idempotency_key meant a user whose request
-- reached failed_terminal / rejected / cancelled / failed_retryable could
-- NEVER re-submit the same form within the 24h key window — the INSERT would
-- violate the index, and the read path returned the dead row. Dedup exists
-- to protect against double-submit of ACTIVE work; terminal/failed requests
-- must be re-creatable. Replace the index with a partial one scoped to
-- active statuses (succeeded stays deduped: re-requesting a deployed stack
-- returns the existing request instead of double-deploying).

-- +goose Up

DROP INDEX IF EXISTS uq_requests_idempotency_key;

-- Active/in-flight + succeeded: identical form resubmission is deduped.
CREATE UNIQUE INDEX IF NOT EXISTS uq_requests_idempotency_key_active
    ON requests(idempotency_key)
    WHERE status IN ('submitted', 'pending_admission', 'generating', 'planning',
                     'plan_ready', 'pending_approval', 'applying', 'reconciling',
                     'reconcile_pending', 'waiting_manual', 'succeeded');

-- Fast lookup for the dedup read path (non-unique, covers all rows).
CREATE INDEX IF NOT EXISTS ix_requests_idempotency_key ON requests(idempotency_key);

COMMENT ON INDEX uq_requests_idempotency_key_active IS 'Idempotency dedup for ACTIVE + succeeded requests only; failed/terminal requests are freely re-creatable (W13 B5).';

-- +goose Down

DROP INDEX IF EXISTS ix_requests_idempotency_key;
DROP INDEX IF EXISTS uq_requests_idempotency_key_active;
CREATE UNIQUE INDEX IF NOT EXISTS uq_requests_idempotency_key ON requests(idempotency_key);
