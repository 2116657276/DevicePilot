-- +goose Up
-- R10: complete the catalog for the Prusa Buddy documents already approved
-- and make the historical Creality records explicit Marlin scope. The
-- migration is intentionally small: it does not introduce a new catalog or
-- firmware abstraction.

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
  AND s.applicable_firmware_families @> '["marlin"]'::jsonb
  AND r.applicable_firmware_families = '[]'::jsonb;

INSERT INTO product_models (id, category, brand, family, model, aliases, firmware_family, coverage_level, status, created_at)
VALUES
    ('00000000-0000-0000-0000-000000000204', '3d_printer', 'Prusa', 'XL', 'XL', '["Original Prusa XL"]'::jsonb, 'prusa_buddy', 'limited', 'planned', now()),
    ('00000000-0000-0000-0000-000000000205', '3d_printer', 'Prusa', 'MK', 'MK3.5', '["MK3.5"]'::jsonb, 'prusa_buddy', 'limited', 'planned', now())
ON CONFLICT (category, brand, model) DO UPDATE
SET aliases = EXCLUDED.aliases,
    firmware_family = EXCLUDED.firmware_family,
    coverage_level = EXCLUDED.coverage_level,
    status = EXCLUDED.status;

UPDATE product_models p
SET status = 'active'
WHERE p.brand = 'Prusa'
  AND p.model IN ('XL', 'MK3.5')
  AND EXISTS (
      SELECT 1
      FROM knowledge_sources s
      JOIN knowledge_documents d ON d.source_id = s.id
      JOIN document_revisions r ON r.document_id = d.id
      WHERE r.status = 'active'
        AND s.review_status = 'approved'
        AND s.applicable_models @> to_jsonb(p.model)
  );

-- +goose Down
DELETE FROM product_models
WHERE id IN (
    '00000000-0000-0000-0000-000000000204',
    '00000000-0000-0000-0000-000000000205'
);
