-- +goose Up
-- Historical Pydantic rows retain their pre-Pi counters. The relation applies
-- only to locally validated Pi results, and cancellation values are closed.

ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_cancellation_reason_check;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_pi_count_relation_check CHECK (
        runtime <> 'pi' OR (tool_calls <= tool_turns AND tool_turns <= model_calls)
    ) NOT VALID,
    ADD CONSTRAINT agent_runs_cancellation_reason_check CHECK (
        cancellation_reason IS NULL OR cancellation_reason IN ('runtime_timeout', 'mcp_timeout')
    ) NOT VALID;

-- +goose Down
ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_cancellation_reason_check,
    DROP CONSTRAINT IF EXISTS agent_runs_pi_count_relation_check;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_cancellation_reason_check CHECK (
        cancellation_reason IS NULL OR char_length(cancellation_reason) BETWEEN 1 AND 120
    );
