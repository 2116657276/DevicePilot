-- +goose Up
-- Batch A: controlled text attachments. Bytes remain in MinIO; PostgreSQL is
-- the source of truth for ownership, association, validation state and hash.
CREATE TABLE IF NOT EXISTS diagnostic_attachments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id uuid REFERENCES diagnostic_sessions(id) ON DELETE CASCADE,
    work_order_id uuid REFERENCES work_orders(id) ON DELETE CASCADE,
    owner_id uuid NOT NULL REFERENCES users(id),
    object_key text NOT NULL UNIQUE,
    file_name text NOT NULL CHECK (char_length(file_name) BETWEEN 1 AND 255),
    media_type text NOT NULL CHECK (media_type IN ('text/plain', 'text/markdown', 'text/x-log', 'application/json', 'application/yaml', 'text/yaml', 'text/x-ini', 'text/x-config')),
    size_bytes bigint NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 10485760),
    sha256 text NOT NULL CHECK (char_length(sha256) = 64),
    status text NOT NULL CHECK (status IN ('uploaded', 'processing', 'ready', 'rejected', 'failed')),
    task_id bigint,
    failure_reason text,
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    processed_at timestamptz,
    CHECK ((session_id IS NOT NULL) <> (work_order_id IS NOT NULL)),
    UNIQUE (owner_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS diagnostic_attachments_session_idx
    ON diagnostic_attachments (session_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS diagnostic_attachments_work_order_idx
    ON diagnostic_attachments (work_order_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS diagnostic_attachments_status_idx
    ON diagnostic_attachments (status, updated_at DESC);

CREATE TABLE IF NOT EXISTS diagnostic_message_attachments (
    diagnostic_message_id uuid NOT NULL REFERENCES diagnostic_messages(id) ON DELETE CASCADE,
    attachment_id uuid NOT NULL REFERENCES diagnostic_attachments(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (diagnostic_message_id, attachment_id)
);

-- +goose Down
DROP TABLE IF EXISTS diagnostic_message_attachments;
DROP TABLE IF EXISTS diagnostic_attachments;
