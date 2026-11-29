package main

import (
	"testing"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform/config"
)

func TestBuildAgentRunnerUsesPiV3ProductionMetadata(t *testing.T) {
	runner, err := buildAgentRunner(config.Config{
		AgentEnabled:         true,
		PiAgentServiceURL:    "http://127.0.0.1:18110",
		InternalSharedSecret: "shared",
		AgentModel:           "deepseek-chat",
	})
	if err != nil {
		t.Fatal(err)
	}
	reporter, ok := runner.(application.AgentRuntimeReporter)
	if !ok {
		t.Fatalf("runner %T does not report runtime metadata", runner)
	}
	runtime, schemaVersion, orchestrationVersion := reporter.RuntimeMetadata()
	if runtime != "pi" || schemaVersion != "agent.result.v3" || orchestrationVersion != "pi-single.v2" {
		t.Fatalf("metadata = (%q, %q, %q)", runtime, schemaVersion, orchestrationVersion)
	}
}
