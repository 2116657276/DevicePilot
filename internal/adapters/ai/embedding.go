package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

const (
	TextEmbeddingSchemaVersion = "text.embed.v1"
	TextEmbeddingModel         = "BAAI/bge-m3"
	embeddingPath              = "/internal/v1/embeddings"
	defaultEmbeddingTimeout    = 15 * time.Second
	defaultEmbeddingMaxBytes   = 16 * 1024 * 1024
)

type QueryEmbedder struct {
	endpoint         string
	sharedSecret     string
	client           *http.Client
	timeout          time.Duration
	maxResponseBytes int64
}

type QueryEmbedderOptions struct {
	BaseURL          string
	SharedSecret     string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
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
	return &QueryEmbedder{endpoint: baseURL + embeddingPath, sharedSecret: options.SharedSecret, client: options.Client, timeout: options.Timeout, maxResponseBytes: options.MaxResponseBytes}, nil
}

func (e *QueryEmbedder) EmbedQuery(ctx context.Context, text string) (knowledge.QueryEmbedding, error) {
	if e == nil || e.client == nil || strings.TrimSpace(e.endpoint) == "" {
		return knowledge.QueryEmbedding{}, domain.ErrDependency
	}
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 6000 {
		return knowledge.QueryEmbedding{}, domain.ErrValidation
	}
	payload, err := json.Marshal(queryEmbeddingRequest{SchemaVersion: TextEmbeddingSchemaVersion, Text: text})
	if err != nil {
		return knowledge.QueryEmbedding{}, fmt.Errorf("encode embedding request: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(requestCtx, http.MethodPost, e.endpoint, bytes.NewReader(payload))
	if err != nil {
		return knowledge.QueryEmbedding{}, fmt.Errorf("build embedding request: %w", err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("X-Internal-Shared-Secret", e.sharedSecret)
	response, err := e.client.Do(httpRequest)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return knowledge.QueryEmbedding{}, fmt.Errorf("%w: embedding request timed out", domain.ErrDependency)
		}
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: embedding request failed: %v", domain.ErrDependency, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return knowledge.QueryEmbedding{}, parserHTTPError(response.StatusCode)
	}
	var wire queryEmbeddingResponse
	decoder := json.NewDecoder(io.LimitReader(response.Body, e.maxResponseBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: invalid embedding response: %v", domain.ErrConflict, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return knowledge.QueryEmbedding{}, fmt.Errorf("%w: invalid embedding response: %v", domain.ErrConflict, err)
	}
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
