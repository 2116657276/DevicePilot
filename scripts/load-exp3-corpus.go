//go:build ignore

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"gopkg.in/yaml.v3"
)

var sourceFiles = []string{
	"data/source-registry/voron-v24-configuration.json",
	"data/source-registry/voron-v24-startup.json",
	"data/source-registry/voron-v24-maintenance.json",
	"data/source-registry/voron-v24-troubleshooting.json",
	"data/source-registry/klipper-faq.json",
	"data/source-registry/prusa-buddy-error-codes.json",
	"data/source-registry/marlin-ender3-v2-maintenance.json",
}

type registryManifest struct {
	AllowExternalProcessing    bool     `json:"allow_external_processing"`
	SourceID                   string   `json:"source_id"`
	Title                      string   `json:"title"`
	Publisher                  string   `json:"publisher"`
	CanonicalURL               string   `json:"canonical_url"`
	TermsURL                   string   `json:"terms_url"`
	RetrievedAt                string   `json:"retrieved_at"`
	Revision                   string   `json:"revision"`
	License                    string   `json:"license"`
	AllowedUse                 string   `json:"allowed_use"`
	ContentSHA256              string   `json:"content_sha256"`
	ApplicableBrands           []string `json:"applicable_brands"`
	ApplicableModels           []string `json:"applicable_models"`
	ApplicableFirmwareFamilies []string `json:"applicable_firmware_families"`
	ApplicableFirmwareVersions []string `json:"applicable_firmware_versions"`
	KnowledgeLayer             string   `json:"knowledge_layer"`
	DocumentType               string   `json:"document_type"`
	FileMediaType              string   `json:"file_media_type"`
	Language                   string   `json:"language"`
	Visibility                 string   `json:"visibility"`
	ReviewStatus               string   `json:"review_status"`
	ReviewerID                 string   `json:"reviewer_id"`
	ReviewedAt                 string   `json:"reviewed_at"`
	Notes                      string   `json:"notes"`
}

const (
	maxChunkChars     = 900
	corpusBatch       = "exp3-corpus-v1"
	frozenVoronSource = "voron-v24-configuration-docs"
)

type docChunk struct {
	Section     string
	Content     string
	PublishedID uuid.UUID
	Models      []string
}

func main() {
	if err := run(); err != nil {
		must(err)
	}
}

func run() error {
	offline := flag.Bool("offline", false, "Load all frozen sources into an offline-only evaluation database")
	cacheDir := flag.String("cache-dir", "data/local/exp3-corpus", "Directory containing source_id.md cache files")
	cacheOnly := flag.Bool("cache-only", false, "Require local corpus files without downloading")
	keepFrozenVoron := flag.Bool("keep-frozen-voron", false, "Preserve the approved local Voron fixture and refresh its vectors in place")
	publishedChunkDir := flag.String("published-chunk-dir", "", "Optional directory of reviewed <chunk UUID>.txt files to preserve published bindings")
	flag.Parse()
	var published capability.Manifest
	if *publishedChunkDir != "" {
		var err error
		published, err = capabilityadapter.LoadManifest("data/capabilities/diagnostic-capabilities.v1.json")
		if err != nil {
			return err
		}
	}
	paths := flag.Args()
	if len(paths) == 0 {
		paths = sourceFiles
	}
	ctx := context.Background()
	dsn := os.Getenv("EXP3_DATABASE_URL")
	if dsn == "" {
		return errors.New("EXP3_DATABASE_URL must target an isolated experiment database")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	embeddingURL := os.Getenv("AI_SERVICE_URL")
	parsedURL, err := url.Parse(embeddingURL)
	if err != nil || parsedURL.Scheme != "http" ||
		(parsedURL.Hostname() != "127.0.0.1" && parsedURL.Hostname() != "::1" && parsedURL.Hostname() != "localhost" && parsedURL.Hostname() != "python") {
		return errors.New("AI_SERVICE_URL must target the local AI container or a loopback endpoint")
	}
	embedder, err := ai.NewQueryEmbedder(ai.QueryEmbedderOptions{
		BaseURL: embeddingURL, SharedSecret: os.Getenv("INTERNAL_SHARED_SECRET"),
		Timeout: 2 * time.Minute,
		Client: &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	})
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialize concurrent imports and publish all replacements together.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('devicepilot-exp3-corpus'))`); err != nil {
		return err
	}

	var hasOtherCorpus bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM knowledge_sources
		WHERE notes NOT LIKE '[exp3-sandbox-copy]%'
		  AND NOT ($1 AND source_id = $2 AND visibility = 'public' AND review_status = 'approved')
	)`, *keepFrozenVoron && *offline, frozenVoronSource).Scan(&hasOtherCorpus); err != nil {
		return err
	}
	if hasOtherCorpus {
		return errors.New("database contains sources outside the experiment corpus")
	}

	// Ensure evaluation product models are active.
	models := []struct {
		id, brand, model string
	}{
		{"00000000-0000-0000-0000-000000000101", "Creality", "Ender-3 V2"},
		{"00000000-0000-0000-0000-000000000501", "Voron", "V2.4"},
		{"00000000-0000-0000-0000-000000000601", "Prusa", "COREONE"},
	}
	for _, m := range models {
		tag, err := tx.Exec(ctx, `UPDATE product_models SET status = 'active' WHERE brand = $1 AND model = $2`, m.brand, m.model)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			_, err = tx.Exec(ctx, `
				INSERT INTO product_models (id, brand, model, status, created_at)
				VALUES ($1, $2, $3, 'active', now())
				ON CONFLICT (id) DO UPDATE SET status = 'active'
			`, m.id, m.brand, m.model)
			if err != nil {
				return err
			}
		}
	}

	deleteSources := func(sourceID string) error {
		_, err := tx.Exec(ctx, `
			WITH target_src AS (SELECT id FROM knowledge_sources WHERE source_id = $1 AND notes LIKE '[exp3-sandbox-copy]%'),
			     target_doc AS (SELECT id FROM knowledge_documents WHERE source_id IN (SELECT id FROM target_src)),
			     target_rev AS (SELECT id FROM document_revisions WHERE document_id IN (SELECT id FROM target_doc)),
			     del_emb AS (DELETE FROM document_embeddings WHERE chunk_id IN (SELECT id FROM document_chunks WHERE revision_id IN (SELECT id FROM target_rev))),
			     del_cit AS (DELETE FROM retrieval_citations WHERE revision_id IN (SELECT id FROM target_rev)),
			     del_chk AS (DELETE FROM document_chunks WHERE revision_id IN (SELECT id FROM target_rev)),
			     del_rev AS (DELETE FROM document_revisions WHERE id IN (SELECT id FROM target_rev)),
			     del_doc AS (DELETE FROM knowledge_documents WHERE id IN (SELECT id FROM target_doc))
			DELETE FROM knowledge_sources WHERE id IN (SELECT id FROM target_src)
		`, sourceID)
		return err
	}

	totalChunks := 0
	for _, path := range paths {
		rawManifest, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var m registryManifest
		if err := json.Unmarshal(rawManifest, &m); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}

		if m.Visibility != "public" || m.ReviewStatus != "approved" || !sourceIDPattern.MatchString(m.SourceID) {
			return fmt.Errorf("%s must declare a valid public approved source", path)
		}
		if !*offline && !m.AllowExternalProcessing {
			if err := deleteSources(m.SourceID); err != nil {
				return err
			}
			fmt.Printf("Excluded from external evaluation: %s %s\n", m.SourceID, m.Revision)
			continue
		}

		body, err := loadOrFetchDoc(m, *cacheDir, *cacheOnly)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		gotSHA := hex.EncodeToString(sum[:])
		if !strings.EqualFold(gotSHA, m.ContentSHA256) {
			return fmt.Errorf("sha256 mismatch for %s: got %s want %s", m.SourceID, gotSHA, m.ContentSHA256)
		}

		if *keepFrozenVoron && *offline && m.SourceID == frozenVoronSource {
			count, err := refreshFrozenVoron(ctx, tx, embedder, m)
			if err != nil {
				return err
			}
			if count > 0 {
				totalChunks += count
				fmt.Printf("refreshed %-32s chunks=%3d embeddings=%3d sha256=%s\n", m.SourceID, count, count, gotSHA)
				continue
			}
		}

		chunks := splitMarkdown(string(body), maxChunkChars)
		if m.DocumentType == "fault_code" && m.FileMediaType == "text/yaml" {
			chunks, err = splitFaultCodeYAML(string(body))
			if err != nil {
				return fmt.Errorf("extract fault-code scopes for %s: %w", m.SourceID, err)
			}
		}
		if len(chunks) == 0 {
			return fmt.Errorf("zero chunks extracted for %s", m.SourceID)
		}

		for idx, chunk := range chunks {
			if utf8.RuneCountInString(chunk.Content) > maxChunkChars {
				return fmt.Errorf("chunk %d exceeds %d characters for %s", idx, maxChunkChars, m.SourceID)
			}
		}
		if *publishedChunkDir != "" {
			chunks, err = includePublishedChunks(chunks, m, published, *publishedChunkDir)
			if err != nil {
				return err
			}
		}
		vectors, err := embedChunks(ctx, embedder, chunks)
		if err != nil {
			return err
		}
		sourceUUID := deterministicID("exp3-source", m.SourceID)
		docUUID := deterministicID("exp3-doc", m.SourceID)
		revUUID := deterministicID("exp3-rev", m.SourceID+":"+m.Revision)

		// Remove previous revision of same source_id to keep idempotent.
		if err := deleteSources(m.SourceID); err != nil {
			return err
		}

		brandsJSON, _ := json.Marshal(nonNil(m.ApplicableBrands))
		modelsJSON, _ := json.Marshal(nonNil(m.ApplicableModels))
		fwFamJSON, _ := json.Marshal(nonNil(m.ApplicableFirmwareFamilies))
		fwVerJSON, _ := json.Marshal(nonNil(m.ApplicableFirmwareVersions))
		layer := m.KnowledgeLayer
		if layer == "" {
			layer = "exact_model"
		}
		retrievedAt, err := time.Parse(time.RFC3339, m.RetrievedAt)
		if err != nil {
			retrievedAt = time.Now().UTC()
		}
		reviewedAt, err := time.Parse(time.RFC3339, m.ReviewedAt)
		if err != nil {
			reviewedAt = retrievedAt
		}

		reviewerID, err := uuid.Parse(m.ReviewerID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO users (id, email, password_hash, display_name, role, created_at)
			VALUES ($1, $2, '!disabled-fixture-account', 'Frozen Source Reviewer', 'admin', $3)
			ON CONFLICT (id) DO NOTHING
		`, reviewerID, "exp3-review-"+reviewerID.String()+"@example.test", reviewedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO knowledge_sources (
				id, source_id, title, publisher, canonical_url, terms_url, retrieved_at, revision,
				license, allowed_use, content_sha256, applicable_brands, applicable_models,
				applicable_firmware_families, applicable_firmware_versions, knowledge_layer,
				allow_external_processing, visibility, review_status, reviewer_id, reviewed_at, notes, created_at
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,$8,
				$9,$10,$11,$12::jsonb,$13::jsonb,
				$14::jsonb,$15::jsonb,$16,
				$17,'public','approved',$18,$19,$20,now()
			)
		`, sourceUUID, m.SourceID, m.Title, m.Publisher, m.CanonicalURL, m.TermsURL, retrievedAt, m.Revision,
			m.License, m.AllowedUse, strings.ToLower(m.ContentSHA256), string(brandsJSON), string(modelsJSON),
			string(fwFamJSON), string(fwVerJSON), layer,
			m.AllowExternalProcessing, reviewerID, reviewedAt, "[exp3-sandbox-copy] "+m.Notes)
		if err != nil {
			return err
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO knowledge_documents (id, source_id, document_type, file_media_type, language, created_at)
			VALUES ($1, $2, $3, $4, $5, now())
		`, docUUID, sourceUUID, m.DocumentType, m.FileMediaType, m.Language)
		if err != nil {
			return err
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO document_revisions (
				id, document_id, revision, content_sha256, status, parser_version,
				applicable_models, applicable_firmware_families, applicable_firmware_versions,
				knowledge_layer, object_key, index_batch_id, created_at, updated_at
			) VALUES (
				$1,$2,$3,$4,'active','exp3-md-v1',
				$5::jsonb,$6::jsonb,$7::jsonb,
				$8,'',$9,now(),now()
			)
		`, revUUID, docUUID, m.Revision, strings.ToLower(m.ContentSHA256),
			string(modelsJSON), string(fwFamJSON), string(fwVerJSON), layer, corpusBatch)
		if err != nil {
			return err
		}

		for idx, ch := range chunks {
			chunkUUID := ch.PublishedID
			if chunkUUID == uuid.Nil {
				chunkUUID = deterministicID("exp3-chunk", fmt.Sprintf("%s:%d", m.SourceID, idx))
			}
			cSum := sha256.Sum256([]byte(ch.Content))
			cHash := hex.EncodeToString(cSum[:])
			chunkModels := modelsJSON
			if len(ch.Models) > 0 {
				chunkModels, err = json.Marshal(ch.Models)
				if err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO document_chunks (
					id, revision_id, chunk_index, title, section, content, content_hash,
					language, parser_version, applicable_models
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'exp3-md-v1',$9::jsonb)
			`, chunkUUID, revUUID, idx, m.Title, ch.Section, ch.Content, cHash, m.Language, string(chunkModels))
			if err != nil {
				return err
			}
			if err := writeEmbedding(ctx, tx, chunkUUID, corpusBatch, vectors[idx]); err != nil {
				return err
			}
		}

		totalChunks += len(chunks)
		fmt.Printf("prepared %-33s chunks=%3d embeddings=%3d sha256=%s\n", m.SourceID, len(chunks), len(vectors), gotSHA)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Printf("TOTAL_REAL_CHUNKS=%d TOTAL_REAL_EMBEDDINGS=%d\n", totalChunks, totalChunks)
	return nil
}

// Existing published bindings refer to historical chunk boundaries. Keep a
// verified compatibility chunk alongside the structurally split corpus.
func includePublishedChunks(chunks []docChunk, source registryManifest, manifest capability.Manifest, directory string) ([]docChunk, error) {
	seen := make(map[uuid.UUID]bool)
	for _, item := range manifest.Capabilities {
		if item.Status != capability.StatusSupported {
			continue
		}
		for _, binding := range item.Evidence {
			if binding.SourceID != source.SourceID || binding.Revision != source.Revision ||
				!strings.EqualFold(binding.SourceSHA256, source.ContentSHA256) {
				continue
			}
			id, err := uuid.Parse(binding.ChunkID)
			if err != nil {
				return nil, fmt.Errorf("invalid published chunk ID for %s: %w", source.SourceID, err)
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			content, err := os.ReadFile(filepath.Join(directory, id.String()+".txt"))
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(content)), binding.ChunkSHA256) {
				return nil, fmt.Errorf("published chunk hash mismatch for %s", id)
			}
			chunks = append(chunks, docChunk{Content: string(content), Section: source.Title, PublishedID: id})
		}
	}
	return chunks, nil
}

func embedChunks(ctx context.Context, embedder *ai.QueryEmbedder, chunks []docChunk) ([]knowledge.QueryEmbedding, error) {
	vectors := make([]knowledge.QueryEmbedding, 0, len(chunks))
	for start := 0; start < len(chunks); start += ai.MaxEmbeddingBatchSize {
		end := min(start+ai.MaxEmbeddingBatchSize, len(chunks))
		texts := make([]string, 0, end-start)
		for _, chunk := range chunks[start:end] {
			texts = append(texts, chunk.Content)
		}
		batch, err := embedder.EmbedBatch(ctx, texts)
		if err != nil {
			return nil, fmt.Errorf("embed chunks %d–%d: %w", start, end-1, err)
		}
		for _, vector := range batch {
			var normSquared float64
			for _, value := range vector.Vector {
				normSquared += float64(value) * float64(value)
			}
			if vector.ModelVersion != ai.BGEM3Snapshot || math.Abs(normSquared-1) > 1e-3 {
				return nil, errors.New("expected normalized vectors from the pinned BGE-M3 snapshot")
			}
		}
		vectors = append(vectors, batch...)
	}
	return vectors, nil
}

func writeEmbedding(ctx context.Context, tx pgx.Tx, chunkID uuid.UUID, batchID string, value knowledge.QueryEmbedding) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO document_embeddings (chunk_id, model, model_version, dimensions, embedding, batch_id, normalized, is_active, created_at)
		VALUES ($1, $2, $3, $4, $5::vector, $6, $7, true, now())
		ON CONFLICT (chunk_id, model, model_version, batch_id) DO UPDATE
		SET embedding = excluded.embedding, normalized = excluded.normalized, is_active = true
	`, chunkID, value.Model, value.ModelVersion, value.Dimensions, pgvector.NewVector(value.Vector).String(), batchID, value.Normalized)
	return err
}

func refreshFrozenVoron(ctx context.Context, tx pgx.Tx, embedder *ai.QueryEmbedder, m registryManifest) (int, error) {
	var revisionID uuid.UUID
	var batchID string
	err := tx.QueryRow(ctx, `
		SELECT r.id, r.index_batch_id
		FROM knowledge_sources s
		JOIN knowledge_documents d ON d.source_id = s.id
		JOIN document_revisions r ON r.document_id = d.id
		WHERE s.source_id = $1 AND s.revision = $2 AND s.content_sha256 = $3
		  AND s.notes NOT LIKE '[exp3-sandbox-copy]%' AND s.review_status = 'approved' AND s.visibility = 'public'
		  AND r.revision = $2 AND r.content_sha256 = $3 AND r.status = 'active'
	`, m.SourceID, m.Revision, m.ContentSHA256).Scan(&revisionID, &batchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `
		SELECT id, section, content, content_hash FROM document_chunks WHERE revision_id = $1 ORDER BY chunk_index
	`, revisionID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	var chunks []docChunk
	for rows.Next() {
		var id uuid.UUID
		var chunk docChunk
		var hash string
		if err := rows.Scan(&id, &chunk.Section, &chunk.Content, &hash); err != nil {
			return 0, err
		}
		if fmt.Sprintf("%x", sha256.Sum256([]byte(chunk.Content))) != hash {
			return 0, errors.New("frozen Voron chunk hash mismatch")
		}
		ids = append(ids, id)
		chunks = append(chunks, chunk)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(chunks) == 0 || batchID == "" {
		return 0, errors.New("frozen Voron revision has no complete index")
	}
	vectors, err := embedChunks(ctx, embedder, chunks)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE document_embeddings SET is_active = false
		WHERE chunk_id = ANY($1::uuid[]) AND (model <> $2 OR model_version <> $3 OR batch_id <> $4)
	`, ids, ai.TextEmbeddingModel, ai.BGEM3Snapshot, batchID); err != nil {
		return 0, err
	}
	for i, id := range ids {
		if err := writeEmbedding(ctx, tx, id, batchID, vectors[i]); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

var sourceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func loadOrFetchDoc(m registryManifest, cacheDir string, cacheOnly bool) ([]byte, error) {
	cachePath := filepath.Join(cacheDir, m.SourceID+".md")
	if b, err := os.ReadFile(cachePath); err == nil && len(b) > 0 {
		return b, nil
	}
	if cacheOnly {
		return nil, fmt.Errorf("missing or empty corpus cache for %s", m.SourceID)
	}
	rawURL := strings.Replace(m.CanonicalURL, "https://github.com/", "https://raw.githubusercontent.com/", 1)
	rawURL = strings.Replace(rawURL, "/blob/", "/", 1)
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "DevicePilot-Eval/1.0")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	_ = os.MkdirAll(filepath.Dir(cachePath), 0o755)
	_ = os.WriteFile(cachePath, b, 0o644)
	return b, nil
}

var mdHeadingRe = regexp.MustCompile(`^(#{1,4})\s+(.+?)\s*$`)

func splitMarkdown(text string, maxChars int) []docChunk {
	var sections []docChunk
	curSec := "Overview"
	var curLines []string
	flush := func() {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if len(body) >= 40 {
			sections = append(sections, docChunk{Section: curSec, Content: body})
		}
		curLines = nil
	}
	for _, line := range strings.Split(text, "\n") {
		if m := mdHeadingRe.FindStringSubmatch(line); len(m) == 3 {
			flush()
			curSec = strings.TrimSpace(m[2])
		} else {
			curLines = append(curLines, line)
		}
	}
	flush()

	var chunks []docChunk
	for _, sec := range sections {
		var pending string
		flushChunk := func() {
			if pending != "" {
				chunks = append(chunks, docChunk{Section: sec.Section, Content: pending})
				pending = ""
			}
		}
		add := func(part, separator string) {
			if pending != "" && utf8.RuneCountInString(pending)+len(separator)+utf8.RuneCountInString(part) > maxChars {
				flushChunk()
			}
			if pending != "" {
				pending += separator
			}
			pending += part
		}
		for _, paragraph := range strings.Split(sec.Content, "\n\n") {
			paragraph = strings.TrimSpace(paragraph)
			if paragraph == "" {
				continue
			}
			if utf8.RuneCountInString(paragraph) <= maxChars {
				add(paragraph, "\n\n")
				continue
			}
			flushChunk()
			for _, line := range strings.Split(paragraph, "\n") {
				runes := []rune(line)
				for len(runes) > maxChars {
					end := maxChars
					for i := end; i > maxChars/2; i-- {
						if unicode.IsSpace(runes[i]) {
							end = i
							break
						}
					}
					add(string(runes[:end]), "\n")
					flushChunk()
					runes = runes[end:]
				}
				if len(runes) > 0 {
					add(string(runes), "\n")
				}
			}
		}
		flushChunk()
	}
	return chunks
}

var faultCodeEntry = regexp.MustCompile(`(?m)^  - code: "([^"]+)"`)

// Keep each upstream YAML entry within the excerpt returned for its code.
func splitFaultCodeYAML(body string) ([]docChunk, error) {
	entries := faultCodeEntry.FindAllStringSubmatchIndex(body, -1)
	chunks := make([]docChunk, 0, len(entries)+1)
	if len(entries) > 0 && entries[0][0] > 0 {
		chunks = append(chunks, splitMarkdown(body[:entries[0][0]], maxChunkChars)...)
	}
	for i, entry := range entries {
		end := len(body)
		if i+1 < len(entries) {
			end = entries[i+1][0]
		}
		content := strings.TrimRight(body[entry[0]:end], "\r\n \t")
		var item []struct {
			Printers []string `yaml:"printers"`
		}
		if err := yaml.Unmarshal([]byte(content), &item); err != nil {
			return nil, err
		}
		if len(item) != 1 {
			return nil, errors.New("expected one fault-code entry")
		}
		models := item[0].Printers
		// The upstream file defines MK4 as the firmware family also used by MK4S and MK3.9.
		for _, model := range item[0].Printers {
			if model == "MK4" {
				models = append(models, "MK4S", "MK3.9")
				break
			}
		}
		chunks = append(chunks, docChunk{Section: body[entry[2]:entry[3]], Content: content, Models: models})
	}
	return chunks, nil
}

func deterministicID(ns, key string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:"+ns+":"+key))
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}
