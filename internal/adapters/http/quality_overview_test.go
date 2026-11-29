package httpadapter

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

type httpQualityReader struct{}

func (httpQualityReader) ReadQualityOverview(context.Context) (application.QualityOverview, error) {
	return application.QualityOverview{
		R10:            application.R10QualitySummary{Availability: application.QualityReportAvailable, Status: "quality_passed_coverage_limited", SupportedPositiveCount: 18},
		R10CoverageOps: application.R10CoverageOpsSummary{Availability: application.QualityReportAvailable, RunID: "20260809T120000Z", HighRiskTargetCount: 13, SupportedCount: 2, BlockedCount: 11, Items: []application.R10CoverageQueueItem{{CaseID: "r10-marlin-02", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", RiskLevel: "high", MissingEvidence: "safety_boundary", CandidateCount: 1, CandidateSourceIDs: []string{"source-1"}, Status: "coverage_gap", BlockerCode: "no_direct_evidence"}}},
		Portfolio:      application.PortfolioQualitySummary{Availability: application.QualityReportAvailable, ReleaseID: "r10-v4-initial-2026-08-20", ManifestID: "r10-v4-initial", SourceSnapshot: "source-snapshot", ToolRegistryVersion: "knowledge.read.v1", ReportSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	}, nil
}

func TestQualityOverviewAPIIsAdminOnlyAndReturnsSummary(t *testing.T) {
	store := memory.NewStore()
	now := time.Now().UTC()
	passwords := application.BcryptPasswordHasher{Cost: 4}
	admin := addQualityUser(t, store, passwords, identity.RoleAdmin, "quality-admin@example.test", now)
	customer := addQualityUser(t, store, passwords, identity.RoleCustomer, "quality-customer@example.test", now)
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: passwords, Agent: application.AgentRunner(agentUnavailableForKnowledgeTest{})})
	if err != nil {
		t.Fatal(err)
	}
	quality, err := application.NewQualityReportService(httpQualityReader{}, platform.RealClock{})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithOptions(app, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), ServerOptions{QualityReports: quality})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	adminLogin, err := app.Login(context.Background(), application.LoginCommand{Email: admin.Email, Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodGet, server.URL+"/v1/quality/overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+adminLogin.SessionToken)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("admin status = %d", response.StatusCode)
	}
	var body struct {
		R10 struct {
			Status                 string `json:"status"`
			SupportedPositiveCount int    `json:"supportedPositiveCount"`
		} `json:"r10"`
		R10CoverageOps struct {
			Availability        string `json:"availability"`
			HighRiskTargetCount int    `json:"highRiskTargetCount"`
			Items               []struct {
				CaseID             string   `json:"caseId"`
				CandidateSourceIDs []string `json:"candidateSourceIds"`
			} `json:"items"`
		} `json:"r10CoverageOps"`
		Portfolio struct {
			ReleaseID           string `json:"releaseId"`
			ManifestID          string `json:"manifestId"`
			SourceSnapshot      string `json:"sourceSnapshot"`
			ToolRegistryVersion string `json:"toolRegistryVersion"`
			ReportHash          string `json:"reportHash"`
		} `json:"portfolio"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.R10.Status != "quality_passed_coverage_limited" || body.R10.SupportedPositiveCount != 18 {
		t.Fatalf("response = %#v", body)
	}
	if body.R10CoverageOps.Availability != "available" || body.R10CoverageOps.HighRiskTargetCount != 13 || len(body.R10CoverageOps.Items) != 1 || body.R10CoverageOps.Items[0].CaseID != "r10-marlin-02" || body.R10CoverageOps.Items[0].CandidateSourceIDs[0] != "source-1" {
		t.Fatalf("coverage operations response = %#v", body.R10CoverageOps)
	}
	if body.Portfolio.ReleaseID != "r10-v4-initial-2026-08-20" || body.Portfolio.ManifestID != "r10-v4-initial" || body.Portfolio.SourceSnapshot != "source-snapshot" || body.Portfolio.ToolRegistryVersion != "knowledge.read.v1" || body.Portfolio.ReportHash != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("portfolio provenance response = %#v", body.Portfolio)
	}
	customerLogin, err := app.Login(context.Background(), application.LoginCommand{Email: customer.Email, Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	forbidden, err := http.NewRequest(http.MethodGet, server.URL+"/v1/quality/overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	forbidden.Header.Set("Authorization", "Bearer "+customerLogin.SessionToken)
	forbiddenResponse, err := server.Client().Do(forbidden)
	if err != nil {
		t.Fatal(err)
	}
	defer forbiddenResponse.Body.Close()
	if forbiddenResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("customer status = %d", forbiddenResponse.StatusCode)
	}
}

func addQualityUser(t *testing.T, store *memory.Store, passwords application.BcryptPasswordHasher, role identity.Role, email string, now time.Time) identity.User {
	t.Helper()
	user := identity.User{ID: uuid.New(), Email: email, DisplayName: email, Role: role, CreatedAt: now}
	hash, err := passwords.Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(context.Background(), user, hash, audit.Entry{ID: uuid.New(), ActorID: user.ID, ActorRole: user.Role, ObjectType: "user", ObjectID: user.ID, Action: "fixture", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return user
}
