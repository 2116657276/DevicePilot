//go:build ignore

package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"

	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type noopAuditor struct{}

func (noopAuditor) RecordAudit(context.Context, audit.Entry) error { return nil }

type noopObjects struct{}

func (noopObjects) Put(context.Context, string, string, []byte) (application.StoredObject, error) {
	return application.StoredObject{}, nil
}
func (noopObjects) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

type precomputedEmbedder struct {
	vectors [][]float32
	counter atomic.Uint64
}

func (e *precomputedEmbedder) EmbedQuery(_ context.Context, _ string) (knowledge.QueryEmbedding, error) {
	idx := e.counter.Add(1) % uint64(len(e.vectors))
	return knowledge.QueryEmbedding{
		Model:        "BAAI/bge-m3",
		ModelVersion: "BAAI/bge-m3",
		Dimensions:   1024,
		Normalized:   true,
		Vector:       e.vectors[idx],
	}, nil
}

type searchReq struct {
	Query          string `json:"query"`
	Brand          string `json:"brand"`
	Model          string `json:"model"`
	FirmwareFamily string `json:"firmware_family"`
	Limit          int    `json:"limit"`
}

func main() {
	var (
		dbURL    = flag.String("db", os.Getenv("DATABASE_URL"), "PostgreSQL URL")
		addr     = flag.String("addr", ":18095", "HTTP listen address")
		maxConns = flag.Int("max-conns", 32, "PG pool max conns")
		minConns = flag.Int("min-conns", 8, "PG pool min conns")
	)
	flag.Parse()

	ctx := context.Background()
	store, err := postgres.New(ctx, *dbURL, int32(*maxConns), int32(*minConns))
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}
	defer store.Close()

	// Load up to 8 real Voron V2.4 embeddings from PG as pre-computed 1024-dim query vectors.
	rows, err := store.Pool.Query(ctx, `
		SELECT e.embedding
		FROM document_embeddings e
		JOIN document_chunks c ON c.id = e.chunk_id
		JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources s ON s.id = d.source_id
		WHERE s.source_id = 'voron-v24-configuration-docs' AND e.is_active
		ORDER BY c.chunk_index
		LIMIT 8`)
	if err != nil {
		log.Fatalf("load query vectors: %v", err)
	}
	var vectors [][]float32
	for rows.Next() {
		var v pgvector.Vector
		if err := rows.Scan(&v); err != nil {
			log.Fatalf("scan vector: %v", err)
		}
		vectors = append(vectors, v.Slice())
	}
	rows.Close()
	if len(vectors) == 0 {
		log.Fatalf("no active Voron V2.4 embeddings found")
	}

	embedder := &precomputedEmbedder{vectors: vectors}
	kService, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store:         store,
		Objects:       noopObjects{},
		QueryEmbedder: embedder,
		Clock:         platform.RealClock{},
		IDs:           platform.RandomIDs{},
	})
	if err != nil {
		log.Fatalf("init knowledge service: %v", err)
	}
	tools, err := application.NewKnowledgeTools(store, kService, noopAuditor{}, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		log.Fatalf("init knowledge tools: %v", err)
	}

	evalActor := identity.User{
		ID:          uuid.MustParse("00000000-0000-0000-0000-00000000e101"),
		Email:       "eval-harness@example.test",
		DisplayName: "Eval Harness",
		Role:        identity.RoleCustomer,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/eval/search", func(w http.ResponseWriter, r *http.Request) {
		var req searchReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Query) == "" {
			req.Query = "printer.cfg"
		}
		if req.Limit <= 0 {
			req.Limit = 10
		}
		hits, err := tools.SearchKnowledgeWithFirmware(
			r.Context(), evalActor, req.Query, req.Brand, req.Model, req.FirmwareFamily, "", "", "", req.Limit,
		)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var top uuid.UUID
		if len(hits) > 0 {
			top = hits[0].ChunkID
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"count": len(hits),
			"top":   top,
		})
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("eval-search-harness listening on %s with %d precomputed Voron V2.4 vectors (pool %d/%d)", *addr, len(vectors), *minConns, *maxConns)
	log.Fatal(srv.ListenAndServe())
}
