package httpadapter

import (
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func (s *Server) requireKnowledgeAdmin(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	if s.knowledge == nil {
		writeAppError(w, r, domain.ErrDependency)
		return identity.User{}, false
	}
	actor := actorFromContext(r.Context())
	if actor.Role != identity.RoleAdmin {
		writeAppError(w, r, domain.ErrForbidden)
		return identity.User{}, false
	}
	return actor, true
}

func (s *Server) getKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	value, err := s.knowledge.GetRevisionAdmin(r.Context(), actor, uuid.UUID(revisionID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, knowledgeRevisionResponseFromContext(value))
}

func (s *Server) retryKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId, params RetryKnowledgeRevisionParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	value, err := s.knowledge.RetryRevision(r.Context(), actor, uuid.UUID(revisionID), params.IdempotencyKey)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, knowledgeRevisionResponseFromContext(value))
}

func (s *Server) revokeKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId, params RevokeKnowledgeRevisionParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	value, err := s.knowledge.RevokeRevisionIdempotent(r.Context(), actor, uuid.UUID(revisionID), params.IdempotencyKey)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, knowledgeRevisionResponseFromContext(value))
}

func (s *Server) listKnowledgeSources(w http.ResponseWriter, r *http.Request, params ListKnowledgeSourcesParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	limit := int64(20)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	var status *knowledge.ReviewStatus
	if params.ReviewStatus != nil {
		value := knowledge.ReviewStatus(*params.ReviewStatus)
		status = &value
	}
	cursor, err := decodeKnowledgeCursor(pointerString(params.Cursor))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	page, err := s.knowledge.ListSources(r.Context(), actor, application.KnowledgeSourceListQuery{ReviewStatus: status, After: cursor, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	items := make([]knowledgeSourceResponse, 0, len(page.Items))
	for _, value := range page.Items {
		items = append(items, knowledgeSourceResponseFromContext(value, nil))
	}
	response := knowledgeSourceListResponse{Items: items}
	if page.NextCursor != nil {
		response.NextCursor = encodeKnowledgeCursor(*page.NextCursor)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getKnowledgeSource(w http.ResponseWriter, r *http.Request, sourceID SourceId) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	values, err := s.knowledge.GetSource(r.Context(), actor, string(sourceID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := knowledgeSourceResponseFromContext(values[0], values)
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getQualityOverview(w http.ResponseWriter, r *http.Request) {
	if s.quality == nil {
		writeAppError(w, r, domain.ErrDependency)
		return
	}
	value, err := s.quality.GetOverview(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, qualityOverviewResponseFromApplication(value))
}

func (s *Server) createKnowledgeSource(w http.ResponseWriter, r *http.Request, params CreateKnowledgeSourceParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	if len(strings.TrimSpace(params.IdempotencyKey)) < 16 || len(strings.TrimSpace(params.IdempotencyKey)) > 128 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	const maxKnowledgeUpload = int64(100 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, maxKnowledgeUpload+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "too large") {
			writeProblem(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "知识原始文件超过 100 MiB 限制")
		} else {
			writeAppError(w, r, domain.ErrValidation)
		}
		return
	}
	manifest, err := parseKnowledgeManifest(r.FormValue("manifest"))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxKnowledgeUpload+1))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	if int64(len(content)) > maxKnowledgeUpload {
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "知识原始文件超过 100 MiB 限制")
		return
	}
	if !allowedKnowledgeMediaType(manifest.FileMediaType) {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	command := knowledgeRegisterCommandFromManifest(actor, manifest, content, params.IdempotencyKey)
	registered, err := s.knowledge.RegisterSource(r.Context(), command)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, knowledgeRevisionResponseFromContext(application.KnowledgeRevisionContext{Source: registered.Source, Document: registered.Document, Revision: registered.Revision}))
}
