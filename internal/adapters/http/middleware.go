package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

type contextKey string

const (
	traceIDKey contextKey = "trace_id"
	actorKey   contextKey = "actor"
)

func generatedParameterError(w http.ResponseWriter, r *http.Request, _ error) {
	writeProblem(w, r, http.StatusUnprocessableEntity, "validation_error", "请求参数不合法")
}

// securityHeadersMiddleware applies response headers that are safe for both
// JSON API responses and the internal MCP endpoint. The API does not serve
// browser HTML, so the CSP intentionally has no script/style/source grants.
// HSTS is deliberately omitted because local development uses plain HTTP.
func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		next.ServeHTTP(w, r)
	})
}

func requiresAuthentication(r *http.Request) bool {
	path := r.URL.Path
	if path == "/v1/auth/login" || path == "/v1/auth/register" {
		return false
	}
	// Default-protect every versioned endpoint. New sensitive routes cannot be
	// accidentally exposed merely because this allowlist was not updated.
	return strings.HasPrefix(path, "/v1/")
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeAppError(w, r, domain.ErrUnauthorized)
			return
		}
		actor, err := s.app.Authenticate(r.Context(), token)
		if err != nil {
			writeAppError(w, r, domain.ErrUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey, actor)))
	})
}

func bearerToken(r *http.Request) string {
	parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func (s *Server) requestMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID := strings.TrimSpace(r.Header.Get("X-Trace-Id"))
		if traceID == "" || len(traceID) > 128 {
			traceID = uuid.New().String()
		}
		w.Header().Set("X-Trace-Id", traceID)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), traceIDKey, traceID)))
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("http handler panic", "trace_id", traceIDFromContext(r.Context()))
				writeProblem(w, r, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if isRequestBodyTooLarge(err) {
			writePayloadTooLarge(w, r, "请求体超过大小限制")
			return false
		}
		writeAppError(w, r, domain.ErrValidation)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeAppError(w, r, domain.ErrValidation)
		return false
	}
	return true
}

func isRequestBodyTooLarge(err error) bool {
	var maxBytesError *http.MaxBytesError
	return errors.As(err, &maxBytesError)
}

func writeAppError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, detail := httpError(err)
	writeProblem(w, r, status, code, detail)
}

func writeRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration, detail string) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	seconds := int64((retryAfter + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	writeProblem(w, r, http.StatusTooManyRequests, "rate_limited", detail)
}

func writePayloadTooLarge(w http.ResponseWriter, r *http.Request, detail string) {
	writeProblem(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", detail)
}

func httpError(err error) (int, string, string) {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return http.StatusUnprocessableEntity, "validation_error", "请求参数不合法"
	case errors.Is(err, domain.ErrUnauthorized):
		return http.StatusUnauthorized, "unauthorized", "登录状态无效或已过期"
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, "forbidden", "当前身份无权执行该操作"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found", "资源不存在或当前身份不可见"
	case errors.Is(err, domain.ErrIdempotencyConflict):
		return http.StatusConflict, "idempotency_conflict", "幂等键已绑定到不同请求"
	case errors.Is(err, domain.ErrIdempotencyInProgress):
		return http.StatusConflict, "idempotency_in_progress", "相同幂等请求仍在处理中，请稍后使用同一幂等键重试"
	case errors.Is(err, domain.ErrAlreadyConsumed):
		return http.StatusConflict, "approval_already_consumed", "确认令牌已经消费"
	case errors.Is(err, domain.ErrExpired):
		return http.StatusConflict, "approval_expired", "确认令牌已过期"
	case errors.Is(err, domain.ErrInvalidTransition):
		return http.StatusConflict, "invalid_state_transition", "工单状态转移不被允许"
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, "conflict", "资源状态或唯一约束发生冲突"
	case errors.Is(err, domain.ErrDependency):
		return http.StatusServiceUnavailable, "dependency_unavailable", "依赖服务暂时不可用，已保留人工接管路径"
	default:
		return http.StatusInternalServerError, "internal_error", "服务暂时不可用"
	}
}

func appErrorCode(err error) string {
	_, code, _ := httpError(err)
	return code
}

func writeSSEEvent(w io.Writer, id, event string, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		return
	}
	if id != "" {
		_, _ = fmt.Fprintf(w, "id: %s\n", id)
	}
	if event != "" {
		_, _ = fmt.Fprintf(w, "event: %s\n", event)
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
}

func writeSSEComment(w io.Writer, value string) {
	_, _ = fmt.Fprintf(w, ": %s\n\n", value)
}

func writeProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	detailValue := detail
	writeJSON(w, status, Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code, Detail: &detailValue, TraceId: traceIDFromContext(r.Context())})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func actorFromContext(ctx context.Context) identity.User {
	value, _ := ctx.Value(actorKey).(identity.User)
	return value
}

func traceIDFromContext(ctx context.Context) string {
	value, _ := ctx.Value(traceIDKey).(string)
	return value
}
