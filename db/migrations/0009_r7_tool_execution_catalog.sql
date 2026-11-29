-- +goose Up
-- R7.3: persist the two read-only model catalog tools introduced by R7.

ALTER TABLE tool_executions
    DROP CONSTRAINT IF EXISTS tool_executions_tool_name_check;

ALTER TABLE tool_executions
    ADD CONSTRAINT tool_executions_tool_name_check
    CHECK (tool_name IN (
        'get_device_context',
        'lookup_fault_code',
        'search_knowledge',
        'get_document_section',
        'search_approved_cases',
        'resolve_device_model',
        'list_supported_models'
    ));

-- +goose Down
ALTER TABLE tool_executions
    DROP CONSTRAINT IF EXISTS tool_executions_tool_name_check;

ALTER TABLE tool_executions
    ADD CONSTRAINT tool_executions_tool_name_check
    CHECK (tool_name IN (
        'get_device_context',
        'lookup_fault_code',
        'search_knowledge',
        'get_document_section',
        'search_approved_cases'
    ));
