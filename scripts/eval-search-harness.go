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
	"github.com/2116657276/DevicePilot/internal/eval/retrieval"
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
		dbURL     = flag.String("db", os.Getenv("DATABASE_URL"), "PostgreSQL URL")
		addr      = flag.String("addr", ":18095", "HTTP listen address")
		maxConns  = flag.Int("max-conns", 32, "PG pool max conns")
		minConns  = flag.Int("min-conns", 8, "PG pool min conns")
		queryPath = flag.String("queries", "", "Stage 3 pre-vector query manifest")
		buildID   = flag.String("build-id", os.Getenv("DP3_BUILD_ID"), "Stage 3 build fingerprint")
		runID     = flag.String("run-id", os.Getenv("DP3_RUN_ID"), "Stage 3 run identifier")
	)
	flag.Parse()

	ctx := context.Background()
	store, err := postgres.New(ctx, *dbURL, int32(*maxConns), int32(*minConns))
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}
	defer store.Close()
	if *queryPath != "" {
		startJointHarness(store, *addr, *queryPath, *buildID, *runID)
		return
	}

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

func startJointHarness(store *postgres.Store, addr, queryPath, buildID, runID string) {
	if buildID == "" || runID == "" {
		log.Fatal("stage3 requires build and run identifiers")
	}
	manifest, err := retrieval.Load(queryPath)
	if err != nil {
		log.Fatalf("load stage3 manifest: %v", err)
	}
	queries := make(map[string]retrieval.Query, len(manifest.Queries))
	for _, query := range manifest.Queries {
		queries[query.ID] = query
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: noopObjects{}, Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		log.Fatalf("initialize stage3 harness: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /eval/pool", func(w http.ResponseWriter, _ *http.Request) {
		stat := store.Pool.Stat()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"acquireCount": stat.AcquireCount(), "acquireNanoseconds": stat.AcquireDuration().Nanoseconds(),
			"emptyAcquireCount": stat.EmptyAcquireCount(), "emptyAcquireNanoseconds": stat.EmptyAcquireWaitTime().Nanoseconds(),
			"canceledAcquireCount": stat.CanceledAcquireCount(), "acquiredConns": stat.AcquiredConns(),
			"totalConns": stat.TotalConns(),
		})
	})
	mux.HandleFunc("POST /eval/search", func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			QueryID string `json:"queryID"`
			Scope   string `json:"scope"`
			K       int    `json:"k"`
			Mode    string `json:"mode"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			http.Error(w, "invalid_request", http.StatusBadRequest)
			return
		}
		query, known := queries[payload.QueryID]
		if !known || (payload.Mode != "hybrid" && payload.Mode != "vector") {
			http.Error(w, "unknown_query_or_mode", http.StatusBadRequest)
			return
		}
		request, err := query.Search(payload.Scope, payload.K, payload.Mode == "hybrid")
		if err != nil {
			http.Error(w, "invalid_search_scope", http.StatusBadRequest)
			return
		}
		hits, err := service.Search(r.Context(), retrieval.Actor, request)
		if err != nil {
			http.Error(w, "search_failed", http.StatusInternalServerError)
			return
		}
		ids := make([]uuid.UUID, 0, len(hits))
		for _, hit := range hits {
			ids = append(ids, hit.ChunkID)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"queryID": payload.QueryID, "scope": payload.Scope, "k": payload.K, "mode": payload.Mode,
			"count": len(ids), "ids": ids, "buildID": buildID, "runID": runID,
		})
	})
	log.Printf("stage3 harness listening on %s for %d frozen queries", addr, len(queries))
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
