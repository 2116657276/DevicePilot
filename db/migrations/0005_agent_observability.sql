-- +goose Up
-- R5.1: persist bounded Agent, read-only tool, and citation facts.
-- Full prompts, model responses, tokens, attachments, and chain-of-thought
-- are deliberately excluded from these tables.

CREATE TABLE IF NOT EXISTS agent_runs (
    id uuid PRIMARY KEY,
    session_id uuid NOT NULL REFERENCES diagnostic_sessions(id),
    device_id uuid NOT NULL REFERENCES devices(id),
    actor_id uuid NOT NULL REFERENCES users(id),
    provider text NOT NULL,
    model text NOT NULL,
    schema_version text NOT NULL,
    input_hash text NOT NULL,
    result_hash text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('running', 'succeeded', 'failed', 'safe_degraded', 'handed_off')),
    handoff_reason text NOT NULL DEFAULT '',
    error_class text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    finished_at timestamptz,
    created_at timestamptz NOT NULL,
    CHECK (char_length(provider) BETWEEN 1 AND 120),
    CHECK (char_length(model) BETWEEN 1 AND 200),
    CHECK (char_length(schema_version) BETWEEN 1 AND 80),
    CHECK (char_length(input_hash) = 64),
    CHECK (result_hash = '' OR char_length(result_hash) = 64),
    CHECK (finished_at IS NULL OR finished_at >= started_at)
);

CREATE INDEX IF NOT EXISTS agent_runs_session_idx ON agent_runs (session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS agent_runs_actor_idx ON agent_runs (actor_id, created_at DESC);

CREATE TABLE IF NOT EXISTS tool_executions (
    id uuid PRIMARY KEY,
    agent_run_id uuid NOT NULL REFERENCES agent_runs(id),
    step_no integer NOT NULL CHECK (step_no > 0),
    tool_name text NOT NULL CHECK (tool_name IN ('get_device_context', 'lookup_fault_code', 'search_knowledge', 'get_document_section', 'search_approved_cases')),
    parameter_hash text NOT NULL CHECK (char_length(parameter_hash) = 64),
    status text NOT NULL CHECK (status IN ('success', 'empty', 'failed', 'timeout', 'denied')),
    result_summary text NOT NULL DEFAULT '',
    citation_count integer NOT NULL DEFAULT 0 CHECK (citation_count >= 0),
    error_class text NOT NULL DEFAULT '',
    duration_ms bigint NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    created_at timestamptz NOT NULL,
    UNIQUE (agent_run_id, step_no),
    CHECK (char_length(result_summary) <= 1000),
    CHECK (char_length(error_class) <= 120)
);

CREATE INDEX IF NOT EXISTS tool_executions_run_idx ON tool_executions (agent_run_id, step_no);

-- A citation must point to a chunk belonging to the same revision. The
-- composite unique index makes that relationship enforceable by PostgreSQL.
CREATE UNIQUE INDEX IF NOT EXISTS document_chunks_id_revision_idx
    ON document_chunks (id, revision_id);

CREATE TABLE IF NOT EXISTS retrieval_citations (
    id uuid PRIMARY KEY,
    diagnostic_message_id uuid NOT NULL REFERENCES diagnostic_messages(id),
    revision_id uuid NOT NULL REFERENCES document_revisions(id),
    chunk_id uuid NOT NULL,
    citation_order integer NOT NULL CHECK (citation_order >= 0),
    content_hash text NOT NULL CHECK (char_length(content_hash) = 64),
    access_checked boolean NOT NULL,
    created_at timestamptz NOT NULL,
    FOREIGN KEY (chunk_id, revision_id) REFERENCES document_chunks(id, revision_id),
    UNIQUE (diagnostic_message_id, citation_order)
);

CREATE INDEX IF NOT EXISTS retrieval_citations_message_idx
    ON retrieval_citations (diagnostic_message_id, citation_order);
CREATE INDEX IF NOT EXISTS retrieval_citations_revision_idx
    ON retrieval_citations (revision_id, chunk_id);

-- +goose Down
DROP TABLE IF EXISTS retrieval_citations;
DROP TABLE IF EXISTS tool_executions;
DROP TABLE IF EXISTS agent_runs;
DROP INDEX IF EXISTS document_chunks_id_revision_idx;
