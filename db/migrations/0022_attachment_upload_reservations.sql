-- +goose Up
CREATE TABLE diagnostic_attachment_uploads (
    object_key text PRIMARY KEY,
    expires_at timestamptz NOT NULL,
    cleanup_after timestamptz NOT NULL,
    retired boolean NOT NULL DEFAULT false
);

CREATE INDEX diagnostic_attachment_uploads_cleanup_idx
    ON diagnostic_attachment_uploads (cleanup_after, object_key);

-- +goose Down
DROP TABLE diagnostic_attachment_uploads;
