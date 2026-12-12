-- +goose Up
-- Apply with old API producers and workers stopped. Keep IDs, unique keys,
-- scheduling, and state, including finalized jobs that an operator can retry.
UPDATE river_job
SET queue = 'knowledge_parse'
WHERE kind = 'knowledge_revision_parse' AND queue = 'default';

-- +goose Down
UPDATE river_job
SET queue = 'default'
WHERE kind = 'knowledge_revision_parse' AND queue = 'knowledge_parse';
