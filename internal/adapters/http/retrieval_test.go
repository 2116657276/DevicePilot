package httpadapter

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type fallbackAgent struct{}

func (fallbackAgent) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{Retrieval: &knowledge.Retrieval{Mode: knowledge.RetrievalTextFallback, FallbackReasons: []knowledge.EmbeddingFailure{knowledge.EmbeddingQueueFull}}}, nil
}

func TestDiagnosticRetrievalProjection(t *testing.T) {
	store := memory.NewStore()
	passwords := application.BcryptPasswordHasher{Cost: 4}
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: passwords, Agent: fallbackAgent{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServer(app, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []identity.Role{identity.RoleCustomer, identity.RoleTechnician, identity.RoleSupportAgent, identity.RoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			ctx := t.Context()
			actor := addQualityUser(t, store, passwords, role, string(role)+"@example.test", time.Now())
			login, err := app.Login(ctx, application.LoginCommand{Email: actor.Email, Password: "correct horse"})
			if err != nil {
				t.Fatal(err)
			}
			dev, err := app.CreateDevice(ctx, application.CreateDeviceCommand{Actor: actor, Brand: "Voron", Model: "V2.4"})
			if err != nil {
				t.Fatal(err)
			}
			session, err := app.CreateDiagnosticSession(ctx, application.CreateDiagnosticSessionCommand{Actor: actor, DeviceID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			path := "/v1/diagnostic-sessions/" + session.ID.String()
			check := func(method, url string) string {
				t.Helper()
				req := httptest.NewRequest(method, url, nil)
				if method == http.MethodPost {
					req = httptest.NewRequest(method, url, strings.NewReader(`{"content":"无法确认的故障"}`))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("Idempotency-Key", "retrieval-replay-"+string(role))
				}
				req.Header.Set("Authorization", "Bearer "+login.SessionToken)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				body := w.Body.String()
				privileged := role == identity.RoleSupportAgent || role == identity.RoleAdmin
				var result diagnosticResultResponse
				switch {
				case method == http.MethodPost:
					if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
						t.Fatal(err)
					}
				case url == path:
					var history diagnosticSessionHistoryResponse
					if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil || len(history.Messages) != 1 || history.Messages[0].Result == nil {
						t.Fatalf("history: %s", body)
					}
					result = *history.Messages[0].Result
				default:
					_, data, ok := strings.Cut(body, "event: diagnosis.message\ndata: ")
					var msg diagnosticMessageResponse
					if !ok || json.Unmarshal([]byte(data), &msg) != nil || msg.Result == nil {
						t.Fatalf("SSE: %s", body)
					}
					result = *msg.Result
				}
				got := result.Retrieval
				if w.Code != http.StatusOK || got == nil || got.Mode != knowledge.RetrievalTextFallback ||
					got.Reason != "语义检索暂时不可用，本轮已使用文本检索。" ||
					strings.Contains(body, "fallbackReasons") != privileged || strings.Contains(body, "queue_full") != privileged {
					t.Fatalf("%s %s: %d %s", method, url, w.Code, body)
				}
				return body
			}
			first := check(http.MethodPost, path+"/messages")
			if replay := check(http.MethodPost, path+"/messages"); replay != first {
				t.Fatal("idempotent replay changed result")
			}
			check(http.MethodGet, path)
			check(http.MethodGet, "/v1/realtime/diagnosis?sessionId="+session.ID.String())
		})
	}
}
