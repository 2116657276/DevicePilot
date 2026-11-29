from __future__ import annotations

from pathlib import Path

SERVICE_ROOT = Path(__file__).parents[1]
APP_ROOT = SERVICE_ROOT / "app"
PROJECT_FILE = SERVICE_ROOT / "pyproject.toml"
REPOSITORY_ROOT = SERVICE_ROOT.parents[1]


def test_python_service_has_no_online_agent_or_mcp_runtime_files() -> None:
    legacy_paths = (
        APP_ROOT / "agent",
        APP_ROOT / "mcp",
    )

    present = [path for path in legacy_paths if path.exists()]

    assert not present, f"legacy Python online runtime paths must be removed: {present}"


def test_python_service_main_exposes_only_data_service_contracts() -> None:
    source = (APP_ROOT / "main.py").read_text(encoding="utf-8")
    forbidden_tokens = (
        "app.agent",
        "app.mcp",
        "AgentRunner",
        "AgentRequest",
        "AgentResult",
        "build_default_runner",
        "AgentExecutionError",
        "/internal/v1/agent/run",
        "pydantic_ai",
        "DeepSeekProvider",
        "OpenAIProvider",
    )

    for token in forbidden_tokens:
        assert token not in source, f"Python data service still references removed online runtime: {token}"


def test_python_dependencies_exclude_online_agent_framework() -> None:
    source = PROJECT_FILE.read_text(encoding="utf-8")

    assert "pydantic-ai" not in source


def test_production_startup_has_no_python_mcp_smoke_entrypoint() -> None:
    production_scripts = (
        REPOSITORY_ROOT / "Makefile",
        REPOSITORY_ROOT / "scripts" / "devicecopilot.sh",
        REPOSITORY_ROOT / "scripts" / "devicecopilot-local.sh",
        REPOSITORY_ROOT / "scripts" / "devicecopilot-demo.sh",
    )
    forbidden_tokens = ("app.mcp", "/internal/v1/agent/run")

    for script in production_scripts:
        source = script.read_text(encoding="utf-8")
        for token in forbidden_tokens:
            assert token not in source, f"production startup still references removed Python runtime: {script} -> {token}"


def test_python_service_retains_parser_and_embedding_entrypoints() -> None:
    source = (APP_ROOT / "main.py").read_text(encoding="utf-8")

    assert "/internal/v1/documents/parse" in source
    assert "/internal/v1/embeddings" in source
