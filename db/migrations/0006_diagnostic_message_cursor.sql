-- +goose Up
-- Persist a monotonic cursor for diagnostic message replay. The cursor is
-- independent of session ownership so a reconnect can resume without
-- re-emitting messages already acknowledged by the client.
CREATE SEQUENCE IF NOT EXISTS diagnostic_message_sequence;

ALTER TABLE diagnostic_messages
    ADD COLUMN IF NOT EXISTS sequence bigint NOT NULL DEFAULT nextval('diagnostic_message_sequence');

CREATE UNIQUE INDEX IF NOT EXISTS diagnostic_messages_sequence_idx
    ON diagnostic_messages (sequence);

CREATE INDEX IF NOT EXISTS diagnostic_messages_session_sequence_idx
    ON diagnostic_messages (session_id, sequence);

-- +goose Down
DROP INDEX IF EXISTS diagnostic_messages_session_sequence_idx;
DROP INDEX IF EXISTS diagnostic_messages_sequence_idx;
ALTER TABLE diagnostic_messages DROP COLUMN IF EXISTS sequence;
DROP SEQUENCE IF EXISTS diagnostic_message_sequence;
