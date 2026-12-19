-- 019_team_cloud_grants.sql: D23 cloud-account authorization matrix + bootstrap wiring.
--
-- Lands doc 04 §2.12 (team_cloud_grants) + doc 06 §3 (授权矩阵驱动申请过滤)
-- in MVP form. Phase 2 adds iam_role_template / budget_quota_cents / expires_at.
--
-- Also wires cloud_accounts to the unified credentials table so the platform
-- Bootstrap AK (D23 layer 1) is an attribute of the cloud account, not a
-- free-floating credential row — matching the user mental model "this AK
-- manages this alicloud account".

-- +goose Up

-- team_cloud_grants: which team may request resources on which cloud_account.
-- MVP simplification: allowed_layers / env_scope_json empty array = all allowed
-- (avoids over-restricting in MVP; Phase 2 enforces strictly).
CREATE TABLE IF NOT EXISTS team_cloud_grants (
    id                BIGINT       PRIMARY KEY,                     -- snowflake ID
    team_id           BIGINT       NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    cloud_account_id  BIGINT       NOT NULL REFERENCES cloud_accounts(id) ON DELETE CASCADE,
    allowed_layers    JSONB        NOT NULL DEFAULT '[]',           -- ["global","middleware","application"]; [] = all
    env_scope_json    JSONB        NOT NULL DEFAULT '[]',           -- ["dev","staging","prod"]; [] = all
    enabled           BOOLEAN      NOT NULL DEFAULT TRUE,
    granted_by        TEXT         NOT NULL DEFAULT '',             -- subject_id of the platform admin who granted
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now()
);

COMMENT ON TABLE team_cloud_grants IS 'D23 team × cloud_account authorization (doc 06 §3). Drives the request-page "target cloud" dropdown. MVP: empty allowed_layers/env_scope_json = all allowed; Phase 2 enforces strictly + adds iam_role_template / budget_quota_cents / expires_at.';
COMMENT ON COLUMN team_cloud_grants.allowed_layers IS 'Layer whitelist. [] = all layers allowed (MVP permissive). Phase 2 rejects requests outside this list.';
COMMENT ON COLUMN team_cloud_grants.env_scope_json IS 'Environment whitelist. [] = all envs allowed (MVP permissive). Phase 2 rejects requests outside this list.';
COMMENT ON COLUMN team_cloud_grants.granted_by IS 'Identity subject_id of the platform admin who created/last-modified this grant. Audit trail.';

CREATE UNIQUE INDEX IF NOT EXISTS uq_team_cloud_grants_team_account
    ON team_cloud_grants(team_id, cloud_account_id);
CREATE INDEX IF NOT EXISTS ix_team_cloud_grants_team ON team_cloud_grants(team_id);
CREATE INDEX IF NOT EXISTS ix_team_cloud_grants_account ON team_cloud_grants(cloud_account_id);

CREATE TRIGGER trg_team_cloud_grants_updated_at
    BEFORE UPDATE ON team_cloud_grants FOR EACH ROW EXECUTE FUNCTION set_updated_at();


-- cloud_accounts: link to the Bootstrap credential row.
ALTER TABLE cloud_accounts
    ADD COLUMN IF NOT EXISTS bootstrap_credential_id BIGINT NULL REFERENCES credentials(id) ON DELETE SET NULL;

COMMENT ON COLUMN cloud_accounts.bootstrap_credential_id IS
    'FK credentials(id) kind=cloud credential_type=bootstrap. The platform-level AK/SK (D23 layer 1) for IAM/billing/role-setup. NULL = not yet bootstrapped. The credential is an attribute of the cloud account, not a free-floating row.';


-- Data migration: promote the W5-era "alicloud-prod" free-floating credential
-- (seeded by the operator) into a real cloud_accounts row with the credential
-- attached. Idempotent — safe to re-run. Uses INSERT...SELECT with a WHERE
-- filter so it is a no-op on re-run or when the credential is absent. The
-- provider is 'aliyun' to match the CHECK constraint in migration 008.
INSERT INTO cloud_accounts (id, provider, account_id, name, alias, display_name,
                            default_region, bootstrap_status, bootstrap_credential_id)
SELECT
    9000000001,
    'aliyun',
    'migrated-from-bootstrap-ak',  -- real account_id unknown from AK alone; operator edits via UI
    'alicloud-prod',
    'alicloud-prod',
    'Alicloud 生产账号',
    'cn-hangzhou',
    'ok',
    c.id
FROM credentials c
WHERE c.kind = 'cloud' AND c.name = 'alicloud-prod'
ON CONFLICT (provider, account_id) DO NOTHING;


-- +goose Down

DROP TRIGGER IF EXISTS trg_team_cloud_grants_updated_at ON team_cloud_grants;
DROP INDEX IF EXISTS ix_team_cloud_grants_account;
DROP INDEX IF EXISTS ix_team_cloud_grants_team;
DROP INDEX IF EXISTS uq_team_cloud_grants_team_account;
DROP TABLE IF EXISTS team_cloud_grants;

ALTER TABLE cloud_accounts DROP COLUMN IF EXISTS bootstrap_credential_id;
