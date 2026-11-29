-- +goose Up
-- R8.1: minimal customer/support collaboration facts.

CREATE TABLE IF NOT EXISTS work_order_assignments (
    work_order_id uuid PRIMARY KEY REFERENCES work_orders(id),
    technician_id uuid NOT NULL REFERENCES users(id),
    assigned_by uuid NOT NULL REFERENCES users(id),
    assigned_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS work_order_assignments_technician_idx
    ON work_order_assignments (technician_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS work_order_comments (
    id uuid PRIMARY KEY,
    work_order_id uuid NOT NULL REFERENCES work_orders(id),
    actor_id uuid NOT NULL REFERENCES users(id),
    visibility text NOT NULL CHECK (visibility IN ('customer', 'internal')),
    body text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    created_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS work_order_comments_order_idx
    ON work_order_comments (work_order_id, created_at, id);

CREATE TABLE IF NOT EXISTS work_order_repairs (
    work_order_id uuid PRIMARY KEY REFERENCES work_orders(id),
    actual_fault text NOT NULL CHECK (char_length(actual_fault) BETWEEN 1 AND 4000),
    resolution text NOT NULL CHECK (char_length(resolution) BETWEEN 1 AND 4000),
    verification text NOT NULL CHECK (char_length(verification) BETWEEN 1 AND 4000),
    parts_used text NOT NULL DEFAULT '' CHECK (char_length(parts_used) <= 2000),
    recorded_by uuid NOT NULL REFERENCES users(id),
    recorded_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS work_order_repairs;
DROP TABLE IF EXISTS work_order_comments;
DROP TABLE IF EXISTS work_order_assignments;
