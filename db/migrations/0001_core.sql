-- +goose Up
-- DeviceCopilot core schema. Apply explicitly with a migration runner.
-- The vector extension is a required PostgreSQL capability, not an alternate data store.

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS users (
    id uuid PRIMARY KEY,
    email text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    display_name text NOT NULL,
    role text NOT NULL CHECK (role IN ('customer', 'support_agent', 'technician', 'admin')),
    created_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS user_sessions (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id),
    token_hash bytea NOT NULL UNIQUE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz
);

CREATE INDEX IF NOT EXISTS user_sessions_active_idx ON user_sessions (token_hash, expires_at) WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS devices (
    id uuid PRIMARY KEY,
    owner_id uuid NOT NULL REFERENCES users(id),
    brand text NOT NULL,
    model text NOT NULL,
    serial_number text NOT NULL DEFAULT '',
    purchase_date date,
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS devices_serial_idx ON devices (owner_id, brand, model, serial_number) WHERE serial_number <> '';

CREATE TABLE IF NOT EXISTS diagnostic_sessions (
    id uuid PRIMARY KEY,
    device_id uuid NOT NULL REFERENCES devices(id),
    owner_id uuid NOT NULL REFERENCES users(id),
    status text NOT NULL CHECK (status IN ('active', 'waiting_for_user', 'human_handoff', 'completed')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS diagnostic_sessions_owner_idx ON diagnostic_sessions (owner_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS work_orders (
    id uuid PRIMARY KEY,
    number text UNIQUE,
    device_id uuid NOT NULL REFERENCES devices(id),
    owner_id uuid NOT NULL REFERENCES users(id),
    status text NOT NULL CHECK (status IN ('draft', 'submitted', 'assigned', 'processing', 'resolved', 'closed', 'cancelled', 'rejected', 'reopened')),
    description text NOT NULL,
    priority text NOT NULL CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
    draft_hash text NOT NULL,
    confirmation_token_hash bytea NOT NULL,
    confirmation_expires_at timestamptz NOT NULL,
    confirmation_consumed_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS work_orders_owner_idx ON work_orders (owner_id, updated_at DESC);

CREATE SEQUENCE IF NOT EXISTS work_order_number_seq;

CREATE TABLE IF NOT EXISTS work_order_events (
    sequence bigserial PRIMARY KEY,
    work_order_id uuid NOT NULL REFERENCES work_orders(id),
    type text NOT NULL,
    actor_id uuid NOT NULL REFERENCES users(id),
    from_status text NOT NULL,
    to_status text NOT NULL,
    data jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS work_order_events_cursor_idx ON work_order_events (work_order_id, sequence);

CREATE TABLE IF NOT EXISTS diagnostic_messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id uuid NOT NULL REFERENCES diagnostic_sessions(id),
    actor_id uuid NOT NULL REFERENCES users(id),
    content text NOT NULL,
    result_json jsonb NOT NULL,
    result_hash text NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (actor_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS idempotency_records (
    id uuid PRIMARY KEY,
    actor_id uuid NOT NULL REFERENCES users(id),
    action text NOT NULL,
    object_id uuid,
    idempotency_key text NOT NULL,
    request_hash text NOT NULL,
    response_json jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (actor_id, action, idempotency_key)
);

CREATE TABLE IF NOT EXISTS audit_logs (
    audit_id uuid PRIMARY KEY,
    request_id text NOT NULL DEFAULT '',
    actor_id uuid NOT NULL REFERENCES users(id),
    actor_role text NOT NULL,
    object_type text NOT NULL,
    object_id uuid NOT NULL,
    action text NOT NULL,
    tool_name text NOT NULL DEFAULT '',
    parameter_hash text NOT NULL DEFAULT '',
    result_summary text NOT NULL DEFAULT '',
    error_class text NOT NULL DEFAULT '',
    from_status text NOT NULL DEFAULT '',
    to_status text NOT NULL DEFAULT '',
    data_version text NOT NULL,
    correlation_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_sources (
    id uuid PRIMARY KEY,
    source_id text NOT NULL UNIQUE,
    title text NOT NULL,
    publisher text NOT NULL,
    canonical_url text NOT NULL,
    retrieved_at timestamptz NOT NULL,
    revision text NOT NULL,
    license text NOT NULL,
    allowed_use text NOT NULL,
    content_sha256 text NOT NULL,
    applicable_models jsonb NOT NULL DEFAULT '[]'::jsonb,
    allow_external_processing boolean NOT NULL DEFAULT false,
    review_status text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_documents (
    id uuid PRIMARY KEY,
    source_id uuid NOT NULL REFERENCES knowledge_sources(id),
    document_type text NOT NULL,
    language text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS document_revisions (
    id uuid PRIMARY KEY,
    document_id uuid NOT NULL REFERENCES knowledge_documents(id),
    revision text NOT NULL,
    content_sha256 text NOT NULL,
    status text NOT NULL,
    parser_version text NOT NULL,
    applicable_models jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_at timestamptz NOT NULL,
    UNIQUE (document_id, revision, content_sha256)
);

CREATE TABLE IF NOT EXISTS document_chunks (
    id uuid PRIMARY KEY,
    revision_id uuid NOT NULL REFERENCES document_revisions(id),
    chunk_index integer NOT NULL,
    title text NOT NULL,
    section text NOT NULL,
    page integer,
    content text NOT NULL,
    content_hash text NOT NULL,
    search_vector tsvector GENERATED ALWAYS AS (to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(section, '') || ' ' || coalesce(content, ''))) STORED,
    UNIQUE (revision_id, chunk_index, content_hash)
);

CREATE INDEX IF NOT EXISTS document_chunks_search_idx ON document_chunks USING gin (search_vector);

CREATE TABLE IF NOT EXISTS document_embeddings (
    chunk_id uuid PRIMARY KEY REFERENCES document_chunks(id),
    model text NOT NULL,
    dimensions integer NOT NULL CHECK (dimensions = 1024),
    embedding vector(1024) NOT NULL,
    created_at timestamptz NOT NULL
);
