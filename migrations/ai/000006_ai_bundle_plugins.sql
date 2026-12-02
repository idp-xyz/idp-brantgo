-- internal/ai (brant_ai; WBS S7-04; ADR-BR-EXT-006): the industry plugins an ExecutionBundle's task
-- profile runs with.
--
-- A bundle of an industry task profile names its plugins in its canonical JSON (content.plugins: an
-- array of {id, version, contract_version, manifest_sha256}, sorted by id), so they are part of the
-- SHA-256 a task records: a task started under one plugin version and resumed under another stops
-- with EXECUTION_BUNDLE_INCOMPATIBLE before a model is asked (CT14). A bundle that names no plugin
-- has no plugins member, so its content and its hash are what they were before this migration; the
-- bundles already recorded are not touched and stay valid.
--
-- plugins_json restates content.plugins as a column that can be read without parsing the document
-- ([] for a bundle without one). The CHECK holds it to the hashed content: the column can never
-- say something the SHA-256 does not cover.
ALTER TABLE brant_ai.execution_bundle
    ADD COLUMN plugins_json jsonb NOT NULL DEFAULT '[]'::jsonb
        CONSTRAINT execution_bundle_plugins_json CHECK (
            jsonb_typeof(plugins_json) = 'array'
            AND plugins_json = coalesce(content -> 'plugins', '[]'::jsonb)
            AND (content -> 'plugins' IS NULL OR jsonb_typeof(content -> 'plugins') = 'array'));

-- A recorded bundle stays immutable: execution_bundle_guard (migrations/ai/000002) refuses every
-- UPDATE and DELETE of a row, whatever the column, so plugins_json is recorded once with the bundle.
-- Adding the column with a constant default rewrites no row through the trigger.
COMMENT ON COLUMN brant_ai.execution_bundle.plugins_json IS
    'content.plugins restated: the industry plugins of the bundle''s task profile, sorted by id; [] when none (ADR-BR-EXT-006)';
