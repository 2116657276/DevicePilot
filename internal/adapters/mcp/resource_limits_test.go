package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

func TestActorConcurrencyLimiterReleasesCapacity(t *testing.T) {
	limiter := newActorConcurrencyLimiter(2)
	actorID := uuid.New()
	if !limiter.Acquire(actorID) || !limiter.Acquire(actorID) {
		t.Fatal("expected first two MCP requests to acquire capacity")
	}
	if limiter.Acquire(actorID) {
		t.Fatal("third MCP request exceeded actor concurrency limit")
	}
	limiter.Release(actorID)
	if !limiter.Acquire(actorID) {
		t.Fatal("released MCP capacity was not reusable")
	}
	limiter.Release(actorID)
	limiter.Release(actorID)
}

func TestServeHTTPRejectsMCPRequestWhenActorCapacityIsExhausted(t *testing.T) {
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	server := &Server{
		authenticate:     func(context.Context, string) (identity.User, error) { return actor, nil },
		actorConcurrency: newActorConcurrencyLimiter(1),
	}
	if !server.actorConcurrency.Acquire(actor.ID) {
		t.Fatal("failed to reserve the test actor capacity")
	}
	defer server.actorConcurrency.Release(actor.ID)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q", recorder.Header().Get("Retry-After"))
	}
	if !strings.Contains(recorder.Body.String(), `"rate_limited"`) {
		t.Fatalf("body = %s", recorder.Body.String())
	}
}

func TestWriteRPCResponsesRejectsOversizedPayload(t *testing.T) {
	response := rpcResponse{JSONRPC: "2.0", ID: []byte(`1`), Result: strings.Repeat("x", maxResponseBytes)}
	recorder := httptest.NewRecorder()
	writeRPCResponses(recorder, []rpcResponse{response}, false)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"response_too_large"`) {
		t.Fatalf("body = %s", recorder.Body.String())
	}
}

func TestNewServerRejectsMissingDependencies(t *testing.T) {
	if _, err := NewServer(Options{Authenticate: func(context.Context, string) (identity.User, error) { return identity.User{}, domain.ErrUnauthorized }}); err == nil {
		t.Fatal("expected missing tools dependency to be rejected")
	}
}
