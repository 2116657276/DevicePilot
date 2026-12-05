// Package ablation implements the local Agent comparison. This package is not
// wired into the online API or runtime.
package ablation

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type activeTurnKey struct{}

type EvidenceRead struct {
	Candidates []uuid.UUID `json:"candidates"`
	Allowed    []uuid.UUID `json:"allowed"`
}

type activeTurn struct {
	mu     sync.Mutex
	open   bool
	token  string
	runID  uuid.UUID
	actor  identity.User
	policy *application.EvidencePolicy
	reads  []EvidenceRead
	wire   []string
	wireOK bool
}

type ScopeStore struct {
	application.KnowledgeStore
	mu                      sync.Mutex
	turns                   map[string]*activeTurn
	snapshot                map[uuid.UUID]Evidence
	enforceProductionPolicy bool
}

func NewScopeStore(store application.KnowledgeStore, snapshot map[uuid.UUID]Evidence) *ScopeStore {
	return &ScopeStore{KnowledgeStore: store, turns: make(map[string]*activeTurn), snapshot: snapshot}
}

func (s *ScopeStore) start(ctx context.Context, req application.AgentRunRequest) (context.Context, *activeTurn, func()) {
	turn := &activeTurn{
		open: true, wireOK: true, token: rand.Text(), runID: req.RunID, actor: req.Actor, policy: req.Evidence,
	}
	s.mu.Lock()
	s.turns[turn.token] = turn
	s.mu.Unlock()
	return context.WithValue(ctx, activeTurnKey{}, turn), turn, func() {
		turn.mu.Lock()
		turn.open = false
		turn.mu.Unlock()
		s.mu.Lock()
		delete(s.turns, turn.token)
		s.mu.Unlock()
	}
}

func (s *ScopeStore) Authenticate(ctx context.Context, token string) (identity.User, error) {
	turn, _ := ctx.Value(activeTurnKey{}).(*activeTurn)
	if turn == nil || turn.token != token {
		return identity.User{}, domain.ErrUnauthorized
	}
	turn.mu.Lock()
	defer turn.mu.Unlock()
	if !turn.open {
		return identity.User{}, domain.ErrUnauthorized
	}
	return turn.actor, nil
}

// BindMCP associates the server request with its authenticated evaluation
// turn. Buffering keeps late MCP responses from releasing evidence after close.
func (s *ScopeStore) BindMCP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.mu.Lock()
		turn := s.turns[token]
		s.mu.Unlock()
		if turn == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		response := httptest.NewRecorder()
		ctx := context.WithValue(r.Context(), activeTurnKey{}, turn)
		if s.enforceProductionPolicy && turn.policy != nil {
			ctx = application.WithKnowledgeEvidencePolicy(ctx, *turn.policy)
		}
		next.ServeHTTP(response, r.WithContext(ctx))
		turn.mu.Lock()
		defer turn.mu.Unlock()
		if !turn.open {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if response.Body.Len() > 0 && response.Code == http.StatusOK {
			ids, ok := outboundEvidence(response.Body.Bytes())
			for _, id := range ids {
				ok = ok && turn.allowed(id)
			}
			turn.wire = append(turn.wire, ids...)
			turn.wireOK = turn.wireOK && ok
			if !ok {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
		}
		for name, values := range response.Header() {
			w.Header()[name] = slices.Clone(values)
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(response.Body.Bytes())
	})
}

func (turn *activeTurn) allowed(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && slices.ContainsFunc(turn.reads, func(read EvidenceRead) bool {
		return slices.Contains(read.Allowed, id)
	})
}

// outboundEvidence observes the serialized, structured tool payload. Search items
// must carry the same chunk identities as the citation objects.
func outboundEvidence(body []byte) ([]string, bool) {
	type entry struct {
		Chunk string `json:"chunk_id"`
	}
	type response struct {
		Result struct {
			Structured struct {
				Items     []entry `json:"items"`
				Citations []entry `json:"citations"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	var messages []response
	if len(body) == 0 {
		return nil, false
	}
	if body[0] == '{' {
		var single response
		if json.Unmarshal(body, &single) != nil {
			return nil, false
		}
		messages = []response{single}
	} else if json.Unmarshal(body, &messages) != nil {
		return nil, false
	}
	var ids []string
	valid := true
	for _, message := range messages {
		payload := message.Result.Structured
		for _, cite := range payload.Citations {
			if cite.Chunk == "" {
				valid = false
			}
			ids = append(ids, cite.Chunk)
		}
		for _, item := range payload.Items {
			if item.Chunk != "" && !slices.Contains(payload.Citations, item) {
				valid = false
				ids = append(ids, item.Chunk)
			}
		}
	}
	return ids, valid
}

func (s *ScopeStore) SearchKnowledge(ctx context.Context, actor identity.User, q knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	turn, _ := ctx.Value(activeTurnKey{}).(*activeTurn)
	if turn == nil || turn.runID == uuid.Nil || turn.actor.ID != actor.ID || turn.actor.Role != actor.Role ||
		turn.policy == nil || !q.ExternalEgressOnly {
		return nil, domain.ErrForbidden
	}
	turn.mu.Lock()
	open := turn.open
	turn.mu.Unlock()
	if !open {
		return nil, domain.ErrForbidden
	}
	hits, err := s.KnowledgeStore.SearchKnowledge(ctx, actor, q)
	if err != nil {
		return nil, err
	}
	out := make([]knowledge.SearchHit, 0, len(hits))
	var read EvidenceRead
	for _, hit := range hits {
		read.Candidates = append(read.Candidates, hit.ChunkID)
		if allowedHit(turn.policy, hit) && VerifyCitations([]diagnosis.Citation{citationForHit(hit)}, s.snapshot).Passed == 1 {
			out = append(out, hit)
			read.Allowed = append(read.Allowed, hit.ChunkID)
		}
	}
	turn.mu.Lock()
	defer turn.mu.Unlock()
	if !turn.open {
		return nil, domain.ErrForbidden
	}
	turn.reads = append(turn.reads, read)
	return out, nil
}

func allowedHit(policy *application.EvidencePolicy, hit knowledge.SearchHit) bool {
	return policy.AllowsKnowledgeHit(hit)
}

func containsFold(values []string, target string) bool {
	return target != "" && slices.ContainsFunc(values, func(v string) bool {
		return strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(target))
	})
}

func citationForHit(hit knowledge.SearchHit) diagnosis.Citation {
	return diagnosis.Citation{
		DocumentID: hit.DocumentID, RevisionID: hit.RevisionID, SourceID: hit.SourceID, ChunkID: hit.ChunkID.String(),
		Revision: hit.SourceRevision, ContentHash: hit.ContentHash, Title: hit.Title, Section: hit.Section,
		Page: hit.Page, SourceURL: hit.SourceURL, Excerpt: hit.Excerpt, KnowledgeLayer: string(hit.KnowledgeLayer),
		FirmwareFamilies: slices.Clone(hit.ApplicableFirmwareFamilies), FirmwareVersions: slices.Clone(hit.ApplicableFirmwareVersions),
	}
}
