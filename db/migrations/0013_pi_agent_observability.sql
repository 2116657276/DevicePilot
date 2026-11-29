-- +goose Up
-- Bounded orchestration metadata only. Prompts, model responses, tool bodies,
-- session tokens, API keys, and chain-of-thought remain intentionally absent.

ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS runtime text NOT NULL DEFAULT 'pi',
    ADD COLUMN IF NOT EXISTS route text NOT NULL DEFAULT 'single',
    ADD COLUMN IF NOT EXISTS model_calls integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS tool_calls integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS input_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS output_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS estimated_cost_usd numeric(18, 8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS orchestration_version text NOT NULL DEFAULT 'pi-single.v2',
    ADD COLUMN IF NOT EXISTS safety_policy_version text NOT NULL DEFAULT 'device-safety.v1';

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_route_check CHECK (route IN ('single', 'team', 'handoff')),
    ADD CONSTRAINT agent_runs_usage_check CHECK (
        model_calls >= 0 AND tool_calls >= 0 AND input_tokens >= 0 AND output_tokens >= 0 AND estimated_cost_usd >= 0
    ),
    ADD CONSTRAINT agent_runs_runtime_length_check CHECK (char_length(runtime) BETWEEN 1 AND 40),
    ADD CONSTRAINT agent_runs_orchestration_version_length_check CHECK (char_length(orchestration_version) BETWEEN 1 AND 120),
    ADD CONSTRAINT agent_runs_safety_policy_version_length_check CHECK (char_length(safety_policy_version) BETWEEN 1 AND 120);

-- +goose Down
ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_safety_policy_version_length_check,
    DROP CONSTRAINT IF EXISTS agent_runs_orchestration_version_length_check,
    DROP CONSTRAINT IF EXISTS agent_runs_runtime_length_check,
    DROP CONSTRAINT IF EXISTS agent_runs_usage_check,
    DROP CONSTRAINT IF EXISTS agent_runs_route_check;

ALTER TABLE agent_runs
    DROP COLUMN IF EXISTS safety_policy_version,
    DROP COLUMN IF EXISTS orchestration_version,
    DROP COLUMN IF EXISTS estimated_cost_usd,
    DROP COLUMN IF EXISTS output_tokens,
    DROP COLUMN IF EXISTS input_tokens,
    DROP COLUMN IF EXISTS tool_calls,
    DROP COLUMN IF EXISTS model_calls,
    DROP COLUMN IF EXISTS route,
    DROP COLUMN IF EXISTS runtime;
