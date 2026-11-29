-- +goose Up
-- R10: make firmware-family and firmware-version scope explicit on source and
-- revision records. Empty arrays remain compatible with older generic records,
-- while newly registered records can be filtered safely by the application.

ALTER TABLE knowledge_sources
    ADD COLUMN IF NOT EXISTS applicable_firmware_families jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS applicable_firmware_versions jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE document_revisions
    ADD COLUMN IF NOT EXISTS applicable_firmware_families jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS applicable_firmware_versions jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE knowledge_sources
    DROP CONSTRAINT IF EXISTS knowledge_sources_firmware_scope_check;
ALTER TABLE knowledge_sources
    ADD CONSTRAINT knowledge_sources_firmware_scope_check
    CHECK (jsonb_typeof(applicable_firmware_families) = 'array' AND jsonb_typeof(applicable_firmware_versions) = 'array');

ALTER TABLE document_revisions
    DROP CONSTRAINT IF EXISTS document_revisions_firmware_scope_check;
ALTER TABLE document_revisions
    ADD CONSTRAINT document_revisions_firmware_scope_check
    CHECK (jsonb_typeof(applicable_firmware_families) = 'array' AND jsonb_typeof(applicable_firmware_versions) = 'array');

CREATE INDEX IF NOT EXISTS knowledge_sources_firmware_families_idx
    ON knowledge_sources USING gin (applicable_firmware_families);
CREATE INDEX IF NOT EXISTS document_revisions_firmware_families_idx
    ON document_revisions USING gin (applicable_firmware_families);

-- Backfill only from source identity already reviewed by the project. Unknown
-- and mixed material stays unscoped until a manifest supplies an explicit
-- family, which is the safe default for generic repair knowledge.
UPDATE knowledge_sources
SET applicable_firmware_families = '["marlin"]'::jsonb
WHERE applicable_firmware_families = '[]'::jsonb
  AND (source_id LIKE 'marlin-%' OR publisher ILIKE '%marlin%');

UPDATE knowledge_sources
SET applicable_firmware_families = '["klipper"]'::jsonb
WHERE applicable_firmware_families = '[]'::jsonb
  AND (source_id LIKE 'klipper-%' OR publisher ILIKE '%klipper%');

UPDATE knowledge_sources
SET applicable_firmware_families = '["prusa_buddy"]'::jsonb
WHERE applicable_firmware_families = '[]'::jsonb
  AND source_id = 'prusa-buddy-error-codes';

UPDATE knowledge_sources
SET applicable_firmware_families = '["marlin"]'::jsonb
WHERE applicable_firmware_families = '[]'::jsonb
  AND publisher ILIKE '%creality%'
  AND applicable_brands @> '["Creality"]'::jsonb;

UPDATE document_revisions r
SET applicable_firmware_families = s.applicable_firmware_families,
    applicable_firmware_versions = s.applicable_firmware_versions
FROM knowledge_documents d
JOIN knowledge_sources s ON s.id = d.source_id
WHERE r.document_id = d.id
  AND r.applicable_firmware_families = '[]'::jsonb
  AND r.applicable_firmware_versions = '[]'::jsonb;

UPDATE product_models SET firmware_family = 'marlin'
WHERE lower(trim(firmware_family)) = 'marlin';

UPDATE product_models SET firmware_family = 'prusa_buddy'
WHERE lower(trim(firmware_family)) IN ('prusa firmware', 'prusa_buddy');

UPDATE product_models SET firmware_family = 'mixed'
WHERE lower(trim(firmware_family)) IN ('marlin/klipper', 'mixed');

INSERT INTO product_models (id, category, brand, family, model, aliases, firmware_family, coverage_level, status, created_at)
VALUES
    ('00000000-0000-0000-0000-000000000401', '3d_printer', 'Sovol', 'SV', 'SV06', '["Sovol SV06"]'::jsonb, 'marlin', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000402', '3d_printer', 'Sovol', 'SV', 'SV06 Plus', '["Sovol SV06 Plus", "SV06PLUS"]'::jsonb, 'marlin', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000501', '3d_printer', 'Voron', 'V2', 'V2.4', '["Voron 2.4", "V2.4r2"]'::jsonb, 'klipper', 'limited', 'planned', now())
ON CONFLICT (category, brand, model) DO UPDATE
SET aliases = EXCLUDED.aliases,
    firmware_family = EXCLUDED.firmware_family,
    coverage_level = EXCLUDED.coverage_level,
    status = EXCLUDED.status;

-- +goose Down
DROP INDEX IF EXISTS document_revisions_firmware_families_idx;
DROP INDEX IF EXISTS knowledge_sources_firmware_families_idx;
ALTER TABLE document_revisions DROP CONSTRAINT IF EXISTS document_revisions_firmware_scope_check;
ALTER TABLE knowledge_sources DROP CONSTRAINT IF EXISTS knowledge_sources_firmware_scope_check;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS applicable_firmware_versions;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS applicable_firmware_families;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS applicable_firmware_versions;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS applicable_firmware_families;
