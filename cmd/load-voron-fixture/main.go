package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
	"github.com/2116657276/DevicePilot/internal/platform/config"
)

const (
	sourceID             = "voron-v24-configuration-docs"
	reviewerEmail        = "voron-fixture-reviewer@example.test"
	reviewerPasswordHash = "!disabled-fixture-account"
	maxBundleBytes       = 2 << 20
)

type fixtureBundle struct {
	SourceID   string
	Revision   string
	ApprovalID uuid.UUID
	ReviewedAt time.Time
	Original   []byte
	Parsed     knowledge.ParsedDocument
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	database, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil || os.Getenv("DEVICEPILOT_ORBSTACK_FIXTURE") != "true" || cfg.AppEnv != "local" ||
		database.ConnConfig.Host != "postgres" || database.ConnConfig.Database != "devicepilot" ||
		cfg.MinIOEndpoint != "minio:9000" || cfg.MinIOBucket != "devicepilot-fixture" {
		return errors.New("loader requires the isolated DevicePilot OrbStack fixture")
	}
	synthetic := len(args) == 1 && args[0] == "--synthetic-demo"
	if len(args) != 0 && !synthetic {
		return errors.New("usage: load-voron-fixture [--synthetic-demo]")
	}
	var bundle fixtureBundle
	var registeredSource application.SourceManifest
	var release application.RuntimeCapabilityRelease
	if synthetic {
		bundle, registeredSource, release, err = loadSyntheticDemo(cfg)
	} else {
		bundle, registeredSource, release, err = readVoronBundle(cfg)
	}
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		return err
	}
	defer store.Close()
	objects, err := minio.New(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, cfg.MinIOUseSSL)
	if err != nil {
		return err
	}
	queue, err := riveradapter.New(riveradapter.Options{
		Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{},
		MaxWorkers: cfg.RiverMaxWorkers, JobTimeout: cfg.WorkerJobTimeout, MaxAttempts: cfg.WorkerMaxAttempts,
	})
	if err != nil {
		return err
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store.WithKnowledgeTaskInserter(queue), Objects: objects, Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		return err
	}
	email := reviewerEmail
	if synthetic {
		email = "synthetic-demo-reviewer@example.test"
		if err := seedDemoProduct(ctx, store); err != nil {
			return err
		}
	}
	actor, err := fixtureReviewer(ctx, store, *registeredSource.ReviewerID, email)
	if err != nil {
		return err
	}
	command := registeredSource.ToRegisterCommand(actor, registeredSource.FileMediaType, bundle.Original)
	command.IdempotencyKey = "orbstack-voron-" + bundle.Parsed.RevisionID.String()
	registered, err := service.RegisterSource(ctx, command)
	if err != nil {
		return fmt.Errorf("register frozen source: %w", err)
	}
	if registered.Source.SourceID != registeredSource.SourceID ||
		registered.Revision.Revision != registeredSource.Revision ||
		registered.Revision.ContentSHA256 != registeredSource.ContentSHA256 ||
		registered.Source.ReviewStatus != knowledge.ReviewApproved ||
		registered.Source.Visibility != knowledge.VisibilityPublic {
		return errors.New("registered source differs from approved fixture")
	}
	// The project rename changed the generated parent UUID. The released
	// textual revision and frozen chunk UUIDs and hashes carry across.
	bundle.Parsed.RevisionID = registered.Revision.ID
	for i := range bundle.Parsed.Chunks {
		bundle.Parsed.Chunks[i].RevisionID = registered.Revision.ID
	}
	switch registered.Revision.Status {
	case knowledge.RevisionPending, knowledge.RevisionFailed:
		if err := service.StartRevision(ctx, actor, registered.Revision.ID); err != nil {
			return err
		}
		fallthrough
	case knowledge.RevisionProcessing:
		commit := service.CommitParsedRevision
		if synthetic {
			commit = service.CommitKeywordOnlyRevision
		}
		if err := commit(ctx, actor, registered.Revision.ID, bundle.Parsed); err != nil {
			return fmt.Errorf("commit frozen index: %w", err)
		}
	case knowledge.RevisionActive:
		// Verify the previously imported index below before reporting success.
	default:
		return fmt.Errorf("cannot restore a revision in state %q", registered.Revision.Status)
	}
	if err := verifyStoredIndex(ctx, store, bundle.Parsed); err != nil {
		return err
	}
	if synthetic {
		fmt.Printf("release=%s source=%s revision=%s chunks=%d embeddings=0 created=%t\n",
			release.ReleaseID, registeredSource.SourceID, registered.Revision.ID, len(bundle.Parsed.Chunks), registered.Created)
		return nil
	}
	// The migration seeds Voron as planned until the isolated database has
	// the approved index. Do not activate any other catalog entry.
	tag, err := store.Pool.Exec(ctx, `
		UPDATE product_models SET status = 'active'
		WHERE category = '3d_printer' AND brand = 'Voron' AND model = 'V2.4'
		  AND firmware_family = 'klipper' AND coverage_level = 'limited'
		  AND status IN ('planned', 'active')
	`)
	if err != nil {
		return fmt.Errorf("activate fixture model: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("expected one limited Voron V2.4 Klipper model in fixture catalog")
	}
	fmt.Printf("release=%s source=%s revision=%s chunks=%d embeddings=%d created=%t\n",
		release.ReleaseID, sourceID, registered.Revision.ID, len(bundle.Parsed.Chunks), len(bundle.Parsed.Embeddings), registered.Created)
	return nil
}

func readVoronBundle(cfg config.Config) (fixtureBundle, application.SourceManifest, application.RuntimeCapabilityRelease, error) {
	var bundle fixtureBundle
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxBundleBytes+1))
	if err != nil || len(data) > maxBundleBytes {
		return bundle, application.SourceManifest{}, application.RuntimeCapabilityRelease{}, errors.New("unable to read local fixture bundle within size limit")
	}
	if err := json.Unmarshal(data, &bundle); err != nil {
		return bundle, application.SourceManifest{}, application.RuntimeCapabilityRelease{}, fmt.Errorf("decode fixture bundle: %w", err)
	}
	source, manifest, release, err := loadRelease(cfg)
	if err != nil {
		return bundle, source, release, err
	}
	return bundle, source, release, validateBundle(bundle, source, manifest)
}

func loadRelease(cfg config.Config) (application.SourceManifest, capability.Manifest, application.RuntimeCapabilityRelease, error) {
	var source application.SourceManifest
	var manifest capability.Manifest
	var release application.RuntimeCapabilityRelease
	raw, err := os.ReadFile(cfg.CapabilitySourceRegistryPath + "/voron-v24-configuration.json")
	if err != nil {
		return source, manifest, release, err
	}
	source, err = application.ParseSourceManifest(raw)
	if err != nil {
		return source, manifest, release, err
	}
	manifest, err = capabilityadapter.LoadManifest(cfg.CapabilityManifestPath)
	if err != nil {
		return source, manifest, release, err
	}
	release, err = capabilityadapter.LoadRuntimeCapabilityRelease(cfg.CapabilityRuntimeReleasePath)
	if err != nil {
		return source, manifest, release, err
	}
	dataset, err := capabilityadapter.LoadCapabilityReleaseDataset(cfg.CapabilityReleaseDatasetPath)
	if err != nil {
		return source, manifest, release, err
	}
	_, err = application.ValidatePublishedCapabilityRelease(release, manifest, dataset)
	return source, manifest, release, err
}

func validateBundle(bundle fixtureBundle, source application.SourceManifest, manifest capability.Manifest) error {
	if bundle.SourceID != sourceID || source.SourceID != sourceID || bundle.Revision != source.Revision ||
		source.ReviewStatus != knowledge.ReviewApproved || source.Visibility != knowledge.VisibilityPublic ||
		source.OwnerID != nil || source.ReviewerID == nil || source.ReviewedAt == nil ||
		fmt.Sprintf("%x", sha256.Sum256(bundle.Original)) != source.ContentSHA256 ||
		bundle.Parsed.ContentSHA256 != source.ContentSHA256 {
		return errors.New("bundle does not match the registered public approved source")
	}
	if err := bundle.Parsed.ValidateShape(); err != nil {
		return fmt.Errorf("verify frozen chunks and embeddings: %w", err)
	}
	hashes := make(map[string]string, len(bundle.Parsed.Chunks))
	for _, chunk := range bundle.Parsed.Chunks {
		hashes[chunk.ID.String()] = chunk.ContentHash
	}
	references := 0
	for _, supported := range manifest.Capabilities {
		if supported.Status != capability.StatusSupported || supported.Scope.Brand != "Voron" || supported.Scope.Model != "V2.4" {
			continue
		}
		for _, evidence := range supported.Evidence {
			if evidence.SourceID != sourceID || evidence.Revision != source.Revision ||
				evidence.SourceSHA256 != source.ContentSHA256 || hashes[evidence.ChunkID] != evidence.ChunkSHA256 {
				return fmt.Errorf("bundle does not satisfy published evidence for %s", supported.ID)
			}
			references++
		}
	}
	if references == 0 {
		return errors.New("published release has no supported Voron evidence")
	}
	return nil
}

func fixtureReviewer(ctx context.Context, store *postgres.Store, id uuid.UUID, email string) (identity.User, error) {
	reviewer, hash, err := store.FindUserByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		reviewer = identity.User{ID: id, Email: email, DisplayName: "Offline fixture provenance", Role: identity.RoleAdmin, CreatedAt: time.Now().UTC()}
		err = store.CreateUser(ctx, reviewer, reviewerPasswordHash, audit.Entry{
			ID: uuid.New(), ActorID: id, ActorRole: reviewer.Role, ObjectType: "user", ObjectID: id,
			Action: "fixture_provenance_placeholder", CreatedAt: reviewer.CreatedAt,
		})
		hash = reviewerPasswordHash
	}
	if err != nil {
		return identity.User{}, err
	}
	if reviewer.ID != id || reviewer.Role != identity.RoleAdmin || hash != reviewerPasswordHash {
		return identity.User{}, errors.New("fixture reviewer must be a non-login provenance record")
	}
	return reviewer, nil
}

func verifyStoredIndex(ctx context.Context, store *postgres.Store, parsed knowledge.ParsedDocument) error {
	var chunks, embeddings int
	err := store.Pool.QueryRow(ctx, `
		SELECT count(DISTINCT c.id), count(e.id)
		FROM document_revisions r JOIN document_chunks c ON c.revision_id=r.id
		LEFT JOIN document_embeddings e ON e.chunk_id=c.id AND e.is_active AND e.batch_id=r.index_batch_id
		WHERE r.id=$1 AND r.status='active' AND r.content_sha256=$2
		    AND c.content_hash=encode(digest(convert_to(c.content,'UTF8'),'sha256'),'hex')
	`, parsed.RevisionID, parsed.ContentSHA256).Scan(&chunks, &embeddings)
	if err != nil {
		return err
	}
	if chunks != len(parsed.Chunks) || embeddings != len(parsed.Embeddings) {
		return errors.New("stored fixture index differs from the verified bundle")
	}
	for _, chunk := range parsed.Chunks {
		var hash string
		err := store.Pool.QueryRow(ctx, "SELECT content_hash FROM document_chunks WHERE id=$1 AND revision_id=$2", chunk.ID, parsed.RevisionID).Scan(&hash)
		if err != nil || hash != chunk.ContentHash {
			return fmt.Errorf("stored chunk %s differs from the verified bundle", chunk.ID)
		}
	}
	return nil
}
