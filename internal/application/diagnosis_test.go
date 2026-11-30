package application_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type turnFactAgent struct {
	requests []AgentRunRequest
}

func (a *turnFactAgent) Run(_ context.Context, request AgentRunRequest) (AgentResult, error) {
	a.requests = append(a.requests, request)
	turn := len(a.requests)
	return AgentResult{
		Result: diagnosis.Result{
			Summary:              fmt.Sprintf("turn-%d diagnosis", turn),
			ConfirmedInformation: []string{fmt.Sprintf("fact-turn-%d", turn)},
			Steps:                []string{"核对配置"},
			Risks:                []string{"注意安全"},
			Uncertainty:          []string{"待现场复核"},
			ShouldEscalate:       true,
			HandoffReason:        "needs_confirmation",
		},
		Provider: "test",
		Model:    "fixture",
	}, nil
}

func TestSendDiagnosticMessageRetainsRecentContextBeyondEightTurns(t *testing.T) {
	store := memory.NewStore()
	agent := &turnFactAgent{}
	service, err := NewService(ServiceOptions{
		Store:     store,
		Clock:     platform.RealClock{},
		IDs:       platform.RandomIDs{},
		Tokens:    RandomTokenIssuer{},
		Passwords: BcryptPasswordHasher{Cost: 4},
		Agent:     agent,
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{
		Email:       "ten-turn@example.com",
		Password:    "correct horse",
		DisplayName: "Ten Turn",
	})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := service.CreateDevice(context.Background(), CreateDeviceCommand{
		Actor: user,
		Brand: "Voron",
		Model: "V2.4",
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{
		Actor:    user,
		DeviceID: dev.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	for turn := 1; turn <= 10; turn++ {
		_, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{
			Actor:          user,
			SessionID:      session.ID,
			Content:        fmt.Sprintf("第 %d 轮诊断补充信息", turn),
			IdempotencyKey: fmt.Sprintf("ten-turn-diag-key-%02d", turn),
		})
		if err != nil {
			t.Fatalf("turn %d failed: %v", turn, err)
		}
	}

	if len(agent.requests) != 10 {
		t.Fatalf("agent requests = %d, want 10", len(agent.requests))
	}

	turn9Ctx := agent.requests[8].Context
	if turn9Ctx.Turn != 8 {
		t.Fatalf("turn 9 context.Turn = %d, want 8", turn9Ctx.Turn)
	}
	if !slices.Contains(turn9Ctx.ConfirmedFacts, "fact-turn-8") {
		t.Fatalf("turn 9 context missing latest fact-turn-8: %#v", turn9Ctx.ConfirmedFacts)
	}

	turn10Ctx := agent.requests[9].Context
	if turn10Ctx.Turn != 9 {
		t.Fatalf("turn 10 context.Turn = %d, want 9", turn10Ctx.Turn)
	}
	if !slices.Contains(turn10Ctx.ConfirmedFacts, "fact-turn-9") {
		t.Fatalf("turn 10 context missing latest fact-turn-9: %#v", turn10Ctx.ConfirmedFacts)
	}
	if slices.Contains(turn10Ctx.ConfirmedFacts, "fact-turn-1") {
		t.Fatalf("turn 10 context should have evicted fact-turn-1 from 8-turn window: %#v", turn10Ctx.ConfirmedFacts)
	}
}

func TestEvidencePolicyStrictChunkBackwardCompatibility(t *testing.T) {
	root := filepath.Join("..", "..")
	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	validCitation := diagnosis.Citation{
		DocumentID:       uuid.New(),
		RevisionID:       uuid.New(),
		SourceID:         "voron-v24-configuration-docs",
		ChunkID:          "e25549cc-8b19-47f1-8d7e-5679cc147833",
		Revision:         "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92",
		ContentHash:      "688f25ebafced713ed749f5dbf6aa42d3beda9cc3ef9aef1dd3f17d5c337871c",
		Title:            "Voron V2.4 Configuration",
		Section:          "Configuration",
		SourceURL:        "https://docs.vorondesign.com/build/software/configuration.html",
		Excerpt:          "Voron V2.4 configuration organization",
		KnowledgeLayer:   "exact_model",
		FirmwareFamilies: []string{"klipper"},
	}

	agent := &countingCapabilityAgent{
		result: diagnosis.Result{
			Summary:     "资料支持该配置问题",
			Evidence:    []string{"官方配置文档"},
			Steps:       []string{"按章节组织 printer.cfg"},
			Risks:       []string{"修改配置前需备份"},
			Uncertainty: []string{"需核对主板型号"},
			Citations:   []diagnosis.Citation{validCitation},
		},
	}
	service, err := NewService(ServiceOptions{
		Store:              memory.NewStore(),
		Clock:              platform.RealClock{},
		IDs:                platform.RandomIDs{},
		Tokens:             RandomTokenIssuer{},
		Passwords:          BcryptPasswordHasher{Cost: 4},
		Agent:              agent,
		CapabilityManifest: &manifest,
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "strict-chunk@example.com", Password: "correct horse", DisplayName: "Strict Chunk"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}

	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{
		Actor:          user,
		SessionID:      session.ID,
		Content:        "Voron V2.4 的 Klipper 配置文件如何组织？",
		IdempotencyKey: "strict-chunk-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ShouldEscalate || len(result.Citations) != 1 {
		t.Fatalf("strict_chunk valid citation should succeed: %#v", result)
	}
	if len(agent.requests) != 1 || agent.requests[0].Evidence == nil || agent.requests[0].Evidence.ScopeMode != EvidenceScopeModeStrictChunk {
		t.Fatalf("expected strict_chunk policy, got: %#v", agent.requests[0].Evidence)
	}

	// Wrong chunk ID must still be rejected in strict_chunk mode.
	badCitation := validCitation
	badCitation.ChunkID = uuid.New().String()
	agent.result.Citations = []diagnosis.Citation{badCitation}
	rejected, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{
		Actor:          user,
		SessionID:      session.ID,
		Content:        "Voron V2.4 的 Klipper 配置文件如何组织？",
		IdempotencyKey: "strict-chunk-reject",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rejected.ShouldEscalate || rejected.HandoffReason != "evidence_binding_failed" {
		t.Fatalf("strict_chunk mismatched chunk should escalate with evidence_binding_failed: %#v", rejected)
	}
}

func TestEvidencePolicyScopeRevisionMultiSourceAndOutOfScopeRejection(t *testing.T) {
	root := filepath.Join("..", "..")
	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, "data", "capabilities", "diagnostic-capabilities-eval-v1.json"))
	if err != nil {
		t.Fatalf("LoadManifest(eval-v1) error = %v", err)
	}
	registry, err := capabilityadapter.LoadSourceRegistryDir(filepath.Join(root, "data", "source-registry"))
	if err != nil {
		t.Fatalf("LoadSourceRegistryDir error = %v", err)
	}
	if err := capabilityadapter.ValidateAgainstSourceRegistry(manifest, registry); err != nil {
		t.Fatalf("ValidateAgainstSourceRegistry(eval-v1) error = %v", err)
	}

	authorizedMultiSourceCitations := []diagnosis.Citation{
		{
			DocumentID:       uuid.New(),
			RevisionID:       uuid.New(),
			SourceID:         "voron-v24-configuration-docs",
			ChunkID:          uuid.New().String(),
			Revision:         "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92",
			ContentHash:      strings.Repeat("1", 64),
			Title:            "Voron V2.4 Configuration",
			Section:          "Configuration",
			SourceURL:        "https://docs.vorondesign.com/build/software/configuration.html",
			Excerpt:          "printer.cfg structure",
			KnowledgeLayer:   "exact_model",
			FirmwareFamilies: []string{"klipper"},
		},
		{
			DocumentID:       uuid.New(),
			RevisionID:       uuid.New(),
			SourceID:         "voron-v24-startup-docs",
			ChunkID:          uuid.New().String(),
			Revision:         "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92",
			ContentHash:      strings.Repeat("2", 64),
			Title:            "Voron V2.4 Startup",
			Section:          "Initial Startup",
			SourceURL:        "https://docs.vorondesign.com/build/startup/index.html",
			Excerpt:          "startup verification checklist",
			KnowledgeLayer:   "exact_model",
			FirmwareFamilies: []string{"klipper"},
		},
	}

	agent := &countingCapabilityAgent{
		result: diagnosis.Result{
			Summary:     "结合多份官方资料确认配置组织方式",
			Evidence:    []string{"配置文档", "启动文档"},
			Steps:       []string{"按官方配置与启动清单逐项核对"},
			Risks:       []string{"修改配置前需备份"},
			Uncertainty: []string{"需现场核对 MCU 路径"},
			Citations:   authorizedMultiSourceCitations,
		},
	}
	service, err := NewService(ServiceOptions{
		Store:              memory.NewStore(),
		Clock:              platform.RealClock{},
		IDs:                platform.RandomIDs{},
		Tokens:             RandomTokenIssuer{},
		Passwords:          BcryptPasswordHasher{Cost: 4},
		Agent:              agent,
		CapabilityManifest: &manifest,
	})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "scope-rev@example.com", Password: "correct horse", DisplayName: "Scope Rev"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Multi-source citations within scope_revision selectors should pass.
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{
		Actor:          user,
		SessionID:      session.ID,
		Content:        "Voron V2.4 的 Klipper 配置文件如何组织？",
		IdempotencyKey: "scope-revision-pass-01",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ShouldEscalate || len(result.Citations) != 2 {
		t.Fatalf("scope_revision multi-source citations should succeed: %#v", result)
	}
	policy := agent.requests[0].Evidence
	if policy == nil || policy.ScopeMode != EvidenceScopeModeScopeRevision || policy.RequiredCitationCount != 1 || len(policy.Selectors) != 2 {
		t.Fatalf("unexpected scope_revision policy: %#v", policy)
	}

	// 2. Out-of-scope source must be rejected.
	outOfScope := authorizedMultiSourceCitations[0]
	outOfScope.SourceID = "voron-v24-maintenance-docs"
	agent.result.Citations = []diagnosis.Citation{outOfScope}
	rejectedSource, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{
		Actor:          user,
		SessionID:      session.ID,
		Content:        "Voron V2.4 的 Klipper 配置文件如何组织？",
		IdempotencyKey: "scope-rev-reject-source",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rejectedSource.ShouldEscalate || rejectedSource.HandoffReason != "evidence_binding_failed" {
		t.Fatalf("out-of-scope source should fail evidence_binding_failed: %#v", rejectedSource)
	}

	// 3. Wrong firmware family must be rejected.
	wrongFirmware := authorizedMultiSourceCitations[0]
	wrongFirmware.FirmwareFamilies = []string{"marlin"}
	agent.result.Citations = []diagnosis.Citation{wrongFirmware}
	rejectedFirmware, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{
		Actor:          user,
		SessionID:      session.ID,
		Content:        "Voron V2.4 的 Klipper 配置文件如何组织？",
		IdempotencyKey: "scope-rev-reject-firmware",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rejectedFirmware.ShouldEscalate || rejectedFirmware.HandoffReason != "evidence_binding_failed" {
		t.Fatalf("wrong firmware family should fail evidence_binding_failed: %#v", rejectedFirmware)
	}
}
