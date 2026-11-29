-- +goose Up
-- R7: canonical device identity and model-scoped knowledge layers.
-- Existing free-text brand/model fields remain compatible; this migration
-- adds an optional canonical ID so older devices and fixtures keep working.

CREATE TABLE IF NOT EXISTS product_models (
    id uuid PRIMARY KEY,
    category text NOT NULL,
    brand text NOT NULL,
    family text NOT NULL DEFAULT '',
    model text NOT NULL,
    aliases jsonb NOT NULL DEFAULT '[]'::jsonb,
    firmware_family text NOT NULL DEFAULT '',
    coverage_level text NOT NULL CHECK (coverage_level IN ('full', 'limited', 'reference_only')),
    status text NOT NULL CHECK (status IN ('active', 'planned', 'retired', 'reference_only')),
    created_at timestamptz NOT NULL,
    UNIQUE (category, brand, model)
);

CREATE INDEX IF NOT EXISTS product_models_brand_model_idx
    ON product_models (brand, model);
CREATE INDEX IF NOT EXISTS product_models_category_status_idx
    ON product_models (category, status, brand, family);
CREATE INDEX IF NOT EXISTS product_models_aliases_idx
    ON product_models USING gin (aliases);

ALTER TABLE devices
    ADD COLUMN IF NOT EXISTS product_model_id uuid REFERENCES product_models(id);

CREATE INDEX IF NOT EXISTS devices_product_model_idx
    ON devices (product_model_id, owner_id);

ALTER TABLE knowledge_sources
    ADD COLUMN IF NOT EXISTS knowledge_layer text NOT NULL DEFAULT 'exact_model';

ALTER TABLE knowledge_sources
    DROP CONSTRAINT IF EXISTS knowledge_sources_knowledge_layer_check;

ALTER TABLE knowledge_sources
    ADD CONSTRAINT knowledge_sources_knowledge_layer_check
    CHECK (knowledge_layer IN ('exact_model', 'model_family', 'firmware_ecosystem', 'generic_repair'));

ALTER TABLE document_revisions
    ADD COLUMN IF NOT EXISTS knowledge_layer text NOT NULL DEFAULT 'exact_model';

ALTER TABLE document_revisions
    DROP CONSTRAINT IF EXISTS document_revisions_knowledge_layer_check;

ALTER TABLE document_revisions
    ADD CONSTRAINT document_revisions_knowledge_layer_check
    CHECK (knowledge_layer IN ('exact_model', 'model_family', 'firmware_ecosystem', 'generic_repair'));

CREATE TABLE IF NOT EXISTS knowledge_revision_models (
    revision_id uuid NOT NULL REFERENCES document_revisions(id) ON DELETE CASCADE,
    product_model_id uuid NOT NULL REFERENCES product_models(id),
    scope_level text NOT NULL CHECK (scope_level IN ('exact_model', 'model_family')),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (revision_id, product_model_id)
);

CREATE INDEX IF NOT EXISTS knowledge_revision_models_model_idx
    ON knowledge_revision_models (product_model_id, scope_level, revision_id);

INSERT INTO product_models (id, category, brand, family, model, aliases, firmware_family, coverage_level, status, created_at)
VALUES
    ('00000000-0000-0000-0000-000000000101', '3d_printer', 'Creality', 'Ender-3', 'Ender-3 V2', '["Ender 3 V2", "Ender-3 V2 4.2.7"]'::jsonb, 'Marlin', 'full', 'active', now()),
    ('00000000-0000-0000-0000-000000000102', '3d_printer', 'Creality', 'CR', 'CR-10', '["CR10", "CR-10S"]'::jsonb, 'Marlin', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000103', '3d_printer', 'Creality', 'Ender-3', 'Ender-3 S1', '["Ender 3 S1"]'::jsonb, 'Marlin', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000201', '3d_printer', 'Prusa', 'MINI', 'MINI', '["Original Prusa MINI", "MINI+"]'::jsonb, 'Prusa firmware', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000202', '3d_printer', 'Prusa', 'MK', 'MK4', '["MK4S", "MK3.9"]'::jsonb, 'Prusa firmware', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000203', '3d_printer', 'Prusa', 'CORE', 'COREONE', '["CORE ONE"]'::jsonb, 'Prusa firmware', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000301', '3d_printer', 'Elegoo', 'Neptune', 'Neptune', '["Neptune 3", "Neptune 4"]'::jsonb, 'Marlin/Klipper', 'reference_only', 'reference_only', now())
ON CONFLICT (category, brand, model) DO NOTHING;

UPDATE knowledge_sources
SET knowledge_layer = CASE
    WHEN source_id LIKE 'marlin-%' THEN 'firmware_ecosystem'
    WHEN source_id LIKE 'prusa-%' THEN 'exact_model'
    ELSE 'exact_model'
END
WHERE knowledge_layer = 'exact_model';

UPDATE document_revisions r
SET knowledge_layer = s.knowledge_layer
FROM knowledge_documents d
JOIN knowledge_sources s ON s.id = d.source_id
WHERE r.document_id = d.id;

INSERT INTO knowledge_revision_models (revision_id, product_model_id, scope_level, created_at)
SELECT r.id, p.id, 'exact_model', now()
FROM document_revisions r
JOIN knowledge_documents d ON d.id = r.document_id
JOIN knowledge_sources s ON s.id = d.source_id
JOIN product_models p ON p.brand = ANY (SELECT jsonb_array_elements_text(s.applicable_brands))
                      AND p.model = ANY (SELECT jsonb_array_elements_text(s.applicable_models))
WHERE s.knowledge_layer = 'exact_model'
ON CONFLICT (revision_id, product_model_id) DO NOTHING;

-- +goose Down
DROP INDEX IF EXISTS knowledge_revision_models_model_idx;
DROP TABLE IF EXISTS knowledge_revision_models;
DROP INDEX IF EXISTS devices_product_model_idx;
ALTER TABLE devices DROP COLUMN IF EXISTS product_model_id;
DROP INDEX IF EXISTS product_models_aliases_idx;
DROP INDEX IF EXISTS product_models_category_status_idx;
DROP INDEX IF EXISTS product_models_brand_model_idx;
DROP TABLE IF EXISTS product_models;
ALTER TABLE document_revisions DROP CONSTRAINT IF EXISTS document_revisions_knowledge_layer_check;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS knowledge_layer;
ALTER TABLE knowledge_sources DROP CONSTRAINT IF EXISTS knowledge_sources_knowledge_layer_check;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS knowledge_layer;
