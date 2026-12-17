package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/2116657276/DevicePilot/internal/adapters/agent"
	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	httpadapter "github.com/2116657276/DevicePilot/internal/adapters/http"
	"github.com/2116657276/DevicePilot/internal/adapters/mcp"
	"github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	qualityreport "github.com/2116657276/DevicePilot/internal/adapters/qualityreport"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/platform"
	"github.com/2116657276/DevicePilot/internal/platform/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config", "error", err)
		os.Exit(1)
	}
	if err := cfg.ValidateForAPI(); err != nil {
		logger.Error("invalid api config", "error", err)
		os.Exit(1)
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		logger.Error("connect postgres", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	turns := &mcp.TurnRegistry{}
	agentRunner, err := buildAgentRunner(cfg)
	if err != nil {
		logger.Error("build agent runner", "error", err)
		os.Exit(1)
	}
	if cfg.AgentEnabled {
		agentRunner = turns.Wrap(agentRunner)
		logger.Info("diagnostic agent enabled", "runtime", "pi", "service", cfg.PiAgentServiceURL, "orchestration_version", "pi-single.v2")
	}
	capabilityManifest, err := capabilityadapter.LoadManifest(cfg.CapabilityManifestPath)
	if err != nil {
		logger.Error("load capability manifest", "path", cfg.CapabilityManifestPath, "error", err)
		os.Exit(1)
	}
	capabilityDataset, err := capabilityadapter.LoadR10Dataset(cfg.CapabilityDatasetPath)
	if err != nil {
		logger.Error("load capability dataset", "path", cfg.CapabilityDatasetPath, "error", err)
		os.Exit(1)
	}
	sourceRegistry, err := capabilityadapter.LoadSourceRegistryDir(cfg.CapabilitySourceRegistryPath)
	if err != nil {
		logger.Error("load capability source registry", "path", cfg.CapabilitySourceRegistryPath, "error", err)
		os.Exit(1)
	}
	if err := capabilityadapter.ValidateReleaseArtifacts(capabilityManifest, capabilityDataset, sourceRegistry); err != nil {
		logger.Error("validate capability release artifacts", "manifest", cfg.CapabilityManifestPath, "dataset", cfg.CapabilityDatasetPath, "source_registry", cfg.CapabilitySourceRegistryPath, "error", err)
		os.Exit(1)
	}
	releaseDataset, err := capabilityadapter.LoadCapabilityReleaseDataset(cfg.CapabilityReleaseDatasetPath)
	if err != nil {
		logger.Error("load capability release dataset", "path", cfg.CapabilityReleaseDatasetPath, "error", err)
		os.Exit(1)
	}
	runtimeRelease, releaseDigest, err := capabilityadapter.LoadRuntimeCapabilityReleaseWithDigest(cfg.CapabilityRuntimeReleasePath)
	if err != nil {
		logger.Error("load runtime capability release", "path", cfg.CapabilityRuntimeReleasePath, "error", err)
		os.Exit(1)
	}
	releaseReport, err := application.ValidatePublishedCapabilityRelease(runtimeRelease, capabilityManifest, releaseDataset)
	if err != nil {
		logger.Error("validate published capability release", "release", runtimeRelease.ReleaseID, "manifest", cfg.CapabilityManifestPath, "release_dataset", cfg.CapabilityReleaseDatasetPath, "runtime_release", cfg.CapabilityRuntimeReleasePath, "error", err)
		os.Exit(1)
	}
	activeSnapshot, err := store.PinKnowledgeSnapshot(ctx, releaseDigest)
	if err != nil {
		logger.Error("pin active knowledge snapshot", "error", err)
		os.Exit(1)
	}
	runtime := application.KnowledgeRuntimeProvenance{SnapshotStatus: "legacy", RetrievalMode: "text_only"}
	if strings.TrimSpace(cfg.AIServiceURL) != "" && strings.TrimSpace(cfg.InternalSharedSecret) != "" {
		runtime.RetrievalMode = "hybrid"
	}
	if activeSnapshot != nil {
		if activeSnapshot.ReleaseID != runtimeRelease.ReleaseID || activeSnapshot.ModelVersion != ai.BGEM3Snapshot {
			logger.Error("active snapshot release or model differs from the loaded runtime")
			os.Exit(1)
		}
		runtime.SnapshotStatus = "active"
		runtime.ActiveSnapshot = activeSnapshot.Digest
		runtime.EmbeddingVersion = activeSnapshot.ModelVersion
	}
	logger.Info("published capability release validated", "release", runtimeRelease.ReleaseID, "manifest", capabilityManifest.ManifestID, "dataset", capabilityManifest.DatasetVersion, "capabilities", len(capabilityManifest.Capabilities), "cases", releaseReport.CaseCount)
	releaseProvenance, err := application.NewCapabilityReleaseProvenanceService(capabilityManifest, runtimeRelease, releaseDataset, releaseReport, platform.RealClock{})
	if err != nil {
		logger.Error("build capability release provenance service", "error", err)
		os.Exit(1)
	}
	releaseProvenance.SetKnowledgeRuntime(runtime)
	app, err := application.NewService(application.ServiceOptions{
		Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{},
		Passwords: application.BcryptPasswordHasher{}, Agent: agentRunner, CapabilityManifest: &capabilityManifest, SessionTTL: cfg.SessionTTL, DraftTTL: cfg.DraftTTL,
	})
	if err != nil {
		logger.Error("build application", "error", err)
		os.Exit(1)
	}
	qualityReader, err := qualityreport.NewReader(cfg.QualityReportsDir)
	if err != nil {
		logger.Error("build quality report reader", "error", err)
		os.Exit(1)
	}
	qualityService, err := application.NewQualityReportService(qualityReader, platform.RealClock{})
	if err != nil {
		logger.Error("build quality report service", "error", err)
		os.Exit(1)
	}
	knowledgeService, attachmentService, knowledgeStore, knowledgeQueue, knowledgeErr := buildKnowledgeDependencies(ctx, cfg, store, app, runtime.EmbeddingVersion)
	if knowledgeErr != nil {
		logger.Warn("knowledge management disabled", "error", knowledgeErr)
	}
	if attachmentService != nil {
		app.SetAttachmentStore(knowledgeStore)
	}
	if knowledgeQueue != nil {
		defer knowledgeQueue.Stop(context.Background())
	}
	var knowledgeMCP http.Handler
	if cfg.MCPEnabled {
		if knowledgeService == nil || knowledgeStore == nil {
			logger.Error("MCP_ENABLED requires knowledge dependencies")
			os.Exit(1)
		}
		knowledgeMCP, err = buildKnowledgeMCP(cfg, knowledgeStore, app, knowledgeService, turns)
		if err != nil {
			logger.Error("build knowledge MCP", "error", err)
			os.Exit(1)
		}
		logger.Info("knowledge MCP enabled", "path", "/internal/mcp", "origins", cfg.MCPAllowedOrigins)
	}
	var taskService *application.TaskService
	if knowledgeQueue != nil {
		taskService, err = application.NewTaskService(knowledgeQueue)
		if err != nil {
			logger.Error("build task service", "error", err)
			os.Exit(1)
		}
	}
	handler, err := httpadapter.NewServerWithOptions(app, knowledgeService, logger, httpadapter.ServerOptions{DatabaseWaitSeconds: func() float64 { return store.Pool.Stat().EmptyAcquireWaitTime().Seconds() }, OldestParseWaitSeconds: store.OldestParseWaitSeconds, LoginRateLimitPerMinute: cfg.LoginRateLimitPerMinute, RegistrationRateLimitPerMinute: cfg.RegistrationRateLimitPerMinute, DiagnosticRateLimitPerMinute: cfg.DiagnosticRateLimitPerMinute, DiagnosticConcurrencyPerActor: cfg.DiagnosticConcurrencyPerActor, DiagnosticMaxConcurrent: cfg.DiagnosticMaxConcurrent, KnowledgeUploadMaxBytes: cfg.KnowledgeUploadMaxBytes, KnowledgeManifestMaxBytes: cfg.KnowledgeManifestMaxBytes, AttachmentMaxBytes: cfg.AttachmentMaxBytes, Attachments: attachmentService, Tasks: taskService, QualityReports: qualityService, CapabilityReleaseProvenance: releaseProvenance}, knowledgeMCP)
	if err != nil {
		logger.Error("build http server", "error", err)
		os.Exit(1)
	}
	server := &http.Server{Addr: cfg.HTTPAddr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
	var pprofServer *http.Server
	if cfg.PprofAddr != "" {
		pprofMux := http.NewServeMux()
		pprofMux.HandleFunc("/debug/pprof/", pprof.Index)
		pprofMux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		pprofMux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		pprofMux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		pprofMux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		pprofServer = &http.Server{Addr: cfg.PprofAddr, Handler: pprofMux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 120 * time.Second}
		go func() {
			logger.Info("pprof started", "addr", cfg.PprofAddr)
			if serveErr := pprofServer.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				logger.Error("pprof stopped unexpectedly", "error", serveErr)
			}
		}()
	}
	go func() {
		logger.Info("api started", "addr", cfg.HTTPAddr)
		if serveErr := server.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("api stopped unexpectedly", "error", serveErr)
			os.Exit(1)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if pprofServer != nil {
		if err := pprofServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("shutdown pprof", "error", err)
		}
	}
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown api", "error", err)
	}
}

func buildAgentRunner(cfg config.Config) (application.AgentRunner, error) {
	if !cfg.AgentEnabled {
		return agent.Unavailable{}, nil
	}
	return agent.NewPiHTTPRunner(agent.HTTPRunnerOptions{
		BaseURL: cfg.PiAgentServiceURL, SharedSecret: cfg.InternalSharedSecret,
		Provider: "pi", Model: cfg.AgentModel, Timeout: 30 * time.Second,
	})
}

func buildKnowledgeDependencies(ctx context.Context, cfg config.Config, store *postgres.Store, authorizer *application.Service, embeddingVersion string) (*application.KnowledgeService, *application.AttachmentService, *postgres.Store, *riveradapter.Client, error) {
	if strings.TrimSpace(cfg.MinIOEndpoint) == "" || strings.TrimSpace(cfg.MinIOAccessKey) == "" || strings.TrimSpace(cfg.MinIOSecretKey) == "" {
		return nil, nil, nil, nil, errors.New("MinIO configuration is missing")
	}
	objectStore, err := minio.NewWithOptions(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, minio.Options{
		Secure:    cfg.MinIOUseSSL,
		Region:    cfg.MinIORegion,
		PathStyle: cfg.MinIOForcePathStyle,
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}, AttachmentHandler: application.UnavailableAttachmentHandler{}, MaxWorkers: cfg.RiverMaxWorkers, JobTimeout: cfg.WorkerJobTimeout, RescueStuckJobsAfter: cfg.WorkerRescueStuckJobsAfter, MaxAttempts: cfg.WorkerMaxAttempts})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue).WithAttachmentTaskInserter(queue)
	var queryEmbedder application.QueryEmbedder
	if strings.TrimSpace(cfg.AIServiceURL) != "" && strings.TrimSpace(cfg.InternalSharedSecret) != "" {
		queryEmbedder, err = ai.NewQueryEmbedder(ai.QueryEmbedderOptions{BaseURL: cfg.AIServiceURL, SharedSecret: cfg.InternalSharedSecret, Timeout: 15 * time.Second, ExpectedModelVersion: embeddingVersion})
		if err != nil {
			return nil, nil, nil, queue, err
		}
	}
	knowledgeService, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: knowledgeStore, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, QueryEmbedder: queryEmbedder, OfflineOnly: cfg.KnowledgeOfflineOnly,
	})
	if err != nil {
		return nil, nil, nil, queue, err
	}
	attachmentService, err := application.NewAttachmentService(application.AttachmentServiceOptions{Store: knowledgeStore, Objects: objectStore, Authorizer: authorizer, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, MaxBytes: cfg.AttachmentMaxBytes})
	if err != nil {
		return nil, nil, nil, queue, err
	}
	return knowledgeService, attachmentService, knowledgeStore, queue, nil
}

func buildKnowledgeMCP(cfg config.Config, knowledgeStore *postgres.Store, app *application.Service, knowledgeService *application.KnowledgeService, turns *mcp.TurnRegistry) (http.Handler, error) {
	tools, err := application.NewKnowledgeTools(knowledgeStore, knowledgeService, knowledgeStore, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		return nil, err
	}
	return mcp.NewServer(mcp.Options{Tools: tools, Turns: turns, Authenticate: app.Authenticate, AllowedOrigins: cfg.MCPAllowedOrigins, ServerVersion: mcp.KnowledgeSchemaVersion, InternalSharedSecret: cfg.InternalSharedSecret, ActorConcurrencyPerActor: cfg.DiagnosticConcurrencyPerActor, MaxConcurrent: cfg.MCPMaxConcurrent, CallbackMaxConcurrent: cfg.MCPCallbackMaxConcurrent})
}
