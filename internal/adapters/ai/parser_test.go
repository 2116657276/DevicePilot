package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func TestDocumentParserUsesVersionedAuthenticatedContract(t *testing.T) {
	payload := []byte("registered document")
	contentSum := sha256.Sum256(payload)
	contentHash := hex.EncodeToString(contentSum[:])
	revisionID := uuid.New()
	chunkID := uuid.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != documentParsePath || r.Method != http.MethodPost {
			t.Fatalf("unexpected parser request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Internal-Shared-Secret") != "shared" {
			t.Fatalf("shared secret header missing")
		}
		var request parseRequestWire
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request.SchemaVersion != DocumentParseSchemaVersion || request.RevisionID != revisionID || request.ContentSHA256 != contentHash || request.ObjectURL != "https://storage.example.test/object" || request.FileMediaType != "text/markdown" {
			t.Fatalf("unexpected request: %+v", request)
		}
		if request.ApplicableModels == nil {
			t.Fatal("applicableModels must be an empty JSON array, not null")
		}
		content := "Temperature error"
		chunkSum := sha256.Sum256([]byte(content))
		_ = json.NewEncoder(w).Encode(parsedDocumentWire{
			SchemaVersion: DocumentParseSchemaVersion, RevisionID: revisionID, ContentSHA256: contentHash, ParserVersion: "docling-test-1",
			Quality:    qualityWire{Pages: 1, ModelMatched: true, LicenseRegistered: true},
			Chunks:     []chunkWire{{ChunkID: chunkID, RevisionID: revisionID, ChunkIndex: 0, Title: "Document", Section: "Document", Content: content, ContentHash: hex.EncodeToString(chunkSum[:]), Language: "en", ParserVersion: "docling-test-1"}},
			Embeddings: []embeddingWire{{ChunkID: chunkID, Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-1", Normalized: true}},
		})
	}))
	defer server.Close()

	parser, err := NewDocumentParser(DocumentParserOptions{BaseURL: server.URL, SharedSecret: "shared", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parser.Parse(context.Background(), application.DocumentParseRequest{
		RevisionID: revisionID, ObjectURL: "https://storage.example.test/object", ContentSHA256: contentHash,
		ParserVersion: "docling-test-1", Language: "en", FileMediaType: "text/markdown", LicenseRegistered: true, ModelMatched: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed.RevisionID != revisionID || parsed.ContentSHA256 != contentHash || len(parsed.Chunks) != 1 || len(parsed.Embeddings) != 1 || len(parsed.Embeddings[0].Vector) != 1024 {
		t.Fatalf("unexpected parsed result: %+v", parsed)
	}
}

func TestDocumentParserMapsUnavailableServiceToDependency(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	parser, err := NewDocumentParser(DocumentParserOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	contentHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	_, err = parser.Parse(context.Background(), application.DocumentParseRequest{RevisionID: uuid.New(), ObjectURL: "https://storage.example.test/object", ContentSHA256: contentHash, ParserVersion: "test", Language: "en", FileMediaType: "text/plain"})
	if !errors.Is(err, domain.ErrDependency) {
		t.Fatalf("expected dependency error, got %v", err)
	}
}

func TestNewDocumentParserRejectsMissingSecretAndUnsafeURL(t *testing.T) {
	if _, err := NewDocumentParser(DocumentParserOptions{BaseURL: "http://localhost", SharedSecret: ""}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected missing secret validation error, got %v", err)
	}
	parser, err := NewDocumentParser(DocumentParserOptions{BaseURL: "http://localhost", SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = parser.Parse(context.Background(), application.DocumentParseRequest{RevisionID: uuid.New(), ObjectURL: "file:///etc/passwd", ContentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ParserVersion: "test", Language: "en", FileMediaType: "text/plain"})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected unsafe object URL validation error, got %v", err)
	}
}

func TestDocumentParserRejectsInvalidMediaType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("parser endpoint should not be called")
	}))
	defer server.Close()
	parser, err := NewDocumentParser(DocumentParserOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = parser.Parse(context.Background(), application.DocumentParseRequest{
		RevisionID: uuid.New(), ObjectURL: "https://storage.example.test/object", ContentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ParserVersion: "test", Language: "en", FileMediaType: "plain-text",
	})
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid media type error = %v", err)
	}
}

func TestQueryEmbedderUsesAuthenticatedVersionedContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != embeddingPath || r.Method != http.MethodPost {
			t.Fatalf("unexpected embedding request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Internal-Shared-Secret") != "shared" {
			t.Fatalf("embedding shared secret header missing")
		}
		var request queryEmbeddingRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode embedding request: %v", err)
		}
		if request.SchemaVersion != TextEmbeddingSchemaVersion || request.Text != "temperature safety" {
			t.Fatalf("unexpected embedding request: %+v", request)
		}
		_ = json.NewEncoder(w).Encode(queryEmbeddingResponse{
			SchemaVersion: TextEmbeddingSchemaVersion, Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024,
			Vector: make([]float32, 1024), Normalized: true,
		})
	}))
	defer server.Close()

	embedder, err := NewQueryEmbedder(QueryEmbedderOptions{BaseURL: server.URL, SharedSecret: "shared", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	value, err := embedder.EmbedQuery(context.Background(), " temperature safety ")
	if err != nil {
		t.Fatal(err)
	}
	if value.Model != "BAAI/bge-m3" || value.ModelVersion != "test-1" || value.Dimensions != 1024 || len(value.Vector) != 1024 || !value.Normalized {
		t.Fatalf("unexpected query embedding: %#v", value)
	}
}

func TestQueryEmbedderMapsHTTPErrorsAndRejectsInvalidResponses(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		reason     string
		want       error
	}{
		{name: "unauthorized", statusCode: http.StatusUnauthorized, want: domain.ErrUnauthorized},
		{name: "unprocessable", statusCode: http.StatusUnprocessableEntity, want: domain.ErrValidation},
		{name: "legacy unavailable", statusCode: http.StatusServiceUnavailable, want: knowledge.EmbeddingDependency},
		{name: "unknown reason", statusCode: http.StatusServiceUnavailable, reason: "unrecognized", want: knowledge.EmbeddingDependency},
		{name: "queue timeout", statusCode: http.StatusServiceUnavailable, reason: "queue_timeout", want: knowledge.EmbeddingQueueTimeout},
		{name: "queue full", statusCode: http.StatusServiceUnavailable, reason: "queue_full", want: knowledge.EmbeddingQueueFull},
		{name: "model unavailable", statusCode: http.StatusServiceUnavailable, reason: "model_unavailable", want: knowledge.EmbeddingUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-DevicePilot-Embedding-Error", test.reason)
				w.WriteHeader(test.statusCode)
			}))
			defer server.Close()
			embedder, err := NewQueryEmbedder(QueryEmbedderOptions{BaseURL: server.URL, SharedSecret: "shared"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = embedder.EmbedQuery(context.Background(), "query")
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schemaVersion": TextEmbeddingSchemaVersion, "model": "BAAI/bge-m3", "modelVersion": "test-1",
			"dimensions": 1023, "vector": make([]float32, 1024), "normalized": true, "unexpected": true,
		})
	}))
	defer server.Close()
	embedder, err := NewQueryEmbedder(QueryEmbedderOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := embedder.EmbedQuery(context.Background(), "query"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("invalid embedding response error = %v", err)
	}
}

func TestQueryEmbedderTimeoutAndConfigurationValidation(t *testing.T) {
	embedder, err := NewQueryEmbedder(QueryEmbedderOptions{BaseURL: "http://embedding.example.test", SharedSecret: "shared", Client: &http.Client{Transport: contextBlockingRoundTripper{}}, Timeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := embedder.EmbedQuery(context.Background(), "query"); !errors.Is(err, domain.ErrDependency) {
		t.Fatalf("timeout error = %v", err)
	}
	if _, err := NewQueryEmbedder(QueryEmbedderOptions{BaseURL: "http://embedding.example.test"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing shared secret error = %v", err)
	}
	if _, err := NewQueryEmbedder(QueryEmbedderOptions{BaseURL: "file:///tmp/ai", SharedSecret: "shared"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("unsafe AI URL error = %v", err)
	}
}

type contextBlockingRoundTripper struct{}

func (contextBlockingRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	<-request.Context().Done()
	return nil, request.Context().Err()
}

func TestDocumentParserRejectsLegacyWorkerForPageBoundaryVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request parseRequestWire
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if request.SchemaVersion != pageBoundaryParseSchema {
			t.Errorf("request schema = %q", request.SchemaVersion)
		}
		// The legacy Python implementation echoes the parser label but uses v1.
		_ = json.NewEncoder(w).Encode(parsedDocumentWire{SchemaVersion: DocumentParseSchemaVersion, ParserVersion: request.ParserVersion})
	}))
	defer server.Close()
	parser, err := NewDocumentParser(DocumentParserOptions{BaseURL: server.URL, SharedSecret: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = parser.Parse(context.Background(), application.DocumentParseRequest{
		RevisionID: uuid.New(), ObjectURL: "https://storage.example.test/object", ContentSHA256: strings.Repeat("a", 64),
		ParserVersion: knowledge.DefaultDoclingParserVersion, Language: "en", FileMediaType: "text/plain",
	})
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "parser contract version") {
		t.Fatalf("legacy worker response error = %v", err)
	}
}
