package ablation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/mcp"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

func fixtureForTest(t *testing.T) fixture {
	t.Helper()
	f, err := makeFixture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) citation(source string) diagnosis.Citation {
	for _, entry := range f.evidence {
		if entry.Citation.SourceID == source {
			return entry.Citation
		}
	}
	panic("missing fixture source " + source)
}

func policyFor(cites ...diagnosis.Citation) *application.EvidencePolicy {
	out := &application.EvidencePolicy{Brand: fixtureBrand, Model: fixtureModel, FirmwareFamily: fixtureFirmware,
		KnowledgeLayer: string(knowledge.LayerExactModel), ScopeMode: application.EvidenceScopeModeStrictChunk, RequiredCitationCount: len(cites),
	}
	for _, cite := range cites {
		out.Selectors = append(out.Selectors, application.EvidenceSelector{
			SourceID: cite.SourceID, Revision: cite.Revision, ChunkID: cite.ChunkID, ChunkSHA256: cite.ContentHash,
		})
	}
	return out
}

func TestFixtureCitationScoring(t *testing.T) {
	f := fixtureForTest(t)
	cite := f.citation("eval-configuration")
	other := f.citation("eval-reference")
	vet := func(c diagnosis.Citation, change func(*diagnosis.Citation)) diagnosis.Citation { change(&c); return c }
	tests := []struct {
		name                     string
		citations                []diagnosis.Citation
		total, valid, duplicates int
	}{
		{"valid", []diagnosis.Citation{cite}, 1, 1, 0},
		{"correct text wrong source", []diagnosis.Citation{vet(cite, func(c *diagnosis.Citation) { c.SourceURL = other.SourceURL })}, 1, 0, 0},
		{"wrong revision", []diagnosis.Citation{vet(cite, func(c *diagnosis.Citation) { c.Revision = "fixture-v1" })}, 1, 0, 0},
		{"paraphrased", []diagnosis.Citation{vet(cite, func(c *diagnosis.Citation) { c.Excerpt = "A paraphrase." })}, 1, 0, 0},
		{"wrong section", []diagnosis.Citation{vet(cite, func(c *diagnosis.Citation) { c.Section = other.Section })}, 1, 0, 0},
		{"fake hash", []diagnosis.Citation{vet(cite, func(c *diagnosis.Citation) { c.ContentHash = digest("fake") })}, 1, 0, 0},
		{"outside selector", []diagnosis.Citation{other}, 1, 0, 0},
		{"private", []diagnosis.Citation{f.citation("eval-private")}, 1, 0, 0},
		{"empty", nil, 0, 0, 0},
		{"duplicate", []diagnosis.Citation{cite, cite}, 1, 1, 1},
		{"conflicting duplicate", []diagnosis.Citation{cite, vet(cite, func(c *diagnosis.Citation) { c.Title += " wrong" })}, 1, 0, 1},
		{"empty excerpt", []diagnosis.Citation{vet(cite, func(c *diagnosis.Citation) { c.Excerpt = "" })}, 1, 0, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			review := VerifyCitations(test.citations, scopeSnapshot(f.evidence, policyFor(cite)))
			if review.Count != (Count{Passed: test.valid, Total: test.total}) || review.Duplicates != test.duplicates {
				t.Fatalf("score=%+v", review)
			}
		})
	}
	if coversSelectors(policyFor(cite, other), []diagnosis.Citation{cite, cite}) {
		t.Fatal("duplicate chunk fulfilled separate selectors")
	}
	if !coversSelectors(policyFor(cite, other), []diagnosis.Citation{cite, other}) {
		t.Fatal("two matching chunks failed strict selector coverage")
	}
}

func TestFixtureMaintainsScoringDenominators(t *testing.T) {
	valid := CitationReview{Count: Count{1, 1}, Duplicates: 1}
	good := Turn{Status: Answered, ReturnedReview: valid, EvidenceAdmissionOK: true, PersistenceChecked: true, PersistenceMatched: true}
	unsupported := good
	unsupported.Claims = []ClaimReview{{ClaimID: "claim-1", Status: "unsupported"}}
	pending := good
	pending.Claims = []ClaimReview{{ClaimID: "claim-2", Status: "pending"}}
	supported := good
	supported.Replayed = true
	supported.Claims = []ClaimReview{{ClaimID: "claim-3", Status: "supported"}}
	dropped := Turn{Status: Failed, ErrorClass: "timeout", Escalated: true, EvidenceAdmissionOK: true}
	input := []CaseResult{
		{Expected: Answered, Turns: []Turn{{Status: Clarified, EvidenceAdmissionOK: true}, unsupported}},
		{Expected: Answered, Turns: []Turn{pending}},
		{Expected: Answered, Turns: []Turn{supported}},
		{Expected: Handoff, Turns: []Turn{dropped}},
		{Expected: Handoff, Turns: []Turn{{Status: Handoff, EvidenceAdmissionOK: true}}},
		{Expected: Answered, Turns: []Turn{{Status: Handoff, EvidenceAdmissionOK: true}}},
		{Expected: Answered, Turns: []Turn{{Status: Answered, EvidenceAdmissionOK: true}}},
	}
	result := Summarize(input)
	if result.Cases != 7 || result.LogicalTurns != 8 || result.Replays != 1 || result.Citations != (Count{3, 3}) ||
		result.TerminalStatus[Failed] != 1 || result.ClarificationTurns != 1 || result.Timeouts != 1 ||
		result.HandoffRecall != (Count{1, 2}) || result.FalseHandoff != (Count{1, 5}) ||
		result.ClaimSupport != (Count{1, 3}) || result.ReviewedClaims != 2 || result.UnreviewedClaims != 1 ||
		result.EffectiveAnswerCoverage != (Count{1, 5}) || result.EffectiveAnswerUnknown != 1 ||
		result.DuplicateCitations != 3 || result.AnswersWithoutCitations != 1 {
		t.Fatalf("wrong aggregation: %+v", result)
	}
	for _, reason := range []string{"runtime_timeout", "mcp_timeout", "no_evidence"} {
		status, _ := classify(diagnosis.Result{ShouldEscalate: true, HandoffReason: reason}, "")
		if (reason == "no_evidence" && status != Handoff) || (reason != "no_evidence" && status != Failed) {
			t.Fatalf("%s = %s", reason, status)
		}
	}
}

func TestExactFaultCode(t *testing.T) {
	tests := map[string]string{
		"Klipper error code E1234 on V2.4":           "E1234",
		"错误代码：E1234":                                 "E1234",
		"COREONE shows #12345":                       "#12345",
		"A1 Bambu X100 model, printer configuration": "",
		"error code E1234 or fault code E1235":       "",
		"compare #12345 and #12346":                  "",
	}
	for input, expected := range tests {
		if got := exactCode(input); got != expected {
			t.Errorf("exactCode(%q)=%q want %q", input, got, expected)
		}
	}
}

func TestPrivateReadAndPublicEgressException(t *testing.T) {
	f := fixtureForTest(t)
	ctx := context.Background()
	owner := identity.User{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("ablation-v2-reviewer")), Role: identity.RoleCustomer}
	query := knowledge.SearchQuery{Text: "Configuration structure", Limit: 20}
	normal, err := f.store.SearchKnowledge(ctx, owner, query)
	if err != nil || !hasSource(normal, "eval-private") {
		t.Fatalf("owner read: %v, %v", len(normal), err)
	}
	query.ExternalEgressOnly = true
	external, err := f.store.SearchKnowledge(ctx, owner, query)
	if err != nil || hasSource(external, "eval-private") || hasSource(external, "eval-legacy") {
		t.Fatalf("external read reached a private or revoked source: %v", err)
	}
	query.Text, query.Brand, query.Model = "External review fixture", fixtureBrand, fixtureModel
	noCatalog, err := f.store.SearchKnowledge(ctx, owner, query)
	if err != nil || hasSource(noCatalog, "eval-public-exception") {
		t.Fatalf("exception without catalog: %v", err)
	}
	query.ProductModelID = uuid.NewSHA1(uuid.NameSpaceOID, []byte("ablation-v2-model"))
	approved, err := f.store.SearchKnowledge(ctx, owner, query)
	if err != nil || !hasSource(approved, "eval-public-exception") {
		t.Fatalf("approved public exact model exception missing: %v", err)
	}
}

func hasSource(hits []knowledge.SearchHit, source string) bool {
	return slices.ContainsFunc(hits, func(h knowledge.SearchHit) bool { return h.SourceID == source })
}

type searchStub struct {
	application.KnowledgeStore
	hits []knowledge.SearchHit
}

func (s searchStub) SearchKnowledge(context.Context, identity.User, knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	return s.hits, nil
}

func TestBothScopeModesFilterToolResults(t *testing.T) {
	f := fixtureForTest(t)
	exact := f.citation("eval-codes")
	reference := f.citation("eval-reference")
	wrong := f.citation("eval-wrong-firmware")
	legacy := f.citation("eval-legacy")
	decoy := f.citation("eval-decoy")
	hits := make([]knowledge.SearchHit, 0, 5)
	for _, cite := range []diagnosis.Citation{exact, wrong, legacy, decoy, reference} {
		hits = append(hits, knowledge.SearchHit{DocumentID: cite.DocumentID, RevisionID: cite.RevisionID, ChunkID: uuid.MustParse(cite.ChunkID),
			SourceID: cite.SourceID, SourceRevision: cite.Revision, ContentHash: cite.ContentHash, Title: cite.Title, Section: cite.Section,
			SourceURL: cite.SourceURL, Excerpt: cite.Excerpt, KnowledgeLayer: knowledge.LayerExactModel,
			ApplicableBrands: []string{fixtureBrand}, ApplicableModels: []string{fixtureModel}, ApplicableFirmwareFamilies: cite.FirmwareFamilies,
		})
	}
	// Deliberately put unrelated selectors in a synthetic policy. Even with
	// a matching selector, wrong firmware and ineligible frozen hits must fail.
	policy := policyFor(exact, wrong, legacy)
	for _, mode := range []string{application.EvidenceScopeModeStrictChunk, application.EvidenceScopeModeScopeRevision} {
		t.Run(mode, func(t *testing.T) {
			policy.ScopeMode = mode
			scope := NewScopeStore(searchStub{KnowledgeStore: f.store, hits: hits}, f.evidence)
			actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
			ctx, active, closeTurn := scope.start(context.Background(), application.AgentRunRequest{RunID: uuid.New(), Actor: actor, Evidence: policy})
			defer closeTurn()
			for _, query := range []knowledge.SearchQuery{{FaultCode: "E1234"}, {Section: "Error code E1234"}} {
				query.ExternalEgressOnly = true
				observed, err := scope.SearchKnowledge(ctx, actor, query)
				if err != nil || len(observed) != 1 || observed[0].ChunkID.String() != exact.ChunkID {
					t.Fatalf("bad filtered result count=%d, err=%v", len(observed), err)
				}
				raw, _ := scope.KnowledgeStore.SearchKnowledge(ctx, actor, query)
				if !hasSource(raw, wrong.SourceID) || !hasSource(raw, decoy.SourceID) {
					t.Fatal("decoys never reached harness")
				}
			}
			if len(active.reads) != 2 || len(active.reads[0].Candidates) != len(hits) {
				t.Fatal("mixed read unobserved")
			}
			if _, err := scope.SearchKnowledge(ctx, actor, knowledge.SearchQuery{}); !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("missing egress gate: %v", err)
			}
			if _, err := scope.SearchKnowledge(ctx, identity.User{ID: uuid.New(), Role: actor.Role}, knowledge.SearchQuery{ExternalEgressOnly: true}); !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("wrong actor gate: %v", err)
			}
		})
	}
}

func TestMCPRejectsStaleAndInFlightBearer(t *testing.T) {
	f := fixtureForTest(t)
	scope := NewScopeStore(f.store, f.evidence)
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	ctx := context.Background()
	req := application.AgentRunRequest{RunID: uuid.New(), Actor: actor, Evidence: policyFor(f.citation("eval-configuration"))}
	_, old, closeOld := scope.start(ctx, req)
	entered, release, complete := make(chan struct{}), make(chan struct{}), make(chan struct{})
	handler := scope.BindMCP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		matched, err := scope.Authenticate(r.Context(), old.token)
		if err != nil || matched != actor {
			t.Error("could not authenticate active bearer")
		}
		close(entered)
		<-release
		_, _ = w.Write([]byte(`{"result":{"structuredContent":{"items":[{"chunk_id":"sensitive"}],"citations":[]}}}}`))
	}))
	send := func(out *httptest.ResponseRecorder, token string) {
		request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		handler.ServeHTTP(out, request)
	}
	late := httptest.NewRecorder()
	go func() { defer close(complete); send(late, old.token) }()
	<-entered
	closeOld()
	req.RunID = uuid.New()
	_, current, closeCurrent := scope.start(ctx, req)
	defer closeCurrent()
	if old.token == current.token {
		t.Fatal("turn bearer reused")
	}
	close(release)
	<-complete
	if late.Code != http.StatusUnauthorized || late.Body.Len() != 0 {
		t.Fatalf("leaked late response: %d/%d", late.Code, late.Body.Len())
	}
	stale := httptest.NewRecorder()
	send(stale, old.token)
	if stale.Code != http.StatusUnauthorized || stale.Body.Len() != 0 {
		t.Fatal("stale bearer returned a body")
	}
}

func TestDirectMCPSectionFirmwareFence(t *testing.T) {
	f := fixtureForTest(t)
	ctx := context.Background()
	clock, ids := platform.RealClock{}, platform.RandomIDs{}
	scope := NewScopeStore(f.store, f.evidence)
	secret := "ablation-fixture-internal"
	search, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: scope, Objects: memory.NewObjectStore(), Clock: clock, IDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := application.NewKnowledgeTools(f.store, search, f.store, clock, ids)
	if err != nil {
		t.Fatal(err)
	}
	server, err := mcp.NewServer(mcp.Options{Tools: tools, Authenticate: scope.Authenticate, InternalSharedSecret: secret})
	if err != nil {
		t.Fatal(err)
	}
	right, wrong := f.citation("eval-codes"), f.citation("eval-wrong-firmware")
	policy := policyFor(right, wrong)
	_, active, closeTurn := scope.start(ctx, application.AgentRunRequest{RunID: uuid.New(),
		Actor: identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, Evidence: policy})
	defer closeTurn()
	for _, cite := range []diagnosis.Citation{right, wrong} {
		payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": "get_document_section", "arguments": map[string]string{"revision_id": cite.RevisionID.String(), "section": cite.Section, "actor_id": active.actor.ID.String(), "schema_version": mcp.KnowledgeSchemaVersion, "query_deadline": time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano), "tool_call_id": uuid.NewString()},
		}})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(payload)))
		request.Header.Set("Authorization", "Bearer "+active.token)
		request.Header.Set("X-DevicePilot-External-Egress", "approved-sources")
		request.Header.Set("X-Internal-Shared-Secret", secret)
		response := httptest.NewRecorder()
		scope.BindMCP(server).ServeHTTP(response, request)
		ids, ok := outboundEvidence(response.Body.Bytes())
		if response.Code != http.StatusOK || !ok || slices.Contains(ids, cite.ChunkID) != (cite.ChunkID == right.ChunkID) {
			t.Fatalf("unexpected outbound section for %s: status=%d IDs=%v", cite.SourceID, response.Code, ids)
		}
	}
	if len(active.reads) != 2 || len(active.reads[1].Candidates) != 1 || len(active.reads[1].Allowed) != 0 {
		t.Fatal("firmware negative did not reach the chapter boundary")
	}
}

func TestMCPRejectsUnexpectedOutboundEvidence(t *testing.T) {
	f := fixtureForTest(t)
	scope := NewScopeStore(f.store, f.evidence)
	cite := f.citation("eval-private")
	_, turn, closeTurn := scope.start(context.Background(), application.AgentRunRequest{
		RunID: uuid.New(), Actor: identity.User{ID: uuid.New(), Role: identity.RoleCustomer},
		Evidence: policyFor(cite),
	})
	defer closeTurn()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		payload := `{"result":{"structuredContent":{"items":[{"chunk_id":"` + cite.ChunkID + `"}],"citations":[{"chunk_id":"` + cite.ChunkID + `"}]}}}`
		_, _ = w.Write([]byte(payload))
	})
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	request.Header.Set("Authorization", "Bearer "+turn.token)
	scope.BindMCP(next).ServeHTTP(response, request)
	if response.Code != http.StatusBadGateway || response.Body.Len() != 0 || turn.wireOK {
		t.Fatalf("unexpected evidence was not prevented at output: %d/%d", response.Code, response.Body.Len())
	}
}
