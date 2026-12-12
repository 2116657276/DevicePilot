package httpadapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, params ListDevicesParams) {
	actor := actorFromContext(r.Context())
	cursor, err := decodePageCursor(pointerString(params.Cursor), "devices")
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	var after *application.DeviceCursor
	if cursor != nil {
		after = &application.DeviceCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	limit := int64(0)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	page, err := s.app.ListDevicesPage(r.Context(), actor, application.DeviceListQuery{After: after, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := deviceListResponse{Items: make([]deviceResponse, 0, len(page.Items))}
	for _, value := range page.Items {
		response.Items = append(response.Items, deviceResponseFromDomain(value))
	}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor("devices", page.NextCursor.CreatedAt, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request) {
	var request createDeviceRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	actor := actorFromContext(r.Context())
	value, err := s.app.CreateDevice(r.Context(), application.CreateDeviceCommand{Actor: actor, Brand: request.Brand, Model: request.Model, SerialNumber: request.SerialNumber, PurchaseDate: request.PurchaseDate, Notes: request.Notes})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, deviceResponseFromDomain(value))
}

func (s *Server) listDeviceDiagnosticCapabilities(w http.ResponseWriter, r *http.Request, deviceID uuid.UUID) {
	values, err := s.app.ListDeviceDiagnosticCapabilities(r.Context(), actorFromContext(r.Context()), deviceID)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := deviceDiagnosticCapabilityListResponse{Items: make([]deviceDiagnosticCapabilityResponse, 0, len(values))}
	for _, value := range values {
		response.Items = append(response.Items, deviceDiagnosticCapabilityResponse{
			CapabilityID:   value.CapabilityID,
			Intent:         value.Intent,
			IntentLabel:    value.IntentLabel,
			FirmwareFamily: value.FirmwareFamily,
			KnowledgeLayer: value.KnowledgeLayer,
			RiskLevel:      value.RiskLevel,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) createDiagnosticSession(w http.ResponseWriter, r *http.Request) {
	var request createDiagnosticSessionRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	deviceID, err := uuid.Parse(request.DeviceID)
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.CreateDiagnosticSession(r.Context(), application.CreateDiagnosticSessionCommand{Actor: actorFromContext(r.Context()), DeviceID: deviceID})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, diagnosticSessionResponseFromDomain(value))
}

func (s *Server) getDiagnosticSessionHistory(w http.ResponseWriter, r *http.Request, sessionID SessionId, params GetDiagnosticSessionHistoryParams) {
	after := int64(0)
	if params.AfterSequence != nil {
		after = *params.AfterSequence
	}
	history, err := s.app.GetDiagnosticSessionHistory(r.Context(), actorFromContext(r.Context()), uuid.UUID(sessionID), after, 100)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := diagnosticSessionHistoryResponse{Session: diagnosticSessionResponseFromDomain(history.Session), Messages: make([]diagnosticMessageResponse, 0, len(history.Messages)), NextCursor: history.NextCursor}
	if history.CurrentDraft != nil {
		response.CurrentDraft = workOrderDraftResponseFromDomain(*history.CurrentDraft)
	}
	for _, message := range history.Messages {
		response.Messages = append(response.Messages, diagnosticMessageResponseFromApplication(message, actorFromContext(r.Context()).Role))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) sendDiagnosticMessage(w http.ResponseWriter, r *http.Request) {
	var request diagnosticMessageRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	sessionID, err := uuid.Parse(chi.URLParam(r, "sessionId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	actor := actorFromContext(r.Context())
	if allowed, retryAfter := s.diagnosticLimiter.Allow(actor.ID.String()); !allowed {
		writeRateLimited(w, r, retryAfter, "诊断请求过于频繁，请稍后重试")
		return
	}
	if !s.diagnosticConcurrency.Acquire(actor.ID) {
		writeRateLimited(w, r, time.Second, "当前账号的诊断任务正在处理中，请稍后重试")
		return
	}
	defer s.diagnosticConcurrency.Release(actor.ID)
	attachmentIDs := make([]uuid.UUID, 0, len(request.AttachmentIDs))
	for _, rawID := range request.AttachmentIDs {
		attachmentID, parseErr := uuid.Parse(strings.TrimSpace(rawID))
		if parseErr != nil {
			writeAppError(w, r, domain.ErrValidation)
			return
		}
		attachmentIDs = append(attachmentIDs, attachmentID)
	}
	// Keep admission separate from MCP and hold the slot through persistence.
	select {
	case s.diagnosticSlots <- struct{}{}:
		defer func() { <-s.diagnosticSlots }()
	default:
		writeRateLimited(w, r, time.Second, "当前诊断任务已满，请稍后重试")
		return
	}
	value, err := s.app.SendDiagnosticMessage(r.Context(), application.SendDiagnosticMessageCommand{Actor: actor, SessionID: sessionID, Content: request.Content, AttachmentIDs: attachmentIDs, IdempotencyKey: r.Header.Get("Idempotency-Key"), SessionToken: bearerToken(r)})
	if err != nil {
		if errors.Is(err, domain.ErrIdempotencyInProgress) {
			w.Header().Set("Retry-After", "1")
		}
		writeAppError(w, r, err)
		return
	}
	s.metrics.recordDiagnosticOutcome(value)
	writeJSON(w, http.StatusOK, diagnosticResultResponseFromDomain(value, actor.Role))
}

func (s *Server) streamDiagnosis(w http.ResponseWriter, r *http.Request, params StreamDiagnosisParams) {
	after := int64(0)
	if params.LastEventID != nil {
		parsed, err := strconv.ParseInt(strings.TrimSpace(*params.LastEventID), 10, 64)
		if err != nil || parsed < 0 {
			writeAppError(w, r, domain.ErrValidation)
			return
		}
		after = parsed
	}
	history, err := s.app.GetDiagnosticSessionHistory(r.Context(), actorFromContext(r.Context()), uuid.UUID(params.SessionId), after, 100)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, "event: ready\ndata: %s\n\n", `{"status":"connected"}`)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
		for _, message := range history.Messages {
			payload, marshalErr := json.Marshal(diagnosticMessageResponseFromApplication(message, actorFromContext(r.Context()).Role))
			if marshalErr != nil {
				return
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: diagnosis.message\ndata: %s\n\n", message.Sequence, payload)
			flusher.Flush()
		}
	}
}
