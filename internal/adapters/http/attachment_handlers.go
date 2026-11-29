package httpadapter

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/attachment"
)

func (s *Server) requireAttachments(w http.ResponseWriter, r *http.Request) (*application.AttachmentService, bool) {
	if s.attachments == nil {
		writeAppError(w, r, domain.ErrDependency)
		return nil, false
	}
	return s.attachments, true
}

func (s *Server) listDiagnosticSessionAttachments(w http.ResponseWriter, r *http.Request, sessionID SessionId, params ListDiagnosticSessionAttachmentsParams) {
	service, ok := s.requireAttachments(w, r)
	if !ok {
		return
	}
	limit := int64(0)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	scope := "attachments:session:" + uuid.UUID(sessionID).String()
	cursor, err := decodePageCursor(pointerString(params.Cursor), scope)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	var after *application.AttachmentCursor
	if cursor != nil {
		after = &application.AttachmentCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	page, err := service.ListSession(r.Context(), actorFromContext(r.Context()), uuid.UUID(sessionID), application.AttachmentListQuery{After: after, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := diagnosticAttachmentListResponse{Items: make([]diagnosticAttachmentResponse, 0, len(page.Items))}
	for _, item := range page.Items {
		response.Items = append(response.Items, diagnosticAttachmentResponseFromDomain(item))
	}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor(scope, page.NextCursor.CreatedAt, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) uploadDiagnosticSessionAttachment(w http.ResponseWriter, r *http.Request, sessionID SessionId, params UploadDiagnosticSessionAttachmentParams) {
	service, ok := s.requireAttachments(w, r)
	if !ok {
		return
	}
	if len(strings.TrimSpace(string(params.IdempotencyKey))) < 16 || len(strings.TrimSpace(string(params.IdempotencyKey))) > 128 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	content, fileName, mediaType, ok := s.readAttachmentMultipart(w, r)
	if !ok {
		return
	}
	id := uuid.UUID(sessionID)
	value, err := service.Upload(r.Context(), application.UploadAttachmentCommand{Actor: actorFromContext(r.Context()), SessionID: &id, FileName: fileName, MediaType: mediaType, Content: content, IdempotencyKey: string(params.IdempotencyKey)})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, diagnosticAttachmentResponseFromDomain(value.Attachment))
}

func (s *Server) getDiagnosticAttachment(w http.ResponseWriter, r *http.Request, attachmentID AttachmentId) {
	service, ok := s.requireAttachments(w, r)
	if !ok {
		return
	}
	value, err := service.Get(r.Context(), actorFromContext(r.Context()), uuid.UUID(attachmentID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, diagnosticAttachmentResponseFromDomain(value))
}

func (s *Server) downloadDiagnosticAttachment(w http.ResponseWriter, r *http.Request, attachmentID AttachmentId) {
	service, ok := s.requireAttachments(w, r)
	if !ok {
		return
	}
	value, err := service.Download(r.Context(), actorFromContext(r.Context()), uuid.UUID(attachmentID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, diagnosticAttachmentDownloadResponse{URL: value.URL, ExpiresAt: value.ExpiresAt})
}

func (s *Server) listWorkOrderAttachments(w http.ResponseWriter, r *http.Request, workOrderID WorkOrderId, params ListWorkOrderAttachmentsParams) {
	service, ok := s.requireAttachments(w, r)
	if !ok {
		return
	}
	limit := int64(0)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	scope := "attachments:work-order:" + uuid.UUID(workOrderID).String()
	cursor, err := decodePageCursor(pointerString(params.Cursor), scope)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	var after *application.AttachmentCursor
	if cursor != nil {
		after = &application.AttachmentCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	page, err := service.ListWorkOrder(r.Context(), actorFromContext(r.Context()), uuid.UUID(workOrderID), application.AttachmentListQuery{After: after, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := diagnosticAttachmentListResponse{Items: make([]diagnosticAttachmentResponse, 0, len(page.Items))}
	for _, item := range page.Items {
		response.Items = append(response.Items, diagnosticAttachmentResponseFromDomain(item))
	}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor(scope, page.NextCursor.CreatedAt, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) uploadWorkOrderAttachment(w http.ResponseWriter, r *http.Request, workOrderID WorkOrderId, params UploadWorkOrderAttachmentParams) {
	service, ok := s.requireAttachments(w, r)
	if !ok {
		return
	}
	if len(strings.TrimSpace(string(params.IdempotencyKey))) < 16 || len(strings.TrimSpace(string(params.IdempotencyKey))) > 128 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	content, fileName, mediaType, ok := s.readAttachmentMultipart(w, r)
	if !ok {
		return
	}
	id := uuid.UUID(workOrderID)
	value, err := service.Upload(r.Context(), application.UploadAttachmentCommand{Actor: actorFromContext(r.Context()), WorkOrderID: &id, FileName: fileName, MediaType: mediaType, Content: content, IdempotencyKey: string(params.IdempotencyKey)})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, diagnosticAttachmentResponseFromDomain(value.Attachment))
}

func (s *Server) readAttachmentMultipart(w http.ResponseWriter, r *http.Request) ([]byte, string, string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, s.attachmentMaxBytes+multipartRequestOverheadBytes)
	if err := r.ParseMultipartForm(s.attachmentMaxBytes); err != nil {
		if isRequestBodyTooLarge(err) {
			writePayloadTooLarge(w, r, "诊断附件超过配置大小限制")
		} else {
			writeAppError(w, r, domain.ErrValidation)
		}
		return nil, "", "", false
	}
	file, header, err := r.FormFile("file")
	if err != nil || header == nil {
		writeAppError(w, r, domain.ErrValidation)
		return nil, "", "", false
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, s.attachmentMaxBytes+1))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return nil, "", "", false
	}
	if int64(len(content)) > s.attachmentMaxBytes {
		writePayloadTooLarge(w, r, "诊断附件超过配置大小限制")
		return nil, "", "", false
	}
	mediaType := strings.TrimSpace(header.Header.Get("Content-Type"))
	if !attachment.IsSupportedMediaType(mediaType) {
		mediaType = inferAttachmentMediaType(header.Filename)
	}
	return content, filepath.Base(header.Filename), mediaType, true
}

func inferAttachmentMediaType(fileName string) string {
	switch strings.ToLower(filepath.Ext(fileName)) {
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".md", ".markdown":
		return "text/markdown"
	case ".log":
		return "text/x-log"
	case ".ini", ".cfg", ".conf":
		return "text/x-ini"
	default:
		return "text/plain"
	}
}
