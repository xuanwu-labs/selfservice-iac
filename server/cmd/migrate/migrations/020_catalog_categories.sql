-- 020_catalog_categories.sql: admin-curated catalog category taxonomy.
--
-- Mirrors layer_logical_refs (migration 010) — a TEXT-slug reference table
-- with Admin CRUD RPCs. Replaces the 3 hardcoded frontend copies of the
-- 5-value category list (ModulesPage.tsx / CatalogPage.tsx / api.ts) with a
-- single DB-backed source of truth.
--
-- category stays on catalog_items (NOT on modules) — modules are raw code,
-- catalog items are productized versions. Same module can publish to multiple
-- categories.

-- +goose Up

CREATE TABLE IF NOT EXISTS catalog_categories (
    logical_id           TEXT         PRIMARY KEY,            -- stable slug, e.g. 'database'
    current_display_name TEXT         NOT NULL,               -- '数据库'
    sort_order           INTEGER      NOT NULL DEFAULT 0,     -- UI ordering in filter + publish Select
    notes                TEXT         NOT NULL DEFAULT '',    -- admin notes
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT now()
);

COMMENT ON TABLE catalog_categories IS 'Admin-curated catalog category taxonomy (mirrors layer_logical_refs). Replaces hardcoded frontend category lists with a single DB source of truth.';
COMMENT ON COLUMN catalog_categories.logical_id IS 'Stable slug PK (e.g. database/compute/network/security). Referenced by catalog_items.category.';
COMMENT ON COLUMN catalog_categories.sort_order IS 'Display ordering in the catalog filter + publish Select. Lower = earlier.';
COMMENT ON COLUMN catalog_categories.notes IS 'Admin notes (e.g. "RDS/Redis/MySQL resources").';

CREATE TRIGGER trg_catalog_categories_updated_at
    BEFORE UPDATE ON catalog_categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Seed from the current hardcoded list so existing catalog_items rows stay valid.
INSERT INTO catalog_categories (logical_id, current_display_name, sort_order, notes, created_at, updated_at) VALUES
    ('database',  '数据库',   1, 'RDS / Redis / MySQL 等数据存储', now(), now()),
    ('compute',   '计算',     2, 'ECS / ECI / Function 等计算资源', now(), now()),
    ('network',   '网络',     3, 'VPC / VSwitch / SLB / NAT / EIP', now(), now()),
    ('storage',   '存储',     4, 'OSS / NAS / Disk 等存储', now(), now()),
    ('middleware', '中间件',  5, 'MQ / Kafka / RocketMQ 等消息中间件', now(), now())
ON CONFLICT (logical_id) DO NOTHING;


-- +goose Down

DROP TRIGGER IF EXISTS trg_catalog_categories_updated_at ON catalog_categories;
DROP TABLE IF EXISTS catalog_categories;
