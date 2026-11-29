package httpadapter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func TestKnowledgeAdminAPI(t *testing.T) {
	store := memory.NewStore()
	clock := platform.RealClock{}
	passwords := application.BcryptPasswordHasher{Cost: 4}
	now := time.Now().UTC()
	admin := identity.User{ID: uuid.New(), Email: "knowledge-admin@example.com", DisplayName: "Knowledge Admin", Role: identity.RoleAdmin, CreatedAt: now}
	passwordHash, err := passwords.Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(nilContext(), admin, passwordHash, audit.Entry{ID: uuid.New(), ActorID: admin.ID, ActorRole: admin.Role, ObjectType: "user", ObjectID: admin.ID, Action: "fixture", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: clock, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: passwords, Agent: application.AgentRunner(agentUnavailableForKnowledgeTest{})})
	if err != nil {
		t.Fatal(err)
	}
	knowledgeService, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithKnowledge(app, knowledgeService, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	login, err := app.Login(nilContext(), application.LoginCommand{Email: admin.Email, Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("# Ender-3 V2\n\nCheck the temperature safety path.")
	digest := sha256.Sum256(content)
	manifest := map[string]any{
		"sourceId": "admin-api-source", "title": "Admin API fixture", "publisher": "Creality", "canonicalUrl": "https://example.test/admin-api-source",
		"retrievedAt": now.Format(time.RFC3339), "revision": "v1", "license": "test", "allowedUse": "internal test",
		"contentSha256": hex.EncodeToString(digest[:]), "applicableBrands": []string{"Creality"}, "applicableModels": []string{"Ender-3 V2"},
		"documentType": "manual", "language": "en", "visibility": "internal", "reviewStatus": "approved", "fileMediaType": "text/markdown",
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	request := multipartKnowledgeRequest(t, server.URL+"/v1/knowledge/sources", login.SessionToken, manifestBytes, content)
	request.Header.Set("Idempotency-Key", "knowledge-admin-create-01")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("create source status = %d, body = %s", response.StatusCode, readBody(response))
	}
	var created knowledgeRevisionResponse
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if created.ID == uuid.Nil || created.Status != knowledge.RevisionPending || created.SourceID != "admin-api-source" {
		t.Fatalf("unexpected created revision = %#v", created)
	}
	replayedCreate := multipartKnowledgeRequest(t, server.URL+"/v1/knowledge/sources", login.SessionToken, manifestBytes, content)
	replayedCreate.Header.Set("Idempotency-Key", "knowledge-admin-create-01")
	replayedResponse, err := server.Client().Do(replayedCreate)
	if err != nil {
		t.Fatal(err)
	}
	if replayedResponse.StatusCode != http.StatusAccepted {
		t.Fatalf("create replay status = %d, body = %s", replayedResponse.StatusCode, readBody(replayedResponse))
	}
	var replayed knowledgeRevisionResponse
	if err := json.NewDecoder(replayedResponse.Body).Decode(&replayed); err != nil {
		t.Fatal(err)
	}
	replayedResponse.Body.Close()
	if replayed.ID != created.ID || replayed.Status != created.Status || !replayed.CreatedAt.Equal(created.CreatedAt) || !replayed.UpdatedAt.Equal(created.UpdatedAt) {
		t.Fatalf("create replay changed the first response: first=%#v replay=%#v", created, replayed)
	}

	list := authorizedRequest(t, http.MethodGet, server.URL+"/v1/knowledge/sources?pageSize=1", login.SessionToken, nil)
	listResponse, err := server.Client().Do(list)
	if err != nil {
		t.Fatal(err)
	}
	if listResponse.StatusCode != http.StatusOK {
		t.Fatalf("list source status = %d, body = %s", listResponse.StatusCode, readBody(listResponse))
	}
	var listed knowledgeSourceListResponse
	if err := json.NewDecoder(listResponse.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	listResponse.Body.Close()
	if len(listed.Items) != 1 || listed.Items[0].SourceID != "admin-api-source" || listed.Items[0].Revision != "v1" {
		t.Fatalf("unexpected source list = %#v", listed)
	}

	detail := authorizedRequest(t, http.MethodGet, server.URL+"/v1/knowledge/sources/admin-api-source", login.SessionToken, nil)
	detailResponse, err := server.Client().Do(detail)
	if err != nil {
		t.Fatal(err)
	}
	if detailResponse.StatusCode != http.StatusOK {
		t.Fatalf("source detail status = %d, body = %s", detailResponse.StatusCode, readBody(detailResponse))
	}
	var detailBody knowledgeSourceResponse
	if err := json.NewDecoder(detailResponse.Body).Decode(&detailBody); err != nil {
		t.Fatal(err)
	}
	detailResponse.Body.Close()
	if len(detailBody.Revisions) != 1 || detailBody.Revisions[0].ID != created.ID {
		t.Fatalf("source detail omitted revision history = %#v", detailBody)
	}

	if err := store.StartKnowledgeRevision(nilContext(), admin, created.ID, now, audit.Entry{ID: uuid.New(), ActorID: admin.ID, ActorRole: admin.Role, ObjectType: "knowledge_revision", ObjectID: created.ID, Action: "fixture_start", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.FailKnowledgeRevision(nilContext(), admin, created.ID, knowledge.RevisionFailed, "fixture parser failed", now, audit.Entry{ID: uuid.New(), ActorID: admin.ID, ActorRole: admin.Role, ObjectType: "knowledge_revision", ObjectID: created.ID, Action: "fixture_failed", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	retry := authorizedRequest(t, http.MethodPost, server.URL+"/v1/knowledge/revisions/"+created.ID.String()+"/retry", login.SessionToken, nil)
	retry.Header.Set("Idempotency-Key", "knowledge-admin-retry-01")
	retryResponse, err := server.Client().Do(retry)
	if err != nil {
		t.Fatal(err)
	}
	if retryResponse.StatusCode != http.StatusAccepted {
		t.Fatalf("retry status = %d, body = %s", retryResponse.StatusCode, readBody(retryResponse))
	}
	retryResponse.Body.Close()

	if err := store.FailKnowledgeRevision(nilContext(), admin, created.ID, knowledge.RevisionNeedsReview, "fixture needs review", now, audit.Entry{ID: uuid.New(), ActorID: admin.ID, ActorRole: admin.Role, ObjectType: "knowledge_revision", ObjectID: created.ID, Action: "fixture_review", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	revoke := authorizedRequest(t, http.MethodPost, server.URL+"/v1/knowledge/revisions/"+created.ID.String()+"/revoke", login.SessionToken, nil)
	revoke.Header.Set("Idempotency-Key", "knowledge-admin-revoke-01")
	revokeResponse, err := server.Client().Do(revoke)
	if err != nil {
		t.Fatal(err)
	}
	if revokeResponse.StatusCode != http.StatusOK {
		t.Fatalf("revoke status = %d, body = %s", revokeResponse.StatusCode, readBody(revokeResponse))
	}
	revokeResponse.Body.Close()
	revokeReplay := authorizedRequest(t, http.MethodPost, server.URL+"/v1/knowledge/revisions/"+created.ID.String()+"/revoke", login.SessionToken, nil)
	revokeReplay.Header.Set("Idempotency-Key", "knowledge-admin-revoke-01")
	revokeReplayResponse, err := server.Client().Do(revokeReplay)
	if err != nil {
		t.Fatal(err)
	}
	if revokeReplayResponse.StatusCode != http.StatusOK {
		t.Fatalf("revoke replay status = %d, body = %s", revokeReplayResponse.StatusCode, readBody(revokeReplayResponse))
	}
	revokeReplayResponse.Body.Close()

	customer, err := app.Register(nilContext(), application.RegisterCommand{Email: "knowledge-customer@example.com", Password: "correct horse", DisplayName: "Customer"})
	if err != nil {
		t.Fatal(err)
	}
	customerLogin, err := app.Login(nilContext(), application.LoginCommand{Email: customer.Email, Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	forbidden := authorizedRequest(t, http.MethodGet, server.URL+"/v1/knowledge/sources", customerLogin.SessionToken, nil)
	forbiddenResponse, err := server.Client().Do(forbidden)
	if err != nil {
		t.Fatal(err)
	}
	if forbiddenResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("customer knowledge status = %d, body = %s", forbiddenResponse.StatusCode, readBody(forbiddenResponse))
	}
	forbiddenResponse.Body.Close()
}

type agentUnavailableForKnowledgeTest struct{}

func (agentUnavailableForKnowledgeTest) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{}, nil
}

func nilContext() context.Context { return context.Background() }

func multipartKnowledgeRequest(t *testing.T, url, token string, manifest, content []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("manifest", string(manifest)); err != nil {
		t.Fatal(err)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="file"; filename="fixture.md"`)
	header.Set("Content-Type", "text/markdown")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, url, &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func authorizedRequest(t *testing.T, method, url, token string, body io.Reader) *http.Request {
	t.Helper()
	request, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	return request
}
