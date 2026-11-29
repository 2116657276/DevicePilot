package httpadapter

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
)

func TestAgentMetricsUseBoundedLabelsAndExcludeExecutionContent(t *testing.T) {
	metrics := newServerMetrics()
	metrics.ObserveAgentRun(application.AgentRunObservation{
		Provider:               "unregistered-provider",
		Outcome:                "succeeded",
		HandoffReason:          "untrusted-model-reason",
		CapabilityGateDuration: 5 * time.Millisecond,
		RuntimeDuration:        10 * time.Millisecond,
		ValidationDuration:     3 * time.Millisecond,
		PersistenceDuration:    2 * time.Millisecond,
		TotalDuration:          20 * time.Millisecond,
		CachedToolCalls:        2,
		Tools: []application.AgentToolObservation{
			{ToolName: "search_knowledge", Outcome: "success", Duration: 6 * time.Millisecond},
			{ToolName: "untrusted-tool", Outcome: "untrusted-outcome", Duration: time.Millisecond},
		},
	})

	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	body := recorder.Body.String()
	for _, expected := range []string{
		"agent_runs_total", `provider="other"`, `outcome="succeeded"`,
		"agent_handoffs_total", `reason="other"`,
		"agent_cached_tool_calls_total", "agent_tool_executions_total",
		`tool="search_knowledge"`, `tool="other"`, `outcome="other"`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("metrics did not contain %q: %s", expected, body)
		}
	}
	for _, forbidden := range []string{"unregistered-provider", "untrusted-model-reason", "untrusted-tool", "untrusted-outcome"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("metrics leaked execution content %q: %s", forbidden, body)
		}
	}
}
