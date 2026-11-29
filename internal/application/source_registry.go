package application

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

// SourceManifest is the machine-readable source registry record. It contains
// provenance metadata only; the original bytes are supplied separately so the
// application can calculate and compare the actual hash before storing them.
type SourceManifest struct {
	SourceID                   string                   `json:"source_id"`
	Title                      string                   `json:"title"`
	Publisher                  string                   `json:"publisher"`
	CanonicalURL               string                   `json:"canonical_url"`
	TermsURL                   string                   `json:"terms_url,omitempty"`
	RetrievedAt                time.Time                `json:"retrieved_at"`
	Revision                   string                   `json:"revision"`
	License                    string                   `json:"license"`
	AllowedUse                 string                   `json:"allowed_use"`
	ContentSHA256              string                   `json:"content_sha256"`
	ApplicableBrands           []string                 `json:"applicable_brands"`
	ApplicableModels           []string                 `json:"applicable_models"`
	ApplicableFirmwareFamilies []string                 `json:"applicable_firmware_families"`
	ApplicableFirmwareVersions []string                 `json:"applicable_firmware_versions"`
	KnowledgeLayer             knowledge.KnowledgeLayer `json:"knowledge_layer,omitempty"`
	DocumentType               string                   `json:"document_type"`
	FileMediaType              string                   `json:"file_media_type"`
	Language                   string                   `json:"language"`
	AllowExternalProcessing    bool                     `json:"allow_external_processing"`
	Visibility                 knowledge.Visibility     `json:"visibility"`
	OwnerID                    *uuid.UUID               `json:"owner_id,omitempty"`
	ReviewStatus               knowledge.ReviewStatus   `json:"review_status"`
	ReviewerID                 *uuid.UUID               `json:"reviewer_id,omitempty"`
	ReviewedAt                 *time.Time               `json:"reviewed_at,omitempty"`
	Notes                      string                   `json:"notes,omitempty"`
}

func ParseSourceManifest(data []byte) (SourceManifest, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var manifest SourceManifest
	if err := decoder.Decode(&manifest); err != nil {
		return SourceManifest{}, domain.ErrValidation
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return SourceManifest{}, domain.ErrValidation
	}
	if err := manifest.Validate(); err != nil {
		return SourceManifest{}, err
	}
	return manifest, nil
}

func (m SourceManifest) Validate() error {
	if strings.TrimSpace(m.DocumentType) == "" || strings.TrimSpace(m.Language) == "" {
		return domain.ErrValidation
	}
	if m.RetrievedAt.IsZero() {
		return domain.ErrValidation
	}
	now := m.RetrievedAt.UTC()
	value := knowledge.SourceRegistration{ID: uuid.New(), SourceID: m.SourceID, Title: m.Title, Publisher: m.Publisher, CanonicalURL: m.CanonicalURL, TermsURL: m.TermsURL, RetrievedAt: now, Revision: m.Revision, License: m.License, AllowedUse: m.AllowedUse, ContentSHA256: strings.ToLower(strings.TrimSpace(m.ContentSHA256)), ApplicableBrands: m.ApplicableBrands, ApplicableModels: m.ApplicableModels, ApplicableFirmwareFamilies: m.ApplicableFirmwareFamilies, ApplicableFirmwareVersions: m.ApplicableFirmwareVersions, KnowledgeLayer: m.KnowledgeLayer, AllowExternalProcessing: m.AllowExternalProcessing, Visibility: m.Visibility, OwnerID: m.OwnerID, ReviewStatus: m.ReviewStatus, ReviewerID: m.ReviewerID, ReviewedAt: m.ReviewedAt, CreatedAt: now}
	if err := value.Validate(); err != nil {
		return err
	}
	document := knowledge.Document{ID: uuid.New(), SourceID: uuid.New(), DocumentType: m.DocumentType, FileMediaType: m.FileMediaType, Language: m.Language, CreatedAt: now}
	return document.Validate()
}

func (m SourceManifest) ToRegisterCommand(actor identity.User, contentType string, content []byte) RegisterKnowledgeSourceCommand {
	registeredContentType := strings.TrimSpace(m.FileMediaType)
	if registeredContentType == "" {
		registeredContentType = strings.TrimSpace(contentType)
	}
	return RegisterKnowledgeSourceCommand{Actor: actor, SourceID: m.SourceID, Title: m.Title, Publisher: m.Publisher, CanonicalURL: m.CanonicalURL, TermsURL: m.TermsURL, RetrievedAt: m.RetrievedAt, Revision: m.Revision, License: m.License, AllowedUse: m.AllowedUse, DeclaredSHA256: m.ContentSHA256, ApplicableBrands: append([]string(nil), m.ApplicableBrands...), ApplicableModels: append([]string(nil), m.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), m.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), m.ApplicableFirmwareVersions...), KnowledgeLayer: m.KnowledgeLayer, DocumentType: m.DocumentType, Language: m.Language, AllowExternalProcessing: m.AllowExternalProcessing, Visibility: m.Visibility, OwnerID: m.OwnerID, ReviewStatus: m.ReviewStatus, ReviewerID: m.ReviewerID, ReviewedAt: m.ReviewedAt, Notes: m.Notes, ContentType: registeredContentType, Content: content}
}
