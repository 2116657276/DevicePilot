package attachment

import (
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

// Status is deliberately small. An uploaded object is not usable as a
// diagnostic reference until the River validation task marks it ready.
type Status string

const (
	StatusUploaded   Status = "uploaded"
	StatusProcessing Status = "processing"
	StatusReady      Status = "ready"
	StatusRejected   Status = "rejected"
	StatusFailed     Status = "failed"
)

const (
	MaxFileNameLength = 255
	MaxSHA256Length   = 64
)

var supportedMediaTypes = map[string]struct{}{
	"text/plain":       {},
	"text/markdown":    {},
	"text/x-log":       {},
	"application/json": {},
	"application/yaml": {},
	"text/yaml":        {},
	"text/x-ini":       {},
	"text/x-config":    {},
}

// Attachment is metadata only. Object bytes never cross this domain boundary.
type Attachment struct {
	ID            uuid.UUID
	SessionID     *uuid.UUID
	WorkOrderID   *uuid.UUID
	OwnerID       uuid.UUID
	ObjectKey     string
	FileName      string
	MediaType     string
	SizeBytes     int64
	SHA256        string
	Status        Status
	TaskID        *int64
	FailureReason string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ProcessedAt   *time.Time
}

func (a Attachment) Validate() error {
	if a.ID == uuid.Nil || a.OwnerID == uuid.Nil || strings.TrimSpace(a.ObjectKey) == "" || strings.TrimSpace(a.FileName) == "" || len([]rune(a.FileName)) > MaxFileNameLength || a.SizeBytes <= 0 || !IsSupportedMediaType(a.MediaType) || len(strings.TrimSpace(a.SHA256)) != MaxSHA256Length || a.CreatedAt.IsZero() || a.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	if a.SessionID == nil && a.WorkOrderID == nil || a.SessionID != nil && *a.SessionID == uuid.Nil || a.WorkOrderID != nil && *a.WorkOrderID == uuid.Nil {
		return domain.ErrValidation
	}
	if a.SessionID != nil && a.WorkOrderID != nil {
		return domain.ErrValidation
	}
	switch a.Status {
	case StatusUploaded, StatusProcessing, StatusReady, StatusRejected, StatusFailed:
	default:
		return domain.ErrValidation
	}
	if !utf8.ValidString(a.FileName) {
		return domain.ErrValidation
	}
	return nil
}

func IsSupportedMediaType(value string) bool {
	value = normalizeMediaType(value)
	_, ok := supportedMediaTypes[value]
	return ok
}

func NormalizeMediaType(value string) string {
	return normalizeMediaType(value)
}

func normalizeMediaType(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if parsed, _, err := mime.ParseMediaType(value); err == nil {
		value = parsed
	}
	return value
}

// MediaTypeForUpload checks both the declaration and the filename hint. The
// hint is intentionally conservative: a known binary extension is rejected,
// while a text file may use any display name.
func MediaTypeForUpload(declared, fileName string) (string, error) {
	mediaType := normalizeMediaType(declared)
	if !IsSupportedMediaType(mediaType) {
		return "", domain.ErrValidation
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".zip" || ext == ".gz" || ext == ".7z" || ext == ".exe" || ext == ".bin" || ext == ".hex" || ext == ".gcode" {
		return "", fmt.Errorf("%w: unsupported attachment extension", domain.ErrValidation)
	}
	return mediaType, nil
}

func (a Attachment) CanReference() bool {
	return a.Status == StatusReady
}
