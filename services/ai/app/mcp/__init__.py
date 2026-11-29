"""Read-only Knowledge MCP client for the Go control plane."""

from app.mcp.client import KnowledgeMCPClient, KnowledgeMCPError

__all__ = ["KnowledgeMCPClient", "KnowledgeMCPError"]
