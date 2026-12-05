package integration_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/platform"
)

func TestRealPrusaFaultCodeChunkScope(t *testing.T) {
	if os.Getenv("TEST_REAL_EXP3_RETRIEVAL") != "1" {
		t.Skip("requires the isolated registered Prusa corpus")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, requiredEnv(t, "TEST_DATABASE_URL"), 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	clock, ids := platform.RealClock{}, platform.RandomIDs{}
	search, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := application.NewKnowledgeTools(store, search, store, clock, ids)
	if err != nil {
		t.Fatal(err)
	}
	const revision = "commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73"
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	actor.Email, actor.DisplayName, actor.CreatedAt = actor.ID.String()+"@scope.example.test", "Scope test", clock.Now()
	if err := store.CreateUser(ctx, actor, "disabled-test-account", audit.Entry{
		ID: ids.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "user",
		ObjectID: actor.ID, Action: "scope_test", DataVersion: "scope-test-v1", CreatedAt: actor.CreatedAt,
	}); err != nil {
		t.Fatal(err)
	}
	ctx = application.WithKnowledgeEvidencePolicy(ctx, application.EvidencePolicy{
		Brand: "Prusa", Model: "COREONE", FirmwareFamily: "prusa_buddy", KnowledgeLayer: "exact_model",
		ScopeMode: application.EvidenceScopeModeScopeRevision,
		Selectors: []application.EvidenceSelector{{SourceID: "prusa-buddy-error-codes", Revision: revision}},
	})
	for _, tc := range []struct {
		code    string
		allowed bool
	}{{"XX108", false}, {"XX115", true}} {
		t.Run(tc.code, func(t *testing.T) {
			hits, err := tools.LookupFaultCodeExternal(ctx, actor, "Prusa", "COREONE", tc.code, revision, 10)
			if err != nil {
				t.Fatal(err)
			}
			if (len(hits) > 0) != tc.allowed {
				t.Fatalf("COREONE %s: got %d allowed hits, expected allowed=%v", tc.code, len(hits), tc.allowed)
			}
			t.Logf("COREONE %s: %d allowed hits", tc.code, len(hits))
		})
	}
}
