-- 025_scrub_request_secrets.sql: scrub plaintext secrets from existing
-- requests (D51, mvp-close-out 05-迁移与回滚).
--
-- Before this migration, values of contract variables flagged sensitive=true
-- were stored in requests.form_values_json (and mirrored into the form_values
-- sub-object of requests.resolved_params_json) as PLAINTEXT. Going forward the
-- platform seals those values ("secbox:v1:...", step-2 wiring). Existing rows
-- cannot be sealed: the plaintext was never available anywhere else, so it is
-- replaced by the placeholder "<scrubbed>" and is NOT recoverable — affected
-- requests must be re-created to obtain a working secret.
--
-- Scope (only these keys are touched):
--   - requests.form_values_json: keys matching a sensitive contract variable.
--   - requests.resolved_params_json -> 'form_values': same keys (sub-object
--     only; defaults/governance snapshots are left as-is).
--
-- Idempotency: a key whose value is already "<scrubbed>" (JSON string) or a
-- sealed value ("secbox:v1:*" — rows written by step-2 code after this
-- migration ran) is never matched again, so re-running touches 0 rows.
--
-- Preview SELECT (run on the dev database BEFORE applying; separate from the
-- UPDATE, same join):
--   WITH sensitive AS (
--       SELECT ci.id AS catalog_item_id, elem ->> 'name' AS var_name
--       FROM catalog_items ci
--       JOIN module_versions mv ON mv.id = ci.module_version_id
--       CROSS JOIN LATERAL jsonb_array_elements(mv.variables_contract_json) elem
--       WHERE jsonb_typeof(mv.variables_contract_json) = 'array'
--         AND COALESCE((elem ->> 'sensitive')::boolean, FALSE)
--   )
--   SELECT r.id, r.status, fv.key AS var_name, fv.value AS current_value
--   FROM requests r
--   JOIN LATERAL jsonb_each(r.form_values_json) fv ON TRUE
--   JOIN sensitive s ON s.catalog_item_id = r.catalog_item_id AND s.var_name = fv.key
--   WHERE jsonb_typeof(r.form_values_json) = 'object'
--     AND fv.value <> '"<scrubbed>"'::jsonb
--     AND COALESCE(fv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
--     AND jsonb_typeof(fv.value) = 'string';

-- +goose Up

WITH sensitive AS (
    SELECT ci.id AS catalog_item_id, elem ->> 'name' AS var_name
    FROM catalog_items ci
    JOIN module_versions mv ON mv.id = ci.module_version_id
    CROSS JOIN LATERAL jsonb_array_elements(mv.variables_contract_json) elem
    WHERE jsonb_typeof(mv.variables_contract_json) = 'array'
      AND COALESCE((elem ->> 'sensitive')::boolean, FALSE)
),
affected AS (
    SELECT r.id AS request_id,
           r.catalog_item_id,
           r.form_values_json,
           r.resolved_params_json
    FROM requests r
    JOIN LATERAL jsonb_each(r.form_values_json) fv ON TRUE
    JOIN sensitive s ON s.catalog_item_id = r.catalog_item_id AND s.var_name = fv.key
    WHERE jsonb_typeof(r.form_values_json) = 'object'
      AND fv.value <> '"<scrubbed>"'::jsonb
      AND COALESCE(fv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
      AND jsonb_typeof(fv.value) = 'string'
    GROUP BY r.id, r.catalog_item_id, r.form_values_json, r.resolved_params_json
)
UPDATE requests r
SET form_values_json = (
        -- Rebuild the object key by key; only plaintext values at sensitive
        -- keys are replaced, every other key passes through verbatim.
        SELECT COALESCE(
            jsonb_object_agg(
                kv.key,
                CASE
                    WHEN sv.var_name IS NOT NULL
                         AND kv.value <> '"<scrubbed>"'::jsonb
                         AND COALESCE(kv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
                         AND jsonb_typeof(kv.value) = 'string'
                        THEN '"<scrubbed>"'::jsonb
                    ELSE kv.value
                END
            ),
            r.form_values_json
        )
        FROM jsonb_each(r.form_values_json) kv
        LEFT JOIN sensitive sv
               ON sv.catalog_item_id = r.catalog_item_id
              AND sv.var_name = kv.key
    ),
    resolved_params_json = CASE
        -- Nullable column: NULL stays NULL. Only the form_values SUB-object
        -- is rewritten; other resolved-params keys are untouched.
        WHEN a.resolved_params_json IS NULL
             OR jsonb_typeof(a.resolved_params_json -> 'form_values') <> 'object'
            THEN a.resolved_params_json
        ELSE jsonb_set(
            a.resolved_params_json,
            '{form_values}',
            (
                SELECT COALESCE(
                    jsonb_object_agg(
                        kv.key,
                        CASE
                            WHEN sv.var_name IS NOT NULL
                                 AND kv.value <> '"<scrubbed>"'::jsonb
                                 AND COALESCE(kv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
                                 AND jsonb_typeof(kv.value) = 'string'
                                THEN '"<scrubbed>"'::jsonb
                            ELSE kv.value
                        END
                    ),
                    a.resolved_params_json -> 'form_values'
                )
                FROM jsonb_each(a.resolved_params_json -> 'form_values') kv
                LEFT JOIN sensitive sv
                       ON sv.catalog_item_id = a.catalog_item_id
                      AND sv.var_name = kv.key
            )
        )
    END
FROM affected a
WHERE r.id = a.request_id;

-- +goose Down

-- Down is a no-op ON PURPOSE: the replaced values are gone and were not
-- stored anywhere else (that is the point of the scrub — the plaintext is
-- unrecoverable by design, see D51 / mvp-close-out 05-迁移与回滚). Affected
-- requests cannot restore their secrets and must be re-created.
-- The statement below exists only so the Down block parses as a real
-- statement (goose requires non-empty Up/Down sections) and touches no data.
SELECT 1;
