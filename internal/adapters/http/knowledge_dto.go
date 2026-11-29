package httpadapter

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

// knowledgeSourceListResponse and related types are HTTP DTOs only. The
// application layer exposes KnowledgeRevisionContext and never depends on
// these transport shapes.
type knowledgeSourceListResponse struct {
	Items      []knowledgeSourceResponse `json:"items"`
	NextCursor string                    `json:"nextCursor"`
}

type knowledgeSourceResponse struct {
	ID                         uuid.UUID                   `json:"id"`
	SourceID                   string                      `json:"sourceId"`
	Title                      string                      `json:"title"`
	Publisher                  string                      `json:"publisher"`
	CanonicalURL               string                      `json:"canonicalUrl"`
	TermsURL                   string                      `json:"termsUrl,omitempty"`
	Revision                   string                      `json:"revision"`
	License                    string                      `json:"license"`
	AllowedUse                 string                      `json:"allowedUse"`
	ContentSHA256              string                      `json:"contentSha256"`
	FileMediaType              string                      `json:"fileMediaType"`
	ApplicableBrands           []string                    `json:"applicableBrands,omitempty"`
	ApplicableModels           []string                    `json:"applicableModels,omitempty"`
	ApplicableFirmwareFamilies []string                    `json:"applicableFirmwareFamilies,omitempty"`
	ApplicableFirmwareVersions []string                    `json:"applicableFirmwareVersions,omitempty"`
	KnowledgeLayer             knowledge.KnowledgeLayer    `json:"knowledgeLayer,omitempty"`
	AllowExternalProcessing    bool                        `json:"allowExternalProcessing"`
	ReviewerID                 *uuid.UUID                  `json:"reviewerId,omitempty"`
	ReviewedAt                 *time.Time                  `json:"reviewedAt,omitempty"`
	Notes                      string                      `json:"notes,omitempty"`
	Visibility                 knowledge.Visibility        `json:"visibility"`
	ReviewStatus               knowledge.ReviewStatus      `json:"reviewStatus"`
	CreatedAt                  time.Time                   `json:"createdAt"`
	Revisions                  []knowledgeRevisionResponse `json:"revisions,omitempty"`
}

type knowledgeRevisionResponse struct {
	ID            uuid.UUID                `json:"id"`
	SourceID      string                   `json:"sourceId"`
	Revision      string                   `json:"revision"`
	ContentSHA256 string                   `json:"contentSha256"`
	FileMediaType string                   `json:"fileMediaType"`
	Status        knowledge.RevisionStatus `json:"status"`
	ParserVersion string                   `json:"parserVersion"`
	IndexBatchID  string                   `json:"indexBatchId,omitempty"`
	FailureReason string                   `json:"failureReason,omitempty"`
	DocumentType  string                   `json:"documentType,omitempty"`
	Language      string                   `json:"language,omitempty"`
	CreatedAt     time.Time                `json:"createdAt"`
	UpdatedAt     time.Time                `json:"updatedAt"`
}

func knowledgeRevisionResponseFromContext(value application.KnowledgeRevisionContext) knowledgeRevisionResponse {
	return knowledgeRevisionResponse{ID: value.Revision.ID, SourceID: value.Source.SourceID, Revision: value.Revision.Revision, ContentSHA256: value.Revision.ContentSHA256, FileMediaType: value.Document.FileMediaType, Status: value.Revision.Status, ParserVersion: value.Revision.ParserVersion, IndexBatchID: value.Revision.IndexBatchID, FailureReason: value.Revision.FailureReason, DocumentType: value.Document.DocumentType, Language: value.Document.Language, CreatedAt: value.Revision.CreatedAt, UpdatedAt: value.Revision.UpdatedAt}
}

func knowledgeSourceResponseFromContext(value application.KnowledgeRevisionContext, revisions []application.KnowledgeRevisionContext) knowledgeSourceResponse {
	response := knowledgeSourceResponse{ID: value.Source.ID, SourceID: value.Source.SourceID, Title: value.Source.Title, Publisher: value.Source.Publisher, CanonicalURL: value.Source.CanonicalURL, TermsURL: value.Source.TermsURL, Revision: value.Source.Revision, License: value.Source.License, AllowedUse: value.Source.AllowedUse, ContentSHA256: value.Source.ContentSHA256, FileMediaType: value.Document.FileMediaType, ApplicableBrands: append([]string(nil), value.Source.ApplicableBrands...), ApplicableModels: append([]string(nil), value.Source.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), value.Source.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), value.Source.ApplicableFirmwareVersions...), KnowledgeLayer: value.Source.KnowledgeLayer, AllowExternalProcessing: value.Source.AllowExternalProcessing, ReviewerID: value.Source.ReviewerID, ReviewedAt: value.Source.ReviewedAt, Notes: value.Source.Notes, Visibility: value.Source.Visibility, ReviewStatus: value.Source.ReviewStatus, CreatedAt: value.Source.CreatedAt}
	if len(revisions) > 0 {
		response.Revisions = make([]knowledgeRevisionResponse, 0, len(revisions))
		for _, revision := range revisions {
			response.Revisions = append(response.Revisions, knowledgeRevisionResponseFromContext(revision))
		}
	}
	return response
}

func parseKnowledgeManifest(raw string, maxBytes int64) (KnowledgeSourceManifest, error) {
	if maxBytes <= 0 || len(raw) == 0 || int64(len(raw)) > maxBytes {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(raw)))
	decoder.DisallowUnknownFields()
	var manifest KnowledgeSourceManifest
	if err := decoder.Decode(&manifest); err != nil {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	if !allowedKnowledgeDocumentType(string(manifest.DocumentType)) || !knowledge.IsSupportedFileMediaType(string(manifest.FileMediaType)) || strings.TrimSpace(manifest.Language) == "" {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	return manifest, nil
}

func knowledgeRegisterCommandFromManifest(actor identity.User, manifest KnowledgeSourceManifest, content []byte, idempotencyKey string) application.RegisterKnowledgeSourceCommand {
	allowExternal := false
	if manifest.AllowExternalProcessing != nil {
		allowExternal = *manifest.AllowExternalProcessing
	}
	brands := []string(nil)
	if manifest.ApplicableBrands != nil {
		brands = append([]string(nil), (*manifest.ApplicableBrands)...)
	}
	models := []string(nil)
	if manifest.ApplicableModels != nil {
		models = append([]string(nil), (*manifest.ApplicableModels)...)
	}
	families := []string(nil)
	if manifest.ApplicableFirmwareFamilies != nil {
		families = append([]string(nil), (*manifest.ApplicableFirmwareFamilies)...)
	}
	versions := []string(nil)
	if manifest.ApplicableFirmwareVersions != nil {
		versions = append([]string(nil), (*manifest.ApplicableFirmwareVersions)...)
	}
	layer := knowledge.LayerExactModel
	if manifest.KnowledgeLayer != nil {
		layer = knowledge.KnowledgeLayer(*manifest.KnowledgeLayer)
	}
	termsURL := ""
	if manifest.TermsUrl != nil {
		termsURL = *manifest.TermsUrl
	}
	notes := ""
	if manifest.Notes != nil {
		notes = *manifest.Notes
	}
	var ownerID *uuid.UUID
	if manifest.Visibility == KnowledgeSourceManifestVisibilityPrivate {
		owner := actor.ID
		ownerID = &owner
	}
	var reviewerID *uuid.UUID
	var reviewedAt *time.Time
	if manifest.ReviewStatus == KnowledgeSourceManifestReviewStatusApproved || manifest.ReviewStatus == KnowledgeSourceManifestReviewStatusRejected {
		reviewer := actor.ID
		reviewerID = &reviewer
		reviewed := time.Now().UTC()
		reviewedAt = &reviewed
	}
	return application.RegisterKnowledgeSourceCommand{Actor: actor, SourceID: manifest.SourceId, Title: manifest.Title, Publisher: manifest.Publisher, CanonicalURL: manifest.CanonicalUrl, TermsURL: termsURL, RetrievedAt: manifest.RetrievedAt, Revision: manifest.Revision, License: manifest.License, AllowedUse: manifest.AllowedUse, DeclaredSHA256: manifest.ContentSha256, ApplicableBrands: brands, ApplicableModels: models, ApplicableFirmwareFamilies: families, ApplicableFirmwareVersions: versions, KnowledgeLayer: layer, DocumentType: string(manifest.DocumentType), Language: manifest.Language, AllowExternalProcessing: allowExternal, Visibility: knowledge.Visibility(manifest.Visibility), OwnerID: ownerID, ReviewStatus: knowledge.ReviewStatus(manifest.ReviewStatus), ReviewerID: reviewerID, ReviewedAt: reviewedAt, Notes: notes, ContentType: string(manifest.FileMediaType), Content: content, IdempotencyKey: idempotencyKey}
}

func encodeKnowledgeCursor(value application.KnowledgeSourceCursor) string {
	return encodePageCursor("knowledge_sources", value.CreatedAt, value.ID)
}

func decodeKnowledgeCursor(raw string) (*application.KnowledgeSourceCursor, error) {
	value, err := decodePageCursor(raw, "knowledge_sources")
	if err != nil || value == nil {
		return nil, err
	}
	return &application.KnowledgeSourceCursor{CreatedAt: value.CreatedAt, ID: value.ID}, nil
}

func allowedKnowledgeDocumentType(value string) bool {
	switch strings.TrimSpace(value) {
	case "manual", "configuration", "fault_code", "faq", "safety", "case":
		return true
	default:
		return false
	}
}
