-- 017_state_backend_credential.sql: wire state_backends / workspaces / modules to credentials(id)
--
-- Implements doc 06 §4a (FK wiring) + doc 09 §6.1 (modules.git_credential_id).
-- Lets the Admin UI reference a credential row by id rather than storing
-- secrets inline or relying on env vars.

-- +goose Up

-- state_backends: aksk auth needs a credential_id; oidc/anonymous must leave it NULL.
ALTER TABLE state_backends
    ADD COLUMN IF NOT EXISTS credential_id BIGINT NULL REFERENCES credentials(id) ON DELETE SET NULL;

COMMENT ON COLUMN state_backends.credential_id IS 'FK credentials(id) kind=state. Required when access_style=aksk; must be NULL for oidc/anonymous. App-enforced.';

-- workspaces (infra-repo): clone credential for the platform's monorepo.
-- Replaces reliance on env AETHER_GITEA_TOKEN.
ALTER TABLE workspaces
    ADD COLUMN IF NOT EXISTS credential_id BIGINT NULL REFERENCES credentials(id) ON DELETE SET NULL;

COMMENT ON COLUMN workspaces.credential_id IS 'FK credentials(id) kind=git. Used by WorkspaceManager.Clone. NULL = public infra repo.';

-- modules: optional per-module git credential (doc 06 §4a + doc 09 §6.1).
-- NULL = public repo. Non-NULL overrides module_sources.credential_id.
ALTER TABLE modules
    ADD COLUMN IF NOT EXISTS git_credential_id BIGINT NULL REFERENCES credentials(id) ON DELETE SET NULL;

COMMENT ON COLUMN modules.git_credential_id IS 'FK credentials(id) kind=git. NULL = public repo. Overrides module_sources.credential_id when set.';

-- Existing default rows: leave credential_id NULL (old oidc / public-repo
-- behavior keeps working). No data migration needed.

CREATE INDEX IF NOT EXISTS ix_state_backends_credential_id ON state_backends(credential_id) WHERE credential_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS ix_workspaces_credential_id ON workspaces(credential_id) WHERE credential_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS ix_modules_git_credential_id ON modules(git_credential_id) WHERE git_credential_id IS NOT NULL;


-- +goose Down

DROP INDEX IF EXISTS ix_modules_git_credential_id;
DROP INDEX IF EXISTS ix_workspaces_credential_id;
DROP INDEX IF EXISTS ix_state_backends_credential_id;

ALTER TABLE modules        DROP COLUMN IF EXISTS git_credential_id;
ALTER TABLE workspaces     DROP COLUMN IF EXISTS credential_id;
ALTER TABLE state_backends DROP COLUMN IF EXISTS credential_id;
