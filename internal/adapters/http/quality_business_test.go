package httpadapter

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	capabilityadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func TestQualityBusinessReadModelsAreAdminOnly(t *testing.T) {
	store := memory.NewStore()
	now := time.Now().UTC()
	passwords := application.BcryptPasswordHasher{Cost: 4}
	admin := addQualityUser(t, store, passwords, identity.RoleAdmin, "quality-business-admin@example.test", now)
	customer := addQualityUser(t, store, passwords, identity.RoleCustomer, "quality-business-customer@example.test", now)
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: passwords, Agent: application.AgentRunner(agentUnavailableForKnowledgeTest{})})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..", "..")
	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := capabilityadapter.LoadRuntimeCapabilityRelease(filepath.Join(root, "data", "capabilities", "diagnostic-runtime-release.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capabilityadapter.LoadCapabilityReleaseDataset(filepath.Join(root, "eval", "capability", "capability-release-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := application.ValidatePublishedCapabilityRelease(release, manifest, dataset)
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := application.NewCapabilityReleaseProvenanceService(manifest, release, dataset, report, platform.RealClock{})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithOptions(app, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), ServerOptions{CapabilityReleaseProvenance: provenance})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	login := func(user identity.User) string {
		value, loginErr := app.Login(context.Background(), application.LoginCommand{Email: user.Email, Password: "correct horse"})
		if loginErr != nil {
			t.Fatal(loginErr)
		}
		return value.SessionToken
	}
	get := func(path, token string) *http.Response {
		request, requestErr := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, requestErr := server.Client().Do(request)
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		return response
	}
	response := get("/v1/quality/release-provenance", login(admin))
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		t.Fatalf("release provenance status = %d", response.StatusCode)
	}
	var body struct {
		Release struct {
			ReleaseID string `json:"releaseId"`
		} `json:"release"`
		Capabilities []struct {
			CapabilityID string `json:"capabilityId"`
		} `json:"capabilities"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	if body.Release.ReleaseID != "r10-v4-initial-2026-08-20" || len(body.Capabilities) != 3 {
		t.Fatalf("release provenance = %#v", body)
	}
	response = get("/v1/quality/repair-results", login(admin))
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		t.Fatalf("repair summary status = %d", response.StatusCode)
	}
	var repair struct {
		TotalCount int `json:"totalCount"`
	}
	if err := json.NewDecoder(response.Body).Decode(&repair); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	if repair.TotalCount != 0 {
		t.Fatalf("empty repair summary = %#v", repair)
	}
	response = get("/v1/quality/release-provenance", login(customer))
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("customer release provenance status = %d", response.StatusCode)
	}
}
