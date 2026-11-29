-- +goose Up
-- Reserve a diagnostic idempotency key before calling the external Agent.
-- The completed response remains in idempotency_records; these short leases
-- only prevent duplicate external execution while a first request is running.
CREATE TABLE IF NOT EXISTS diagnostic_idempotency_claims (
    actor_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    idempotency_key text NOT NULL CHECK (char_length(idempotency_key) BETWEEN 16 AND 128),
    request_hash text NOT NULL CHECK (char_length(request_hash) = 64),
    claim_token uuid NOT NULL,
    claimed_at timestamptz NOT NULL,
    PRIMARY KEY (actor_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS diagnostic_idempotency_claims_claimed_at_idx
    ON diagnostic_idempotency_claims (claimed_at);

-- +goose Down
DROP TABLE IF EXISTS diagnostic_idempotency_claims;
