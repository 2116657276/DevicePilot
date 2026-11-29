-- +goose Up
-- A cache count is execution metadata only. It records run-scoped reuse of a
-- successful read; no prompt, tool arguments, tool body, or evidence payload
-- is persisted here.

ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS cached_tool_calls integer NOT NULL DEFAULT 0;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_cached_tool_calls_check CHECK (
        cached_tool_calls BETWEEN 0 AND 8
    ) NOT VALID;

ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_pi_count_relation_check;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_pi_count_relation_check CHECK (
        runtime <> 'pi' OR (
            tool_calls + cached_tool_calls <= tool_turns
            AND tool_turns <= model_calls
        )
    ) NOT VALID;

-- +goose Down
ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_pi_count_relation_check,
    DROP CONSTRAINT IF EXISTS agent_runs_cached_tool_calls_check;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_pi_count_relation_check CHECK (
        runtime <> 'pi' OR (tool_calls <= tool_turns AND tool_turns <= model_calls)
    ) NOT VALID;

ALTER TABLE agent_runs
    DROP COLUMN IF EXISTS cached_tool_calls;
