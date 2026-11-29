-- +goose Up
-- The live runtime is deliberately a bounded single Pi agent. Historical
-- team audit rows remain readable, while all newly written rows reject the
-- retired route without rewriting prior audit evidence.

ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_route_check;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_route_check
    CHECK (route IN ('single', 'handoff')) NOT VALID;

-- +goose Down
ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_route_check;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_route_check
    CHECK (route IN ('single', 'team', 'handoff')) NOT VALID;
