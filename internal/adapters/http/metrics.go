package httpadapter

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/go-chi/chi/v5"
)

type serverMetrics struct {
	registry           *prometheus.Registry
	requests           *prometheus.CounterVec
	durations          *prometheus.HistogramVec
	logins             *prometheus.CounterVec
	retrievals         *prometheus.CounterVec
	diagnosticOutcomes *prometheus.CounterVec
	agentRuns          *prometheus.CounterVec
	agentDurations     *prometheus.HistogramVec
	agentHandoffs      *prometheus.CounterVec
	agentToolCalls     *prometheus.CounterVec
	agentToolDurations *prometheus.HistogramVec
	cachedToolCalls    *prometheus.CounterVec
}

func newServerMetrics() *serverMetrics {
	metrics := &serverMetrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests handled by the API.",
		}, []string{"route", "method", "status"}),
		durations: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "http_request_duration_seconds",
			Help: "HTTP request duration in seconds.",
		}, []string{"route", "method"}),
		logins: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "login_attempts_total",
			Help: "Login attempts classified by a fixed outcome.",
		}, []string{"outcome"}),
		retrievals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "knowledge_retrievals_total",
			Help: "Completed knowledge query executions by retrieval mode and bounded fallback reason.",
		}, []string{"mode", "reason"}),
		diagnosticOutcomes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "diagnostic_outcomes_total",
			Help: "Validated diagnostic outcomes classified by fixed capability and evidence states.",
		}, []string{"capability_status", "evidence_status", "escalated"}),
		agentRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_runs_total",
			Help: "Completed diagnostic Agent runs classified by a bounded provider and outcome.",
		}, []string{"provider", "outcome"}),
		agentDurations: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "agent_run_duration_seconds",
			Help:    "Diagnostic Agent execution duration by bounded phase.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30},
		}, []string{"phase"}),
		agentHandoffs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_handoffs_total",
			Help: "Agent handoffs classified by a bounded reason code.",
		}, []string{"reason"}),
		agentToolCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_tool_executions_total",
			Help: "Actual remote knowledge-tool executions by bounded tool and outcome.",
		}, []string{"tool", "outcome"}),
		agentToolDurations: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "agent_tool_execution_duration_seconds",
			Help:    "Actual remote knowledge-tool execution duration by bounded tool.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}, []string{"tool"}),
		cachedToolCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_cached_tool_calls_total",
			Help: "Run-scoped knowledge-tool reads served without a second MCP request.",
		}, []string{"provider"}),
	}
	metrics.registry.MustRegister(
		metrics.requests, metrics.durations, metrics.logins, metrics.diagnosticOutcomes, metrics.retrievals,
		metrics.agentRuns, metrics.agentDurations, metrics.agentHandoffs,
		metrics.agentToolCalls, metrics.agentToolDurations, metrics.cachedToolCalls,
	)
	return metrics
}

func (m *serverMetrics) registerDatabaseWait(get func() float64) {
	m.registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Name: "database_pool_empty_acquire_wait_seconds_total",
		Help: "Cumulative successful acquisition wait when the API database pool was empty.",
	}, get))
}

func (m *serverMetrics) registerOldestParseWait(get func(context.Context) (float64, error), timeout time.Duration) {
	m.registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "knowledge_parse_oldest_eligible_task_seconds",
		Help: "Seconds since the oldest waiting parse job became eligible. NaN means the query failed.",
	}, func() float64 {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		value, err := get(ctx)
		if err != nil {
			return math.NaN()
		}
		return value
	}))
}

func (m *serverMetrics) recordRetrieval(mode knowledge.RetrievalMode, reason knowledge.EmbeddingFailure) {
	m.retrievals.WithLabelValues(string(mode), string(reason)).Inc()
}

func (m *serverMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *serverMetrics) recordLogin(outcome string) {
	switch outcome {
	case "success", "unauthorized", "rate_limited", "error":
		m.logins.WithLabelValues(outcome).Inc()
	default:
		m.logins.WithLabelValues("error").Inc()
	}
}

// recordDiagnosticOutcome intentionally uses only finite control-plane states.
// It never records user/device/session identifiers, question text, citations,
// model output, or raw errors as Prometheus labels.
func (m *serverMetrics) recordDiagnosticOutcome(result diagnosis.Result) {
	capabilityStatus := "unscoped"
	if result.Capability != nil {
		switch string(result.Capability.Status) {
		case "supported", "needs_clarification", "boundary":
			capabilityStatus = string(result.Capability.Status)
		}
	}
	evidenceStatus := "not_applicable"
	if result.EvidenceAssessment != nil {
		switch result.EvidenceAssessment.Status {
		case "sufficient", "missing", "conflict", "not_applicable":
			evidenceStatus = result.EvidenceAssessment.Status
		}
	}
	m.diagnosticOutcomes.WithLabelValues(capabilityStatus, evidenceStatus, strconv.FormatBool(result.ShouldEscalate)).Inc()
}

// ObserveAgentRun implements application.AgentRunObserver. All labels are
// normalized to finite sets so no request content, device data, or model text
// can enter the Prometheus time-series key space.
func (m *serverMetrics) ObserveAgentRun(observation application.AgentRunObservation) {
	provider := normalizeAgentProvider(observation.Provider)
	m.agentRuns.WithLabelValues(provider, normalizeAgentOutcome(observation.Outcome)).Inc()
	m.observeAgentPhase("capability_gate", observation.CapabilityGateDuration)
	m.observeAgentPhase("runtime", observation.RuntimeDuration)
	m.observeAgentPhase("validation", observation.ValidationDuration)
	m.observeAgentPhase("persistence", observation.PersistenceDuration)
	m.observeAgentPhase("total", observation.TotalDuration)
	if observation.HandoffReason != "" {
		m.agentHandoffs.WithLabelValues(normalizeAgentHandoffReason(observation.HandoffReason)).Inc()
	}
	if observation.CachedToolCalls > 0 {
		m.cachedToolCalls.WithLabelValues(provider).Add(float64(observation.CachedToolCalls))
	}
	for _, tool := range observation.Tools {
		toolName := normalizeAgentToolName(tool.ToolName)
		m.agentToolCalls.WithLabelValues(toolName, normalizeAgentToolOutcome(tool.Outcome)).Inc()
		if tool.Duration > 0 {
			m.agentToolDurations.WithLabelValues(toolName).Observe(tool.Duration.Seconds())
		}
	}
}

func (m *serverMetrics) observeAgentPhase(phase string, duration time.Duration) {
	if duration > 0 {
		m.agentDurations.WithLabelValues(phase).Observe(duration.Seconds())
	}
}

func normalizeAgentProvider(value string) string {
	switch value {
	case "pi", "capability-gate", "unavailable", "unknown":
		return value
	default:
		return "other"
	}
}

func normalizeAgentOutcome(value string) string {
	switch value {
	case "succeeded", "handed_off", "safe_degraded", "persistence_failed":
		return value
	default:
		return "other"
	}
}

func normalizeAgentHandoffReason(value string) string {
	switch value {
	case "capability_boundary", "no_evidence", "safety_risk", "runtime_timeout", "mcp_timeout", "runtime_unavailable", "invalid_citation", "evidence_missing", "citation_validation_failed", "evidence_binding_failed", "evidence_conflict", "dependency_unavailable", "protocol_error", "unauthorized", "forbidden", "policy_denied":
		return value
	default:
		return "other"
	}
}

func normalizeAgentToolName(value string) string {
	switch value {
	case "get_device_context", "lookup_fault_code", "search_knowledge", "get_document_section", "search_approved_cases", "resolve_device_model", "list_supported_models":
		return value
	default:
		return "other"
	}
}

func normalizeAgentToolOutcome(value string) string {
	switch value {
	case "success", "empty", "failed", "timeout", "denied":
		return value
	default:
		return "other"
	}
}

func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		wrapped := &metricsResponseWriter{ResponseWriter: w}
		next.ServeHTTP(wrapped, r)
		status := wrapped.status
		if status == 0 {
			status = http.StatusOK
		}
		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unmatched"
		}
		method := normalizeMetricMethod(r.Method)
		s.metrics.requests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
		s.metrics.durations.WithLabelValues(route, method).Observe(time.Since(started).Seconds())
	})
}

func normalizeMetricMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

type metricsResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *metricsResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *metricsResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func (w *metricsResponseWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *metricsResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
