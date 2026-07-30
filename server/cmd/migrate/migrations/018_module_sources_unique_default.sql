-- 018_module_sources_unique_default.sql: DB-enforce the singleton-default invariant.
--
-- Closes the W5 code-review P0: SaveModuleSource + SaveStateBackend clear all
-- other rows' is_default inside a tx, but under READ COMMITTED two concurrent
-- "set default" calls could both succeed at the app layer. state_backends
-- already had this partial unique index (migration 011); module_sources did
-- not. This migration adds the symmetric guard so the second concurrent
-- commit fails with 23505 and the handler maps it to AlreadyExists.

-- +goose Up

-- Drop the non-unique index from migration 016 and replace with a partial
-- unique index mirroring uq_state_backends_single_default.
DROP INDEX IF EXISTS ix_module_sources_default;
CREATE UNIQUE INDEX IF NOT EXISTS uq_module_sources_single_default
    ON module_sources ((1)) WHERE is_default;

COMMENT ON INDEX uq_module_sources_single_default IS
    'Enforce at most one module_sources row with is_default=TRUE. Mirrors uq_state_backends_single_default. Concurrent SaveModuleSource(is_default=true) calls will see one succeed and the other fail with 23505 (handler maps to AlreadyExists).';

-- +goose Down

DROP INDEX IF EXISTS uq_module_sources_single_default;
CREATE INDEX IF NOT EXISTS ix_module_sources_default ON module_sources(is_default) WHERE is_default;
