-- 016_credentials.sql: unified credentials center + module_sources
--
-- Implements doc 06 §4a (lifted from W2 proposal to MVP). Single source of
-- truth for all "how the platform accesses external systems" secrets:
-- git tokens, state AK/SK, (Phase 2) cloud exec creds, TF registry tokens.
--
-- MVP storage: AES-256-GCM ciphertext in secret_blob (key from
-- AETHER_SECRET_KEY, see server/core/secrets/aes.go). Phase 2 swaps to
-- Vault/KMS via the reserved secret_ref column without schema change.
--
-- Schema authority: docs/04 §2 (NEW tables) + docs/06 §4a.

-- +goose Up

CREATE TABLE IF NOT EXISTS credentials (
    id              BIGINT       PRIMARY KEY,                     -- snowflake ID
    kind            TEXT         NOT NULL                         -- credential category
                    CHECK (kind IN ('git', 'state', 'cloud', 'registry')),
    name            TEXT         NOT NULL,                        -- human label, e.g. "Gitea Platform Token"
    credential_type TEXT         NOT NULL,                        -- git: https_token|ssh_key; state: aksk
                                                                  -- cloud (Phase 2): bootstrap|execution_oidc|execution_long_lived
    target_host     TEXT         NOT NULL DEFAULT '',             -- git: host; state: endpoint host. used for URL auto-match
    username        TEXT         NOT NULL DEFAULT '',             -- git: oauth2 / username; state: Access Key (public id)
    secret_blob     TEXT         NOT NULL DEFAULT '',             -- AES-256-GCM ciphertext base64 (aad = kind|name). NEVER returned by API.
    secret_ref      TEXT         NOT NULL DEFAULT '',             -- Phase 2: vault://path or kms ref. Empty in MVP.
    status          TEXT         NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'revoked', 'expired')),
    last_used_at    TIMESTAMPTZ  NULL,                            -- updated by TestCredential / injection success
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now()           -- auto-maintained by trigger
);

COMMENT ON TABLE credentials IS 'Unified credential store (doc 06 §4a). Single source of truth for git/state/cloud/registry secrets. MVP scope is platform-wide; Phase 2 adds scope_type/scope_id for per-team isolation.';
COMMENT ON COLUMN credentials.id IS 'Snowflake ID (app-generated BIGINT, no DB autoincrement).';
COMMENT ON COLUMN credentials.kind IS 'git | state | cloud | registry. MVP surfaces git+state only; cloud+registry reserved for Phase 2.';
COMMENT ON COLUMN credentials.name IS 'Human label. Unique within (kind, name).';
COMMENT ON COLUMN credentials.credential_type IS 'git: https_token|ssh_key; state: aksk; cloud: bootstrap|execution_oidc|execution_long_lived.';
COMMENT ON COLUMN credentials.target_host IS 'Host portion of the target URL. Lets module registration auto-match a credential by git_source host.';
COMMENT ON COLUMN credentials.username IS 'git: oauth2 / login; state: Access Key (non-secret public id).';
COMMENT ON COLUMN credentials.secret_blob IS 'AES-256-GCM ciphertext (base64). AAD = kind|name. NEVER returned by any API. MVP fallback for Vault/KMS.';
COMMENT ON COLUMN credentials.secret_ref IS 'Phase 2: vault://path or KMS key ref. Empty in MVP (secret_blob holds the encrypted value).';
COMMENT ON COLUMN credentials.status IS 'active | revoked | expired. Revoked rows fail TestCredential and injection.';
COMMENT ON COLUMN credentials.last_used_at IS 'Set on successful TestCredential / injection. Surfaces rotation hints.';

CREATE UNIQUE INDEX IF NOT EXISTS uq_credentials_kind_name ON credentials(kind, name);
CREATE INDEX IF NOT EXISTS ix_credentials_kind ON credentials(kind);
CREATE INDEX IF NOT EXISTS ix_credentials_target_host ON credentials(target_host) WHERE target_host != '';

CREATE TRIGGER trg_credentials_updated_at
    BEFORE UPDATE ON credentials FOR EACH ROW EXECUTE FUNCTION set_updated_at();


CREATE TABLE IF NOT EXISTS module_sources (
    id              BIGINT       PRIMARY KEY,                     -- snowflake ID
    name            TEXT         NOT NULL,                        -- human label, e.g. "Atomic Modules Main"
    git_url         TEXT         NOT NULL,                        -- git repo URL (https:// or git@)
    default_branch  TEXT         NOT NULL DEFAULT 'main',
    credential_id   BIGINT       NULL REFERENCES credentials(id) ON DELETE SET NULL,  -- NULL = public repo
    is_default      BOOLEAN      NOT NULL DEFAULT FALSE,          -- at most one row true (app-enforced)
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now()
);

COMMENT ON TABLE module_sources IS 'Module source repository presets. Lets the module registration page offer a dropdown instead of asking the operator to type a URL each time. doc 09 §6.1.';
COMMENT ON COLUMN module_sources.git_url IS 'Repository URL. Unique — one preset per repo.';
COMMENT ON COLUMN module_sources.credential_id IS 'FK credentials(id) kind=git. NULL = public repo (clone anonymously).';
COMMENT ON COLUMN module_sources.is_default IS 'App-enforced singleton: the row the registration page pre-selects.';

CREATE UNIQUE INDEX IF NOT EXISTS uq_module_sources_git_url ON module_sources(git_url);
CREATE INDEX IF NOT EXISTS ix_module_sources_default ON module_sources(is_default) WHERE is_default;

CREATE TRIGGER trg_module_sources_updated_at
    BEFORE UPDATE ON module_sources FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Seed one default module source. Points at the public atomic modules repo
-- used by QUICKSTART. Admin can edit it later (incl. attaching a credential
-- for private repos) via the Admin → Backends → Module Repo tab.
INSERT INTO module_sources (id, name, git_url, default_branch, credential_id, is_default)
VALUES (1, 'Atomic Modules (public)', 'https://github.com/terramate-io/terramate-aws-modules.git', 'main', NULL, TRUE)
ON CONFLICT (git_url) DO NOTHING;


-- +goose Down

DROP TRIGGER IF EXISTS trg_module_sources_updated_at ON module_sources;
DROP TRIGGER IF EXISTS trg_credentials_updated_at ON credentials;

DROP TABLE IF EXISTS module_sources;
DROP TABLE IF EXISTS credentials;
