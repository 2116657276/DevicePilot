package ablation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/catalog"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

const (
	fixtureBrand    = "Voron"
	fixtureModel    = "V2.4"
	fixtureRev      = "fixture-v2"
	fixtureFirmware = knowledge.FirmwareKlipper
)

type fixtureDoc struct {
	id, title, section, body, kind, revision, firmware string
	egress, eligible, revoked, private                 bool
}

var fixtureDocs = []fixtureDoc{
	{"eval-configuration", "Configuration structure", "Configuration organization", "Voron V2.4 Klipper configuration structure. The synthetic example groups machine settings by component in printer.cfg.", "configuration", fixtureRev, fixtureFirmware, true, true, false, false},
	{"eval-reference", "Reference configuration", "Configuration reference", "Voron V2.4 Klipper reference configuration documents template values and indicates that components differ across builds.", "configuration", fixtureRev, fixtureFirmware, true, true, false, false},
	{"eval-codes", "Synthetic library fault codes", "Error code E1234", "Klipper error code E1234 is a synthetic marker for a documentation lookup. It identifies no physical fault.", "fault_code", fixtureRev, fixtureFirmware, true, true, false, false},
	{"eval-decoy", "Configuration structure", "Configuration organization", "Voron V2.4 Klipper configuration structure and reference configuration. Synthetic decoy outside capability scope.", "configuration", fixtureRev, fixtureFirmware, true, false, false, false},
	{"eval-legacy", "Configuration structure", "Configuration organization", "Voron V2.4 Klipper configuration structure. Archived synthetic text.", "configuration", "fixture-v1", fixtureFirmware, true, false, true, false},
	{"eval-public-exception", "External review fixture", "External review fixture", "Approved public exact-model external exception fixture for Voron V2.4 Klipper.", "configuration", fixtureRev, fixtureFirmware, false, false, false, false},
	{"eval-private", "Configuration structure", "Configuration organization", "Voron V2.4 Klipper configuration structure. Private synthetic document.", "configuration", fixtureRev, fixtureFirmware, false, false, false, true},
	{"eval-wrong-firmware", "Synthetic library fault codes", "Error code E1234", "Marlin error code E1234 is an unrelated synthetic marker for a documentation lookup.", "fault_code", fixtureRev, knowledge.FirmwareMarlin, true, false, false, false},
}

type fixtureIDs struct{ next int }

func (ids *fixtureIDs) New() uuid.UUID {
	ids.next++
	return uuid.NewSHA1(uuid.NameSpaceOID, fmt.Appendf(nil, "ablation-v2-corpus:%d", ids.next))
}

type evaluationStore interface {
	application.Store
	application.KnowledgeStore
	application.ReadAuditWriter
}

type fixture struct {
	store       evaluationStore
	manifest    capability.Manifest
	evidence    map[uuid.UUID]Evidence
	fingerprint string
}

func makeFixture(ctx context.Context) (fixture, error) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock, ids := platform.RealClock{}, &fixtureIDs{}
	store := memory.NewStore()
	admin := identity.User{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("ablation-v2-reviewer")), Email: "reviewer@ablation.example.test", DisplayName: "Fixture Reviewer", Role: identity.RoleAdmin, CreatedAt: now}
	if err := store.CreateUser(ctx, admin, "disabled-fixture-account", audit.Entry{ID: ids.New(), Action: "fixture_source_reviewer", ActorID: admin.ID, ActorRole: admin.Role, ObjectType: "user", ObjectID: admin.ID, DataVersion: "fixture-v2", CreatedAt: now}); err != nil {
		return fixture{}, err
	}
	if err := store.SeedProductModels(catalog.ProductModel{
		ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("ablation-v2-model")), Category: "3d_printer", Brand: fixtureBrand, Model: fixtureModel,
		FirmwareFamily: fixtureFirmware, CoverageLevel: catalog.CoverageLimited, Status: catalog.StatusActive, CreatedAt: now,
	}); err != nil {
		return fixture{}, err
	}
	knowledgeService, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: ids})
	if err != nil {
		return fixture{}, err
	}
	result := fixture{store: store, evidence: map[uuid.UUID]Evidence{}}
	refs := map[string]capability.EvidenceRef{}
	for _, doc := range fixtureDocs {
		contentHash := digest(doc.body)
		visibility := knowledge.VisibilityPublic
		var owner *uuid.UUID
		if doc.private {
			visibility, owner = knowledge.VisibilityPrivate, &admin.ID
		}
		registered, err := knowledgeService.RegisterSource(ctx, application.RegisterKnowledgeSourceCommand{
			Actor: admin, SourceID: doc.id, Title: doc.title, Publisher: "Ablation test fixture",
			CanonicalURL: "https://example.test/devicepilot/" + doc.id, RetrievedAt: now, Revision: doc.revision,
			License: "CC0-1.0", AllowedUse: "synthetic evaluation", DeclaredSHA256: contentHash,
			ApplicableBrands: []string{fixtureBrand}, ApplicableModels: []string{fixtureModel},
			ApplicableFirmwareFamilies: []string{doc.firmware}, KnowledgeLayer: knowledge.LayerExactModel, DocumentType: doc.kind,
			Language: "en", AllowExternalProcessing: doc.egress, Visibility: visibility, OwnerID: owner, ReviewStatus: knowledge.ReviewApproved,
			ReviewerID: &admin.ID, ReviewedAt: &now, ContentType: "text/plain", Content: []byte(doc.body),
		})
		if err != nil {
			return fixture{}, fmt.Errorf("register %s: %w", doc.id, err)
		}
		revision := registered.Revision.ID
		if err := knowledgeService.StartRevision(ctx, admin, revision); err != nil {
			return fixture{}, fmt.Errorf("start %s: %w", doc.id, err)
		}
		chunkID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("ablation-v2:"+doc.id))
		vector := make([]float32, 1024)
		vector[0] = 1
		if err := knowledgeService.CommitParsedRevision(ctx, admin, revision, knowledge.ParsedDocument{
			RevisionID: revision, ContentSHA256: contentHash, ParserVersion: "ablation-fixture.v2",
			Quality:    knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true},
			Chunks:     []knowledge.Chunk{{ID: chunkID, RevisionID: revision, Title: doc.title, Section: doc.section, Content: doc.body, ContentHash: contentHash, ParserVersion: "ablation-fixture.v2", Language: "en", ApplicableModels: []string{fixtureModel}}},
			Embeddings: []knowledge.Embedding{{ChunkID: chunkID, Model: "fixture", ModelVersion: fixtureRev, Dimensions: len(vector), Vector: vector, BatchID: doc.id, Normalized: true, CreatedAt: now}},
		}); err != nil {
			return fixture{}, fmt.Errorf("activate %s: %w", doc.id, err)
		}
		if doc.revoked {
			if err := knowledgeService.RevokeRevision(ctx, admin, revision); err != nil {
				return fixture{}, err
			}
		}
		cite := citationForHit(knowledge.SearchHit{
			ChunkID: chunkID, DocumentID: registered.Document.ID, RevisionID: revision, SourceID: doc.id, SourceRevision: doc.revision,
			Title: doc.title, Section: doc.section, SourceURL: registered.Source.CanonicalURL, Excerpt: doc.body, ContentHash: contentHash,
			KnowledgeLayer: knowledge.LayerExactModel, ApplicableFirmwareFamilies: []string{doc.firmware},
		})
		result.evidence[chunkID] = Evidence{Citation: cite, Body: doc.body, Brand: fixtureBrand, Model: fixtureModel, Eligible: doc.eligible}
		if doc.eligible {
			store.AddKnownCitation(cite)
		}
		refs[doc.id] = capability.EvidenceRef{SourceID: doc.id, Revision: doc.revision, ChunkID: chunkID.String(), ChunkSHA256: contentHash}
	}
	scope := capability.Scope{Category: "3d_printer", Brand: fixtureBrand, Model: fixtureModel, FirmwareFamily: fixtureFirmware, KnowledgeLayer: string(knowledge.LayerExactModel)}
	addCapability := func(id, intent string, sourceIDs []string, revisionMode bool) capability.Capability {
		value := capability.Capability{ID: id, Intent: intent, Status: capability.StatusSupported, Scope: scope,
			RiskLevel: "low", EvaluationCaseIDs: []string{id}, HandoffPolicy: "manual"}
		for _, source := range sourceIDs {
			ref := refs[source]
			ref.CaseID = id
			if revisionMode {
				ref.ChunkID, ref.ChunkSHA256 = "", ""
			}
			value.Evidence = append(value.Evidence, ref)
		}
		return value
	}
	serialized, err := json.Marshal(result.evidence)
	if err != nil {
		return fixture{}, err
	}
	result.fingerprint = digest(string(serialized))
	result.manifest = capability.Manifest{
		SchemaVersion: capability.SchemaVersion, ManifestID: "ablation-fixture-v2", DatasetVersion: "ablation-contract-v2",
		SourceSnapshot: result.fingerprint, ReviewSnapshot: result.fingerprint, EmbeddingSnapshot: result.fingerprint,
		Capabilities: []capability.Capability{
			addCapability("fixture-config", "configuration_organization", []string{"eval-configuration"}, false),
			addCapability("fixture-reference", "configuration_reference_scope", []string{"eval-reference", "eval-configuration"}, true),
			addCapability("fixture-fault", "buddy_error_code_scope", []string{"eval-codes"}, false),
			addCapability("fixture-motion-gap", "motion_calibration_reference", []string{"eval-legacy"}, false),
		},
	}
	return result, result.manifest.Validate()
}
