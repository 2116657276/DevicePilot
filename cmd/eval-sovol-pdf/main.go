package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

var defaultSourceIDs = []string{
	"sovol-sv06-manual-2026-08-06",
	"sovol-sv06-plus-manual-2026-08-06",
}

type report struct {
	Status      string         `json:"status"`
	CodeVersion string         `json:"code_version"`
	GeneratedAt time.Time      `json:"generated_at"`
	Sources     []sourceReport `json:"sources"`
	Checks      checks         `json:"checks"`
}

type sourceReport struct {
	SourceID              string  `json:"source_id"`
	RevisionID            string  `json:"revision_id,omitempty"`
	Revision              string  `json:"revision,omitempty"`
	ParserVersion         string  `json:"parser_version,omitempty"`
	SourceReviewStatus    string  `json:"source_review_status,omitempty"`
	Status                string  `json:"status"`
	ChunkCount            int     `json:"chunk_count"`
	NonEmptyChunkCount    int     `json:"non_empty_chunk_count"`
	PagedChunkCount       int     `json:"paged_chunk_count"`
	EmbeddingCount        int     `json:"embedding_count"`
	EmbeddingDimensions   []int   `json:"embedding_dimensions,omitempty"`
	CitationTotal         int     `json:"citation_total"`
	CitationAccessible    int     `json:"citation_accessible"`
	CitationAccessibility float64 `json:"citation_accessibility"`
	FailureReason         string  `json:"failure_reason,omitempty"`
}

type checks struct {
	ParseNot500           bool `json:"parse_not_500"`
	BodyNonEmpty          bool `json:"body_non_empty"`
	PagesPresent          bool `json:"pages_present"`
	Embeddings1024        bool `json:"embeddings_1024"`
	CitationAccessibility bool `json:"citation_accessibility_100_percent"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	outputPath := flag.String("output", "", "independent Sovol PDF report path")
	sourceIDsValue := flag.String("source-ids", strings.Join(defaultSourceIDs, ","), "comma-separated Sovol source IDs")
	flag.Parse()
	codeVersion := strings.TrimSpace(os.Getenv("EVAL_CODE_VERSION"))
	if codeVersion == "" {
		return errors.New("EVAL_CODE_VERSION is required because this workspace has no Git metadata")
	}
	databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if databaseURL == "" {
		return errors.New("EVAL_DATABASE_URL or DATABASE_URL is required")
	}
	sourceIDs := splitValues(*sourceIDsValue)
	if len(sourceIDs) == 0 {
		return errors.New("at least one source ID is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, databaseURL, 2, 0)
	if err != nil {
		return fmt.Errorf("connect Sovol PDF evaluation database: %w", err)
	}
	defer store.Close()
	actor, err := findActor(ctx, store)
	if err != nil {
		return err
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		return fmt.Errorf("build Sovol PDF citation validator: %w", err)
	}
	value := report{Status: "passed", CodeVersion: codeVersion, GeneratedAt: time.Now().UTC(), Sources: make([]sourceReport, 0, len(sourceIDs))}
	for _, sourceID := range sourceIDs {
		item, err := evaluateSource(ctx, store, service, actor, sourceID)
		if err != nil {
			return err
		}
		value.Sources = append(value.Sources, item)
	}
	value.Checks = aggregateChecks(value.Sources)
	if !value.Checks.ParseNot500 || !value.Checks.BodyNonEmpty || !value.Checks.PagesPresent || !value.Checks.Embeddings1024 || !value.Checks.CitationAccessibility {
		value.Status = "failed"
	}
	if strings.TrimSpace(*outputPath) == "" {
		*outputPath = filepath.Join("eval", "reports", "generated", "sovol-pdf", value.GeneratedAt.Format("20060102T150405Z"), "report.json")
	}
	if err := writeReport(*outputPath, value); err != nil {
		return err
	}
	fmt.Printf("Sovol PDF independent evaluation %s: %s\n", value.Status, *outputPath)
	if value.Status != "passed" {
		return fmt.Errorf("Sovol PDF acceptance checks failed; report=%s", *outputPath)
	}
	return nil
}

func findActor(ctx context.Context, store *postgres.Store) (identity.User, error) {
	actorIDValue := strings.TrimSpace(os.Getenv("EVAL_ACTOR_ID"))
	if actorIDValue == "" {
		actorIDValue = strings.TrimSpace(os.Getenv("WORKER_ACTOR_ID"))
	}
	var actorID uuid.UUID
	var err error
	if actorIDValue != "" {
		actorID, err = uuid.Parse(actorIDValue)
		if err != nil {
			return identity.User{}, fmt.Errorf("parse evaluation actor: %w", err)
		}
	} else if err := store.Pool.QueryRow(ctx, `SELECT id FROM users WHERE role = 'admin' ORDER BY created_at, id LIMIT 1`).Scan(&actorID); err != nil {
		return identity.User{}, fmt.Errorf("find evaluation admin: %w", err)
	}
	actor, err := store.FindUserByID(ctx, actorID)
	if err != nil {
		return identity.User{}, fmt.Errorf("load evaluation actor: %w", err)
	}
	if actor.Role != identity.RoleAdmin && actor.Role != identity.RoleSupportAgent {
		return identity.User{}, errors.New("evaluation actor must be admin or support_agent")
	}
	return actor, nil
}

func evaluateSource(ctx context.Context, store *postgres.Store, service *application.KnowledgeService, actor identity.User, sourceID string) (sourceReport, error) {
	item := sourceReport{SourceID: sourceID, Status: "failed"}
	var revisionID uuid.UUID
	var revisionStatus, sourceReviewStatus, revision, parserVersion string
	err := store.Pool.QueryRow(ctx, `
		SELECT r.id, r.revision, r.status::text, r.parser_version, src.review_status::text
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE src.source_id = $1 AND r.status = 'active'
		ORDER BY r.created_at DESC, r.id DESC
		LIMIT 1`, sourceID).Scan(&revisionID, &revision, &revisionStatus, &parserVersion, &sourceReviewStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		item.FailureReason = "no active revision"
		return item, nil
	}
	if err != nil {
		return item, fmt.Errorf("find active Sovol revision %s: %w", sourceID, err)
	}
	item.RevisionID = revisionID.String()
	item.Revision = revision
	item.ParserVersion = parserVersion
	item.SourceReviewStatus = sourceReviewStatus
	if revisionStatus != "active" || sourceReviewStatus != "approved" {
		item.FailureReason = "active revision or source approval check failed"
		return item, nil
	}
	rows, err := store.Pool.Query(ctx, `
		SELECT d.id, c.id, c.section, c.content, c.page, src.canonical_url, e.dimensions, e.is_active
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		JOIN document_chunks c ON c.revision_id = r.id
		LEFT JOIN document_embeddings e ON e.chunk_id = c.id
		WHERE r.id = $1
		ORDER BY c.chunk_index, c.id`, revisionID)
	if err != nil {
		return item, fmt.Errorf("read active Sovol chunks %s: %w", sourceID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var documentID, chunkID uuid.UUID
		var section, content, sourceURL string
		var page *int
		var dimensions *int
		var embeddingActive *bool
		if err := rows.Scan(&documentID, &chunkID, &section, &content, &page, &sourceURL, &dimensions, &embeddingActive); err != nil {
			return item, fmt.Errorf("scan active Sovol chunk %s: %w", sourceID, err)
		}
		_ = chunkID
		item.ChunkCount++
		if strings.TrimSpace(content) != "" {
			item.NonEmptyChunkCount++
		}
		if page != nil {
			item.PagedChunkCount++
		}
		if dimensions != nil && embeddingActive != nil && *embeddingActive {
			item.EmbeddingCount++
			item.EmbeddingDimensions = append(item.EmbeddingDimensions, *dimensions)
		}
		item.CitationTotal++
		citation := application.KnowledgeCitation{DocumentID: documentID, RevisionID: revisionID, Section: section, Excerpt: content, SourceURL: sourceURL}
		if err := service.ValidateCitation(ctx, actor, citation); err == nil {
			item.CitationAccessible++
		}
	}
	if err := rows.Err(); err != nil {
		return item, fmt.Errorf("iterate active Sovol chunks %s: %w", sourceID, err)
	}
	if item.CitationTotal > 0 {
		item.CitationAccessibility = float64(item.CitationAccessible) / float64(item.CitationTotal)
	}
	if item.ChunkCount > 0 && item.NonEmptyChunkCount == item.ChunkCount && item.PagedChunkCount == item.ChunkCount && item.EmbeddingCount == item.ChunkCount && allEmbeddingDimensions1024(item.EmbeddingDimensions) && item.CitationAccessible == item.CitationTotal {
		item.Status = "passed"
	}
	return item, nil
}

func aggregateChecks(sources []sourceReport) checks {
	value := checks{ParseNot500: len(sources) > 0, BodyNonEmpty: len(sources) > 0, PagesPresent: len(sources) > 0, Embeddings1024: len(sources) > 0, CitationAccessibility: len(sources) > 0}
	for _, source := range sources {
		value.ParseNot500 = value.ParseNot500 && source.Status == "passed" && !strings.Contains(strings.ToLower(source.FailureReason), "500")
		value.BodyNonEmpty = value.BodyNonEmpty && source.ChunkCount > 0 && source.NonEmptyChunkCount == source.ChunkCount
		value.PagesPresent = value.PagesPresent && source.ChunkCount > 0 && source.PagedChunkCount == source.ChunkCount
		value.Embeddings1024 = value.Embeddings1024 && source.ChunkCount > 0 && source.EmbeddingCount == source.ChunkCount && allEmbeddingDimensions1024(source.EmbeddingDimensions)
		value.CitationAccessibility = value.CitationAccessibility && source.CitationTotal > 0 && source.CitationAccessible == source.CitationTotal
	}
	return value
}

func allEmbeddingDimensions1024(values []int) bool {
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		if value != 1024 {
			return false
		}
	}
	return true
}

func splitValues(value string) []string {
	result := make([]string, 0)
	seen := map[string]struct{}{}
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	sort.Strings(result)
	return result
}

func writeReport(path string, value report) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode Sovol PDF report: %w", err)
	}
	data = append(data, '\n')
	if parent := filepath.Dir(path); parent != "." && parent != "" {
		if err := os.MkdirAll(parent, 0o750); err != nil {
			return fmt.Errorf("create Sovol PDF report directory: %w", err)
		}
	}
	if err := os.WriteFile(path, data, 0o640); err != nil {
		return fmt.Errorf("write Sovol PDF report: %w", err)
	}
	return nil
}
