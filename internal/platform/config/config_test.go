package config

import (
	"testing"
	"time"
)

func TestLoadUsesR2LocalHTTPDefaults(t *testing.T) {
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("AI_SERVICE_URL", "")
	t.Setenv("MCP_ENABLED", "")
	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.HTTPAddr != "127.0.0.1:18080" {
		t.Fatalf("HTTPAddr = %q, want 127.0.0.1:18080", config.HTTPAddr)
	}
	if config.AIServiceURL != "" {
		t.Fatalf("AIServiceURL = %q, want empty when not explicitly configured", config.AIServiceURL)
	}
	if config.MCPEnabled {
		t.Fatal("MCPEnabled defaulted to true")
	}
	if config.LoginRateLimitPerMinute != 5 {
		t.Fatalf("LoginRateLimitPerMinute = %d, want 5", config.LoginRateLimitPerMinute)
	}
	if config.RegistrationRateLimitPerMinute != 5 {
		t.Fatalf("RegistrationRateLimitPerMinute = %d, want 5", config.RegistrationRateLimitPerMinute)
	}
	if config.DiagnosticRateLimitPerMinute != 10 {
		t.Fatalf("DiagnosticRateLimitPerMinute = %d, want 10", config.DiagnosticRateLimitPerMinute)
	}
	if config.DiagnosticConcurrencyPerActor != 2 {
		t.Fatalf("DiagnosticConcurrencyPerActor = %d, want 2", config.DiagnosticConcurrencyPerActor)
	}
	if config.KnowledgeUploadMaxBytes != 64<<20 {
		t.Fatalf("KnowledgeUploadMaxBytes = %d, want 64 MiB", config.KnowledgeUploadMaxBytes)
	}
	if config.KnowledgeManifestMaxBytes != 1<<20 {
		t.Fatalf("KnowledgeManifestMaxBytes = %d, want 1 MiB", config.KnowledgeManifestMaxBytes)
	}
	if config.AttachmentMaxBytes != 10<<20 {
		t.Fatalf("AttachmentMaxBytes = %d, want 10 MiB", config.AttachmentMaxBytes)
	}
	if config.QualityReportsDir != "eval/reports/generated" {
		t.Fatalf("QualityReportsDir = %q, want eval/reports/generated", config.QualityReportsDir)
	}
	if config.CapabilityManifestPath != "data/capabilities/diagnostic-capabilities.v1.json" {
		t.Fatalf("CapabilityManifestPath = %q, want default manifest path", config.CapabilityManifestPath)
	}
	if config.CapabilityDatasetPath != "eval/multibrand/r10-open-firmware-v4-coverage-ops.json" {
		t.Fatalf("CapabilityDatasetPath = %q, want frozen R10 dataset path", config.CapabilityDatasetPath)
	}
	if config.CapabilitySourceRegistryPath != "data/source-registry" {
		t.Fatalf("CapabilitySourceRegistryPath = %q, want source registry path", config.CapabilitySourceRegistryPath)
	}
	if config.CapabilityReleaseDatasetPath != "eval/capability/capability-release-v1.json" {
		t.Fatalf("CapabilityReleaseDatasetPath = %q, want default release dataset path", config.CapabilityReleaseDatasetPath)
	}
	if config.CapabilityRuntimeReleasePath != "data/capabilities/diagnostic-runtime-release.v1.json" {
		t.Fatalf("CapabilityRuntimeReleasePath = %q, want default runtime release path", config.CapabilityRuntimeReleasePath)
	}
}

func TestLoadReadsPiAgentServiceURL(t *testing.T) {
	t.Setenv("PI_AGENT_SERVICE_URL", "http://127.0.0.1:18110")
	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.PiAgentServiceURL != "http://127.0.0.1:18110" {
		t.Fatalf("PiAgentServiceURL = %q", config.PiAgentServiceURL)
	}
}

func TestValidateForAPIRequiresLocalPiURLWhenAgentEnabled(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
	}{
		{name: "missing"},
		{name: "external host", baseURL: "http://agent.example.com:18110"},
		{name: "https", baseURL: "https://127.0.0.1:18110"},
		{name: "credentials", baseURL: "http://user:pass@127.0.0.1:18110"},
		{name: "query", baseURL: "http://127.0.0.1:18110?token=secret"},
		{name: "path", baseURL: "http://127.0.0.1:18110/internal/v2/agent/run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := Config{DatabaseURL: "postgres://local", AgentEnabled: true, MCPEnabled: true, InternalSharedSecret: "shared", PiAgentServiceURL: tt.baseURL}
			if err := config.ValidateForAPI(); err == nil {
				t.Fatalf("ValidateForAPI accepted Pi URL %q", tt.baseURL)
			}
		})
	}
}

func TestValidateForAPIAcceptsLoopbackPiURLWhenAgentEnabled(t *testing.T) {
	for _, baseURL := range []string{"http://127.0.0.1:18110", "http://localhost:18110", "http://[::1]:18110/"} {
		config := Config{DatabaseURL: "postgres://local", AgentEnabled: true, MCPEnabled: true, InternalSharedSecret: "shared", PiAgentServiceURL: baseURL}
		if err := config.ValidateForAPI(); err != nil {
			t.Fatalf("ValidateForAPI rejected Pi URL %q: %v", baseURL, err)
		}
	}
}

func TestValidateForAPIRejectsGeneratedSharedSecretPlaceholder(t *testing.T) {
	for _, config := range []Config{
		{DatabaseURL: "postgres://local", AgentEnabled: true, MCPEnabled: true, InternalSharedSecret: "generate-on-first-run", PiAgentServiceURL: "http://127.0.0.1:18110"},
		{DatabaseURL: "postgres://local", MCPEnabled: true, InternalSharedSecret: "generate-on-first-run"},
		{DatabaseURL: "postgres://local", AIServiceURL: "http://127.0.0.1:18090", InternalSharedSecret: "generate-on-first-run"},
	} {
		if err := config.ValidateForAPI(); err == nil {
			t.Fatalf("ValidateForAPI accepted generated secret placeholder: %#v", config)
		}
	}
}

func TestValidateForAPIAllowsMissingPiURLWhenAgentDisabled(t *testing.T) {
	config := Config{DatabaseURL: "postgres://local"}
	if err := config.ValidateForAPI(); err != nil {
		t.Fatalf("ValidateForAPI rejected disabled Agent config: %v", err)
	}
}

func TestLoadHonorsQualityReportsDirectory(t *testing.T) {
	t.Setenv("QUALITY_REPORTS_DIR", "/tmp/devicepilot-quality-reports")
	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.QualityReportsDir != "/tmp/devicepilot-quality-reports" {
		t.Fatalf("QualityReportsDir = %q", config.QualityReportsDir)
	}
}

func TestLoadHonorsLocalHTTPOverride(t *testing.T) {
	t.Setenv("HTTP_ADDR", ":19080")
	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.HTTPAddr != ":19080" {
		t.Fatalf("HTTPAddr = %q, want :19080", config.HTTPAddr)
	}
}

func TestLoadHonorsLoginRateLimit(t *testing.T) {
	t.Setenv("LOGIN_RATE_LIMIT_PER_MINUTE", "7")
	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.LoginRateLimitPerMinute != 7 {
		t.Fatalf("LoginRateLimitPerMinute = %d, want 7", config.LoginRateLimitPerMinute)
	}
}

func TestLoadValidatesKnowledgeUploadLimits(t *testing.T) {
	tests := []struct {
		name    string
		nameEnv string
		value   string
		wantErr bool
	}{
		{name: "custom file limit", nameEnv: "KNOWLEDGE_UPLOAD_MAX_BYTES", value: "1048576"},
		{name: "custom manifest limit", nameEnv: "KNOWLEDGE_JSON_MAX_BYTES", value: "1024"},
		{name: "file limit exceeds parser contract", nameEnv: "KNOWLEDGE_UPLOAD_MAX_BYTES", value: "67108865", wantErr: true},
		{name: "invalid file limit", nameEnv: "KNOWLEDGE_UPLOAD_MAX_BYTES", value: "not-a-number", wantErr: true},
		{name: "manifest limit exceeds contract", nameEnv: "KNOWLEDGE_JSON_MAX_BYTES", value: "1048577", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(test.nameEnv, test.value)
			_, err := Load()
			if test.wantErr && err == nil {
				t.Fatal("Load accepted an invalid knowledge resource limit")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("Load rejected a valid knowledge resource limit: %v", err)
			}
		})
	}
}

func TestLoadRejectsInvalidBooleanSettings(t *testing.T) {
	for _, name := range []string{"DATABASE_AUTO_MIGRATE", "MINIO_USE_SSL", "MINIO_FORCE_PATH_STYLE", "AGENT_ENABLED", "MCP_ENABLED"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "not-a-boolean")
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted invalid %s", name)
			}
		})
	}
}

func TestLoadReadsObjectStorageR2Settings(t *testing.T) {
	t.Setenv("MINIO_REGION", " auto ")
	t.Setenv("MINIO_FORCE_PATH_STYLE", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MinIORegion != "auto" || !cfg.MinIOForcePathStyle {
		t.Fatalf("got region=%q pathStyle=%v, want auto/true", cfg.MinIORegion, cfg.MinIOForcePathStyle)
	}
}

func TestLoadWorkerRescueStuckJobsAfterDefaultAndOverride(t *testing.T) {
	t.Setenv("WORKER_JOB_TIMEOUT_SECONDS", "")
	t.Setenv("WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorkerJobTimeout != 600*time.Second {
		t.Fatalf("WorkerJobTimeout = %s, want 10m", cfg.WorkerJobTimeout)
	}
	if cfg.WorkerRescueStuckJobsAfter != 900*time.Second {
		t.Fatalf("WorkerRescueStuckJobsAfter = %s, want 15m", cfg.WorkerRescueStuckJobsAfter)
	}

	t.Setenv("WORKER_JOB_TIMEOUT_SECONDS", "10")
	t.Setenv("WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS", "15")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorkerRescueStuckJobsAfter != 15*time.Second {
		t.Fatalf("WorkerRescueStuckJobsAfter = %s, want 15s", cfg.WorkerRescueStuckJobsAfter)
	}

	t.Setenv("WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS", "0")
	if _, err := Load(); err == nil {
		t.Fatal("Load accepted non-positive WORKER_RESCUE_STUCK_JOBS_AFTER_SECONDS")
	}
}

func TestValidateForWorkerRescueStuckJobsAfterConstraint(t *testing.T) {
	invalid := Config{
		DatabaseURL:                "postgres://local",
		RiverMaxWorkers:            4,
		WorkerJobTimeout:           10 * time.Second,
		WorkerRescueStuckJobsAfter: 9 * time.Second,
		WorkerMaxAttempts:          8,
	}
	if err := invalid.ValidateForWorker(); err == nil {
		t.Fatal("ValidateForWorker accepted WorkerRescueStuckJobsAfter < WorkerJobTimeout")
	}

	for _, rescue := range []time.Duration{10 * time.Second, 15 * time.Second} {
		valid := invalid
		valid.WorkerRescueStuckJobsAfter = rescue
		if err := valid.ValidateForWorker(); err != nil {
			t.Fatalf("ValidateForWorker rejected WorkerRescueStuckJobsAfter=%s >= JobTimeout=%s: %v", rescue, valid.WorkerJobTimeout, err)
		}
	}
}

func TestValidateForAPIPprofAddrLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"", "127.0.0.1:18060", "localhost:18060", "[::1]:18060"} {
		cfg := Config{DatabaseURL: "postgres://local", PprofAddr: addr}
		if err := cfg.ValidateForAPI(); err != nil {
			t.Fatalf("ValidateForAPI rejected valid PprofAddr %q: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:18060", ":18060", "192.168.1.10:18060", "example.com:18060", "127.0.0.1"} {
		cfg := Config{DatabaseURL: "postgres://local", PprofAddr: addr}
		if err := cfg.ValidateForAPI(); err == nil {
			t.Fatalf("ValidateForAPI accepted non-loopback or invalid PprofAddr %q", addr)
		}
	}
}
