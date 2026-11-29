package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Config struct {
	AppEnv                         string
	HTTPAddr                       string
	DatabaseURL                    string
	DatabaseMaxConns               int32
	DatabaseMinConns               int32
	DatabaseAutoMigrate            bool
	SessionTTL                     time.Duration
	LoginRateLimitPerMinute        int
	RegistrationRateLimitPerMinute int
	DiagnosticRateLimitPerMinute   int
	DiagnosticConcurrencyPerActor  int
	DraftTTL                       time.Duration
	AIServiceURL                   string
	InternalSharedSecret           string
	MinIOEndpoint                  string
	MinIOAccessKey                 string
	MinIOSecretKey                 string
	MinIOUseSSL                    bool
	MinIOBucket                    string
	RiverMaxWorkers                int
	WorkerJobTimeout               time.Duration
	WorkerMaxAttempts              int
	WorkerActorID                  uuid.UUID
	ParserVersion                  string
	AgentEnabled                   bool
	AgentProvider                  string
	AgentModel                     string
	MCPEnabled                     bool
	MCPAllowedOrigins              []string
	QualityReportsDir              string
}

func Load() (Config, error) {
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
	riverWorkers, err := intEnv("RIVER_MAX_WORKERS", 4)
	if err != nil {
		return Config{}, err
	}
	workerTimeoutSeconds, err := intEnv("WORKER_JOB_TIMEOUT_SECONDS", 600)
	if err != nil {
		return Config{}, err
	}
	workerMaxAttempts, err := intEnv("WORKER_MAX_ATTEMPTS", 8)
	if err != nil {
		return Config{}, err
	}
	if riverWorkers <= 0 || riverWorkers > 1000 || workerTimeoutSeconds <= 0 || workerMaxAttempts <= 0 || workerMaxAttempts > 100 {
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
	var workerActorID uuid.UUID
	if rawActorID := os.Getenv("WORKER_ACTOR_ID"); rawActorID != "" {
		workerActorID, err = uuid.Parse(rawActorID)
		if err != nil {
			return Config{}, fmt.Errorf("WORKER_ACTOR_ID: %w", err)
		}
	}
	return Config{
		AppEnv: os.Getenv("APP_ENV"), HTTPAddr: valueOr("HTTP_ADDR", "127.0.0.1:18080"), DatabaseURL: os.Getenv("DATABASE_URL"),
		DatabaseMaxConns: int32(maxConns), DatabaseMinConns: int32(minConns), DatabaseAutoMigrate: boolEnv("DATABASE_AUTO_MIGRATE", false),
		SessionTTL: time.Duration(sessionHours) * time.Hour, LoginRateLimitPerMinute: loginRateLimit, RegistrationRateLimitPerMinute: registrationRateLimit, DiagnosticRateLimitPerMinute: diagnosticRateLimit, DiagnosticConcurrencyPerActor: diagnosticConcurrency, DraftTTL: 15 * time.Minute, AIServiceURL: os.Getenv("AI_SERVICE_URL"),
		InternalSharedSecret: os.Getenv("INTERNAL_SHARED_SECRET"), MinIOEndpoint: os.Getenv("MINIO_ENDPOINT"), MinIOAccessKey: os.Getenv("MINIO_ACCESS_KEY"), MinIOSecretKey: os.Getenv("MINIO_SECRET_KEY"), MinIOUseSSL: boolEnv("MINIO_USE_SSL", false), MinIOBucket: valueOr("MINIO_BUCKET", "devicecopilot"),
		RiverMaxWorkers: riverWorkers, WorkerJobTimeout: time.Duration(workerTimeoutSeconds) * time.Second, WorkerMaxAttempts: workerMaxAttempts,
		WorkerActorID: workerActorID, ParserVersion: valueOr("PARSER_VERSION", "docling-v1"), AgentEnabled: boolEnv("AGENT_ENABLED", false), AgentProvider: valueOr("AGENT_PROVIDER", "deepseek"), AgentModel: valueOr("DEEPSEEK_MODEL", valueOr("MODEL_NAME", "unknown")), MCPEnabled: boolEnv("MCP_ENABLED", false), MCPAllowedOrigins: csvEnv("MCP_ALLOWED_ORIGINS"), QualityReportsDir: valueOr("QUALITY_REPORTS_DIR", "eval/reports/generated"),
	}, nil
}

func (c Config) ValidateForAPI() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.AppEnv == "production" && c.DatabaseAutoMigrate {
		return fmt.Errorf("DATABASE_AUTO_MIGRATE must be false in production")
	}
	return nil
}

func (c Config) ValidateForWorker() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.RiverMaxWorkers <= 0 || c.WorkerJobTimeout <= 0 || c.WorkerMaxAttempts <= 0 {
		return fmt.Errorf("worker settings are invalid")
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

func boolEnv(name string, fallback bool) bool {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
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
