package application_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type countingCapabilityAgent struct {
	calls    int
	result   diagnosis.Result
	requests []AgentRunRequest
}

func (a *countingCapabilityAgent) Run(_ context.Context, request AgentRunRequest) (AgentResult, error) {
	a.calls++
	a.requests = append(a.requests, request)
	return AgentResult{Result: a.result, Provider: "test", Model: "fixture"}, nil
}

func TestSendDiagnosticMessageAppliesCapabilityGateBeforeAgent(t *testing.T) {
	agent := &countingCapabilityAgent{result: diagnosis.Result{Summary: "不应调用", Steps: []string{"不应调用"}, Risks: []string{"不应调用"}, Uncertainty: []string{"不应调用"}, ShouldEscalate: true}}
	service, err := NewService(ServiceOptions{Store: memory.NewStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: RandomTokenIssuer{}, Passwords: BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: capabilityManifestForServiceTest()})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "capability-gate@example.com", Password: "correct horse", DisplayName: "Capability Gate"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "配置如何组织？", IdempotencyKey: "capability-gate-key-1"})
	if err != nil {
		t.Fatal(err)
	}
	if agent.calls != 0 {
		t.Fatalf("agent calls = %d, want 0", agent.calls)
	}
	if result.Capability == nil || result.Capability.Status != capability.StatusNeedsClarification || len(result.NextQuestions) == 0 || result.ShouldEscalate {
		t.Fatalf("unexpected clarification result: %#v", result)
	}
	if result.EvidenceAssessment == nil || result.EvidenceAssessment.Status != "not_applicable" {
		t.Fatalf("unexpected evidence assessment: %#v", result.EvidenceAssessment)
	}
}

func TestSendDiagnosticMessageKeepsEveryFrozenNonSupportedR10CaseOutsideAgent(t *testing.T) {
	root := filepath.Join("..", "..")
	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capabilityadapter.LoadR10Dataset(filepath.Join(root, "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	agent := &countingCapabilityAgent{result: diagnosis.Result{Summary: "不应调用", Steps: []string{"不应调用"}, Risks: []string{"不应调用"}, Uncertainty: []string{"不应调用"}, ShouldEscalate: true}}
	service, err := NewService(ServiceOptions{Store: memory.NewStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: RandomTokenIssuer{}, Passwords: BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: &manifest})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "frozen-r10-service-gate@example.com", Password: "correct horse", DisplayName: "Frozen R10 Service Gate"})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for caseID, value := range dataset.Cases {
		if value.Decision == "supported" {
			continue
		}
		device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: value.Brand, Model: value.Model})
		if err != nil {
			t.Fatalf("create device for %s: %v", caseID, err)
		}
		session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
		if err != nil {
			t.Fatalf("create session for %s: %v", caseID, err)
		}
		result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: value.Question, IdempotencyKey: "frozen-r10-" + caseID})
		if err != nil {
			t.Fatalf("send message for %s: %v", caseID, err)
		}
		checked++
		if result.Capability != nil && result.Capability.Status == capability.StatusSupported {
			t.Fatalf("non-supported R10 case %s entered supported route: %#v", caseID, result.Capability)
		}
	}
	if checked != 57 || agent.calls != 0 {
		t.Fatalf("checked=%d agent calls=%d, want 57 and 0", checked, agent.calls)
	}
}

func TestSendDiagnosticMessageRunsAgentOnlyForSupportedCapability(t *testing.T) {
	documentID := uuid.New()
	revisionID := uuid.New()
	agent := &countingCapabilityAgent{result: diagnosis.Result{Summary: "资料支持该问题", Evidence: []string{"固定资料"}, Steps: []string{"核对配置"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"仍需现场确认"}, Citations: []diagnosis.Citation{{DocumentID: documentID, RevisionID: revisionID, SourceID: "source", ChunkID: "chunk", Revision: "revision", ContentHash: strings.Repeat("a", 64), Title: "Voron", Section: "Configuration", SourceURL: "https://example.com/voron", Excerpt: "approved excerpt", KnowledgeLayer: "exact_model", FirmwareFamilies: []string{"klipper"}}}}}
	service, err := NewService(ServiceOptions{Store: memory.NewStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: RandomTokenIssuer{}, Passwords: BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: capabilityManifestForServiceTest()})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "capability-supported@example.com", Password: "correct horse", DisplayName: "Capability Supported"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "Klipper 配置如何组织？", IdempotencyKey: "capability-supported-key-1"})
	if err != nil {
		t.Fatal(err)
	}
	if agent.calls != 1 || result.Capability == nil || result.Capability.Status != capability.StatusSupported || result.EvidenceAssessment == nil || result.EvidenceAssessment.Status != "sufficient" {
		t.Fatalf("unexpected supported result: calls=%d result=%#v", agent.calls, result)
	}
}

func TestSendDiagnosticMessageContinuesFromConfirmedSession(t *testing.T) {
	documentID := uuid.New()
	revisionID := uuid.New()
	agent := &countingCapabilityAgent{result: diagnosis.Result{Summary: "资料支持该问题", Evidence: []string{"固定资料"}, Steps: []string{"核对配置"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"仍需现场确认"}, Citations: []diagnosis.Citation{{DocumentID: documentID, RevisionID: revisionID, SourceID: "source", ChunkID: "chunk", Revision: "revision", ContentHash: strings.Repeat("a", 64), Title: "Voron", Section: "Configuration", SourceURL: "https://example.com/voron", Excerpt: "approved excerpt", KnowledgeLayer: "exact_model", FirmwareFamilies: []string{"klipper"}}}}}
	service, err := NewService(ServiceOptions{Store: memory.NewStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: RandomTokenIssuer{}, Passwords: BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: capabilityManifestForServiceTest()})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "capability-follow-up@example.com", Password: "correct horse", DisplayName: "Capability Follow Up"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "配置如何组织？", IdempotencyKey: "capability-follow-up-1"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Capability == nil || first.Capability.Status != capability.StatusNeedsClarification || agent.calls != 0 {
		t.Fatalf("first result = %#v, agent calls=%d", first, agent.calls)
	}
	second, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "Klipper", IdempotencyKey: "capability-follow-up-2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Capability == nil || second.Capability.Status != capability.StatusSupported || agent.calls != 1 {
		t.Fatalf("follow-up result = %#v, agent calls=%d", second, agent.calls)
	}
	if len(agent.requests) != 1 || agent.requests[0].Question != "Klipper" || agent.requests[0].Context.Turn != 1 || agent.requests[0].Context.ConfirmedIntent != "configuration_organization" {
		t.Fatalf("agent requests = %#v", agent.requests)
	}
	got := agent.requests[0].Context
	if got.CapabilityStatus != capability.StatusSupported || got.CapabilityID != second.Capability.CapabilityID ||
		got.ConfirmedFirmwareFamily != "klipper" || len(got.OutstandingQuestions) != 0 {
		t.Fatalf("resolved agent context = %#v", got)
	}
}

func TestSendDiagnosticMessageRejectsCitationOutsideCapabilityEvidence(t *testing.T) {
	agent := &countingCapabilityAgent{result: diagnosis.Result{Summary: "资料支持该问题", Evidence: []string{"无关资料"}, Steps: []string{"核对配置"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"仍需现场确认"}, Citations: []diagnosis.Citation{{DocumentID: uuid.New(), RevisionID: uuid.New(), Title: "Unrelated", Section: "Other", SourceURL: "https://example.com/unrelated", Excerpt: "unrelated excerpt"}}}}
	service, err := NewService(ServiceOptions{Store: memory.NewStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: RandomTokenIssuer{}, Passwords: BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: capabilityManifestForServiceTest()})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "capability-evidence-binding@example.com", Password: "correct horse", DisplayName: "Capability Evidence Binding"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "Klipper 配置如何组织？", IdempotencyKey: "capability-evidence-binding-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.ShouldEscalate || result.HandoffReason != "evidence_binding_failed" || agent.calls != 1 {
		t.Fatalf("unbound citation result = %#v, calls=%d", result, agent.calls)
	}
}

func TestSendDiagnosticMessageRejectsCitationOutsideCapabilityApplicability(t *testing.T) {
	agent := &countingCapabilityAgent{result: diagnosis.Result{Summary: "资料支持该问题", Evidence: []string{"范围不匹配资料"}, Steps: []string{"核对配置"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"仍需现场确认"}, Citations: []diagnosis.Citation{{DocumentID: uuid.New(), RevisionID: uuid.New(), SourceID: "source", ChunkID: "chunk", Revision: "revision", ContentHash: strings.Repeat("a", 64), Title: "Voron", Section: "Configuration", SourceURL: "https://example.com/voron", Excerpt: "wrong applicability", KnowledgeLayer: "model_family", FirmwareFamilies: []string{"marlin"}}}}}
	service, err := NewService(ServiceOptions{Store: memory.NewStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: RandomTokenIssuer{}, Passwords: BcryptPasswordHasher{Cost: 4}, Agent: agent, CapabilityManifest: capabilityManifestForServiceTest()})
	if err != nil {
		t.Fatal(err)
	}
	user, err := service.Register(context.Background(), RegisterCommand{Email: "capability-applicability@example.com", Password: "correct horse", DisplayName: "Capability Applicability"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "Klipper 配置如何组织？", IdempotencyKey: "capability-applicability-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.ShouldEscalate || result.HandoffReason != "evidence_binding_failed" || agent.calls != 1 {
		t.Fatalf("inapplicable citation result = %#v, calls=%d", result, agent.calls)
	}
}

func capabilityManifestForServiceTest() *capability.Manifest {
	return &capability.Manifest{
		SchemaVersion: capability.SchemaVersion, ManifestID: "service-test-manifest", DatasetVersion: "dataset-test", SourceSnapshot: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ReviewSnapshot: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", EmbeddingSnapshot: "cccccccccccccccccccccccccccccccccccccccc",
		Capabilities: []capability.Capability{{ID: "voron-config", Status: capability.StatusSupported, Intent: "configuration_organization", Scope: capability.Scope{Category: "klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model"}, RiskLevel: "low", Evidence: []capability.EvidenceRef{{SourceID: "source", Revision: "revision", CaseID: "case", ChunkID: "chunk", ChunkSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SourceSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}, EvaluationCaseIDs: []string{"case"}, HandoffPolicy: "missing_or_mismatched_evidence"}},
	}
}
