package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
)

// Visibility determines who may use a registered source in retrieval.
type Visibility string

// ExternalEgressPolicyVersion identifies the retrieval-time governance rule
// applied before evidence can enter an external model request.
const ExternalEgressPolicyVersion = "knowledge-egress.v1"

const (
	VisibilityPublic   Visibility = "public"
	VisibilityInternal Visibility = "internal"
	VisibilityPrivate  Visibility = "private"
)

// ReviewStatus is deliberately separate from revision status. A source may be
// registered before an operator has approved its licence and scope.
type ReviewStatus string

const (
	ReviewPending  ReviewStatus = "pending"
	ReviewApproved ReviewStatus = "approved"
	ReviewRejected ReviewStatus = "rejected"
)

type RevisionStatus string

const (
	RevisionPending     RevisionStatus = "pending"
	RevisionProcessing  RevisionStatus = "processing"
	RevisionActive      RevisionStatus = "active"
	RevisionNeedsReview RevisionStatus = "needs_review"
	RevisionFailed      RevisionStatus = "failed"
	RevisionRevoked     RevisionStatus = "revoked"
)

// KnowledgeLayer controls how a revision participates in model-aware
// retrieval. Exact and family evidence is model-scoped; ecosystem and generic
// evidence may be used only as an explicit fallback.
type KnowledgeLayer string

const (
	LayerExactModel        KnowledgeLayer = "exact_model"
	LayerModelFamily       KnowledgeLayer = "model_family"
	LayerFirmwareEcosystem KnowledgeLayer = "firmware_ecosystem"
	LayerGenericRepair     KnowledgeLayer = "generic_repair"
)

const (
	FirmwareMarlin         = "marlin"
	FirmwareKlipper        = "klipper"
	FirmwarePrusaBuddy     = "prusa_buddy"
	FirmwareRepRapFirmware = "reprap_firmware"
)

type SourceRegistration struct {
	ID                         uuid.UUID
	SourceID                   string
	Title                      string
	Publisher                  string
	CanonicalURL               string
	TermsURL                   string
	RetrievedAt                time.Time
	Revision                   string
	License                    string
	AllowedUse                 string
	ContentSHA256              string
	ApplicableBrands           []string
	ApplicableModels           []string
	ApplicableFirmwareFamilies []string
	ApplicableFirmwareVersions []string
	AllowExternalProcessing    bool
	Visibility                 Visibility
	OwnerID                    *uuid.UUID
	ReviewStatus               ReviewStatus
	ReviewerID                 *uuid.UUID
	ReviewedAt                 *time.Time
	Notes                      string
	KnowledgeLayer             KnowledgeLayer
	CreatedAt                  time.Time
}

type Document struct {
	ID            uuid.UUID
	SourceID      uuid.UUID
	DocumentType  string
	FileMediaType string
	Language      string
	CreatedAt     time.Time
}

// supportedFileMediaTypes is the conservative intersection of the public
// upload contract and the Python Docling adapter. Values are canonical media
// types rather than HTTP Content-Type headers, so parameters are intentionally
// not accepted. Keeping the set in the domain prevents a source from being
// accepted by Go only to fail later in the asynchronous parser.
var supportedFileMediaTypes = map[string]struct{}{
	"application/pdf":    {},
	"text/html":          {},
	"text/markdown":      {},
	"text/x-markdown":    {},
	"text/plain":         {},
	"application/ini":    {},
	"text/ini":           {},
	"text/x-ini":         {},
	"text/yaml":          {},
	"application/yaml":   {},
	"application/x-yaml": {},
	"text/x-c":           {},
	"text/x-c++":         {},
	"text/x-cpp":         {},
	"application/x-c":    {},
}

// IsSupportedFileMediaType reports whether a canonical media type is safe to
// admit to the current ingestion pipeline. Values are compared case
// insensitively, but parameters are rejected so stored values always conform
// to the public OpenAPI enum.
func IsSupportedFileMediaType(value string) bool {
	_, ok := supportedFileMediaTypes[strings.ToLower(strings.TrimSpace(value))]
	return ok
}

type DocumentRevision struct {
	ID                         uuid.UUID
	DocumentID                 uuid.UUID
	Revision                   string
	ContentSHA256              string
	ObjectKey                  string
	Status                     RevisionStatus
	ParserVersion              string
	ApplicableBrands           []string
	ApplicableModels           []string
	ApplicableFirmwareFamilies []string
	ApplicableFirmwareVersions []string
	IndexBatchID               string
	FailureReason              string
	KnowledgeLayer             KnowledgeLayer
	CreatedAt                  time.Time
	UpdatedAt                  time.Time
}

type Chunk struct {
	ID               uuid.UUID
	RevisionID       uuid.UUID
	ChunkIndex       int
	Title            string
	Section          string
	Page             *int
	Content          string
	ContentHash      string
	Language         string
	ParserVersion    string
	ApplicableModels []string
}

type Embedding struct {
	ChunkID      uuid.UUID
	Model        string
	ModelVersion string
	Dimensions   int
	Vector       []float32
	BatchID      string
	Normalized   bool
	CreatedAt    time.Time
}

type QualityReport struct {
	EmptyDocument     bool     `json:"emptyDocument"`
	GarbledRatio      float64  `json:"garbledRatio"`
	Pages             int      `json:"pages"`
	DuplicateHash     bool     `json:"duplicateHash"`
	TableDamage       bool     `json:"tableDamage"`
	OCRConfidence     *float64 `json:"ocrConfidence,omitempty"`
	ModelMatched      bool     `json:"modelMatched"`
	LicenseRegistered bool     `json:"licenseRegistered"`
	Warnings          []string `json:"warnings,omitempty"`
}

type ParsedDocument struct {
	RevisionID    uuid.UUID
	ContentSHA256 string
	ParserVersion string
	Quality       QualityReport
	Chunks        []Chunk
	Embeddings    []Embedding
}

// QueryEmbedding is the vector returned for a search query. It deliberately
// does not reuse Embedding because a query has no chunk, batch, or persistence
// timestamp. The application validates it before passing it to an adapter.
type QueryEmbedding struct {
	Model        string
	ModelVersion string
	Dimensions   int
	Vector       []float32
	Normalized   bool
}

type SearchSourceBinding struct {
	SourceID    string `json:"source_id"`
	Revision    string `json:"revision"`
	ChunkID     string `json:"chunk_id"`
	ChunkSHA256 string `json:"chunk_sha256"`
}

type SearchQuery struct {
	SourceBindings []SearchSourceBinding `json:"-"`
	Text           string
	// SemanticText and KeywordText are internal retrieval channels. Text keeps
	// the audited, controlled query; SemanticText preserves the user's original
	// wording for embedding, while KeywordText avoids CJK tokenization turning
	// a reviewed English alias expansion into an impossible AND query.
	SemanticText          string `json:"-"`
	KeywordText           string `json:"-"`
	Brand                 string
	Model                 string
	FaultCode             string
	DocumentType          string
	Language              string
	Revision              string
	Section               string
	Page                  *int
	RevisionID            uuid.UUID
	ChunkID               uuid.UUID
	ProductModelID        uuid.UUID
	KnowledgeLayer        KnowledgeLayer
	FirmwareFamily        string
	Embedding             []float32
	EmbeddingModel        string
	EmbeddingModelVersion string
	// RevisionUpdatedBefore is an internal evaluation fence. It keeps a bound
	// retrieval run on the source snapshot frozen with the dataset, including
	// the activation state at that time; it is not exposed publicly.
	RevisionUpdatedBefore *time.Time
	// ExternalEgressOnly is an internal safety fence. When set, retrieval may
	// return only active, approved material permitted by the explicit source
	// flag or the narrow catalog/public/model-scope exception identified by
	// ExternalEgressPolicyVersion.
	ExternalEgressOnly bool
	// ExternalFirmwareAssertion is set only by the explicitly enabled internal
	// egress path when the quality fixture supplies a verified firmware scope.
	// It never relaxes the source/revision firmware filter; it only prevents the
	// catalog's default firmware from silently overriding that explicit scope.
	ExternalFirmwareAssertion bool `json:"-"`
	Limit                     int
}

type SearchHit struct {
	ChunkID                 uuid.UUID
	ChunkIndex              int
	DocumentID              uuid.UUID
	RevisionID              uuid.UUID
	SourceID                string
	Title                   string
	Section                 string
	Page                    int
	Excerpt                 string
	ContentHash             string
	SourceURL               string
	SourceRevision          string
	License                 string
	AllowExternalProcessing bool
	// ExternalEgressApproved records that the current read path has passed the
	// effective external-egress policy. It is distinct from
	// AllowExternalProcessing, which preserves the source manifest's explicit
	// flag for audit and governance. The field is populated by the application
	// layer only for an external-egress request.
	ExternalEgressApproved     bool
	Visibility                 Visibility
	DocumentType               string
	Language                   string
	ApplicableBrands           []string
	ApplicableModels           []string
	ChunkApplicableModels      []string
	ApplicableFirmwareFamilies []string
	ApplicableFirmwareVersions []string
	ParserVersion              string
	EmbeddingModel             string
	EmbeddingModelVersion      string
	KnowledgeLayer             KnowledgeLayer
	Score                      float64
}

func (s SourceRegistration) Validate() error {
	if s.ID == uuid.Nil || strings.TrimSpace(s.SourceID) == "" || len([]rune(s.SourceID)) > 128 || strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Publisher) == "" || strings.TrimSpace(s.License) == "" || strings.TrimSpace(s.AllowedUse) == "" || strings.TrimSpace(s.Revision) == "" || len([]rune(s.Revision)) > 128 {
		return domain.ErrValidation
	}
	if !validHTTPURL(s.CanonicalURL) || strings.TrimSpace(s.TermsURL) != "" && !validHTTPURL(s.TermsURL) {
		return domain.ErrValidation
	}
	if !validSHA256(s.ContentSHA256) || s.RetrievedAt.IsZero() || s.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	if !validVisibility(s.Visibility) || !validReviewStatus(s.ReviewStatus) {
		return domain.ErrValidation
	}
	if s.KnowledgeLayer != "" && !validKnowledgeLayer(s.KnowledgeLayer) {
		return domain.ErrValidation
	}
	if (s.ReviewerID == nil) != (s.ReviewedAt == nil) || s.ReviewedAt != nil && s.ReviewedAt.IsZero() {
		return domain.ErrValidation
	}
	if s.ReviewStatus == ReviewApproved || s.ReviewStatus == ReviewRejected {
		if s.ReviewerID == nil || *s.ReviewerID == uuid.Nil || s.ReviewedAt == nil {
			return domain.ErrValidation
		}
	}
	if s.Visibility == VisibilityPrivate && (s.OwnerID == nil || *s.OwnerID == uuid.Nil) {
		return domain.ErrValidation
	}
	if s.Visibility != VisibilityPrivate && s.OwnerID != nil {
		return domain.ErrValidation
	}
	for _, model := range s.ApplicableModels {
		if strings.TrimSpace(model) == "" || len([]rune(model)) > 200 {
			return domain.ErrValidation
		}
	}
	for _, brand := range s.ApplicableBrands {
		if strings.TrimSpace(brand) == "" || len([]rune(brand)) > 200 {
			return domain.ErrValidation
		}
	}
	if err := validateFirmwareScope(s.ApplicableFirmwareFamilies, s.ApplicableFirmwareVersions); err != nil {
		return err
	}
	return nil
}

func (d Document) Validate() error {
	if d.ID == uuid.Nil || d.SourceID == uuid.Nil || strings.TrimSpace(d.DocumentType) == "" || len([]rune(d.DocumentType)) > 100 || !IsSupportedFileMediaType(d.FileMediaType) || strings.TrimSpace(d.Language) == "" || d.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	return nil
}

func (r DocumentRevision) Validate() error {
	if r.ID == uuid.Nil || r.DocumentID == uuid.Nil || strings.TrimSpace(r.Revision) == "" || !validSHA256(r.ContentSHA256) || strings.TrimSpace(r.ObjectKey) == "" || !validRevisionStatus(r.Status) || r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	if r.KnowledgeLayer != "" && !validKnowledgeLayer(r.KnowledgeLayer) {
		return domain.ErrValidation
	}
	if err := validateFirmwareScope(r.ApplicableFirmwareFamilies, r.ApplicableFirmwareVersions); err != nil {
		return err
	}
	if r.Status == RevisionActive && strings.TrimSpace(r.ParserVersion) == "" {
		return domain.ErrValidation
	}
	return nil
}

func (c Chunk) Validate() error {
	if c.ID == uuid.Nil || c.RevisionID == uuid.Nil || c.ChunkIndex < 0 || strings.TrimSpace(c.Title) == "" || strings.TrimSpace(c.Section) == "" || strings.TrimSpace(c.Content) == "" || !validSHA256(c.ContentHash) || strings.TrimSpace(c.Language) == "" || strings.TrimSpace(c.ParserVersion) == "" {
		return domain.ErrValidation
	}
	if c.Page != nil && *c.Page <= 0 {
		return domain.ErrValidation
	}
	return nil
}

func (e Embedding) Validate() error {
	if e.ChunkID == uuid.Nil || strings.TrimSpace(e.Model) == "" || strings.TrimSpace(e.ModelVersion) == "" || e.Dimensions != 1024 || len(e.Vector) != e.Dimensions || strings.TrimSpace(e.BatchID) == "" || e.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	for _, value := range e.Vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return domain.ErrValidation
		}
	}
	return nil
}

func (e QueryEmbedding) Validate() error {
	if strings.TrimSpace(e.Model) == "" || len([]rune(e.Model)) > 200 || strings.TrimSpace(e.ModelVersion) == "" || len([]rune(e.ModelVersion)) > 100 || e.Dimensions != 1024 || len(e.Vector) != e.Dimensions || !e.Normalized {
		return domain.ErrValidation
	}
	for _, value := range e.Vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return domain.ErrValidation
		}
	}
	return nil
}

func (q SearchQuery) Validate() error {
	if strings.TrimSpace(q.Text) == "" && strings.TrimSpace(q.Section) == "" && q.ChunkID == uuid.Nil && len(q.Embedding) == 0 {
		return domain.ErrValidation
	}
	if len([]rune(q.Text)) > 6000 || len([]rune(q.Brand)) > 200 || len([]rune(q.Model)) > 200 || len([]rune(q.FaultCode)) > 120 || len([]rune(q.DocumentType)) > 100 || len([]rune(q.Language)) > 20 || len([]rune(q.Revision)) > 160 || len([]rune(q.Section)) > 400 || len([]rune(q.FirmwareFamily)) > 80 {
		return domain.ErrValidation
	}
	if q.FirmwareFamily != "" && !validFirmwareFamily(q.FirmwareFamily) {
		return domain.ErrValidation
	}
	if q.KnowledgeLayer != "" && !validKnowledgeLayer(q.KnowledgeLayer) {
		return domain.ErrValidation
	}
	if q.Page != nil && (*q.Page < 1 || *q.Page > 100000) {
		return domain.ErrValidation
	}
	if q.RevisionUpdatedBefore != nil && q.RevisionUpdatedBefore.IsZero() {
		return domain.ErrValidation
	}
	if q.Limit < 1 || q.Limit > 50 {
		return domain.ErrValidation
	}
	if len(q.Embedding) == 0 {
		if strings.TrimSpace(q.EmbeddingModel) != "" || strings.TrimSpace(q.EmbeddingModelVersion) != "" {
			return domain.ErrValidation
		}
		return nil
	}
	if strings.TrimSpace(q.EmbeddingModel) == "" || len([]rune(q.EmbeddingModel)) > 200 || strings.TrimSpace(q.EmbeddingModelVersion) == "" || len([]rune(q.EmbeddingModelVersion)) > 100 || len(q.Embedding) != 1024 {
		return domain.ErrValidation
	}
	for _, value := range q.Embedding {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return domain.ErrValidation
		}
	}
	return nil
}

func (r *DocumentRevision) Transition(to RevisionStatus, now time.Time) error {
	if !validRevisionStatus(to) || now.IsZero() {
		return domain.ErrValidation
	}
	allowed := false
	switch r.Status {
	case RevisionPending:
		allowed = to == RevisionProcessing || to == RevisionFailed
	case RevisionFailed:
		allowed = to == RevisionProcessing
	case RevisionProcessing:
		allowed = to == RevisionActive || to == RevisionNeedsReview || to == RevisionFailed
	case RevisionNeedsReview:
		allowed = to == RevisionProcessing || to == RevisionActive || to == RevisionRevoked
	case RevisionActive:
		allowed = to == RevisionRevoked
	case RevisionRevoked:
		allowed = false
	}
	if !allowed {
		return domain.ErrInvalidTransition
	}
	r.Status = to
	r.UpdatedAt = now.UTC()
	return nil
}

func (p ParsedDocument) ValidateAgainst(revision DocumentRevision) error {
	if p.RevisionID != revision.ID || p.ContentSHA256 != revision.ContentSHA256 || strings.TrimSpace(p.ParserVersion) == "" || len(p.Chunks) == 0 || len(p.Embeddings) != len(p.Chunks) {
		return domain.ErrValidation
	}
	return p.validateShape()
}

func (p ParsedDocument) ValidateShape() error {
	if p.RevisionID == uuid.Nil || !validSHA256(p.ContentSHA256) || strings.TrimSpace(p.ParserVersion) == "" || len(p.Chunks) == 0 || len(p.Embeddings) != len(p.Chunks) {
		return domain.ErrValidation
	}
	return p.validateShape()
}

const DefaultDoclingParserVersion = "docling-v2"

const KeywordOnlyIndexBatch = "keyword-only"

func (p ParsedDocument) ValidateKeywordOnlyAgainst(revision DocumentRevision) error {
	if p.RevisionID != revision.ID || p.ContentSHA256 != revision.ContentSHA256 {
		return domain.ErrValidation
	}
	return p.ValidateKeywordOnlyShape()
}

// ValidateKeywordOnlyShape checks a parsed index that intentionally has no vectors.
func (p ParsedDocument) ValidateKeywordOnlyShape() error {
	if p.RevisionID == uuid.Nil || !validSHA256(p.ContentSHA256) || strings.TrimSpace(p.ParserVersion) == "" || len(p.Chunks) == 0 || len(p.Embeddings) != 0 {
		return domain.ErrValidation
	}
	return p.validateShape()
}

func (p ParsedDocument) validateShape() error {
	if p.Quality.EmptyDocument || p.Quality.DuplicateHash || p.Quality.TableDamage || p.Quality.GarbledRatio > 0.20 || !p.Quality.ModelMatched || !p.Quality.LicenseRegistered {
		return domain.ErrConflict
	}
	seenChunks := make(map[uuid.UUID]struct{}, len(p.Chunks))
	seenIndexes := make(map[int]struct{}, len(p.Chunks))
	for _, chunk := range p.Chunks {
		if err := chunk.Validate(); err != nil || chunk.RevisionID != p.RevisionID || chunk.ParserVersion != p.ParserVersion {
			return domain.ErrValidation
		}
		if _, ok := seenChunks[chunk.ID]; ok {
			return domain.ErrConflict
		}
		if _, ok := seenIndexes[chunk.ChunkIndex]; ok {
			return domain.ErrConflict
		}
		seenChunks[chunk.ID] = struct{}{}
		seenIndexes[chunk.ChunkIndex] = struct{}{}
		if hashText(chunk.Content) != chunk.ContentHash {
			return domain.ErrConflict
		}
	}
	seenEmbeddings := make(map[uuid.UUID]struct{}, len(p.Embeddings))
	for _, embedding := range p.Embeddings {
		if err := embedding.Validate(); err != nil {
			return domain.ErrValidation
		}
		if _, ok := seenChunks[embedding.ChunkID]; !ok {
			return domain.ErrConflict
		}
		if _, ok := seenEmbeddings[embedding.ChunkID]; ok {
			return domain.ErrConflict
		}
		seenEmbeddings[embedding.ChunkID] = struct{}{}
	}
	return nil
}

func hashText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func validHTTPURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.User == nil
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validVisibility(value Visibility) bool {
	return value == VisibilityPublic || value == VisibilityInternal || value == VisibilityPrivate
}

func validReviewStatus(value ReviewStatus) bool {
	return value == ReviewPending || value == ReviewApproved || value == ReviewRejected
}

func validRevisionStatus(value RevisionStatus) bool {
	switch value {
	case RevisionPending, RevisionProcessing, RevisionActive, RevisionNeedsReview, RevisionFailed, RevisionRevoked:
		return true
	default:
		return false
	}
}

func validKnowledgeLayer(value KnowledgeLayer) bool {
	switch value {
	case LayerExactModel, LayerModelFamily, LayerFirmwareEcosystem, LayerGenericRepair:
		return true
	default:
		return false
	}
}

func validFirmwareFamily(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case FirmwareMarlin, FirmwareKlipper, FirmwarePrusaBuddy, FirmwareRepRapFirmware:
		return true
	default:
		return false
	}
}

func validateFirmwareScope(families, versions []string) error {
	for _, family := range families {
		if !validFirmwareFamily(family) {
			return domain.ErrValidation
		}
	}
	for _, version := range versions {
		if strings.TrimSpace(version) == "" || len([]rune(version)) > 160 {
			return domain.ErrValidation
		}
	}
	return nil
}
