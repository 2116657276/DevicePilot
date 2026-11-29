-- +goose Up
-- Local, bounded Pi controller statistics only. No prompts, tool bodies,
-- provider responses, credentials, or chain-of-thought are persisted.

ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS tool_turns integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS deferred_tool_calls integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cancellation_reason text;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_pi_turn_usage_check CHECK (
        tool_turns BETWEEN 0 AND 8 AND deferred_tool_calls BETWEEN 0 AND 64
    ),
    ADD CONSTRAINT agent_runs_cancellation_reason_check CHECK (
        cancellation_reason IS NULL OR char_length(cancellation_reason) BETWEEN 1 AND 120
    );

-- +goose Down
ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_cancellation_reason_check,
    DROP CONSTRAINT IF EXISTS agent_runs_pi_turn_usage_check;

ALTER TABLE agent_runs
    DROP COLUMN IF EXISTS cancellation_reason,
    DROP COLUMN IF EXISTS deferred_tool_calls,
    DROP COLUMN IF EXISTS tool_turns;
