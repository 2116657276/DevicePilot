// Package ai contains narrow HTTP adapters for the isolated Python service.
package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

const (
	DocumentParseSchemaVersion = "document.parse.v1"
	pageBoundaryParseSchema    = "document.parse.v2"
	documentParsePath          = "/internal/v1/documents/parse"
	defaultParserTimeout       = 5 * time.Minute
	defaultMaxResponseBytes    = 64 * 1024 * 1024
)

type DocumentParser struct {
	endpoint         string
	sharedSecret     string
	client           *http.Client
	timeout          time.Duration
	maxResponseBytes int64
}

type DocumentParserOptions struct {
	BaseURL          string
	SharedSecret     string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
}

func NewDocumentParser(options DocumentParserOptions) (*DocumentParser, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("%w: invalid AI service URL", domain.ErrValidation)
	}
	if strings.TrimSpace(options.SharedSecret) == "" {
		return nil, fmt.Errorf("%w: internal shared secret is required", domain.ErrValidation)
	}
	if options.Client == nil {
		options.Client = &http.Client{}
	}
	if options.Timeout <= 0 {
		options.Timeout = defaultParserTimeout
	}
	if options.Timeout > 15*time.Minute {
		return nil, fmt.Errorf("%w: parser timeout is too large", domain.ErrValidation)
	}
	if options.MaxResponseBytes <= 0 {
		options.MaxResponseBytes = defaultMaxResponseBytes
	}
	if options.MaxResponseBytes > 256*1024*1024 {
		return nil, fmt.Errorf("%w: parser response limit is too large", domain.ErrValidation)
	}
	return &DocumentParser{endpoint: baseURL + documentParsePath, sharedSecret: options.SharedSecret, client: options.Client, timeout: options.Timeout, maxResponseBytes: options.MaxResponseBytes}, nil
}

func (p *DocumentParser) Parse(ctx context.Context, request application.DocumentParseRequest) (knowledge.ParsedDocument, error) {
	if p == nil || p.client == nil || strings.TrimSpace(p.endpoint) == "" {
		return knowledge.ParsedDocument{}, domain.ErrDependency
	}
	if err := validateParseRequest(request); err != nil {
		return knowledge.ParsedDocument{}, err
	}
	// Python's Pydantic contract expects an array for optional collection
	// fields. A nil Go slice would otherwise be encoded as JSON null, which
	// rejects generic firmware-ecosystem documents whose model scope is empty.
	applicableModels := append([]string{}, request.ApplicableModels...)
	schema := DocumentParseSchemaVersion
	if request.ParserVersion == knowledge.DefaultDoclingParserVersion {
		schema = pageBoundaryParseSchema
	}
	payload, err := json.Marshal(parseRequestWire{
		SchemaVersion:           schema,
		RevisionID:              request.RevisionID,
		ObjectURL:               request.ObjectURL,
		ContentSHA256:           strings.ToLower(request.ContentSHA256),
		ParserVersion:           request.ParserVersion,
		Language:                request.Language,
		FileMediaType:           request.FileMediaType,
		ApplicableModels:        applicableModels,
		LicenseRegistered:       request.LicenseRegistered,
		ModelMatched:            request.ModelMatched,
		AllowExternalProcessing: request.AllowExternalProcessing,
	})
	if err != nil {
		return knowledge.ParsedDocument{}, fmt.Errorf("encode parser request: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(requestCtx, http.MethodPost, p.endpoint, bytes.NewReader(payload))
	if err != nil {
		return knowledge.ParsedDocument{}, fmt.Errorf("build parser request: %w", err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("X-Internal-Shared-Secret", p.sharedSecret)
	response, err := p.client.Do(httpRequest)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return knowledge.ParsedDocument{}, fmt.Errorf("%w: parser request timed out", domain.ErrDependency)
		}
		return knowledge.ParsedDocument{}, fmt.Errorf("%w: parser request failed: %v", domain.ErrDependency, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return knowledge.ParsedDocument{}, parserHTTPError(response.StatusCode)
	}
	return decodeParsedDocument(io.LimitReader(response.Body, p.maxResponseBytes), schema, request.ParserVersion)
}

// DecodeSnapshotDocument validates the same v2 payload used by the AI service.
func DecodeSnapshotDocument(input io.Reader) (knowledge.ParsedDocument, error) {
	return decodeParsedDocument(input, pageBoundaryParseSchema, knowledge.DefaultDoclingParserVersion)
}

func decodeParsedDocument(input io.Reader, schema, parserVersion string) (knowledge.ParsedDocument, error) {
	var wire parsedDocumentWire
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return knowledge.ParsedDocument{}, fmt.Errorf("%w: invalid parser response: %v", domain.ErrConflict, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return knowledge.ParsedDocument{}, fmt.Errorf("%w: invalid parser response: %v", domain.ErrConflict, err)
	}
	if wire.SchemaVersion != schema || wire.ParserVersion != parserVersion {
		return knowledge.ParsedDocument{}, fmt.Errorf("%w: parser contract version does not match the request", domain.ErrConflict)
	}
	parsed, err := wire.toDomain()
	if err != nil {
		return knowledge.ParsedDocument{}, fmt.Errorf("%w: invalid parser response: %v", domain.ErrConflict, err)
	}
	return parsed, nil
}

func validateParseRequest(request application.DocumentParseRequest) error {
	mediaType, _, mediaErr := mime.ParseMediaType(strings.TrimSpace(request.FileMediaType))
	if request.RevisionID == uuid.Nil || strings.TrimSpace(request.ParserVersion) == "" || strings.TrimSpace(request.Language) == "" || !validSHA256(request.ContentSHA256) || mediaErr != nil || !strings.Contains(mediaType, "/") {
		return domain.ErrValidation
	}
	parsed, err := url.Parse(strings.TrimSpace(request.ObjectURL))
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return domain.ErrValidation
	}
	return nil
}

func parserHTTPError(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return domain.ErrUnauthorized
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return domain.ErrValidation
	case http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusServiceUnavailable:
		return domain.ErrDependency
	default:
		return fmt.Errorf("%w: parser returned HTTP %d", domain.ErrDependency, status)
	}
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

type parseRequestWire struct {
	SchemaVersion           string    `json:"schemaVersion"`
	RevisionID              uuid.UUID `json:"revisionId"`
	ObjectURL               string    `json:"objectUrl"`
	ContentSHA256           string    `json:"contentSha256"`
	ParserVersion           string    `json:"parserVersion"`
	Language                string    `json:"language"`
	FileMediaType           string    `json:"fileMediaType"`
	ApplicableModels        []string  `json:"applicableModels"`
	LicenseRegistered       bool      `json:"licenseRegistered"`
	ModelMatched            bool      `json:"modelMatched"`
	AllowExternalProcessing bool      `json:"allowExternalProcessing"`
}

type parsedDocumentWire struct {
	SchemaVersion string          `json:"schemaVersion"`
	RevisionID    uuid.UUID       `json:"revisionId"`
	ContentSHA256 string          `json:"contentSha256"`
	ParserVersion string          `json:"parserVersion"`
	Quality       qualityWire     `json:"quality"`
	Chunks        []chunkWire     `json:"chunks"`
	Embeddings    []embeddingWire `json:"embeddings"`
}

type qualityWire struct {
	EmptyDocument     bool     `json:"emptyDocument"`
	GarbledRatio      float64  `json:"garbledRatio"`
	Pages             int      `json:"pages"`
	DuplicateHash     bool     `json:"duplicateHash"`
	TableDamage       bool     `json:"tableDamage"`
	OCRConfidence     *float64 `json:"ocrConfidence"`
	ModelMatched      bool     `json:"modelMatched"`
	LicenseRegistered bool     `json:"licenseRegistered"`
	Warnings          []string `json:"warnings"`
}

type chunkWire struct {
	ChunkID          uuid.UUID `json:"chunkId"`
	RevisionID       uuid.UUID `json:"revisionId"`
	ChunkIndex       int       `json:"chunkIndex"`
	Title            string    `json:"title"`
	Section          string    `json:"section"`
	Page             *int      `json:"page"`
	Content          string    `json:"content"`
	ContentHash      string    `json:"contentHash"`
	Language         string    `json:"language"`
	ParserVersion    string    `json:"parserVersion"`
	ApplicableModels []string  `json:"applicableModels"`
}

type embeddingWire struct {
	ChunkID      uuid.UUID `json:"chunkId"`
	Model        string    `json:"model"`
	ModelVersion string    `json:"modelVersion"`
	Dimensions   int       `json:"dimensions"`
	Vector       []float32 `json:"vector"`
	BatchID      string    `json:"batchId"`
	Normalized   bool      `json:"normalized"`
}

func (w parsedDocumentWire) toDomain() (knowledge.ParsedDocument, error) {
	if w.RevisionID == uuid.Nil || !validSHA256(w.ContentSHA256) || strings.TrimSpace(w.ParserVersion) == "" || len(w.Chunks) == 0 || len(w.Chunks) != len(w.Embeddings) {
		return knowledge.ParsedDocument{}, domain.ErrValidation
	}
	parsed := knowledge.ParsedDocument{
		RevisionID: w.RevisionID, ContentSHA256: strings.ToLower(w.ContentSHA256), ParserVersion: w.ParserVersion,
		Quality: knowledge.QualityReport{EmptyDocument: w.Quality.EmptyDocument, GarbledRatio: w.Quality.GarbledRatio, Pages: w.Quality.Pages, DuplicateHash: w.Quality.DuplicateHash, TableDamage: w.Quality.TableDamage, OCRConfidence: w.Quality.OCRConfidence, ModelMatched: w.Quality.ModelMatched, LicenseRegistered: w.Quality.LicenseRegistered, Warnings: append([]string(nil), w.Quality.Warnings...)},
		Chunks:  make([]knowledge.Chunk, 0, len(w.Chunks)), Embeddings: make([]knowledge.Embedding, 0, len(w.Embeddings)),
	}
	for _, chunk := range w.Chunks {
		parsed.Chunks = append(parsed.Chunks, knowledge.Chunk{ID: chunk.ChunkID, RevisionID: chunk.RevisionID, ChunkIndex: chunk.ChunkIndex, Title: chunk.Title, Section: chunk.Section, Page: chunk.Page, Content: chunk.Content, ContentHash: strings.ToLower(chunk.ContentHash), Language: chunk.Language, ParserVersion: chunk.ParserVersion, ApplicableModels: append([]string(nil), chunk.ApplicableModels...)})
	}
	for _, embedding := range w.Embeddings {
		parsed.Embeddings = append(parsed.Embeddings, knowledge.Embedding{ChunkID: embedding.ChunkID, Model: embedding.Model, ModelVersion: embedding.ModelVersion, Dimensions: embedding.Dimensions, Vector: append([]float32(nil), embedding.Vector...), BatchID: embedding.BatchID, Normalized: embedding.Normalized, CreatedAt: time.Now().UTC()})
	}
	return parsed, nil
}

var _ application.DocumentParser = (*DocumentParser)(nil)
