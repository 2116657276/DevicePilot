package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/catalog"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

const KnowledgeToolSchemaVersion = "knowledge.read.v1"

type ToolDefinition struct {
	Name        string
	Version     string
	ReadOnly    bool
	InputSchema map[string]string
}

type DeviceContext struct {
	ID                 uuid.UUID `json:"id"`
	ProductModelID     uuid.UUID `json:"productModelId,omitempty"`
	Brand              string    `json:"brand"`
	Model              string    `json:"model"`
	CoverageLevel      string    `json:"coverageLevel,omitempty"`
	CoverageStatus     string    `json:"coverageStatus,omitempty"`
	SerialNumberMasked string    `json:"serialNumberMasked,omitempty"`
	PurchaseDate       string    `json:"purchaseDate,omitempty"`
	NotesSummary       string    `json:"notesSummary,omitempty"`
}

type ReadAuditWriter interface {
	RecordAudit(ctx context.Context, entry audit.Entry) error
}

type readAuditCorrelationKey struct{}

// WithReadAuditCorrelation carries a transport-owned tool call ID to the
// application audit entry without making the domain depend on MCP.
func WithReadAuditCorrelation(ctx context.Context, correlationID string) context.Context {
	return context.WithValue(ctx, readAuditCorrelationKey{}, strings.TrimSpace(correlationID))
}

type KnowledgeTools struct {
	core    Store
	search  *KnowledgeService
	auditor ReadAuditWriter
	clock   Clock
	ids     IDGenerator
}

func NewKnowledgeTools(core Store, search *KnowledgeService, auditor ReadAuditWriter, clock Clock, ids IDGenerator) (*KnowledgeTools, error) {
	if core == nil || search == nil || auditor == nil || clock == nil || ids == nil {
		return nil, domain.ErrValidation
	}
	return &KnowledgeTools{core: core, search: search, auditor: auditor, clock: clock, ids: ids}, nil
}

func (t *KnowledgeTools) Definitions() []ToolDefinition {
	return []ToolDefinition{
		{Name: "get_device_context", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"device_id": "uuid"}},
		{Name: "lookup_fault_code", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"brand": "string", "model": "string", "code": "string"}},
		{Name: "search_knowledge", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"query": "string", "brand": "string?", "model": "string?", "document_type": "string?", "top_k": "integer?"}},
		{Name: "get_document_section", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"revision_id": "uuid", "section": "string"}},
		{Name: "search_approved_cases", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"query": "string", "brand": "string?", "model": "string?", "fault_code": "string?", "top_k": "integer?"}},
		{Name: "resolve_device_model", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"brand": "string", "model": "string"}},
		{Name: "list_supported_models", Version: KnowledgeToolSchemaVersion, ReadOnly: true, InputSchema: map[string]string{"category": "string?", "brand": "string?", "family": "string?", "include_planned": "boolean?", "limit": "integer?"}},
	}
}

// AuditReadCall lets an outer read-only transport record validation and
// deadline failures that occur before an application tool can run. The
// parameter value is hashed by the application and never persisted verbatim.
func (t *KnowledgeTools) AuditReadCall(ctx context.Context, actor identity.User, toolName string, parameters any, resultSummary, errorClass string) error {
	if actor.ID == uuid.Nil || strings.TrimSpace(toolName) == "" {
		return domain.ErrValidation
	}
	return t.auditWithClass(ctx, actor, toolName, uuid.Nil, parameters, strings.TrimSpace(resultSummary), strings.TrimSpace(errorClass))
}

func (t *KnowledgeTools) GetDeviceContext(ctx context.Context, actor identity.User, deviceID uuid.UUID) (DeviceContext, error) {
	if deviceID == uuid.Nil {
		return DeviceContext{}, domain.ErrValidation
	}
	value, err := t.core.GetDevice(ctx, actor, deviceID)
	if err != nil {
		if auditErr := t.audit(ctx, actor, "get_device_context", deviceID, struct {
			DeviceID uuid.UUID
		}{deviceID}, "", err); auditErr != nil {
			return DeviceContext{}, auditErr
		}
		return DeviceContext{}, err
	}
	result := DeviceContext{ID: value.ID, ProductModelID: uuidValue(value.ProductModelID), Brand: value.Brand, Model: value.Model, SerialNumberMasked: maskSerialNumber(value.SerialNumber), PurchaseDate: value.PurchaseDate, NotesSummary: truncateRunes(value.Notes, 240)}
	if catalogStore, ok := t.core.(ProductModelCatalog); ok {
		if resolution, resolveErr := ResolveModel(ctx, catalogStore, value.Brand, value.Model, false); resolveErr == nil && resolution.Status == ModelResolutionResolved {
			model := resolution.Candidates[0]
			result.ProductModelID = model.ID
			result.CoverageLevel = string(model.CoverageLevel)
			result.CoverageStatus = string(model.Status)
		}
	}
	if err := t.audit(ctx, actor, "get_device_context", value.ID, struct {
		DeviceID uuid.UUID
	}{value.ID}, "device context returned", nil); err != nil {
		return DeviceContext{}, err
	}
	return result, nil
}

func (t *KnowledgeTools) LookupFaultCode(ctx context.Context, actor identity.User, brand, model, code, revision string, limit int) ([]knowledge.SearchHit, error) {
	return t.lookupFaultCode(ctx, actor, brand, model, code, revision, limit, false)
}

func (t *KnowledgeTools) LookupFaultCodeExternal(ctx context.Context, actor identity.User, brand, model, code, revision string, limit int) ([]knowledge.SearchHit, error) {
	return t.lookupFaultCode(ctx, actor, brand, model, code, revision, limit, true)
}

func (t *KnowledgeTools) lookupFaultCode(ctx context.Context, actor identity.User, brand, model, code, revision string, limit int, externalEgressOnly bool) ([]knowledge.SearchHit, error) {
	brand, model, code = strings.TrimSpace(brand), strings.TrimSpace(model), strings.TrimSpace(code)
	revision = strings.TrimSpace(revision)
	if brand == "" || model == "" || code == "" || len([]rune(brand)) > 120 || len([]rune(model)) > 120 || len([]rune(code)) > 120 || len([]rune(revision)) > 160 {
		return nil, domain.ErrValidation
	}
	searchQuery := knowledge.SearchQuery{Text: code, Brand: brand, Model: model, FaultCode: code, Revision: revision, DocumentType: "fault_code", ExternalEgressOnly: externalEgressOnly, Limit: limit, KnowledgeLayer: knowledge.LayerExactModel}
	if resolved, ok := t.resolveQueryModel(ctx, brand, model); ok {
		searchQuery.ProductModelID = resolved.ID
	}
	var result []knowledge.SearchHit
	var searchErr error
	if searchQuery.ProductModelID != uuid.Nil {
		result, searchErr = t.search.Search(ctx, actor, searchQuery)
	} else {
		result = []knowledge.SearchHit{}
	}
	auditErr := t.auditSearch(ctx, actor, "lookup_fault_code", uuid.Nil, searchQuery, result, searchErr)
	if searchErr != nil {
		return nil, searchErr
	}
	if externalEgressOnly {
		markExternalEgressApproved(result)
	}
	if auditErr != nil {
		return nil, auditErr
	}
	return result, nil
}

func (t *KnowledgeTools) SearchKnowledge(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledge(ctx, actor, query, brand, model, documentType, revision, faultCode, "", limit)
}

// SearchKnowledgeExternal is an internal-only variant used by the explicitly
// enabled local DeepSeek quality run. The egress fence is carried into the
// store query; callers cannot obtain an unfiltered result by omitting a
// separate post-processing step.
func (t *KnowledgeTools) SearchKnowledgeExternal(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, "", limit, true, false, false)
}

// SearchKnowledgeExternalDirect is reserved for the strict external quality
// path. It keeps both the egress fence and the internal evidence abstention.
func (t *KnowledgeTools) SearchKnowledgeExternalDirect(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, "", limit, true, false, true)
}

// SearchKnowledgeWithFirmware is the evaluation and internal-tool variant
// that accepts an explicitly identified firmware family. The normal public
// read tool derives this value from the product catalog; callers use this
// narrow method only when the device identity includes a verified firmware
// family and a mismatch must result in an empty, safe result.
func (t *KnowledgeTools) SearchKnowledgeWithFirmware(ctx context.Context, actor identity.User, query string, brand, model, firmwareFamily, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledge(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit)
}

func (t *KnowledgeTools) SearchKnowledgeWithFirmwareExternal(ctx context.Context, actor identity.User, query string, brand, model, firmwareFamily, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, true, true, false)
}

// SearchKnowledgeWithFirmwareDirect is an internal evidence-path variant.
// It preserves the normal identity, firmware and source filters, then applies
// the direct-evidence gate. Public HTTP/MCP callers must not use this method
// implicitly; they opt in through the internal MCP argument only.
func (t *KnowledgeTools) SearchKnowledgeWithFirmwareDirect(ctx context.Context, actor identity.User, query string, brand, model, firmwareFamily, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, false, true, true)
}

// SearchKnowledgeWithFirmwareExternalDirect combines the internal direct
// evidence gate with the external-egress source fence used by strict quality.
func (t *KnowledgeTools) SearchKnowledgeWithFirmwareExternalDirect(ctx context.Context, actor identity.User, query string, brand, model, firmwareFamily, documentType, revision, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, true, true, true)
}

// SearchBoundKnowledge locates an exact release chunk while preserving model,
// firmware, visibility and external processing filters.
func (t *KnowledgeTools) SearchBoundKnowledge(ctx context.Context, actor identity.User, brand, model, firmwareFamily, revision string, chunkID uuid.UUID, externalEgress bool) ([]knowledge.SearchHit, error) {
	if chunkID == uuid.Nil || strings.TrimSpace(brand) == "" || strings.TrimSpace(model) == "" ||
		strings.TrimSpace(firmwareFamily) == "" || strings.TrimSpace(revision) == "" {
		return nil, domain.ErrValidation
	}
	query := knowledge.SearchQuery{
		ChunkID: chunkID, Brand: brand, Model: model, FirmwareFamily: firmwareFamily, Revision: revision,
		Limit: 1, ExternalEgressOnly: externalEgress, ExternalFirmwareAssertion: externalEgress,
	}
	hits, err := t.searchScoped(ctx, actor, query)
	if err == nil && externalEgress {
		markExternalEgressApproved(hits)
	}
	if auditErr := t.auditSearch(ctx, actor, "search_knowledge", chunkID, query, hits, err); err == nil {
		err = auditErr
	}
	return hits, err
}

func (t *KnowledgeTools) searchKnowledge(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode, firmwareFamily string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, false, false, false)
}

func (t *KnowledgeTools) searchKnowledgeWithEgress(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode, firmwareFamily string, limit int, externalEgressOnly, externalFirmwareAssertion, directEvidence bool) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeAtWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, nil, externalEgressOnly, externalFirmwareAssertion, directEvidence)
}

// SearchKnowledgeWithFirmwareAt is an internal evaluation variant. The
// cutoff fences revision activation/update time so a frozen R10 dataset
// cannot be affected by material activated later, such as independent Sovol PDFs. It
// does not change any public HTTP or MCP contract.
func (t *KnowledgeTools) SearchKnowledgeWithFirmwareAt(ctx context.Context, actor identity.User, query string, brand, model, firmwareFamily, documentType, revision, faultCode string, limit int, cutoff time.Time) ([]knowledge.SearchHit, error) {
	if cutoff.IsZero() {
		return nil, domain.ErrValidation
	}
	return t.searchKnowledgeAtWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, &cutoff, false, false, false)
}

// SearchKnowledgeWithFirmwareAtDirect is the frozen-snapshot counterpart of
// SearchKnowledgeWithFirmwareDirect. It is used only by the R10 v3 evaluator
// so later source activation cannot change a historical comparison.
func (t *KnowledgeTools) SearchKnowledgeWithFirmwareAtDirect(ctx context.Context, actor identity.User, query string, brand, model, firmwareFamily, documentType, revision, faultCode string, limit int, cutoff time.Time) ([]knowledge.SearchHit, error) {
	if cutoff.IsZero() {
		return nil, domain.ErrValidation
	}
	return t.searchKnowledgeAtWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, &cutoff, false, false, true)
}

func (t *KnowledgeTools) searchKnowledgeAt(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode, firmwareFamily string, limit int, cutoff *time.Time) ([]knowledge.SearchHit, error) {
	return t.searchKnowledgeAtWithEgress(ctx, actor, query, brand, model, documentType, revision, faultCode, firmwareFamily, limit, cutoff, false, false, false)
}

func (t *KnowledgeTools) searchKnowledgeAtWithEgress(ctx context.Context, actor identity.User, query string, brand, model, documentType, revision, faultCode, firmwareFamily string, limit int, cutoff *time.Time, externalEgressOnly, externalFirmwareAssertion, directEvidence bool) ([]knowledge.SearchHit, error) {
	query, brand, model, documentType, revision, faultCode = strings.TrimSpace(query), strings.TrimSpace(brand), strings.TrimSpace(model), strings.TrimSpace(documentType), strings.TrimSpace(revision), strings.TrimSpace(faultCode)
	firmwareFamily = strings.TrimSpace(firmwareFamily)
	if query == "" || len([]rune(query)) > 6000 || len([]rune(brand)) > 120 || len([]rune(model)) > 160 || len([]rune(documentType)) > 100 || len([]rune(revision)) > 160 || len([]rune(faultCode)) > 120 || len([]rune(firmwareFamily)) > 80 {
		return nil, domain.ErrValidation
	}
	semanticQuery := query
	query = knowledge.ExpandControlledTerms(query)
	keywordText := knowledge.ControlledTermKeywordText(semanticQuery)
	if directEvidence && keywordText == "" && strings.Contains(semanticQuery, "机械检查") {
		// Match English maintenance instructions in the keyword channel. The
		// semantic channel and direct-evidence gate still use the original query.
		keywordText = "periodically check"
	}
	searchQuery := knowledge.SearchQuery{Text: query, SemanticText: semanticQuery, KeywordText: keywordText, Brand: brand, Model: model, FirmwareFamily: firmwareFamily, DocumentType: documentType, Revision: revision, FaultCode: faultCode, RevisionUpdatedBefore: cutoff, ExternalEgressOnly: externalEgressOnly, ExternalFirmwareAssertion: externalFirmwareAssertion, Limit: limit}
	result, searchErr := t.searchScoped(ctx, actor, searchQuery)
	if searchErr == nil && directEvidence {
		// Controlled terms are retrieval-only hints. The evidence floor must
		// judge the user's original question, otherwise an expansion can
		// accidentally change a safety/version decision or promote a chunk that
		// only matches the added alias.
		result = ApplyDirectEvidenceGate(semanticQuery, result).Hits
	}
	if searchErr == nil && externalEgressOnly {
		markExternalEgressApproved(result)
	}
	if auditErr := t.auditSearch(ctx, actor, "search_knowledge", uuid.Nil, searchQuery, result, searchErr); searchErr != nil {
		return nil, searchErr
	} else if auditErr != nil {
		return nil, auditErr
	}
	return result, nil
}

func (t *KnowledgeTools) GetDocumentSection(ctx context.Context, actor identity.User, revisionID uuid.UUID, section string, page *int, limit int) ([]knowledge.SearchHit, error) {
	return t.getDocumentSection(ctx, actor, revisionID, section, page, limit, false)
}

func (t *KnowledgeTools) GetDocumentSectionExternal(ctx context.Context, actor identity.User, revisionID uuid.UUID, section string, page *int, limit int) ([]knowledge.SearchHit, error) {
	return t.getDocumentSection(ctx, actor, revisionID, section, page, limit, true)
}

func (t *KnowledgeTools) getDocumentSection(ctx context.Context, actor identity.User, revisionID uuid.UUID, section string, page *int, limit int, externalEgressOnly bool) ([]knowledge.SearchHit, error) {
	section = strings.TrimSpace(section)
	if revisionID == uuid.Nil || section == "" || len([]rune(section)) > 300 || page != nil && (*page < 1 || *page > 100000) {
		return nil, domain.ErrValidation
	}
	searchQuery := knowledge.SearchQuery{Section: section, Page: page, RevisionID: revisionID, ExternalEgressOnly: externalEgressOnly, Limit: limit}
	if policy, ok := knowledgeEvidencePolicy(ctx); ok {
		resolved, ok := t.resolveQueryModel(ctx, policy.Brand, policy.Model)
		if !ok {
			return nil, domain.ErrForbidden
		}
		searchQuery.ProductModelID = resolved.ID
	}
	result, searchErr := t.search.Search(ctx, actor, searchQuery)
	if searchErr == nil && externalEgressOnly {
		markExternalEgressApproved(result)
	}
	if auditErr := t.auditSearch(ctx, actor, "get_document_section", revisionID, searchQuery, result, searchErr); searchErr != nil {
		return nil, searchErr
	} else if auditErr != nil {
		return nil, auditErr
	}
	return result, nil
}

func (t *KnowledgeTools) SearchApprovedCases(ctx context.Context, actor identity.User, query, brand, model, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	return t.searchApprovedCases(ctx, actor, query, brand, model, faultCode, limit, false)
}

func (t *KnowledgeTools) SearchApprovedCasesExternal(ctx context.Context, actor identity.User, query, brand, model, faultCode string, limit int) ([]knowledge.SearchHit, error) {
	// Internal cases are never eligible for external model processing, even if
	// an individual source was later marked egress-allowed.
	return []knowledge.SearchHit{}, nil
}

func markExternalEgressApproved(hits []knowledge.SearchHit) {
	for index := range hits {
		hits[index].ExternalEgressApproved = true
	}
}

func (t *KnowledgeTools) searchApprovedCases(ctx context.Context, actor identity.User, query, brand, model, faultCode string, limit int, externalEgressOnly bool) ([]knowledge.SearchHit, error) {
	query, brand, model, faultCode = strings.TrimSpace(query), strings.TrimSpace(brand), strings.TrimSpace(model), strings.TrimSpace(faultCode)
	if query == "" || len([]rune(query)) > 6000 || len([]rune(brand)) > 120 || len([]rune(model)) > 160 || len([]rune(faultCode)) > 120 {
		return nil, domain.ErrValidation
	}
	searchQuery := knowledge.SearchQuery{Text: query, Brand: brand, Model: model, FaultCode: faultCode, DocumentType: "case", ExternalEgressOnly: externalEgressOnly, Limit: limit}
	result, searchErr := t.searchScoped(ctx, actor, searchQuery)
	if auditErr := t.auditSearch(ctx, actor, "search_approved_cases", uuid.Nil, searchQuery, result, searchErr); searchErr != nil {
		return nil, searchErr
	} else if auditErr != nil {
		return nil, auditErr
	}
	return result, nil
}

// ResolveDeviceModel canonicalizes user-entered identity without treating a
// fuzzy match as a business fact. The caller must handle ambiguous and
// unresolved results before asking for model-specific evidence.
func (t *KnowledgeTools) ResolveDeviceModel(ctx context.Context, actor identity.User, brand, model string) (ModelResolution, error) {
	catalogStore, ok := t.core.(ProductModelCatalog)
	if !ok {
		return ModelResolution{}, domain.ErrDependency
	}
	result, err := ResolveModel(ctx, catalogStore, brand, model, false)
	auditErr := t.auditWithClass(ctx, actor, "resolve_device_model", uuid.Nil, struct {
		Brand string `json:"brand"`
		Model string `json:"model"`
	}{strings.TrimSpace(brand), strings.TrimSpace(model)}, "status="+result.Status, errorClassOrEmpty(err))
	if err != nil {
		return ModelResolution{}, err
	}
	if auditErr != nil {
		return ModelResolution{}, auditErr
	}
	return result, nil
}

func (t *KnowledgeTools) ListSupportedModels(ctx context.Context, actor identity.User, query ProductModelListQuery) ([]catalog.ProductModel, error) {
	catalogStore, ok := t.core.(ProductModelCatalog)
	if !ok {
		return nil, domain.ErrDependency
	}
	if query.Limit == 0 {
		query.Limit = 50
	}
	values, err := catalogStore.ListProductModels(ctx, query)
	auditErr := t.auditWithClass(ctx, actor, "list_supported_models", uuid.Nil, query, fmt.Sprintf("models=%d", len(values)), errorClassOrEmpty(err))
	if err != nil {
		return nil, err
	}
	if auditErr != nil {
		return nil, auditErr
	}
	return NormalizeProductModelList(values), nil
}

func (t *KnowledgeTools) resolveQueryModel(ctx context.Context, brand, model string) (catalog.ProductModel, bool) {
	if strings.TrimSpace(brand) == "" || strings.TrimSpace(model) == "" {
		return catalog.ProductModel{}, false
	}
	catalogStore, ok := t.core.(ProductModelCatalog)
	if !ok {
		return catalog.ProductModel{}, false
	}
	resolution, err := ResolveModel(ctx, catalogStore, brand, model, false)
	if err != nil || resolution.Status != ModelResolutionResolved {
		return catalog.ProductModel{}, false
	}
	return resolution.Candidates[0], true
}

func queryMentionsConflictingModel(ctx context.Context, source ProductModelCatalog, text, brand, model string) bool {
	values, err := source.ListProductModels(ctx, ProductModelListQuery{IncludePlanned: true, Limit: 100})
	if err != nil {
		return false
	}
	textKey := catalog.Normalize(text)
	brandKey := catalog.Normalize(brand)
	modelKey := catalog.Normalize(model)
	for _, value := range values {
		candidateBrand := catalog.Normalize(value.Brand)
		if candidateBrand != "" && candidateBrand != brandKey && strings.Contains(textKey, candidateBrand) {
			return true
		}
		for _, candidateModel := range append([]string{value.Model}, value.Aliases...) {
			candidateKey := catalog.Normalize(candidateModel)
			if candidateKey != "" && candidateKey != modelKey && strings.Contains(textKey, candidateKey) {
				return true
			}
		}
	}
	return false
}

func (t *KnowledgeTools) searchScoped(ctx context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	if query.Limit == 0 {
		query.Limit = 10
	}
	if err := query.Validate(); err != nil {
		return nil, err
	}
	model, resolved := t.resolveQueryModel(ctx, query.Brand, query.Model)
	if !resolved {
		// An unresolved or ambiguous identity must not be used to retrieve
		// evidence. Returning an empty result makes the caller hand off or ask
		// for clarification instead of presenting generic material as fact.
		return []knowledge.SearchHit{}, nil
	}
	if requestedFirmware := strings.TrimSpace(query.FirmwareFamily); requestedFirmware != "" {
		normalizedRequested, ok := normalizeFirmwareFamily(requestedFirmware)
		if !ok {
			return nil, domain.ErrValidation
		}
		normalizedCatalog, catalogKnown := normalizeFirmwareFamily(model.FirmwareFamily)
		if (!catalogKnown || normalizedCatalog != normalizedRequested) && !query.ExternalFirmwareAssertion {
			// A verified firmware mismatch is a safety boundary, not a reason to
			// search another ecosystem and guess. The caller can hand off or ask
			// for clarification based on the empty result. The only exception is
			// the explicit internal quality fixture, which carries the asserted
			// firmware scope into the source/revision filters and citations.
			return []knowledge.SearchHit{}, nil
		}
		query.FirmwareFamily = normalizedRequested
	}
	if catalogStore, ok := t.core.(ProductModelCatalog); ok && queryMentionsConflictingModel(ctx, catalogStore, query.Text, query.Brand, query.Model) {
		return []knowledge.SearchHit{}, nil
	}
	query.ProductModelID = model.ID
	if firmwareFamily, ok := normalizeFirmwareFamily(model.FirmwareFamily); !ok && strings.TrimSpace(model.FirmwareFamily) != "" && !query.ExternalFirmwareAssertion {
		// A catalog entry such as Elegoo Neptune may span more than one
		// firmware ecosystem. Do not guess which ecosystem the user has. The
		// explicit internal quality fixture supplies the scope separately.
		return []knowledge.SearchHit{}, nil
	} else if ok && strings.TrimSpace(query.FirmwareFamily) == "" {
		query.FirmwareFamily = firmwareFamily
	}
	semanticText := strings.TrimSpace(query.SemanticText)
	if semanticText == "" {
		semanticText = query.Text
	}
	if err := t.search.prepareQueryEmbedding(ctx, &query, semanticText); err != nil {
		return nil, err
	}
	layers := []knowledge.KnowledgeLayer{knowledge.LayerExactModel, knowledge.LayerModelFamily, knowledge.LayerFirmwareEcosystem, knowledge.LayerGenericRepair}
	result := make([]knowledge.SearchHit, 0, query.Limit)
	seen := make(map[uuid.UUID]struct{})
	for _, layer := range layers {
		query.KnowledgeLayer = layer
		var hits []knowledge.SearchHit
		var err error
		if len(query.Embedding) > 0 {
			hits, err = t.search.Search(ctx, actor, query)
		} else {
			ftsQuery := query
			originalText := strings.TrimSpace(ftsQuery.SemanticText)
			if originalText == "" {
				originalText = strings.TrimSpace(ftsQuery.Text)
			}
			ftsQuery.Text = knowledge.ExpandControlledTerms(ftsQuery.Text)
			ftsQuery.SemanticText = originalText
			if strings.TrimSpace(ftsQuery.KeywordText) == "" && ftsQuery.Text != originalText {
				ftsQuery.KeywordText = knowledge.ControlledTermKeywordText(originalText)
			}
			hits, err = t.search.searchPrepared(ctx, actor, ftsQuery)
		}
		if err != nil {
			return nil, err
		}
		for _, hit := range hits {
			if _, exists := seen[hit.ChunkID]; exists {
				continue
			}
			seen[hit.ChunkID] = struct{}{}
			result = append(result, hit)
			if len(result) >= query.Limit {
				return result, nil
			}
		}
	}
	return result, nil
}

func normalizeFirmwareFamily(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case knowledge.FirmwareMarlin:
		return knowledge.FirmwareMarlin, true
	case knowledge.FirmwareKlipper:
		return knowledge.FirmwareKlipper, true
	case knowledge.FirmwarePrusaBuddy, "prusa firmware":
		return knowledge.FirmwarePrusaBuddy, true
	case knowledge.FirmwareRepRapFirmware:
		return knowledge.FirmwareRepRapFirmware, true
	case "", "mixed", "marlin/klipper":
		return "", false
	default:
		return "", false
	}
}

func errorClassOrEmpty(err error) string {
	if err == nil {
		return ""
	}
	return knowledgeToolErrorClass(err)
}

func uuidValue(value *uuid.UUID) uuid.UUID {
	if value == nil {
		return uuid.Nil
	}
	return *value
}

func (t *KnowledgeTools) auditSearch(ctx context.Context, actor identity.User, toolName string, objectID uuid.UUID, parameters any, hits []knowledge.SearchHit, searchErr error) error {
	if searchErr == nil && len(hits) == 0 {
		return t.auditWithClass(ctx, actor, toolName, objectID, parameters, "hits=0", "empty_result")
	}
	return t.audit(ctx, actor, toolName, objectID, parameters, fmt.Sprintf("hits=%d", len(hits)), searchErr)
}

func (t *KnowledgeTools) audit(ctx context.Context, actor identity.User, toolName string, objectID uuid.UUID, parameters any, result string, operationErr error) error {
	if operationErr == nil {
		return t.auditWithClass(ctx, actor, toolName, objectID, parameters, result, "")
	}
	errorClass := knowledgeToolErrorClass(operationErr)
	return t.auditWithClass(ctx, actor, toolName, objectID, parameters, "error:"+errorClass, errorClass)
}

func (t *KnowledgeTools) auditWithClass(ctx context.Context, actor identity.User, toolName string, objectID uuid.UUID, parameters any, result, errorClass string) error {
	entry := newAudit(t.ids.New(), "", actor.ID, actor.Role, "knowledge_tool", objectID, "read", t.clock.Now().UTC())
	entry.ToolName = toolName
	entry.ParameterHash = hashValue(parameters)
	entry.DataVersion = KnowledgeToolSchemaVersion
	entry.ErrorClass = errorClass
	entry.ResultSummary = result
	if correlationID, ok := ctx.Value(readAuditCorrelationKey{}).(string); ok {
		entry.CorrelationID = correlationID
	}
	return t.auditor.RecordAudit(ctx, entry)
}

func knowledgeToolErrorClass(err error) string {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return "validation_error"
	case errors.Is(err, domain.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, domain.ErrForbidden):
		return "forbidden"
	case errors.Is(err, domain.ErrNotFound):
		return "not_found"
	case errors.Is(err, domain.ErrDependency):
		return "dependency_unavailable"
	case errors.Is(err, domain.ErrConflict):
		return "conflict"
	default:
		return "internal_error"
	}
}

func maskSerialNumber(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) == 0 {
		return ""
	}
	if len(runes) <= 4 {
		return strings.Repeat("*", len(runes))
	}
	return strings.Repeat("*", len(runes)-4) + string(runes[len(runes)-4:])
}

func truncateRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
