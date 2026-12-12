package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

const (
	TextEmbeddingSchemaVersion = "text.embed.v1"
	TextEmbeddingModel         = "BAAI/bge-m3"
	BGEM3Snapshot              = "5617a9f61b028005a4858fdac845db406aefb181"
	MaxEmbeddingBatchSize      = 16
	batchEmbeddingSchema       = "text.embed.batch.v1"
	embeddingPath              = "/internal/v1/embeddings"
	defaultEmbeddingTimeout    = 15 * time.Second
	defaultEmbeddingMaxBytes   = 16 * 1024 * 1024
)

type QueryEmbedder struct {
	endpoint             string
	sharedSecret         string
	client               *http.Client
	timeout              time.Duration
	maxResponseBytes     int64
	expectedModelVersion string
}

type QueryEmbedderOptions struct {
	BaseURL              string
	SharedSecret         string
	Client               *http.Client
	Timeout              time.Duration
	MaxResponseBytes     int64
	ExpectedModelVersion string
}

func NewQueryEmbedder(options QueryEmbedderOptions) (*QueryEmbedder, error) {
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
		options.Timeout = defaultEmbeddingTimeout
	}
	if options.Timeout > 2*time.Minute {
		return nil, fmt.Errorf("%w: embedding timeout is too large", domain.ErrValidation)
	}
	if options.MaxResponseBytes <= 0 {
		options.MaxResponseBytes = defaultEmbeddingMaxBytes
	}
	if options.MaxResponseBytes > 64*1024*1024 {
		return nil, fmt.Errorf("%w: embedding response limit is too large", domain.ErrValidation)
	}
	return &QueryEmbedder{endpoint: baseURL + embeddingPath, sharedSecret: options.SharedSecret, client: options.Client, timeout: options.Timeout, maxResponseBytes: options.MaxResponseBytes, expectedModelVersion: options.ExpectedModelVersion}, nil
}

func (e *QueryEmbedder) EmbedQuery(ctx context.Context, text string) (knowledge.QueryEmbedding, error) {
	if e == nil || e.client == nil || strings.TrimSpace(e.endpoint) == "" {
		return knowledge.QueryEmbedding{}, domain.ErrDependency
	}
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 6000 {
		return knowledge.QueryEmbedding{}, domain.ErrValidation
	}
	var wire queryEmbeddingResponse
	if err := e.request(ctx, e.endpoint, queryEmbeddingRequest{SchemaVersion: TextEmbeddingSchemaVersion, Text: text}, &wire); err != nil {
		return knowledge.QueryEmbedding{}, err
	}
	return e.validateResponse(wire)
}

func (e *QueryEmbedder) EmbedBatch(ctx context.Context, texts []string) ([]knowledge.QueryEmbedding, error) {
	if e == nil || e.client == nil || strings.TrimSpace(e.endpoint) == "" {
		return nil, domain.ErrDependency
	}
	if len(texts) == 0 || len(texts) > MaxEmbeddingBatchSize {
		return nil, domain.ErrValidation
	}
	input := struct {
		SchemaVersion string   `json:"schemaVersion"`
		Texts         []string `json:"texts"`
	}{batchEmbeddingSchema, texts}
	var output struct {
		SchemaVersion string                   `json:"schemaVersion"`
		Embeddings    []queryEmbeddingResponse `json:"embeddings"`
	}
	if err := e.request(ctx, e.endpoint+"/batch", input, &output); err != nil {
		return nil, err
	}
	if output.SchemaVersion != batchEmbeddingSchema || len(output.Embeddings) != len(texts) {
		return nil, fmt.Errorf("%w: invalid embedding batch", domain.ErrConflict)
	}
	result := make([]knowledge.QueryEmbedding, len(texts))
	for i, wire := range output.Embeddings {
		value, err := e.validateResponse(wire)
		if err != nil {
			return nil, fmt.Errorf("embedding %d: %w", i, err)
		}
		result[i] = value
	}
	return result, nil
}

func (e *QueryEmbedder) request(ctx context.Context, endpoint string, input, output any) error {
	payload, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode embedding request: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build embedding request: %w", err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("X-Internal-Shared-Secret", e.sharedSecret)
	response, err := e.client.Do(httpRequest)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return knowledge.EmbeddingDependency
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusServiceUnavailable {
		switch reason := knowledge.EmbeddingFailure(response.Header.Get("X-DevicePilot-Embedding-Error")); reason {
		case knowledge.EmbeddingQueueTimeout, knowledge.EmbeddingQueueFull, knowledge.EmbeddingUnavailable:
			return reason
		default:
			return knowledge.EmbeddingDependency
		}
	}
	if response.StatusCode != http.StatusOK {
		return parserHTTPError(response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, e.maxResponseBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("%w: invalid embedding response: %v", domain.ErrConflict, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return fmt.Errorf("%w: invalid embedding response: %v", domain.ErrConflict, err)
	}
	return nil
}

func (e *QueryEmbedder) validateResponse(wire queryEmbeddingResponse) (knowledge.QueryEmbedding, error) {
	if e.expectedModelVersion != "" && (wire.ModelVersion != e.expectedModelVersion || wire.Dimensions != 1024 || !wire.Normalized) {
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: query embedding differs from the active knowledge snapshot model", domain.ErrConflict)
	}
	return wire.validate()
}

func (wire queryEmbeddingResponse) validate() (knowledge.QueryEmbedding, error) {
	value := knowledge.QueryEmbedding{Model: wire.Model, ModelVersion: wire.ModelVersion, Dimensions: wire.Dimensions, Vector: wire.Vector, Normalized: wire.Normalized}
	if wire.SchemaVersion != TextEmbeddingSchemaVersion {
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: unsupported embedding schema", domain.ErrConflict)
	}
	if value.Model != TextEmbeddingModel {
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: unsupported embedding model", domain.ErrConflict)
	}
	if err := value.Validate(); err != nil {
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: invalid query embedding", domain.ErrConflict)
	}
	return value, nil
}

type queryEmbeddingRequest struct {
	SchemaVersion string `json:"schemaVersion"`
	Text          string `json:"text"`
}

type queryEmbeddingResponse struct {
	SchemaVersion string    `json:"schemaVersion"`
	Model         string    `json:"model"`
	ModelVersion  string    `json:"modelVersion"`
	Dimensions    int       `json:"dimensions"`
	Vector        []float32 `json:"vector"`
	Normalized    bool      `json:"normalized"`
}

var _ application.QueryEmbedder = (*QueryEmbedder)(nil)
