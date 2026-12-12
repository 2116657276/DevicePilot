-- +goose Up
ALTER TABLE document_revisions
    ADD COLUMN snapshot_payload_sha256 text CHECK (snapshot_payload_sha256 ~ '^[a-f0-9]{64}$');

ALTER TABLE document_revisions
    DROP CONSTRAINT document_revisions_document_id_revision_content_sha256_key;
CREATE UNIQUE INDEX document_revisions_legacy_identity
    ON document_revisions (document_id, revision, content_sha256)
    WHERE snapshot_payload_sha256 IS NULL;

CREATE TABLE knowledge_snapshots (
    digest text PRIMARY KEY CHECK (digest ~ '^[a-f0-9]{64}$'),
    release_digest text NOT NULL CHECK (release_digest ~ '^[a-f0-9]{64}$'),
    release_id text NOT NULL,
    model_version text NOT NULL,
    source_count integer NOT NULL CHECK (source_count > 0),
    active boolean NOT NULL DEFAULT false
);

CREATE UNIQUE INDEX knowledge_snapshots_single_active
    ON knowledge_snapshots (active) WHERE active;

CREATE TABLE knowledge_snapshot_revisions (
    snapshot_digest text NOT NULL REFERENCES knowledge_snapshots(digest),
    revision_id uuid NOT NULL REFERENCES document_revisions(id),
    PRIMARY KEY (snapshot_digest, revision_id)
);

CREATE INDEX knowledge_snapshot_revisions_revision_idx
    ON knowledge_snapshot_revisions (revision_id);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM document_revisions WHERE snapshot_payload_sha256 IS NOT NULL) THEN
        RAISE EXCEPTION 'knowledge snapshot revisions exist; use snapshot rollback to preserve references';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP INDEX document_revisions_legacy_identity;
ALTER TABLE document_revisions
    DROP COLUMN snapshot_payload_sha256,
    ADD CONSTRAINT document_revisions_document_id_revision_content_sha256_key
        UNIQUE (document_id, revision, content_sha256);
DROP TABLE knowledge_snapshot_revisions;
DROP TABLE knowledge_snapshots;
