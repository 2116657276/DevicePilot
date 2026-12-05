package retrieval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type queryCapture struct {
	sql      string
	args     []any
	settings []string
}

type captureKey struct{}
type tracer struct{}

func (tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	capture, _ := ctx.Value(captureKey{}).(*queryCapture)
	if capture == nil {
		return ctx
	}
	switch {
	case strings.HasPrefix(data.SQL, "SET LOCAL hnsw."):
		capture.settings = append(capture.settings, data.SQL)
	case strings.HasPrefix(data.SQL, "WITH\n") && strings.Contains(data.SQL, "filtered AS ("):
		capture.sql = data.SQL
		capture.args = append([]any(nil), data.Args...)
	}
	return ctx
}

func (tracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type row struct {
	QueryID           string          `json:"queryID"`
	Scope             string          `json:"scope"`
	K                 int             `json:"k"`
	Mode              string          `json:"mode"`
	Eligible          int             `json:"eligible"`
	Recall            *float64        `json:"recall,omitempty"`
	IndexedCandidates int             `json:"indexedCandidates"`
	UsedExact         bool            `json:"usedExact"`
	Shortage          bool            `json:"shortage"`
	Duplicates        int             `json:"duplicates"`
	OutOfScope        int             `json:"outOfScope"`
	IDs               []uuid.UUID     `json:"ids"`
	HitEvidence       []hitEvidence   `json:"hitEvidence"`
	ExpectedIDs       []uuid.UUID     `json:"exactIDs,omitempty"`
	GUC               []string        `json:"guc"`
	Plan              json.RawMessage `json:"explain"`
	ExactPlan         json.RawMessage `json:"exactExplain,omitempty"`
	StoreMs           float64         `json:"storeMs"`
}

type hitEvidence struct {
	ChunkID     uuid.UUID `json:"chunkID"`
	RevisionID  uuid.UUID `json:"revisionID"`
	ContentHash string    `json:"contentHash"`
}

type noObjects struct{}

func (noObjects) Put(context.Context, string, string, []byte) (application.StoredObject, error) {
	return application.StoredObject{}, fmt.Errorf("read-only evaluation")
}
func (noObjects) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", fmt.Errorf("read-only evaluation")
}

func Run(dbURL, path, subset string, output io.Writer) error {
	manifest, err := Load(path)
	if err != nil {
		return err
	}
	switch subset {
	case "":
	case "development":
		manifest.Queries = manifest.Queries[:16]
	case "holdout":
		manifest.Queries = manifest.Queries[16:]
	default:
		return fmt.Errorf("unknown query subset")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return fmt.Errorf("invalid stage3 database configuration")
	}
	if cfg.ConnConfig.Database != "dp_stage3" {
		return fmt.Errorf("stage3 requires the dp_stage3 database")
	}
	cfg.ConnConfig.Tracer = tracer{}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("cannot connect to stage3 database")
	}
	defer pool.Close()
	store := &postgres.Store{Pool: pool}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: noObjects{}, Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		return err
	}
	sql := `SELECT c.id, s.source_id
		FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id
		JOIN document_embeddings e ON e.chunk_id = c.id AND e.is_active AND e.model = $1 AND e.model_version = $1
		ORDER BY c.id`
	rows, err := pool.Query(ctx, sql, embeddingModel)
	if err != nil {
		return fmt.Errorf("read stage3 corpus: %w", err)
	}
	var sources = make(map[uuid.UUID]string)
	for rows.Next() {
		var id uuid.UUID
		var source string
		if err := rows.Scan(&id, &source); err != nil {
			rows.Close()
			return err
		}
		sources[id] = source
	}
	rows.Close()
	if len(sources) != 10000 || rows.Err() != nil {
		return fmt.Errorf("stage3 corpus must contain 10,000 benchmark chunks")
	}
	encoder := json.NewEncoder(output)
	for _, scope := range Scopes {
		allowed := expectedScope(scope, sources)
		expected := map[string]int{"narrow": 100, "model": 800, "firmware": 3800}
		if len(allowed) != expected[scope] {
			return fmt.Errorf("scope %s has %d expected chunks, want %d", scope, len(allowed), expected[scope])
		}
		for _, query := range manifest.Queries {
			for _, mode := range []string{"vector", "hybrid"} {
				for _, k := range []int{5, 10} {
					result, err := measure(ctx, store, service, query, scope, mode, k, allowed)
					if err != nil {
						return fmt.Errorf("measure %s/%s/%s/%d: %w", scope, query.ID, mode, k, err)
					}
					if err := encoder.Encode(result); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func expectedScope(scope string, sources map[uuid.UUID]string) map[uuid.UUID]bool {
	result := make(map[uuid.UUID]bool)
	for id, source := range sources {
		narrow := source == "eval-10k-voron-v24-klipper-narrow"
		model := narrow || source == "eval-10k-voron-v24-klipper"
		firmware := model || source == "eval-10k-voron-trident-klipper" ||
			source == "eval-10k-elegoo-neptune4-klipper" || source == "eval-10k-sovol-sv08-klipper"
		if (scope == "narrow" && narrow) || (scope == "model" && model) || (scope == "firmware" && firmware) {
			result[id] = true
		}
	}
	return result
}

func measure(ctx context.Context, store *postgres.Store, service *application.KnowledgeService, query Query, scope, mode string, k int, allowed map[uuid.UUID]bool) (row, error) {
	result := row{QueryID: query.ID, Scope: scope, Mode: mode, K: k, Eligible: len(allowed)}
	req, err := query.Search(scope, k, mode == "hybrid")
	if err != nil {
		return result, err
	}
	capture := &queryCapture{}
	traceCtx := context.WithValue(ctx, captureKey{}, capture)
	start := time.Now()
	var hits []knowledge.SearchHit
	if mode == "hybrid" {
		hits, err = service.Search(traceCtx, Actor, req)
	} else {
		hits, err = store.SearchKnowledge(traceCtx, Actor, req)
	}
	result.StoreMs = float64(time.Since(start).Microseconds()) / 1000
	if err != nil {
		return result, err
	}
	if capture.sql == "" || len(capture.args) < 7 {
		return result, fmt.Errorf("production SQL trace missing")
	}
	tx, err := store.Pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	for _, setting := range capture.settings {
		if _, err := tx.Exec(ctx, setting); err != nil {
			return result, err
		}
	}
	result.GUC = capture.settings
	result.Plan, err = explain(ctx, tx, capture.sql, capture.args)
	if err != nil {
		return result, err
	}
	candidates, found, err := indexedCandidates(result.Plan)
	if err != nil || !found {
		return result, fmt.Errorf("vector_indexed count missing from query plan")
	}
	result.IndexedCandidates = candidates
	result.UsedExact = candidates < k
	if mode != "vector" {
		return result, score(&result, hits, nil, allowed)
	}
	exact, err := exactSQL(capture, k)
	if err != nil {
		return result, err
	}
	result.ExactPlan, err = explain(ctx, tx, exact, capture.args)
	if err != nil {
		return result, err
	}
	if strings.Contains(string(result.ExactPlan), "document_embeddings_active_vector_idx") {
		return result, fmt.Errorf("exact oracle selected the ANN index")
	}
	rows, err := tx.Query(ctx, exact, capture.args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		result.ExpectedIDs = append(result.ExpectedIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(result.ExpectedIDs) != min(k, len(allowed)) {
		return result, fmt.Errorf("exact Top-K returned an unexpected count")
	}
	return result, score(&result, hits, result.ExpectedIDs, allowed)
}

func score(result *row, hits []knowledge.SearchHit, exact []uuid.UUID, allowed map[uuid.UUID]bool) error {
	seen := make(map[uuid.UUID]bool)
	valid := make(map[uuid.UUID]bool)
	for _, hit := range hits {
		if seen[hit.ChunkID] {
			result.Duplicates++
		}
		seen[hit.ChunkID] = true
		if allowed[hit.ChunkID] {
			valid[hit.ChunkID] = true
		} else {
			result.OutOfScope++
		}
		result.IDs = append(result.IDs, hit.ChunkID)
		result.HitEvidence = append(result.HitEvidence, hitEvidence{hit.ChunkID, hit.RevisionID, hit.ContentHash})
	}
	result.Shortage = len(valid) < min(result.K, len(allowed))
	if len(exact) == 0 {
		return nil
	}
	exactIDs := make(map[uuid.UUID]bool)
	for _, id := range exact {
		if !allowed[id] || exactIDs[id] {
			return fmt.Errorf("exact Top-K contains an ineligible or duplicate chunk")
		}
		exactIDs[id] = true
	}
	found := 0
	for id := range valid {
		if exactIDs[id] {
			found++
		}
	}
	value := float64(found) / float64(len(exact))
	result.Recall = &value
	return nil
}

type planNode struct {
	Name  string `json:"Subplan Name"`
	Rows  int    `json:"Actual Rows"`
	Plans []planNode
}

func (p planNode) indexedCandidates() (int, bool) {
	if p.Name == "CTE vector_indexed" {
		return p.Rows, true
	}
	for _, sub := range p.Plans {
		if rows, found := sub.indexedCandidates(); found {
			return rows, true
		}
	}
	return 0, false
}

func indexedCandidates(raw json.RawMessage) (int, bool, error) {
	var statements []struct{ Plan planNode }
	if err := json.Unmarshal(raw, &statements); err != nil {
		return 0, false, err
	}
	if len(statements) != 1 {
		return 0, false, fmt.Errorf("expected one plan")
	}
	n, found := statements[0].Plan.indexedCandidates()
	return n, found, nil
}

func exactSQL(capture *queryCapture, k int) (string, error) {
	end := strings.Index(capture.sql, "),\nvector_candidates AS MATERIALIZED")
	if end < 0 {
		return "", fmt.Errorf("cannot identify the end of the production scope")
	}
	count := len(capture.args)
	return capture.sql[:end] + fmt.Sprintf(`)
		SELECT f.chunk_id
		FROM filtered f JOIN document_embeddings e USING (chunk_id)
		WHERE $2::int IS NOT NULL AND e.is_active AND e.model = $%d AND e.model_version = $%d
		GROUP BY f.chunk_index, f.chunk_id
		ORDER BY MIN(e.embedding <=> $%d), f.chunk_index, f.chunk_id
		LIMIT %d`, count-1, count, count-2, k), nil
}

var planVector = regexp.MustCompile(`'\[[0-9eE.,+ -]{1000,}\]'::vector`)

func explain(ctx context.Context, tx pgx.Tx, sql string, args []any) (json.RawMessage, error) {
	var raw []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, SETTINGS, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
		return nil, err
	}
	return json.RawMessage(planVector.ReplaceAll(raw, []byte("'<query-vector>'::vector"))), nil
}
