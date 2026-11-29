package agent

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

// This test is opt-in because it requires the local fixture AI and MCP
// services. It exercises the same Go adapter used by the API, without
// persisting prompts, responses, tokens, or model output.
func TestR7LiveFixtureAgentAdapter(t *testing.T) {
	if os.Getenv("R7_AGENT_LIVE_TEST") != "1" {
		t.Skip("set R7_AGENT_LIVE_TEST=1 for the local cross-process check")
	}
	baseURL := os.Getenv("R7_AGENT_AI_SERVICE_URL")
	secret := os.Getenv("INTERNAL_SHARED_SECRET")
	sessionToken := os.Getenv("R7_AGENT_SESSION_TOKEN")
	deviceID, err := uuid.Parse(os.Getenv("R7_AGENT_DEVICE_ID"))
	if err != nil {
		t.Fatal("R7_AGENT_DEVICE_ID must be a UUID")
	}
	sessionID, err := uuid.Parse(os.Getenv("R7_AGENT_SESSION_ID"))
	if err != nil {
		t.Fatal("R7_AGENT_SESSION_ID must be a UUID")
	}
	actorID, err := uuid.Parse(os.Getenv("R7_AGENT_ACTOR_ID"))
	if err != nil {
		t.Fatal("R7_AGENT_ACTOR_ID must be a UUID")
	}
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: baseURL, SharedSecret: secret, Timeout: 35 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	value, err := runner.Run(context.Background(), application.AgentRunRequest{
		RunID: uuid.New(), Actor: identity.User{ID: actorID, Role: identity.RoleCustomer},
		Session:  diagnosis.Session{ID: sessionID, DeviceID: deviceID},
		Device:   device.Device{ID: deviceID, Brand: "Creality", Model: "CR-10"},
		Question: "CR-10 加热异常，先检查哪些与该型号相关的部件？",
		Deadline: time.Now().UTC().Add(30 * time.Second), SessionToken: sessionToken,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Result.Citations) == 0 || value.Result.ShouldEscalate {
		t.Fatalf("unexpected live fixture result: citations=%d handoff=%t", len(value.Result.Citations), value.Result.ShouldEscalate)
	}
}
