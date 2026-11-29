package httpadapter

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

const (
	workOrderRealtimePollInterval = 250 * time.Millisecond
	workOrderRealtimeHeartbeat    = 10 * time.Second
	workOrderRealtimeMaxDuration  = 30 * time.Second
)

func (s *Server) listWorkOrders(w http.ResponseWriter, r *http.Request, params ListWorkOrdersParams) {
	sortMode := application.WorkOrderSortRecent
	if params.Sort != nil {
		sortMode = application.WorkOrderSort(*params.Sort)
	}
	cursor, err := decodeWorkOrderCursor(pointerString(params.Cursor), sortMode)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	var after *application.WorkOrderCursor
	if cursor != nil {
		after = cursor
	}
	limit := int64(0)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	query := application.WorkOrderListQuery{After: after, Limit: limit, Sort: sortMode}
	if params.Queue != nil {
		query.Queue = application.WorkOrderQueue(*params.Queue)
	}
	if params.Status != nil {
		query.Status = workorder.Status(*params.Status)
	}
	if params.Priority != nil {
		query.Priority = workorder.Priority(*params.Priority)
	}
	if params.AssigneeId != nil {
		assigneeID := uuid.UUID(*params.AssigneeId)
		query.AssigneeID = &assigneeID
	}
	page, err := s.app.ListWorkOrdersPage(r.Context(), actorFromContext(r.Context()), query)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := workOrderListResponse{Items: make([]workOrderResponse, 0, len(page.Items)), Summary: workOrderQueueSummaryResponse{Total: page.Summary.Total, Active: page.Summary.Active, Urgent: page.Summary.Urgent, Unassigned: page.Summary.Unassigned}}
	for _, value := range page.Items {
		response.Items = append(response.Items, workOrderResponseFromDomain(value))
	}
	if page.NextCursor != nil {
		response.NextCursor = encodeWorkOrderCursor(*page.NextCursor)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) listWorkOrderCollaborators(w http.ResponseWriter, r *http.Request) {
	values, err := s.app.ListWorkOrderCollaborators(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := workOrderCollaboratorListResponse{Items: make([]workOrderCollaboratorResponse, 0, len(values))}
	for _, value := range values {
		response.Items = append(response.Items, workOrderCollaboratorResponse{ID: value.ID, DisplayName: value.DisplayName, Role: string(value.Role)})
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) assignWorkOrderTechnician(w http.ResponseWriter, r *http.Request) {
	var request assignWorkOrderRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	technicianID, err := uuid.Parse(request.TechnicianID)
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.AssignWorkOrder(r.Context(), application.AssignWorkOrderRequest{Actor: actorFromContext(r.Context()), WorkOrderID: workOrderID, TechnicianID: technicianID, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderResponseFromDomain(value))
}

func (s *Server) listWorkOrderComments(w http.ResponseWriter, r *http.Request) {
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	values, err := s.app.ListWorkOrderComments(r.Context(), actorFromContext(r.Context()), workOrderID)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := make([]workOrderCommentResponse, 0, len(values))
	for _, value := range values {
		response = append(response, workOrderCommentResponseFromDomain(value))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) createWorkOrderComment(w http.ResponseWriter, r *http.Request) {
	var request createWorkOrderCommentRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.AddWorkOrderComment(r.Context(), application.AddWorkOrderCommentCommand{Actor: actorFromContext(r.Context()), WorkOrderID: workOrderID, Visibility: workorder.CommentVisibility(request.Visibility), Body: request.Body, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, workOrderCommentResponseFromDomain(value))
}

func (s *Server) confirmWorkOrder(w http.ResponseWriter, r *http.Request) {
	var request confirmWorkOrderRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.ConfirmWorkOrder(r.Context(), application.ConfirmWorkOrderCommand{Actor: actorFromContext(r.Context()), WorkOrderID: id, DraftHash: request.DraftHash, ConfirmationToken: request.ConfirmationToken, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, workOrderResponseFromDomain(value))
}

func (s *Server) transitionWorkOrder(w http.ResponseWriter, r *http.Request) {
	var request transitionWorkOrderRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.TransitionWorkOrder(r.Context(), application.TransitionCommand{Actor: actorFromContext(r.Context()), WorkOrderID: id, ToStatus: workorder.Status(request.ToStatus), Note: request.Note, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderResponseFromDomain(value))
}

func (s *Server) listWorkOrderEvents(w http.ResponseWriter, r *http.Request, id uuid.UUID, params ListWorkOrderEventsParams) {
	if params.Limit != nil && *params.Limit < 1 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	after := int64(0)
	if params.AfterSequence != nil {
		after = *params.AfterSequence
	}
	limit := int64(0)
	if params.Limit != nil {
		limit = int64(*params.Limit)
	}
	page, err := s.app.ListWorkOrderEvents(r.Context(), actorFromContext(r.Context()), id, application.WorkOrderEventQuery{AfterSequence: after, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := workOrderEventPageResponse{Events: make([]workOrderEventResponse, 0, len(page.Events)), NextSequence: page.NextSequence, HasMore: page.HasMore}
	for _, value := range page.Events {
		response.Events = append(response.Events, workOrderEventResponseFromDomain(value))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getWorkOrderRepairResult(w http.ResponseWriter, r *http.Request) {
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.GetWorkOrderRepairResult(r.Context(), actorFromContext(r.Context()), workOrderID)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderRepairResultResponseFromDomain(value))
}

func (s *Server) saveWorkOrderRepairResult(w http.ResponseWriter, r *http.Request) {
	var request saveWorkOrderRepairResultRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.SaveWorkOrderRepairResult(r.Context(), application.SaveRepairResultCommand{Actor: actorFromContext(r.Context()), WorkOrderID: workOrderID, ActualFault: request.ActualFault, Resolution: request.Resolution, Verification: request.Verification, PartsUsed: request.PartsUsed, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderRepairResultResponseFromDomain(value))
}

func (s *Server) workOrderRealtime(w http.ResponseWriter, r *http.Request, params ConnectWorkOrderRealtimeParams) {
	after := int64(0)
	if params.LastEventID != nil {
		parsed, err := strconv.ParseInt(strings.TrimSpace(*params.LastEventID), 10, 64)
		if err != nil || parsed < 0 {
			writeAppError(w, r, domain.ErrValidation)
			return
		}
		after = parsed
	}
	actor := actorFromContext(r.Context())
	if _, err := s.app.ListWorkOrderEvents(r.Context(), actor, uuid.UUID(params.WorkOrderId), application.WorkOrderEventQuery{AfterSequence: after, Limit: 1}); err != nil {
		writeAppError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	writeSSEEvent(w, "", "ready", map[string]any{"status": "connected", "afterSequence": after})
	flusher.Flush()

	deadline := time.NewTimer(workOrderRealtimeMaxDuration)
	defer deadline.Stop()
	poll := time.NewTicker(workOrderRealtimePollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(workOrderRealtimeHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			writeSSEEvent(w, "", "done", map[string]any{"status": "reconnect", "afterSequence": after})
			flusher.Flush()
			return
		case <-heartbeat.C:
			writeSSEComment(w, "heartbeat")
			flusher.Flush()
		case <-poll.C:
			page, err := s.app.ListWorkOrderEvents(r.Context(), actor, uuid.UUID(params.WorkOrderId), application.WorkOrderEventQuery{AfterSequence: after, Limit: application.MaxWorkOrderEventLimit})
			if err != nil {
				writeSSEEvent(w, "", "error", map[string]any{"code": appErrorCode(err)})
				flusher.Flush()
				return
			}
			for _, event := range page.Events {
				payload := workOrderEventResponseFromDomain(event)
				writeSSEEvent(w, strconv.FormatInt(event.Sequence, 10), "work_order.event", payload)
				flusher.Flush()
				after = event.Sequence
			}
		}
	}
}
