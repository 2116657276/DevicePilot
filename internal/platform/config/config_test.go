package config

import "testing"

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
	if config.QualityReportsDir != "eval/reports/generated" {
		t.Fatalf("QualityReportsDir = %q, want eval/reports/generated", config.QualityReportsDir)
	}
}

func TestLoadHonorsQualityReportsDirectory(t *testing.T) {
	t.Setenv("QUALITY_REPORTS_DIR", "/tmp/devicecopilot-quality-reports")
	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.QualityReportsDir != "/tmp/devicecopilot-quality-reports" {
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
