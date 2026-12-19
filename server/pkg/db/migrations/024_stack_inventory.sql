-- 024_stack_inventory.sql: resource inventory visibility on stacks (D48/D49,
-- mvp-close-out task 4.1). After a successful apply the reconciling stage
-- collects `terraform output -json` + `terraform state pull`, sanitizes them
-- (sensitive outputs masked, resource attributes whitelist-only) and stores
-- the JSON here plus the request that produced it. All columns are NULL until
-- the first post-migration apply; legacy stacks simply show "no inventory".
-- Code rollback leaves the columns idle and harmless.

-- +goose Up

ALTER TABLE stacks
    ADD COLUMN outputs_json JSONB NULL,
    ADD COLUMN resources_json JSONB NULL,
    ADD COLUMN inventory_captured_at TIMESTAMPTZ NULL,
    ADD COLUMN last_request_id BIGINT NULL REFERENCES requests(id) ON DELETE SET NULL;

COMMENT ON COLUMN stacks.outputs_json IS 'Sanitized Terraform outputs: [{"name","value","sensitive"}]; sensitive values are empty strings (D49).';
COMMENT ON COLUMN stacks.resources_json IS 'Sanitized resource list: [{"type","name","module","index","attributes"}]; attributes are whitelist scalars only (D49).';
COMMENT ON COLUMN stacks.inventory_captured_at IS 'When the inventory was last collected (reconciling stage after a successful apply).';
COMMENT ON COLUMN stacks.last_request_id IS 'Most recent request that deployed this stack. FK requests(id) ON DELETE SET NULL.';

-- +goose Down

ALTER TABLE stacks
    DROP COLUMN IF EXISTS last_request_id,
    DROP COLUMN IF EXISTS inventory_captured_at,
    DROP COLUMN IF EXISTS resources_json,
    DROP COLUMN IF EXISTS outputs_json;
