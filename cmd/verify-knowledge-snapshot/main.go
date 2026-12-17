package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"mime"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
	"github.com/2116657276/DevicePilot/internal/platform/config"
)

type header struct {
	SchemaVersion         string   `json:"schemaVersion"`
	RuntimeReleaseSHA256  string   `json:"runtimeReleaseSha256"`
	ParserVersion         string   `json:"parserVersion"`
	EmbeddingModel        string   `json:"embeddingModel"`
	EmbeddingModelVersion string   `json:"embeddingModelVersion"`
	EmbeddingDimensions   int      `json:"embeddingDimensions"`
	EmbeddingNormalized   bool     `json:"embeddingNormalized"`
	OCRLanguages          []string `json:"ocrLanguages"`
}

type document struct {
	Source   json.RawMessage `json:"source"`
	Original []byte          `json:"original"`
	Parsed   json.RawMessage `json:"parsed"`
}

type binding struct {
	payload  string
	revision string
	source   string
	chunks   map[string]string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("verify-knowledge-snapshot", flag.ContinueOnError)
	bundlePath := flags.String("bundle", "", "Path to the local snapshot JSONL")
	releasePath := flags.String("release", "", "Path to the runtime release")
	manifestPath := flags.String("manifest", "", "Path to the reviewed capability manifest")
	casesPath := flags.String("cases", "", "Path to the release cases")
	operation := flags.String("operation", "verify", "verify, stage, activate, or deactivate")
	registryPath := flags.String("registry", "", "Directory of trusted source manifests")
	datasetPath := flags.String("dataset", "", "Reviewed capability dataset")
	actorIDValue := flags.String("actor-id", "", "Local administrator UUID for stage or activate")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *bundlePath == "" || *releasePath == "" || (*manifestPath == "") != (*casesPath == "") {
		return errors.New("provide --bundle and --release, and supply --manifest and --cases together to validate capability evidence")
	}
	if *operation != "verify" && *operation != "stage" && *operation != "activate" && *operation != "deactivate" {
		return errors.New("operation must be verify, stage, activate, or deactivate")
	}
	write := *operation != "verify"
	if write && (*manifestPath == "" || *casesPath == "" || *registryPath == "" || *datasetPath == "" || *actorIDValue == "") {
		return errors.New("stage and activate require --manifest, --cases, --registry, --dataset, and --actor-id")
	}
	release, releaseSHA, err := capabilityadapter.LoadRuntimeCapabilityReleaseWithDigest(*releasePath)
	if err != nil {
		return err
	}
	bundle, err := os.Open(*bundlePath)
	if err != nil {
		return err
	}
	defer bundle.Close()

	sum := sha256.New()
	bindings, chunks, err := verify(io.TeeReader(bundle, sum), releaseSHA)
	if err != nil {
		return err
	}
	if *manifestPath != "" {
		manifest, err := capabilityadapter.LoadManifest(*manifestPath)
		if err != nil {
			return err
		}
		cases, err := capabilityadapter.LoadCapabilityReleaseDataset(*casesPath)
		if err != nil {
			return err
		}
		if _, err := application.ValidateCapabilityReleaseDeclaration(release, manifest, cases); err != nil {
			return err
		}
		if write {
			if *operation == "activate" && release.Status != "published" {
				return errors.New("activation requires a published release")
			}
			reviewed, err := capabilityadapter.LoadR10Dataset(*datasetPath)
			if err != nil {
				return err
			}
			registry, err := capabilityadapter.LoadSourceRegistryDir(*registryPath)
			if err != nil {
				return err
			}
			if err := capabilityadapter.ValidateReleaseArtifacts(manifest, reviewed, registry); err != nil {
				return err
			}
		}
		for _, item := range manifest.Capabilities {
			if item.Status != capability.StatusSupported {
				continue
			}
			for _, evidence := range item.Evidence {
				value, ok := bindings[evidence.SourceID]
				if !ok || value.revision != evidence.Revision || (evidence.SourceSHA256 != "" && value.source != evidence.SourceSHA256) {
					return fmt.Errorf("capability %q source revision is absent or differs from the snapshot", item.ID)
				}
				if evidence.ChunkID != "" && value.chunks[evidence.ChunkID] != evidence.ChunkSHA256 {
					return fmt.Errorf("capability %q chunk binding differs from the snapshot", item.ID)
				}
			}
		}
	}
	meta := postgres.KnowledgeSnapshot{
		Digest: hex.EncodeToString(sum.Sum(nil)), ReleaseDigest: releaseSHA, ReleaseID: release.ReleaseID,
		ModelVersion: ai.BGEM3Snapshot, SourceCount: len(bindings),
	}
	if write {
		if _, err := bundle.Seek(0, io.SeekStart); err != nil {
			return err
		}
		trusted, err := trustedSources(*registryPath, bindings)
		if err != nil {
			return err
		}
		if err := applySnapshot(context.Background(), bundle, meta, bindings, trusted, *actorIDValue, *operation); err != nil {
			return err
		}
		fmt.Printf("operation=%s digest=%s\n", *operation, meta.Digest)
	}
	fmt.Printf("release=%s sources=%d chunks=%d vectors=%d capability_bindings_checked=%t\n",
		release.ReleaseID, len(bindings), chunks, chunks, *manifestPath != "")
	return nil
}

func trustedSources(directory string, bindings map[string]binding) (map[string]application.SourceManifest, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]application.SourceManifest, len(bindings))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(directory, entry.Name()))
		if err != nil {
			return nil, err
		}
		manifest, err := application.ParseSourceManifest(data)
		if err == nil {
			if _, needed := bindings[manifest.SourceID]; needed {
				sources[manifest.SourceID] = manifest
			}
		}
	}
	if len(sources) != len(bindings) {
		return nil, errors.New("snapshot source missing a complete trusted registry manifest")
	}
	return sources, nil
}

func applySnapshot(ctx context.Context, bundle io.Reader, meta postgres.KnowledgeSnapshot, bindings map[string]binding,
	trusted map[string]application.SourceManifest, actorIDValue, operation string) error {
	actorID, err := uuid.Parse(actorIDValue)
	if err != nil {
		return fmt.Errorf("invalid actor UUID: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		return err
	}
	defer store.Close()
	actor, err := store.FindUserByID(ctx, actorID)
	if err != nil {
		return err
	}
	if actor.Role != identity.RoleAdmin {
		return errors.New("knowledge snapshot requires an administrator")
	}
	if operation == "deactivate" {
		return store.DeactivateKnowledgeSnapshot(ctx, meta, actor)
	}
	objects, err := minio.NewWithOptions(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, minio.Options{
		Secure:    cfg.MinIOUseSSL,
		Region:    cfg.MinIORegion,
		PathStyle: cfg.MinIOForcePathStyle,
	})
	if err != nil {
		return err
	}

	revisions := make([]uuid.UUID, 0, len(bindings))
	seen := make(map[string]bool, len(bindings))
	scanner := newScanner(bundle)
	if !scanner.Scan() {
		return errors.New("snapshot header is missing")
	}
	for scanner.Scan() {
		var row document
		if err := decode(scanner.Bytes(), &row); err != nil {
			return err
		}
		manifest, err := application.ParseSourceManifest(row.Source)
		if err != nil {
			return err
		}
		binding, ok := bindings[manifest.SourceID]
		if !ok || seen[manifest.SourceID] || binding.payload != digest(scanner.Bytes()) {
			return errors.New("snapshot changed during verification")
		}
		seen[manifest.SourceID] = true
		if !reflect.DeepEqual(trusted[manifest.SourceID], manifest) {
			return fmt.Errorf("source %q differs from the trusted registry", manifest.SourceID)
		}
		parsed, err := ai.DecodeSnapshotDocument(bytes.NewReader(row.Parsed))
		if err != nil {
			return err
		}
		staging := store.WithSnapshotStaging(binding.payload)
		service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
			Store: staging, Objects: objects, Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
		})
		if err != nil {
			return err
		}
		if operation == "stage" {
			if _, err := service.RegisterSnapshotSource(ctx, manifest.ToRegisterCommand(actor, manifest.FileMediaType, row.Original), parsed.RevisionID); err != nil {
				return fmt.Errorf("register %q: %w", manifest.SourceID, err)
			}
		}
		current, err := service.GetRevisionAdmin(ctx, actor, parsed.RevisionID)
		if err != nil {
			return err
		}
		if !matchesStoredSource(manifest, current) {
			return fmt.Errorf("registered source %q differs from the trusted registry", manifest.SourceID)
		}
		if operation == "stage" {
			if err := stageRevision(ctx, service, actor, current.Revision, parsed); err != nil {
				return fmt.Errorf("stage %q: %w", manifest.SourceID, err)
			}
		}
		storedHash := sha256.New()
		err = objects.ReadInto(ctx, current.Revision.ObjectKey, int64(len(row.Original)), storedHash)
		if err != nil {
			return fmt.Errorf("read back %q: %w", manifest.SourceID, err)
		}
		if !strings.EqualFold(hex.EncodeToString(storedHash.Sum(nil)), manifest.ContentSHA256) {
			return fmt.Errorf("stored original %q differs from the trusted digest", manifest.SourceID)
		}
		revisions = append(revisions, parsed.RevisionID)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(revisions) != len(bindings) {
		return errors.New("snapshot was truncated after verification")
	}
	if operation == "stage" {
		return store.StageKnowledgeSnapshot(ctx, meta, revisions)
	}
	return store.ActivateKnowledgeSnapshot(ctx, meta, actor)
}

func matchesStoredSource(manifest application.SourceManifest, current application.KnowledgeRevisionContext) bool {
	source := current.Source
	layer := manifest.KnowledgeLayer
	if layer == "" {
		layer = knowledge.LayerExactModel
	}
	registeredType, _, err := mime.ParseMediaType(current.Document.FileMediaType)
	declaredType, _, declaredErr := mime.ParseMediaType(manifest.FileMediaType)
	return err == nil && declaredErr == nil && registeredType == declaredType &&
		source.SourceID == manifest.SourceID && source.Revision == manifest.Revision &&
		strings.EqualFold(current.Revision.ContentSHA256, manifest.ContentSHA256) && source.CanonicalURL == manifest.CanonicalURL &&
		source.License == manifest.License && source.AllowedUse == manifest.AllowedUse &&
		source.ReviewStatus == manifest.ReviewStatus && source.Visibility == manifest.Visibility &&
		source.AllowExternalProcessing == manifest.AllowExternalProcessing && source.KnowledgeLayer == layer &&
		slices.Equal(source.ApplicableBrands, manifest.ApplicableBrands) &&
		slices.Equal(source.ApplicableModels, manifest.ApplicableModels) &&
		slices.Equal(source.ApplicableFirmwareFamilies, manifest.ApplicableFirmwareFamilies) &&
		slices.Equal(source.ApplicableFirmwareVersions, manifest.ApplicableFirmwareVersions) &&
		current.Document.DocumentType == manifest.DocumentType &&
		current.Document.Language == manifest.Language
}

func stageRevision(ctx context.Context, service *application.KnowledgeService, actor identity.User, revision knowledge.DocumentRevision, parsed knowledge.ParsedDocument) error {
	switch revision.Status {
	case knowledge.RevisionActive, knowledge.RevisionNeedsReview:
		return nil
	case knowledge.RevisionPending, knowledge.RevisionFailed:
		if err := service.StartRevision(ctx, actor, revision.ID); err != nil {
			return err
		}
	case knowledge.RevisionProcessing:
		// Resume a prior import that stopped before committing its index.
	default:
		return fmt.Errorf("cannot stage revision in status %s", revision.Status)
	}
	return service.CommitStagedSnapshotRevision(ctx, actor, revision.ID, parsed)
}

func newScanner(input io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4<<10), 128<<20)
	return scanner
}

func verify(input io.Reader, releaseSHA string) (map[string]binding, int, error) {
	scanner := newScanner(input)
	if !scanner.Scan() {
		return nil, 0, errors.New("snapshot header is missing")
	}
	var meta header
	if err := decode(scanner.Bytes(), &meta); err != nil {
		return nil, 0, fmt.Errorf("invalid snapshot header: %w", err)
	}
	if meta.SchemaVersion != "knowledge.snapshot.v1" || meta.RuntimeReleaseSHA256 != releaseSHA ||
		meta.ParserVersion != knowledge.DefaultDoclingParserVersion || meta.EmbeddingModel != ai.TextEmbeddingModel ||
		meta.EmbeddingModelVersion != ai.BGEM3Snapshot || meta.EmbeddingDimensions != 1024 || !meta.EmbeddingNormalized {
		return nil, 0, errors.New("snapshot parser, model or release binding does not match")
	}
	bindings := make(map[string]binding)
	chunks := 0
	for scanner.Scan() {
		sourceID, value, err := verifyDocument(scanner.Bytes(), meta)
		if err != nil {
			return nil, 0, fmt.Errorf("snapshot document %d: %w", len(bindings)+1, err)
		}
		if _, exists := bindings[sourceID]; exists {
			return nil, 0, errors.New("duplicate source in snapshot")
		}
		bindings[sourceID] = value
		chunks += len(value.chunks)
	}
	if err := scanner.Err(); err != nil {
		return nil, 0, err
	}
	if len(bindings) == 0 {
		return nil, 0, errors.New("snapshot must contain approved sources")
	}
	return bindings, chunks, nil
}

func verifyDocument(line []byte, meta header) (string, binding, error) {
	var row document
	if err := decode(line, &row); err != nil {
		return "", binding{}, err
	}
	manifest, err := application.ParseSourceManifest(row.Source)
	if err != nil || manifest.Visibility != knowledge.VisibilityPublic || manifest.ReviewStatus != knowledge.ReviewApproved ||
		len(row.Original) == 0 || len(row.Original) > 64<<20 || !strings.EqualFold(digest(row.Original), manifest.ContentSHA256) {
		return "", binding{}, errors.New("source is not approved and public or original hash differs")
	}
	parsed, err := ai.DecodeSnapshotDocument(bytes.NewReader(row.Parsed))
	if err != nil || !strings.EqualFold(parsed.ContentSHA256, manifest.ContentSHA256) || len(parsed.Chunks) > 512 || parsed.ParserVersion != meta.ParserVersion {
		return "", binding{}, errors.New("parsed document differs from the source")
	}
	if err := parsed.ValidateShape(); err != nil {
		return "", binding{}, fmt.Errorf("invalid parsed index: %w", err)
	}
	if len(parsed.Quality.Warnings) != 0 || (parsed.Quality.OCRConfidence != nil && *parsed.Quality.OCRConfidence < 0.80) {
		return "", binding{}, errors.New("snapshot source did not pass the parser quality gate")
	}
	identity := strings.Join([]string{"devicepilot:knowledge:snapshot", meta.ParserVersion, manifest.SourceID, manifest.Revision, strings.ToLower(manifest.ContentSHA256)}, "\x00")
	if parsed.RevisionID != uuid.NewSHA1(uuid.NameSpaceURL, []byte(identity)) {
		return "", binding{}, errors.New("snapshot revision ID differs from source identity")
	}
	value := binding{payload: digest(line), revision: manifest.Revision, source: strings.ToLower(manifest.ContentSHA256), chunks: make(map[string]string, len(parsed.Chunks))}
	for _, chunk := range parsed.Chunks {
		if chunk.ID != uuid.NewSHA1(parsed.RevisionID, []byte(fmt.Sprintf("%d:%s", chunk.ChunkIndex, chunk.ContentHash))) {
			return "", binding{}, errors.New("snapshot chunk ID differs from its content identity")
		}
		value.chunks[chunk.ID.String()] = chunk.ContentHash
	}
	for _, embedding := range parsed.Embeddings {
		if embedding.Model != meta.EmbeddingModel || embedding.ModelVersion != meta.EmbeddingModelVersion ||
			embedding.Dimensions != meta.EmbeddingDimensions || !embedding.Normalized {
			return "", binding{}, errors.New("vector and bundle model binding differ")
		}
		var normSquared float64
		for _, coordinate := range embedding.Vector {
			normSquared += float64(coordinate) * float64(coordinate)
		}
		if math.Abs(normSquared-1) > 0.001 {
			return "", binding{}, errors.New("snapshot vector is not unit-normalized")
		}
	}
	return manifest.SourceID, value, nil
}

func decode(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("trailing snapshot content")
	}
	return nil
}

func digest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
