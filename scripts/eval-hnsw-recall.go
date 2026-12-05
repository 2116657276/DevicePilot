//go:build ignore

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/eval/retrieval"
)

const filtered = `WITH filtered AS MATERIALIZED (
	SELECT c.id AS chunk_id, c.chunk_index
	FROM document_chunks c
	JOIN document_revisions r ON r.id = c.revision_id
	JOIN knowledge_documents d ON d.id = r.document_id
	JOIN knowledge_sources s ON s.id = d.source_id
	WHERE r.status = 'active' AND s.review_status = 'approved' AND s.visibility = 'public'
		AND s.applicable_firmware_families @> '["klipper"]'::jsonb
		AND ($1 = 38 OR (s.applicable_brands @> '["Voron"]'::jsonb AND s.applicable_models @> '["V2.4"]'::jsonb))
		AND ($1 <> 1 OR (s.source_id = 'eval-10k-voron-v24-klipper' AND c.chunk_index < 100))
)`

const embeddingScope = `e.is_active AND e.model = 'BAAI/bge-m3' AND e.model_version = 'BAAI/bge-m3'`
const distance = `e.embedding <=> $2::text::vector`

const exact = filtered + `
SELECT f.chunk_id::text
FROM filtered f JOIN document_embeddings e USING (chunk_id)
WHERE ` + embeddingScope + `
ORDER BY (` + distance + `) + 0, f.chunk_index, f.chunk_id LIMIT 10`

const original = filtered + `, global_candidates AS MATERIALIZED (
	SELECT e.chunk_id, ` + distance + ` AS dist, e.model, e.model_version
	FROM document_embeddings e WHERE e.is_active
	ORDER BY ` + distance + ` LIMIT 64
)
SELECT f.chunk_id::text
FROM global_candidates e JOIN filtered f USING (chunk_id)
WHERE e.model = 'BAAI/bge-m3' AND e.model_version = 'BAAI/bge-m3'
ORDER BY e.dist + 0, f.chunk_index, f.chunk_id LIMIT 10`

const iterative = filtered + `, candidates AS MATERIALIZED (
	SELECT e.chunk_id, ` + distance + ` AS dist
	FROM document_embeddings e
	WHERE ` + embeddingScope + `
		AND CASE WHEN e.chunk_id IN (SELECT chunk_id FROM filtered) THEN true ELSE false END
	ORDER BY ` + distance + ` LIMIT 40
)
SELECT f.chunk_id::text
FROM candidates e JOIN filtered f USING (chunk_id)
ORDER BY e.dist + 0, f.chunk_index, f.chunk_id LIMIT 10`

type measurement struct {
	Recall5    float64         `json:"recallAt5"`
	Recall10   float64         `json:"recallAt10"`
	Candidates int             `json:"returned"`
	Explain    json.RawMessage `json:"explain,omitempty"`
}

type result struct {
	FilterPercent   int             `json:"filterGroup"`
	Eligible        int             `json:"eligible"`
	Query           int             `json:"sample"`
	ExactGlobalRank int             `json:"bestEligibleGlobalRank"`
	Original        measurement     `json:"globalLimit64"`
	Iterative       measurement     `json:"filteredIterative"`
	ExactPlan       json.RawMessage `json:"exactExplain,omitempty"`
}

func main() {
	db := flag.String("db", os.Getenv("DATABASE_URL"), "Isolated experimental PostgreSQL connection")
	protocol := flag.String("protocol", "historical", "historical or stage3")
	queries := flag.String("queries", "", "Stage 3 frozen manifest")
	generate := flag.Bool("generate-queries", false, "Print the Stage 3 frozen manifest and exit")
	subset := flag.String("subset", "", "Stage 3 query subset: development, holdout, or empty for all")
	flag.Parse()
	if *generate {
		check(json.NewEncoder(os.Stdout).Encode(retrieval.Generate()))
		return
	}
	if *db == "" {
		fail("set DATABASE_URL for the isolated experimental database")
	}
	if *protocol == "stage3" {
		check(retrieval.Run(*db, *queries, *subset, os.Stdout))
		return
	}
	if *protocol != "historical" {
		fail("unknown recall protocol")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, *db)
	if err != nil {
		fail("cannot connect to the experimental database")
	}
	defer conn.Close(ctx)
	var count, embeddings int
	check(conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM document_chunks), (SELECT count(*) FROM document_embeddings WHERE is_active)`).Scan(&count, &embeddings))
	if count != 10014 || embeddings != count {
		fail("expected 10,014 chunks with active embeddings")
	}
	_, err = conn.Exec(ctx, `SET hnsw.iterative_scan = relaxed_order; SET hnsw.ef_search = 64`)
	check(err)
	samples := ids(ctx, conn, `SELECT embedding::text FROM document_embeddings WHERE is_active ORDER BY chunk_id LIMIT 16`)
	var results []result
	counterexampleFound := false
	for _, group := range []int{1, 8, 38} {
		var eligible int
		check(conn.QueryRow(ctx, filtered+` SELECT count(*) FROM filtered`, group).Scan(&eligible))
		for i, vector := range samples {
			ground := ids(ctx, conn, exact, group, vector)
			if len(ground) != 10 {
				fail("exact ground truth has fewer than ten neighbors")
			}
			entry := result{FilterPercent: group, Eligible: eligible, Query: i + 1}
			check(conn.QueryRow(ctx, `
				WITH ranked AS (
					SELECT chunk_id, row_number() OVER (ORDER BY (embedding <=> $1::text::vector) + 0, chunk_id) AS rank
					FROM document_embeddings WHERE is_active
				)
				SELECT rank FROM ranked WHERE chunk_id = $2::text::uuid
			`, vector, ground[0]).Scan(&entry.ExactGlobalRank))
			if group == 1 && entry.ExactGlobalRank > 64 {
				counterexampleFound = true
			}
			for _, query := range []struct {
				sql string
				out *measurement
			}{{original, &entry.Original}, {iterative, &entry.Iterative}} {
				found := ids(ctx, conn, query.sql, group, vector)
				query.out.Recall5 = recall(ground, found, 5)
				query.out.Recall10 = recall(ground, found, 10)
				query.out.Candidates = len(found)
				if i == 0 || (entry.ExactGlobalRank > 64 && len(found) < 10) {
					query.out.Explain = explain(ctx, conn, query.sql, group, vector)
				}
			}
			if i == 0 {
				entry.ExactPlan = explain(ctx, conn, exact, group, vector)
			}
			results = append(results, entry)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if !counterexampleFound {
		fail("no query had an eligible best neighbor beyond global rank 64")
	}
	plans := verifyProductionQuery(ctx, *db, samples[0])
	check(enc.Encode(struct {
		Samples         []result                   `json:"samples"`
		ProductionPlans map[string]json.RawMessage `json:"productionPlans"`
	}{results, plans}))
}

func recall(ground, found []string, k int) float64 {
	hits := 0
	for _, id := range found[:min(k, len(found))] {
		if slices.Contains(ground[:k], id) {
			hits++
		}
	}
	return float64(hits) / float64(k)
}

func ids(ctx context.Context, conn *pgx.Conn, query string, args ...any) []string {
	rows, err := conn.Query(ctx, query, args...)
	check(err)
	defer rows.Close()
	values, err := pgx.CollectRows(rows, pgx.RowTo[string])
	check(err)
	return values
}

func explain(ctx context.Context, conn *pgx.Conn, query string, group int, vector string) json.RawMessage {
	var raw []byte
	check(conn.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+query, group, vector).Scan(&raw))
	return redactPlan(raw)
}

// Capture the exact statement and arguments executed by Store.SearchKnowledge
// so planner verification also covers the production RRF and filter SQL.
type searchTrace struct {
	sql  string
	args []any
}

func (t *searchTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "vector_candidates AS MATERIALIZED") {
		t.sql, t.args = data.SQL, append([]any(nil), data.Args...)
	}
	return ctx
}

func (*searchTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func verifyProductionQuery(ctx context.Context, dsn, queryVector string) map[string]json.RawMessage {
	cfg, err := pgxpool.ParseConfig(dsn)
	check(err)
	trace := &searchTrace{}
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(err)
	defer pool.Close()
	store := postgres.Store{Pool: pool}
	var vector pgvector.Vector
	check(vector.Parse(queryVector))
	plans := make(map[string]json.RawMessage)
	for _, scope := range []struct{ name, brand, model string }{
		{"exact-model", "Voron", "V2.4"},
		{"firmware-wide", "", ""},
	} {
		hits, err := store.SearchKnowledge(ctx, identity.User{Role: identity.RoleCustomer}, knowledge.SearchQuery{
			Brand: scope.brand, Model: scope.model, FirmwareFamily: "klipper", Limit: 10,
			Embedding: vector.Slice(), EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "BAAI/bge-m3",
		})
		check(err)
		if len(hits) != 10 || trace.sql == "" {
			fail("production search did not return ten scoped candidates")
		}
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		check(err)
		_, err = tx.Exec(ctx, `SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.ef_search = 64`)
		check(err)
		var raw []byte
		check(tx.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+trace.sql, trace.args...).Scan(&raw))
		check(tx.Rollback(ctx))
		if !strings.Contains(string(raw), "document_embeddings_active_vector_idx") {
			fail("production plan lost the HNSW index for " + scope.name)
		}
		plans[scope.name] = redactPlan(raw)
	}
	return plans
}

var planVector = regexp.MustCompile(`'\[[0-9eE.,+ -]{1000,}\]'::vector`)

func redactPlan(raw []byte) json.RawMessage {
	return planVector.ReplaceAll(raw, []byte("'<query-vector>'::vector"))
}

func check(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
