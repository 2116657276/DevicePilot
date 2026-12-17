package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type Config struct {
	AppEnv                         string
	HTTPAddr                       string
	PprofAddr                      string
	DatabaseURL                    string
	DatabaseMaxConns               int32
	DatabaseMinConns               int32
	DatabaseAutoMigrate            bool
	KnowledgeUploadMaxBytes        int64
	KnowledgeManifestMaxBytes      int64
	AttachmentMaxBytes             int64
	SessionTTL                     time.Duration
	LoginRateLimitPerMinute        int
	RegistrationRateLimitPerMinute int
	DiagnosticRateLimitPerMinute   int
	DiagnosticConcurrencyPerActor  int
	DiagnosticMaxConcurrent        int
	MCPMaxConcurrent               int
	MCPCallbackMaxConcurrent       int
	DraftTTL                       time.Duration
	AIServiceURL                   string
	KnowledgeOfflineOnly           bool
	InternalSharedSecret           string
	MinIOEndpoint                  string
	MinIOAccessKey                 string
	MinIOSecretKey                 string
	MinIOUseSSL                    bool
	MinIOBucket                    string
	MinIORegion                    string
	MinIOForcePathStyle            bool
	RiverMaxWorkers                int
	WorkerJobTimeout               time.Duration
	WorkerRescueStuckJobsAfter     time.Duration
	WorkerMaxAttempts              int
	WorkerActorID                  uuid.UUID
	ParserVersion                  string
	AgentEnabled                   bool
	PiAgentServiceURL              string
	AgentModel                     string
	MCPEnabled                     bool
	MCPAllowedOrigins              []string
	QualityReportsDir              string
	CapabilityManifestPath         string
	CapabilityDatasetPath          string
	CapabilitySourceRegistryPath   string
	CapabilityReleaseDatasetPath   string
	CapabilityRuntimeReleasePath   string
}

func Load() (Config, error) {
	knowledgeUploadMaxBytes, err := int64Env("KNOWLEDGE_UPLOAD_MAX_BYTES", 64<<20)
	if err != nil {
		return Config{}, err
	}
	knowledgeManifestMaxBytes, err := int64Env("KNOWLEDGE_JSON_MAX_BYTES", 1<<20)
	if err != nil {
		return Config{}, err
	}
	if knowledgeUploadMaxBytes <= 0 || knowledgeUploadMaxBytes > 64<<20 {
		return Config{}, fmt.Errorf("KNOWLEDGE_UPLOAD_MAX_BYTES must be between 1 and %d", 64<<20)
	}
	if knowledgeManifestMaxBytes <= 0 || knowledgeManifestMaxBytes > 1<<20 {
		return Config{}, fmt.Errorf("KNOWLEDGE_JSON_MAX_BYTES must be between 1 and %d", 1<<20)
	}
	attachmentMaxBytes, err := int64Env("ATTACHMENT_MAX_BYTES", 10<<20)
	if err != nil {
		return Config{}, err
	}
	if attachmentMaxBytes <= 0 || attachmentMaxBytes > 10<<20 {
		return Config{}, fmt.Errorf("ATTACHMENT_MAX_BYTES must be between 1 and %d", 10<<20)
	}
	maxConns, err := intEnv("DATABASE_MAX_CONNS", 10)
	if err != nil {
		return Config{}, err
	}
	minConns, err := intEnv("DATABASE_MIN_CONNS", 2)
	if err != nil {
		return Config{}, err
	}
	sessionHours, err := intEnv("SESSION_TTL_HOURS", 24)
	if err != nil {
		return Config{}, err
	}
	if maxConns <= 0 || minConns < 0 || minConns > maxConns || sessionHours <= 0 {
		return Config{}, fmt.Errorf("invalid database pool or session settings")
	}
	riverWorkers, err := intEnv("RIVER_MAX_WORKERS", 2)
	if err != nil {
		return Config{}, err
	}
	workerTimeoutSeconds, err := intEnv("WORKER_JOB_TIMEOUT_SECONDS", 600)
	if err != nil {
		return Config{}, err
	}
	defaultRescueSeconds := max(workerTimeoutSeconds+300, 900)
	workerRescueSeconds, err := intEnv("WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS", defaultRescueSeconds)
	if err != nil {
		return Config{}, err
	}
	workerMaxAttempts, err := intEnv("WORKER_MAX_ATTEMPTS", 8)
	if err != nil {
		return Config{}, err
	}
	if riverWorkers <= 0 || riverWorkers > 1000 || workerTimeoutSeconds <= 0 || workerRescueSeconds <= 0 || workerMaxAttempts <= 0 || workerMaxAttempts > 100 {
		return Config{}, fmt.Errorf("invalid worker settings")
	}
	loginRateLimit, err := intEnv("LOGIN_RATE_LIMIT_PER_MINUTE", 5)
	if err != nil {
		return Config{}, err
	}
	if loginRateLimit < 1 || loginRateLimit > 1000 {
		return Config{}, fmt.Errorf("invalid login rate limit")
	}
	registrationRateLimit, err := intEnv("REGISTRATION_RATE_LIMIT_PER_MINUTE", 5)
	if err != nil {
		return Config{}, err
	}
	diagnosticRateLimit, err := intEnv("DIAGNOSTIC_RATE_LIMIT_PER_MINUTE", 10)
	if err != nil {
		return Config{}, err
	}
	diagnosticConcurrency, err := intEnv("DIAGNOSTIC_CONCURRENCY_PER_ACTOR", 2)
	if err != nil {
		return Config{}, err
	}
	if registrationRateLimit < 1 || registrationRateLimit > 1000 || diagnosticRateLimit < 1 || diagnosticRateLimit > 1000 || diagnosticConcurrency < 1 || diagnosticConcurrency > 100 {
		return Config{}, fmt.Errorf("invalid registration or diagnostic resource limits")
	}
	diagnosticMaxConcurrent, err := intEnv("DIAGNOSTIC_MAX_CONCURRENT", 2)
	if err != nil {
		return Config{}, err
	}
	mcpMaxConcurrent, err := intEnv("MCP_MAX_CONCURRENT", 2)
	if err != nil {
		return Config{}, err
	}
	mcpCallbackMaxConcurrent, err := intEnv("MCP_CALLBACK_MAX_CONCURRENT", 2)
	if err != nil {
		return Config{}, err
	}
	for _, limit := range []int{diagnosticMaxConcurrent, mcpMaxConcurrent, mcpCallbackMaxConcurrent} {
		if limit < 1 || limit > 100 {
			return Config{}, fmt.Errorf("diagnostic and MCP concurrency limits must be between 1 and 100")
		}
	}
	databaseAutoMigrate, err := boolEnv("DATABASE_AUTO_MIGRATE", false)
	if err != nil {
		return Config{}, err
	}
	minIOUseSSL, err := boolEnv("MINIO_USE_SSL", false)
	if err != nil {
		return Config{}, err
	}
	minIOForcePathStyle, err := boolEnv("MINIO_FORCE_PATH_STYLE", false)
	if err != nil {
		return Config{}, err
	}
	agentEnabled, err := boolEnv("AGENT_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	mcpEnabled, err := boolEnv("MCP_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	knowledgeOfflineOnly, err := boolEnv("KNOWLEDGE_OFFLINE_ONLY", false)
	if err != nil {
		return Config{}, err
	}
	var workerActorID uuid.UUID
	if rawActorID := os.Getenv("WORKER_ACTOR_ID"); rawActorID != "" {
		workerActorID, err = uuid.Parse(rawActorID)
		if err != nil {
			return Config{}, fmt.Errorf("WORKER_ACTOR_ID: %w", err)
		}
	}
	return Config{
		AppEnv: os.Getenv("APP_ENV"), HTTPAddr: valueOr("HTTP_ADDR", "127.0.0.1:18080"), PprofAddr: strings.TrimSpace(os.Getenv("PPROF_ADDR")), DatabaseURL: os.Getenv("DATABASE_URL"),
		DatabaseMaxConns: int32(maxConns), DatabaseMinConns: int32(minConns), DatabaseAutoMigrate: databaseAutoMigrate, KnowledgeUploadMaxBytes: knowledgeUploadMaxBytes, KnowledgeManifestMaxBytes: knowledgeManifestMaxBytes, AttachmentMaxBytes: attachmentMaxBytes,
		SessionTTL: time.Duration(sessionHours) * time.Hour, LoginRateLimitPerMinute: loginRateLimit, RegistrationRateLimitPerMinute: registrationRateLimit, DiagnosticRateLimitPerMinute: diagnosticRateLimit, DiagnosticConcurrencyPerActor: diagnosticConcurrency, DraftTTL: 15 * time.Minute, AIServiceURL: os.Getenv("AI_SERVICE_URL"), KnowledgeOfflineOnly: knowledgeOfflineOnly,
		DiagnosticMaxConcurrent: diagnosticMaxConcurrent, MCPMaxConcurrent: mcpMaxConcurrent, MCPCallbackMaxConcurrent: mcpCallbackMaxConcurrent,
		InternalSharedSecret: os.Getenv("INTERNAL_SHARED_SECRET"), MinIOEndpoint: os.Getenv("MINIO_ENDPOINT"), MinIOAccessKey: os.Getenv("MINIO_ACCESS_KEY"), MinIOSecretKey: os.Getenv("MINIO_SECRET_KEY"), MinIOUseSSL: minIOUseSSL, MinIOBucket: valueOr("MINIO_BUCKET", "devicepilot"), MinIORegion: strings.TrimSpace(os.Getenv("MINIO_REGION")), MinIOForcePathStyle: minIOForcePathStyle,
		RiverMaxWorkers: riverWorkers, WorkerJobTimeout: time.Duration(workerTimeoutSeconds) * time.Second, WorkerRescueStuckJobsAfter: time.Duration(workerRescueSeconds) * time.Second, WorkerMaxAttempts: workerMaxAttempts,
		WorkerActorID: workerActorID, ParserVersion: valueOr("PARSER_VERSION", knowledge.DefaultDoclingParserVersion), AgentEnabled: agentEnabled, PiAgentServiceURL: os.Getenv("PI_AGENT_SERVICE_URL"), AgentModel: valueOr("DEEPSEEK_MODEL", valueOr("MODEL_NAME", "unknown")), MCPEnabled: mcpEnabled, MCPAllowedOrigins: csvEnv("MCP_ALLOWED_ORIGINS"), QualityReportsDir: valueOr("QUALITY_REPORTS_DIR", "eval/reports/generated"), CapabilityManifestPath: valueOr("CAPABILITY_MANIFEST_PATH", "data/capabilities/diagnostic-capabilities.v1.json"), CapabilityDatasetPath: valueOr("CAPABILITY_DATASET_PATH", "eval/multibrand/r10-open-firmware-v4-coverage-ops.json"), CapabilitySourceRegistryPath: valueOr("CAPABILITY_SOURCE_REGISTRY_PATH", "data/source-registry"), CapabilityReleaseDatasetPath: valueOr("CAPABILITY_RELEASE_DATASET_PATH", "eval/capability/capability-release-v1.json"), CapabilityRuntimeReleasePath: valueOr("CAPABILITY_RUNTIME_RELEASE_PATH", "data/capabilities/diagnostic-runtime-release.v1.json"),
	}, nil
}

func (c Config) ValidateForAPI() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.AppEnv == "production" && c.DatabaseAutoMigrate {
		return fmt.Errorf("DATABASE_AUTO_MIGRATE must be false in production")
	}
	if c.AgentEnabled {
		if strings.TrimSpace(c.InternalSharedSecret) == "" {
			return fmt.Errorf("INTERNAL_SHARED_SECRET is required when AGENT_ENABLED=true")
		}
		if isGeneratedSharedSecretPlaceholder(c.InternalSharedSecret) {
			return fmt.Errorf("INTERNAL_SHARED_SECRET must be generated before AGENT_ENABLED=true")
		}
		if !c.MCPEnabled {
			return fmt.Errorf("MCP_ENABLED must be true when AGENT_ENABLED=true")
		}
		if !isLocalHTTPServiceURL(c.PiAgentServiceURL) {
			return fmt.Errorf("PI_AGENT_SERVICE_URL must be a local HTTP service URL when AGENT_ENABLED=true")
		}
	}
	if (c.MCPEnabled || strings.TrimSpace(c.AIServiceURL) != "") && isGeneratedSharedSecretPlaceholder(c.InternalSharedSecret) {
		return fmt.Errorf("INTERNAL_SHARED_SECRET must be generated before enabling internal services")
	}
	if strings.TrimSpace(c.PprofAddr) != "" && !isLoopbackHostPort(c.PprofAddr) {
		return fmt.Errorf("PPROF_ADDR must bind to a loopback host (127.0.0.1, localhost, or ::1)")
	}
	return nil
}

func isGeneratedSharedSecretPlaceholder(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "generate-on-first-run")
}

func isLoopbackHostPort(raw string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil || host == "" || strings.TrimSpace(port) == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

func isLocalHTTPServiceURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

func (c Config) ValidateForWorker() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.RiverMaxWorkers <= 0 || c.WorkerJobTimeout <= 0 || c.WorkerRescueStuckJobsAfter <= 0 || c.WorkerMaxAttempts <= 0 {
		return fmt.Errorf("worker settings are invalid")
	}
	if c.WorkerRescueStuckJobsAfter < c.WorkerJobTimeout {
		return fmt.Errorf("WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS (%s) must be >= WORKER_JOB_TIMEOUT_SECONDS (%s)", c.WorkerRescueStuckJobsAfter, c.WorkerJobTimeout)
	}
	return nil
}

func intEnv(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return parsed, nil
}

func int64Env(name string, fallback int64) (int64, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return parsed, nil
}

func boolEnv(name string, fallback bool) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return parsed, nil
}

func valueOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func csvEnv(name string) []string {
	values := strings.Split(os.Getenv(name), ",")
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}
