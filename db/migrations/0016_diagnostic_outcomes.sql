-- +goose Up
-- User-reported diagnostic outcomes are a separate product signal. They are
-- bound to the persisted message/result hash and never become knowledge facts.
CREATE TABLE IF NOT EXISTS diagnostic_outcomes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    diagnostic_message_id uuid NOT NULL REFERENCES diagnostic_messages(id) ON DELETE CASCADE,
    actor_id uuid NOT NULL REFERENCES users(id),
    result_hash text NOT NULL CHECK (char_length(result_hash) = 64),
    manifest_id text NOT NULL DEFAULT '',
    capability_id text NOT NULL DEFAULT '',
    capability_status text NOT NULL DEFAULT '',
    evidence_status text NOT NULL DEFAULT '',
    outcome text NOT NULL CHECK (outcome IN ('resolved', 'still_investigating', 'needs_handoff')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (diagnostic_message_id)
);

CREATE INDEX IF NOT EXISTS diagnostic_outcomes_group_idx
    ON diagnostic_outcomes (manifest_id, capability_id, capability_status, evidence_status, outcome);

-- +goose Down
DROP INDEX IF EXISTS diagnostic_outcomes_group_idx;
DROP TABLE IF EXISTS diagnostic_outcomes;
