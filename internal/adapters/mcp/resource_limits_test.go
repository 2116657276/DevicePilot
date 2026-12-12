package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/2116657276/DevicePilot/internal/application"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/google/uuid"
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

func TestMCPActiveTurnRetainsCapacityUnderOrdinaryOverload(t *testing.T) {
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	turns := &TurnRegistry{}
	deadline := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	token := turnTokenPrefix + "test-active"
	turns.turns.Store(token, turn{Context: ctx, request: application.AgentRunRequest{
		Actor: actor, Deadline: deadline, Evidence: &application.EvidencePolicy{},
	}})
	server := &Server{
		turns: turns, internalSharedSecret: "test-only",
		authenticate:     func(context.Context, string) (identity.User, error) { return actor, nil },
		actorConcurrency: newActorConcurrencyLimiter(1), requestSlots: make(chan struct{}, 1),
		callbackConcurrency: newActorConcurrencyLimiter(1), callbackSlots: make(chan struct{}, 1),
	}
	server.requestSlots <- struct{}{}
	request := func(token string, internal bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		if internal {
			req.Header.Set("X-DevicePilot-External-Egress", "approved-sources")
			req.Header.Set("X-Internal-Shared-Secret", "test-only")
		}
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, req)
		return recorder
	}
	if result := request("ordinary", false); result.Code != 429 || result.Header().Get("Retry-After") != "1" {
		t.Fatalf("ordinary MCP overload: HTTP %d, %s", result.Code, result.Body.String())
	}
	if result := request(token, true); result.Code != 200 {
		t.Fatalf("active turn callback: HTTP %d, %s", result.Code, result.Body.String())
	}
	if result := request(token, false); result.Code != 401 {
		t.Fatalf("unverified callback: HTTP %d, %s", result.Code, result.Body.String())
	}
	server.callbackSlots <- struct{}{}
	if result := request(token, true); result.Code != 429 {
		t.Fatalf("callback own limit: HTTP %d, %s", result.Code, result.Body.String())
	}
	t.Log("ordinary lane full: MCP 429; authenticated same-actor callback: 200; unverified callback: 401; callback own limit: 429")
}
