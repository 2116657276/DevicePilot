package ablation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
)

type SourceRevision struct {
	SourceID string `json:"sourceID"`
	Revision string `json:"revision"`
}

func RunPostgresFixture(ctx context.Context, dataset Dataset, datasetHash, node, entry, dsn, aiURL, secret, manifestPath string) (Report, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if dsn == "" || err != nil || !strings.HasPrefix(cfg.ConnConfig.Database, "devicepilot_") || !strings.HasSuffix(cfg.ConnConfig.Database, "_eval") {
		return Report{}, errors.New("ABLATION_DATABASE_URL must name a dedicated devicepilot_*_eval database")
	}
	manifest, err := capabilityadapter.LoadManifest(manifestPath)
	if err != nil {
		return Report{}, err
	}
	endpoint, err := url.Parse(aiURL)
	if err != nil || endpoint.Scheme != "http" ||
		(endpoint.Hostname() != "localhost" && endpoint.Hostname() != "127.0.0.1" && endpoint.Hostname() != "::1" && endpoint.Hostname() != "python") {
		return Report{}, errors.New("AI_SERVICE_URL must use the isolated Python model service")
	}
	adapter, err := ai.NewQueryEmbedder(ai.QueryEmbedderOptions{BaseURL: aiURL, SharedSecret: secret,
		Client: &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	})
	if err != nil {
		return Report{}, err
	}
	probe, err := adapter.EmbedQuery(ctx, "DevicePilot BGE-M3 snapshot check")
	if err != nil || probe.Model != ai.TextEmbeddingModel || probe.ModelVersion != ai.BGEM3Snapshot {
		return Report{}, errors.New("isolated AI service did not return the pinned BGE-M3 query embedding")
	}
	store, err := postgres.New(ctx, dsn, 6, 0)
	if err != nil {
		return Report{}, err
	}
	defer store.Close()
	snapshot, fingerprint, err := postgresSnapshot(ctx, store)
	if err != nil {
		return Report{}, err
	}
	result, err := runFixture(ctx, dataset, datasetHash, node, entry, fixture{
		store: store, manifest: manifest, evidence: snapshot, fingerprint: fingerprint,
	}, adapter)
	if err != nil {
		return result, err
	}
	_, after, err := postgresSnapshot(ctx, store)
	if err != nil || after != fingerprint {
		return result, errors.New("evidence snapshot changed during evaluation")
	}
	return result, nil
}

func postgresSnapshot(ctx context.Context, store *postgres.Store) (map[uuid.UUID]Evidence, string, error) {
	rows, err := store.Pool.Query(ctx, `
        SELECT c.id, d.id, r.id, s.source_id, r.revision, c.content_hash, c.title, c.section,
               COALESCE(c.page, 0), s.canonical_url, c.content,
               COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(s.knowledge_layer, ''), 'exact_model'),
               s.applicable_brands, s.applicable_models, r.applicable_models, c.applicable_models,
               s.applicable_firmware_families, r.applicable_firmware_families,
               s.applicable_firmware_versions, r.applicable_firmware_versions,
               s.content_sha256, s.allow_external_processing,
               e.model, e.model_version, e.dimensions, e.normalized, e.embedding::text, vector_norm(e.embedding)
        FROM document_chunks c
        JOIN document_revisions r ON r.id = c.revision_id
        JOIN knowledge_documents d ON d.id = r.document_id
        JOIN knowledge_sources s ON s.id = d.source_id
        LEFT JOIN document_embeddings e ON e.chunk_id = c.id AND e.is_active
        WHERE s.review_status = 'approved' AND s.visibility = 'public' AND r.status = 'active'
        ORDER BY c.id, e.id
    `)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	snapshot := make(map[uuid.UUID]Evidence)
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for rows.Next() {
		var id uuid.UUID
		var cite diagnosis.Citation
		var body, originalHash string
		var brands, sourceModels, revisionModels, chunkModels, sourceFamilies, revisionFamilies, sourceVersions, revisionVersions []string
		var external bool
		var model, version, vector *string
		var dimension *int
		var normalized *bool
		var norm *float64
		if err := rows.Scan(&id, &cite.DocumentID, &cite.RevisionID, &cite.SourceID, &cite.Revision,
			&cite.ContentHash, &cite.Title, &cite.Section, &cite.Page, &cite.SourceURL, &body, &cite.KnowledgeLayer,
			&brands, &sourceModels, &revisionModels, &chunkModels, &sourceFamilies, &revisionFamilies,
			&sourceVersions, &revisionVersions, &originalHash, &external, &model, &version, &dimension,
			&normalized, &vector, &norm); err != nil {
			return nil, "", err
		}
		if _, duplicate := snapshot[id]; duplicate || digest(body) != cite.ContentHash ||
			model == nil || *model != ai.TextEmbeddingModel || version == nil || *version != ai.BGEM3Snapshot ||
			dimension == nil || *dimension != 1024 || normalized == nil || !*normalized ||
			vector == nil || norm == nil || math.Abs(*norm-1) >= 0.001 {
			return nil, "", errors.New("registered snapshot contains a duplicate, invalid hash, or missing pinned embedding")
		}
		cite.ChunkID = id.String()
		cite.FirmwareFamilies = uniqueStrings(sourceFamilies, revisionFamilies)
		cite.FirmwareVersions = uniqueStrings(sourceVersions, revisionVersions)
		models := uniqueStrings(sourceModels, revisionModels, chunkModels)
		item := Evidence{Citation: cite, Body: body, Eligible: true, Brands: brands, Models: models, ChunkModels: chunkModels}
		if err := encoder.Encode([]any{item.Citation, brands, models, chunkModels, originalHash, external, *model, *version, *vector}); err != nil {
			return nil, "", err
		}
		snapshot[id] = item
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(snapshot) == 0 {
		return nil, "", errors.New("registered snapshot is empty")
	}
	return snapshot, hex.EncodeToString(hash.Sum(nil)), nil
}

func uniqueStrings(groups ...[]string) []string {
	var result []string
	for _, group := range groups {
		for _, value := range group {
			if value != "" && !slices.Contains(result, value) {
				result = append(result, value)
			}
		}
	}
	return result
}

func availableSources(snapshot map[uuid.UUID]Evidence) []SourceRevision {
	seen := make(map[SourceRevision]bool)
	var result []SourceRevision
	for _, evidence := range snapshot {
		key := SourceRevision{evidence.Citation.SourceID, evidence.Citation.Revision}
		if !seen[key] {
			result = append(result, key)
			seen[key] = true
		}
	}
	slices.SortFunc(result, func(a, b SourceRevision) int {
		if bySource := strings.Compare(a.SourceID, b.SourceID); bySource != 0 {
			return bySource
		}
		return strings.Compare(a.Revision, b.Revision)
	})
	return result
}
