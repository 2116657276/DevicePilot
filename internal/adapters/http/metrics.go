package httpadapter

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/go-chi/chi/v5"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
)

type serverMetrics struct {
	registry           *prometheus.Registry
	requests           *prometheus.CounterVec
	durations          *prometheus.HistogramVec
	logins             *prometheus.CounterVec
	diagnosticOutcomes *prometheus.CounterVec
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
		diagnosticOutcomes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "diagnostic_outcomes_total",
			Help: "Validated diagnostic outcomes classified by fixed capability and evidence states.",
		}, []string{"capability_status", "evidence_status", "escalated"}),
	}
	metrics.registry.MustRegister(metrics.requests, metrics.durations, metrics.logins, metrics.diagnosticOutcomes)
	return metrics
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
