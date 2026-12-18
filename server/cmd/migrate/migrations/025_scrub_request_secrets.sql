-- 025_scrub_request_secrets.sql: scrub plaintext secrets from existing
-- requests (D51, mvp-close-out 05-迁移与回滚).
--
-- Before this migration, values of contract variables flagged sensitive=true
-- were stored in requests.form_values_json AND mirrored into the provenance
-- snapshot requests.resolved_params_json (its form_values / defaults /
-- governance sub-objects) as PLAINTEXT. Going forward the platform seals
-- those values ("secbox:v1:...", step-2 wiring). Existing rows cannot be
-- sealed: the plaintext was never available anywhere else, so it is replaced
-- by the placeholder "<scrubbed>" and is NOT recoverable — affected requests
-- must be re-created to obtain a working secret.
--
-- Scope (only these keys are touched):
--   - requests.form_values_json: keys matching a sensitive contract variable.
--   - requests.resolved_params_json: the SAME keys inside its 'form_values',
--     'defaults' and 'governance' sub-objects. All other resolved-params keys
--     (component, cardinality, dependencies, ...) pass through verbatim.
--
-- Idempotency: a key whose value is already "<scrubbed>" (JSON string) or a
-- sealed value ("secbox:v1:*" — rows written by step-2 code after this
-- migration ran) is never matched again, so re-running touches 0 rows.
-- Non-string JSON values (numbers, booleans, objects) are never touched.
--
-- Preview SELECT (run on the dev database BEFORE applying; separate from the
-- UPDATE, same join + same filters — one row per (request, source, variable):
--   WITH sensitive AS (
--       SELECT ci.id AS catalog_item_id, elem ->> 'name' AS var_name
--       FROM catalog_items ci
--       JOIN module_versions mv ON mv.id = ci.module_version_id
--       CROSS JOIN LATERAL jsonb_array_elements(mv.variables_contract_json) elem
--       WHERE jsonb_typeof(mv.variables_contract_json) = 'array'
--         AND COALESCE((elem ->> 'sensitive')::boolean, FALSE)
--   ),
--   candidates AS (
--       SELECT r.id, r.status, 'form_values_json' AS source,
--              fv.key AS var_name, fv.value AS current_value
--       FROM requests r
--       JOIN LATERAL jsonb_each(
--           CASE WHEN jsonb_typeof(r.form_values_json) = 'object'
--                THEN r.form_values_json ELSE '{}'::jsonb END) fv ON TRUE
--       JOIN sensitive s ON s.catalog_item_id = r.catalog_item_id AND s.var_name = fv.key
--       WHERE fv.value <> '"<scrubbed>"'::jsonb
--         AND COALESCE(fv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
--         AND jsonb_typeof(fv.value) = 'string'
--       UNION ALL
--       SELECT r.id, r.status, 'resolved_params.' || top.key,
--              kv.key AS var_name, kv.value AS current_value
--       FROM requests r
--       JOIN LATERAL jsonb_each(
--           CASE WHEN jsonb_typeof(r.resolved_params_json) = 'object'
--                THEN r.resolved_params_json ELSE '{}'::jsonb END) top ON TRUE
--       CROSS JOIN LATERAL jsonb_each(
--           CASE WHEN top.key IN ('form_values', 'defaults', 'governance')
--                     AND jsonb_typeof(top.value) = 'object'
--                THEN top.value ELSE '{}'::jsonb END) kv ON TRUE
--       JOIN sensitive s ON s.catalog_item_id = r.catalog_item_id AND s.var_name = kv.key
--       WHERE kv.value <> '"<scrubbed>"'::jsonb
--         AND COALESCE(kv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
--         AND jsonb_typeof(kv.value) = 'string'
--   )
--   SELECT * FROM candidates ORDER BY id, source, var_name;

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
    -- A request is affected while ANY of the four scrub targets still holds a
    -- plaintext sensitive value (not yet "<scrubbed>", not sealed, a string).
    SELECT r.id AS request_id,
           r.catalog_item_id,
           r.form_values_json,
           r.resolved_params_json
    FROM requests r
    WHERE EXISTS (
              SELECT 1
              FROM jsonb_each(
                  CASE WHEN jsonb_typeof(r.form_values_json) = 'object'
                       THEN r.form_values_json ELSE '{}'::jsonb END) kv
              JOIN sensitive s ON s.catalog_item_id = r.catalog_item_id
                              AND s.var_name = kv.key
              WHERE kv.value <> '"<scrubbed>"'::jsonb
                AND COALESCE(kv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
                AND jsonb_typeof(kv.value) = 'string'
          ) OR EXISTS (
              SELECT 1
              FROM jsonb_each(
                  CASE WHEN jsonb_typeof(r.resolved_params_json) = 'object'
                       THEN r.resolved_params_json ELSE '{}'::jsonb END) top
              CROSS JOIN LATERAL jsonb_each(
                  CASE WHEN top.key IN ('form_values', 'defaults', 'governance')
                            AND jsonb_typeof(top.value) = 'object'
                       THEN top.value ELSE '{}'::jsonb END) kv
              JOIN sensitive s ON s.catalog_item_id = r.catalog_item_id
                              AND s.var_name = kv.key
              WHERE kv.value <> '"<scrubbed>"'::jsonb
                AND COALESCE(kv.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
                AND jsonb_typeof(kv.value) = 'string'
          )
)
UPDATE requests r
SET form_values_json = (
        -- Rebuild the object key by key; only plaintext string values at
        -- sensitive keys are replaced, every other key passes through verbatim.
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
        FROM jsonb_each(
            CASE WHEN jsonb_typeof(r.form_values_json) = 'object'
                 THEN r.form_values_json ELSE '{}'::jsonb END) kv
        LEFT JOIN sensitive sv
               ON sv.catalog_item_id = r.catalog_item_id
              AND sv.var_name = kv.key
    ),
    resolved_params_json = CASE
        -- Nullable column: NULL stays NULL. Non-object JSON (should not
        -- happen) is left alone rather than risk a jsonb_each failure.
        WHEN a.resolved_params_json IS NULL
             OR jsonb_typeof(a.resolved_params_json) <> 'object'
            THEN a.resolved_params_json
        -- Rebuild the top level; the three provenance sub-objects get the
        -- same key-by-key scrub as form_values_json above. Everything else
        -- (component, cardinality, dependencies) is untouched.
        ELSE (
            SELECT jsonb_object_agg(
                kv.key,
                CASE
                    WHEN kv.key IN ('form_values', 'defaults', 'governance')
                         AND jsonb_typeof(kv.value) = 'object'
                        THEN (
                            SELECT COALESCE(
                                jsonb_object_agg(
                                    sk.key,
                                    CASE
                                        WHEN sv.var_name IS NOT NULL
                                             AND sk.value <> '"<scrubbed>"'::jsonb
                                             AND COALESCE(sk.value #>> '{}', '') NOT LIKE 'secbox:v1:%'
                                             AND jsonb_typeof(sk.value) = 'string'
                                            THEN '"<scrubbed>"'::jsonb
                                        ELSE sk.value
                                    END
                                ),
                                kv.value
                            )
                            FROM jsonb_each(kv.value) sk
                            LEFT JOIN sensitive sv
                                   ON sv.catalog_item_id = a.catalog_item_id
                                  AND sv.var_name = sk.key
                        )
                    ELSE kv.value
                END
            )
            FROM jsonb_each(a.resolved_params_json) kv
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
