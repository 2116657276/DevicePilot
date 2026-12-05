//go:build ignore

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
)

const (
	embeddingDim          = 1024
	embeddingModel        = "BAAI/bge-m3"
	embeddingModelVersion = "BAAI/bge-m3"
	evalSourcePrefix      = "eval-10k-"
)

type corpusSpec struct {
	SourceID       string
	Brand          string
	Model          string
	FirmwareFamily string
	ChunkCount     int
}

var specs = []corpusSpec{
	// Target exact-model filter (Voron V2.4 + klipper): 800 synthetic + 14 real = 814 / 10014 (~8.13%)
	{SourceID: "eval-10k-voron-v24-klipper", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", ChunkCount: 800},
	{SourceID: "eval-10k-voron-v24-rrf", Brand: "Voron", Model: "V2.4", FirmwareFamily: "reprapfirmware", ChunkCount: 200},
	{SourceID: "eval-10k-voron-trident-klipper", Brand: "Voron", Model: "Trident", FirmwareFamily: "klipper", ChunkCount: 1000},

	{SourceID: "eval-10k-creality-ender3v2-marlin", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", ChunkCount: 1000},
	{SourceID: "eval-10k-creality-cr10-marlin", Brand: "Creality", Model: "CR-10", FirmwareFamily: "marlin", ChunkCount: 1000},

	{SourceID: "eval-10k-prusa-mk4-buddy", Brand: "Prusa", Model: "MK4", FirmwareFamily: "prusa_buddy", ChunkCount: 1000},
	{SourceID: "eval-10k-prusa-mini-buddy", Brand: "Prusa", Model: "MINI", FirmwareFamily: "prusa_buddy", ChunkCount: 1000},

	{SourceID: "eval-10k-elegoo-neptune4-klipper", Brand: "Elegoo", Model: "Neptune 4", FirmwareFamily: "klipper", ChunkCount: 1000},
	{SourceID: "eval-10k-elegoo-neptune3pro-marlin", Brand: "Elegoo", Model: "Neptune 3 Pro", FirmwareFamily: "marlin", ChunkCount: 1000},

	{SourceID: "eval-10k-sovol-sv06-marlin", Brand: "Sovol", Model: "SV06", FirmwareFamily: "marlin", ChunkCount: 1000},
	{SourceID: "eval-10k-sovol-sv08-klipper", Brand: "Sovol", Model: "SV08", FirmwareFamily: "klipper", ChunkCount: 1000},
}

var topicTerms = []string{
	"quad gantry leveling", "bed mesh calibration", "extruder rotation distance",
	"hotend thermistor PID tuning", "input shaper resonance compensation",
	"stepper driver TMC2209 UART current", "Z-offset probe accuracy",
	"heated bed SSR thermal runaway", "belt tension XY gantry alignment",
	"canbus toolhead communication timeout", "chamber temperature sensor macro",
	"filament runout sensor debounce", "homing override sensorless stallguard",
	"pressure advance tuning tower", "nozzle cooling fan PWM frequency",
	"MCU firmware communication error",
}

func main() {
	var (
		dbURL  = flag.String("db", os.Getenv("DATABASE_URL"), "PostgreSQL connection URL")
		seed   = flag.Int64("seed", 20261130, "Deterministic RNG seed")
		reset  = flag.Bool("reset", true, "Remove previous eval-10k-* synthetic sources before seeding")
		layout = flag.String("layout", "historical", "historical or stage3-synthetic-v1")
	)
	flag.Parse()

	if strings.TrimSpace(*dbURL) == "" {
		fmt.Fprintln(os.Stderr, "error: -db or DATABASE_URL is required")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	pool, err := pgxpool.New(ctx, *dbURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect db: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	start := time.Now()
	activeSpecs := specs
	switch *layout {
	case "historical":
	case "stage3-synthetic-v1":
		var dbName string
		var chunks, sources int
		err := pool.QueryRow(ctx, `SELECT current_database(),
			(SELECT count(*) FROM document_chunks), (SELECT count(*) FROM knowledge_sources)`).Scan(&dbName, &chunks, &sources)
		if err != nil || dbName != "dp_stage3" || chunks != 0 || sources != 0 || *reset {
			fmt.Fprintln(os.Stderr, "stage3 layout requires an empty dp_stage3 database and -reset=false")
			os.Exit(1)
		}
		activeSpecs = append([]corpusSpec(nil), specs...)
		activeSpecs[0].ChunkCount = 700
		activeSpecs = append(activeSpecs, corpusSpec{
			SourceID: "eval-10k-voron-v24-klipper-narrow", Brand: "Voron",
			Model: "V2.4", FirmwareFamily: "klipper", ChunkCount: 100,
		})
	default:
		fmt.Fprintln(os.Stderr, "unknown seed layout")
		os.Exit(1)
	}
	if *reset {
		if err := cleanupEvalSources(ctx, pool); err != nil {
			fmt.Fprintf(os.Stderr, "cleanup previous eval sources: %v\n", err)
			os.Exit(1)
		}
	}

	rng := rand.New(rand.NewSource(*seed))
	baseTime := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)

	totalChunks := 0
	for sIdx, spec := range activeSpecs {
		if err := seedSpec(ctx, pool, rng, baseTime, sIdx, spec); err != nil {
			fmt.Fprintf(os.Stderr, "seed %s: %v\n", spec.SourceID, err)
			os.Exit(1)
		}
		totalChunks += spec.ChunkCount
	}

	fmt.Printf("Inserted %d synthetic chunks across %d sources in %s; running ANALYZE...\n", totalChunks, len(activeSpecs), time.Since(start).Round(time.Millisecond))

	analyzeStart := time.Now()
	for _, tbl := range []string{
		"document_chunks",
		"document_embeddings",
		"document_revisions",
		"knowledge_documents",
		"knowledge_sources",
	} {
		if _, err := pool.Exec(ctx, "ANALYZE "+tbl); err != nil {
			fmt.Fprintf(os.Stderr, "analyze %s: %v\n", tbl, err)
			os.Exit(1)
		}
	}
	fmt.Printf("ANALYZE completed in %s\n", time.Since(analyzeStart).Round(time.Millisecond))

	if err := verifyState(ctx, pool, *layout); err != nil {
		fmt.Fprintf(os.Stderr, "verify failed: %v\n", err)
		os.Exit(1)
	}
}

func cleanupEvalSources(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		DELETE FROM document_embeddings e
		USING document_chunks c, document_revisions r, knowledge_documents d, knowledge_sources s
		WHERE e.chunk_id = c.id AND c.revision_id = r.id AND r.document_id = d.id AND d.source_id = s.id
		  AND s.source_id LIKE $1`, evalSourcePrefix+"%")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		DELETE FROM document_chunks c
		USING document_revisions r, knowledge_documents d, knowledge_sources s
		WHERE c.revision_id = r.id AND r.document_id = d.id AND d.source_id = s.id
		  AND s.source_id LIKE $1`, evalSourcePrefix+"%")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		DELETE FROM document_revisions r
		USING knowledge_documents d, knowledge_sources s
		WHERE r.document_id = d.id AND d.source_id = s.id
		  AND s.source_id LIKE $1`, evalSourcePrefix+"%")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		DELETE FROM knowledge_documents d
		USING knowledge_sources s
		WHERE d.source_id = s.id
		  AND s.source_id LIKE $1`, evalSourcePrefix+"%")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM knowledge_sources WHERE source_id LIKE $1`, evalSourcePrefix+"%")
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func seedSpec(ctx context.Context, pool *pgxpool.Pool, rng *rand.Rand, baseTime time.Time, sIdx int, spec corpusSpec) error {
	sourceUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:source:"+spec.SourceID))
	docUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:doc:"+spec.SourceID))
	revUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:rev:"+spec.SourceID))

	brandsJSON, _ := json.Marshal([]string{spec.Brand})
	modelsJSON, _ := json.Marshal([]string{spec.Model})
	fwJSON, _ := json.Marshal([]string{spec.FirmwareFamily})
	emptyArr := []byte("[]")

	revSum := sha256.Sum256([]byte("eval-10k-revision:" + spec.SourceID))
	revSHA := hex.EncodeToString(revSum[:])
	revision := "eval-2026-11-30"
	if spec.SourceID == "eval-10k-voron-v24-klipper-narrow" {
		revision = "eval-stage3-narrow-v1"
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		INSERT INTO knowledge_sources (
			id, source_id, title, publisher, canonical_url, terms_url, retrieved_at, revision,
			license, allowed_use, content_sha256, applicable_brands, applicable_models,
			applicable_firmware_families, applicable_firmware_versions, allow_external_processing,
			review_status, created_at, visibility, notes, knowledge_layer
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13,
			$14, $15, $16,
			$17, $18, $19, $20, $21
		)`,
		sourceUUID, spec.SourceID,
		fmt.Sprintf("%s %s (%s) Synthetic Eval Manual", spec.Brand, spec.Model, spec.FirmwareFamily),
		"DevicePilot Eval Synthetic Corpus",
		fmt.Sprintf("https://eval.devicepilot.local/docs/%s", spec.SourceID),
		"https://eval.devicepilot.local/terms",
		baseTime, revision,
		"CC-BY-4.0", "benchmark_only", revSHA,
		brandsJSON, modelsJSON, fwJSON, emptyArr,
		false, "approved", baseTime, "public",
		"Synthetic 10k benchmark corpus (seed=20261130)", "exact_model",
	)
	if err != nil {
		return fmt.Errorf("insert knowledge_sources: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO knowledge_documents (id, source_id, document_type, file_media_type, language, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		docUUID, sourceUUID, "manual", "text/markdown", "en", baseTime,
	)
	if err != nil {
		return fmt.Errorf("insert knowledge_documents: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO document_revisions (
			id, document_id, revision, content_sha256, status, parser_version,
			applicable_models, applicable_firmware_families, applicable_firmware_versions,
			created_at, object_key, updated_at, index_batch_id, failure_reason, knowledge_layer
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9,
			$10, $11, $12, $13, $14, $15
		)`,
		revUUID, docUUID, revision, revSHA, "active", "eval-seeder-v1",
		modelsJSON, fwJSON, emptyArr,
		baseTime, fmt.Sprintf("knowledge/%s/%s/%s", spec.SourceID, revision, revSHA),
		baseTime, fmt.Sprintf("eval-batch-%02d", sIdx), "", "exact_model",
	)
	if err != nil {
		return fmt.Errorf("insert document_revisions: %w", err)
	}

	chunkRows := make([][]any, 0, spec.ChunkCount)
	embRows := make([][]any, 0, spec.ChunkCount)

	for i := 0; i < spec.ChunkCount; i++ {
		chunkUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(fmt.Sprintf("devicepilot:chunk:%s:%d", spec.SourceID, i)))
		embUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(fmt.Sprintf("devicepilot:emb:%s:%d", spec.SourceID, i)))

		topicA := topicTerms[(i+sIdx*3)%len(topicTerms)]
		topicB := topicTerms[(i*7+sIdx+5)%len(topicTerms)]
		section := fmt.Sprintf("Section %d.%d - %s", (i/50)+1, (i%50)+1, topicA)
		title := fmt.Sprintf("%s %s %s Guide #%04d", spec.Brand, spec.Model, spec.FirmwareFamily, i+1)
		content := buildContent(spec, topicA, topicB, i)
		sum := sha256.Sum256([]byte(content))
		contentHash := hex.EncodeToString(sum[:])
		page := (i / 4) + 1

		chunkRows = append(chunkRows, []any{
			chunkUUID,
			revUUID,
			i,
			title,
			section,
			page,
			content,
			contentHash,
			"en",
			"eval-seeder-v1",
			modelsJSON,
		})

		vec := randomUnitVector(rng, embeddingDim)
		embRows = append(embRows, []any{
			embUUID,
			chunkUUID,
			embeddingModel,
			embeddingDim,
			pgvector.NewVector(vec),
			baseTime.Add(time.Duration(i) * time.Millisecond),
			embeddingModelVersion,
			fmt.Sprintf("eval-batch-%02d", sIdx),
			true,
			true,
		})
	}

	_, err = tx.CopyFrom(
		ctx,
		pgx.Identifier{"document_chunks"},
		[]string{"id", "revision_id", "chunk_index", "title", "section", "page", "content", "content_hash", "language", "parser_version", "applicable_models"},
		pgx.CopyFromRows(chunkRows),
	)
	if err != nil {
		return fmt.Errorf("copy document_chunks: %w", err)
	}

	const batchSize = 200
	for startIdx := 0; startIdx < len(embRows); startIdx += batchSize {
		endIdx := startIdx + batchSize
		if endIdx > len(embRows) {
			endIdx = len(embRows)
		}
		batch := &pgx.Batch{}
		for _, row := range embRows[startIdx:endIdx] {
			batch.Queue(`
				INSERT INTO document_embeddings (
					id, chunk_id, model, dimensions, embedding, created_at,
					model_version, batch_id, normalized, is_active
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
				row...,
			)
		}
		br := tx.SendBatch(ctx, batch)
		for range embRows[startIdx:endIdx] {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return fmt.Errorf("batch insert document_embeddings: %w", err)
			}
		}
		if err := br.Close(); err != nil {
			return fmt.Errorf("close embedding batch: %w", err)
		}
	}

	return tx.Commit(ctx)
}

func buildContent(spec corpusSpec, topicA, topicB string, idx int) string {
	// Target length: 400-600 chars
	return fmt.Sprintf(
		"Diagnostic reference entry #%04d for %s %s running %s firmware. "+
			"When troubleshooting %s alongside %s, inspect printer.cfg and verify stepper endstop states, "+
			"heater thermistor resistance readings, and mechanical gantry squareness before adjusting configuration offsets. "+
			"Record the baseline calibration telemetry values (offset=%0.3fmm, current=%0.2fA, temp=%dC) and confirm "+
			"reproducible homing behavior across three consecutive test cycles without thermal or motion faults.",
		idx+1, spec.Brand, spec.Model, spec.FirmwareFamily, topicA, topicB,
		float64(idx%200)*0.005, 0.55+float64(idx%40)*0.01, 200+(idx%60),
	)
}

func randomUnitVector(rng *rand.Rand, dim int) []float32 {
	v := make([]float32, dim)
	var sumSq float64
	for i := 0; i < dim; i++ {
		val := rng.NormFloat64()
		v[i] = float32(val)
		sumSq += val * val
	}
	invNorm := float32(1.0 / math.Sqrt(sumSq))
	for i := 0; i < dim; i++ {
		v[i] *= invNorm
	}
	return v
}

func verifyState(ctx context.Context, pool *pgxpool.Pool, layout string) error {
	var totalChunks, activeEmbeddings, voronRealChunks, targetFiltered int
	var hnswValid bool
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM document_chunks`).Scan(&totalChunks); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM document_embeddings WHERE is_active`).Scan(&activeEmbeddings); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM document_chunks c
		JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources s ON s.id = d.source_id
		WHERE s.source_id = 'voron-v24-configuration-docs' AND r.status = 'active'`).Scan(&voronRealChunks); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM document_chunks c
		JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources s ON s.id = d.source_id
		WHERE r.status = 'active' AND s.review_status = 'approved'
		  AND s.applicable_brands @> '["Voron"]'::jsonb
		  AND s.applicable_models @> '["V2.4"]'::jsonb
		  AND s.applicable_firmware_families @> '["klipper"]'::jsonb`).Scan(&targetFiltered); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `
		SELECT i.indisvalid
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = 'document_embeddings_active_vector_idx'`).Scan(&hnswValid); err != nil {
		return err
	}

	fmt.Printf("Verification:\n")
	fmt.Printf("  total_chunks=%d\n", totalChunks)
	fmt.Printf("  active_embeddings=%d\n", activeEmbeddings)
	fmt.Printf("  voron_real_chunks=%d\n", voronRealChunks)
	fmt.Printf("  target_filtered(Voron V2.4/klipper)=%d (%.2f%%)\n", targetFiltered, float64(targetFiltered)*100.0/float64(totalChunks))
	fmt.Printf("  hnsw_index_valid=%v\n", hnswValid)

	if layout == "stage3-synthetic-v1" {
		if totalChunks != 10000 || activeEmbeddings != 10000 || targetFiltered != 800 || voronRealChunks != 0 || !hnswValid {
			return fmt.Errorf("stage3 corpus verification gate failed")
		}
		return nil
	}
	if totalChunks < 10014 || activeEmbeddings < 10014 || voronRealChunks != 14 || !hnswValid {
		return fmt.Errorf("verification gate failed")
	}
	return nil
}
