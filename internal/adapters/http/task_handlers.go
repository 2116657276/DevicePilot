package httpadapter

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

func (s *Server) requireTaskAdmin(w http.ResponseWriter, r *http.Request) (*application.TaskService, identity.User, bool) {
	if s.tasks == nil {
		writeAppError(w, r, domain.ErrDependency)
		return nil, identity.User{}, false
	}
	actor := actorFromContext(r.Context())
	if actor.Role != identity.RoleAdmin {
		writeAppError(w, r, domain.ErrForbidden)
		return nil, identity.User{}, false
	}
	return s.tasks, actor, true
}

func (s *Server) listAdminTasks(w http.ResponseWriter, r *http.Request, params ListAdminTasksParams) {
	service, actor, ok := s.requireTaskAdmin(w, r)
	if !ok {
		return
	}
	query := application.TaskQuery{}
	if params.Kind != nil {
		query.Kind = string(*params.Kind)
	}
	if params.State != nil {
		query.State = string(*params.State)
	}
	if params.PageSize != nil {
		query.Limit = int64(*params.PageSize)
	}
	if params.BeforeId != nil {
		query.BeforeID = int64(*params.BeforeId)
	}
	page, err := service.List(r.Context(), actor, query)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := adminTaskListResponse{Items: make([]adminTaskResponse, 0, len(page.Items))}
	for _, item := range page.Items {
		response.Items = append(response.Items, adminTaskResponseFromApplication(item))
	}
	if page.NextBefore > 0 {
		response.NextCursor = strconv.FormatInt(page.NextBefore, 10)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getAdminTask(w http.ResponseWriter, r *http.Request, taskID TaskId) {
	service, actor, ok := s.requireTaskAdmin(w, r)
	if !ok {
		return
	}
	value, err := service.Get(r.Context(), actor, int64(taskID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, adminTaskResponseFromApplication(value))
}

func (s *Server) retryAdminTask(w http.ResponseWriter, r *http.Request, taskID TaskId, params RetryAdminTaskParams) {
	service, actor, ok := s.requireTaskAdmin(w, r)
	if !ok {
		return
	}
	key := strings.TrimSpace(string(params.IdempotencyKey))
	value, err := service.Retry(r.Context(), actor, int64(taskID), key)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, adminTaskResponseFromApplication(value))
}
