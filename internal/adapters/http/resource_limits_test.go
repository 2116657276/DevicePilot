package httpadapter

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func TestActorConcurrencyLimiterReleasesCapacity(t *testing.T) {
	limiter := newActorConcurrencyLimiter(2)
	actorID := uuid.New()
	if !limiter.Acquire(actorID) || !limiter.Acquire(actorID) {
		t.Fatal("expected the first two diagnostic calls to acquire capacity")
	}
	if limiter.Acquire(actorID) {
		t.Fatal("third diagnostic call exceeded the actor concurrency limit")
	}
	limiter.Release(actorID)
	if !limiter.Acquire(actorID) {
		t.Fatal("released diagnostic capacity was not reusable")
	}
	limiter.Release(actorID)
	limiter.Release(actorID)
}

func TestResourceRateLimiterDefaultsAreExplicit(t *testing.T) {
	if got := newRateLimiter(0, 5).limit; got != 5 {
		t.Fatalf("registration default rate limit = %d, want 5", got)
	}
	if got := newRateLimiter(0, 10).limit; got != 10 {
		t.Fatalf("diagnostic default rate limit = %d, want 10", got)
	}
}

type blockingDiagnosticAgent struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (a *blockingDiagnosticAgent) Run(ctx context.Context, _ application.AgentRunRequest) (application.AgentResult, error) {
	a.calls.Add(1)
	a.started <- struct{}{}
	select {
	case <-a.release:
		return application.AgentResult{Result: diagnosis.Result{Summary: "需要人工接管", Steps: []string{"提供完整设备状态"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"资料不足"}, ShouldEscalate: true}}, nil
	case <-ctx.Done():
		return application.AgentResult{}, ctx.Err()
	}
}

func TestHTTPDiagnosticConcurrencyLimitIsActorBound(t *testing.T) {
	blockingAgent := &blockingDiagnosticAgent{started: make(chan struct{}, 3), release: make(chan struct{})}
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: blockingAgent})
	if err != nil {
		t.Fatal(err)
	}
	user, err := app.Register(context.Background(), application.RegisterCommand{Email: "diagnostic-limit@example.com", Password: "correct horse", DisplayName: "Diagnostic Limit"})
	if err != nil {
		t.Fatal(err)
	}
	login, err := app.Login(context.Background(), application.LoginCommand{Email: user.Email, Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := app.CreateDevice(context.Background(), application.CreateDeviceCommand{Actor: user, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := app.CreateDiagnosticSession(context.Background(), application.CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithOptions(app, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), ServerOptions{DiagnosticRateLimitPerMinute: 100, DiagnosticConcurrencyPerActor: 2})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	responses := make(chan *http.Response, 2)
	var group sync.WaitGroup
	for index := 0; index < 2; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			responses <- doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/diagnostic-sessions/"+session.ID.String()+"/messages", login.SessionToken, map[string]any{"content": "温度异常"}, map[string]string{"Idempotency-Key": "diagnostic-limit-000" + string(rune('1'+index))})
		}(index)
	}
	for index := 0; index < 2; index++ {
		select {
		case <-blockingAgent.started:
		case <-time.After(time.Second):
			t.Fatal("diagnostic calls did not reach the agent")
		}
	}
	third := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/diagnostic-sessions/"+session.ID.String()+"/messages", login.SessionToken, map[string]any{"content": "第三次温度异常"}, map[string]string{"Idempotency-Key": "diagnostic-limit-0003"})
	if third.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third diagnostic status = %d, body = %s", third.StatusCode, readBody(third))
	}
	third.Body.Close()
	if got := blockingAgent.calls.Load(); got != 2 {
		t.Fatalf("third diagnostic reached agent, calls = %d", got)
	}
	close(blockingAgent.release)
	group.Wait()
	close(responses)
	for response := range responses {
		response.Body.Close()
	}
	if blockingAgent.calls.Load() != 2 {
		t.Fatal("diagnostic calls did not release cleanly")
	}
}
