"""R4 diagnostic Agent boundary.

The package deliberately exposes only the versioned request/result contracts and
the small runner used by the internal FastAPI endpoint.  Authentication,
authorization, persistence, and work-order writes remain in Go.
"""

from app.agent.contracts import AgentRequest, AgentResult, DiagnosticResult
from app.agent.runner import AgentRunner, StrictDeepSeekRunner, build_default_runner

__all__ = [
    "AgentRequest",
    "AgentResult",
    "AgentRunner",
    "DiagnosticResult",
    "StrictDeepSeekRunner",
    "build_default_runner",
]
