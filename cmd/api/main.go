package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/agent"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/ai"
	httpadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/http"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/mcp"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/minio"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	qualityreport "github.com/zhoujianlin/DeviceCopilot/internal/adapters/qualityreport"
	riveradapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/river"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform/config"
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
	agentRunner := application.AgentRunner(agent.Unavailable{})
	if cfg.AgentEnabled {
		if strings.TrimSpace(cfg.AIServiceURL) == "" || strings.TrimSpace(cfg.InternalSharedSecret) == "" {
			logger.Error("agent is enabled but AI_SERVICE_URL or INTERNAL_SHARED_SECRET is missing")
			os.Exit(1)
		}
		agentRunner, err = agent.NewHTTPRunner(agent.HTTPRunnerOptions{BaseURL: cfg.AIServiceURL, SharedSecret: cfg.InternalSharedSecret, Provider: cfg.AgentProvider, Model: cfg.AgentModel, Timeout: 35 * time.Second})
		if err != nil {
			logger.Error("build agent runner", "error", err)
			os.Exit(1)
		}
		logger.Info("diagnostic agent enabled", "service", cfg.AIServiceURL)
	}
	app, err := application.NewService(application.ServiceOptions{
		Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{},
		Passwords: application.BcryptPasswordHasher{}, Agent: agentRunner, SessionTTL: cfg.SessionTTL, DraftTTL: cfg.DraftTTL,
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
	knowledgeService, knowledgeStore, knowledgeQueue, knowledgeErr := buildKnowledgeDependencies(ctx, cfg, store)
	if knowledgeErr != nil {
		logger.Warn("knowledge management disabled", "error", knowledgeErr)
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
		knowledgeMCP, err = buildKnowledgeMCP(cfg, knowledgeStore, app, knowledgeService)
		if err != nil {
			logger.Error("build knowledge MCP", "error", err)
			os.Exit(1)
		}
		logger.Info("knowledge MCP enabled", "path", "/internal/mcp", "origins", cfg.MCPAllowedOrigins)
	}
	handler, err := httpadapter.NewServerWithOptions(app, knowledgeService, logger, httpadapter.ServerOptions{LoginRateLimitPerMinute: cfg.LoginRateLimitPerMinute, RegistrationRateLimitPerMinute: cfg.RegistrationRateLimitPerMinute, DiagnosticRateLimitPerMinute: cfg.DiagnosticRateLimitPerMinute, DiagnosticConcurrencyPerActor: cfg.DiagnosticConcurrencyPerActor, QualityReports: qualityService}, knowledgeMCP)
	if err != nil {
		logger.Error("build http server", "error", err)
		os.Exit(1)
	}
	server := &http.Server{Addr: cfg.HTTPAddr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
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
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown api", "error", err)
	}
}

func buildKnowledgeDependencies(ctx context.Context, cfg config.Config, store *postgres.Store) (*application.KnowledgeService, *postgres.Store, *riveradapter.Client, error) {
	if strings.TrimSpace(cfg.MinIOEndpoint) == "" || strings.TrimSpace(cfg.MinIOAccessKey) == "" || strings.TrimSpace(cfg.MinIOSecretKey) == "" {
		return nil, nil, nil, errors.New("MinIO configuration is missing")
	}
	objectStore, err := minio.New(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, cfg.MinIOUseSSL)
	if err != nil {
		return nil, nil, nil, err
	}
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}, MaxWorkers: cfg.RiverMaxWorkers, JobTimeout: cfg.WorkerJobTimeout, MaxAttempts: cfg.WorkerMaxAttempts})
	if err != nil {
		return nil, nil, nil, err
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	var queryEmbedder application.QueryEmbedder
	if strings.TrimSpace(cfg.AIServiceURL) != "" && strings.TrimSpace(cfg.InternalSharedSecret) != "" {
		queryEmbedder, err = ai.NewQueryEmbedder(ai.QueryEmbedderOptions{BaseURL: cfg.AIServiceURL, SharedSecret: cfg.InternalSharedSecret, Timeout: 15 * time.Second})
		if err != nil {
			return nil, nil, queue, err
		}
	}
	knowledgeService, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: knowledgeStore, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, QueryEmbedder: queryEmbedder,
	})
	if err != nil {
		return nil, nil, queue, err
	}
	return knowledgeService, knowledgeStore, queue, nil
}

func buildKnowledgeMCP(cfg config.Config, knowledgeStore *postgres.Store, app *application.Service, knowledgeService *application.KnowledgeService) (http.Handler, error) {
	tools, err := application.NewKnowledgeTools(knowledgeStore, knowledgeService, knowledgeStore, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		return nil, err
	}
	return mcp.NewServer(mcp.Options{Tools: tools, Authenticate: app.Authenticate, AllowedOrigins: cfg.MCPAllowedOrigins, ServerVersion: mcp.KnowledgeSchemaVersion, InternalSharedSecret: cfg.InternalSharedSecret, ActorConcurrencyPerActor: cfg.DiagnosticConcurrencyPerActor})
}
