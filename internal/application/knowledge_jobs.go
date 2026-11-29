package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

const (
	KnowledgeRevisionParseTaskKind    = "knowledge_revision_parse"
	KnowledgeRevisionParseTaskVersion = "knowledge.parse.v1"
)

// ParseRevisionArgs is the versioned, database-serializable boundary between
// an application use case and River. The revision is the business identity;
// retry attempts must not create a second parsing meaning.
type ParseRevisionArgs struct {
	RevisionID  uuid.UUID `json:"revision_id"`
	TaskVersion string    `json:"task_version"`
}

func NewParseRevisionArgs(revisionID uuid.UUID) (ParseRevisionArgs, error) {
	args := ParseRevisionArgs{RevisionID: revisionID, TaskVersion: KnowledgeRevisionParseTaskVersion}
	if err := args.Validate(); err != nil {
		return ParseRevisionArgs{}, err
	}
	return args, nil
}

func (a ParseRevisionArgs) Kind() string { return KnowledgeRevisionParseTaskKind }

func (a ParseRevisionArgs) Validate() error {
	if a.RevisionID == uuid.Nil || strings.TrimSpace(a.TaskVersion) != KnowledgeRevisionParseTaskVersion {
		return domain.ErrValidation
	}
	return nil
}

func (a ParseRevisionArgs) IdempotencyKey() string {
	return fmt.Sprintf("knowledge-parse:%s:%s", a.RevisionID, a.TaskVersion)
}

// KnowledgeRevisionJobHandler is intentionally an application port. The
// River adapter only decides retry/cancel semantics; it cannot access a
// database, object store, parser provider, or model directly.
type KnowledgeRevisionJobHandler interface {
	HandleKnowledgeRevisionParse(context.Context, ParseRevisionArgs) error
}

type EnqueuedTask struct {
	ID    int64
	Kind  string
	State string
}

type KnowledgeTaskQueue interface {
	EnqueueKnowledgeRevisionParse(context.Context, ParseRevisionArgs) (EnqueuedTask, error)
}

type KnowledgeRevisionJobHandlerFunc func(context.Context, ParseRevisionArgs) error

func (f KnowledgeRevisionJobHandlerFunc) HandleKnowledgeRevisionParse(ctx context.Context, args ParseRevisionArgs) error {
	if f == nil {
		return domain.ErrDependency
	}
	return f(ctx, args)
}

// UnavailableKnowledgeRevisionHandler keeps the worker safe to start before
// the real Go orchestration and Python parser are configured. River retries
// this dependency error; it never fabricates an index result.
type UnavailableKnowledgeRevisionHandler struct{}

func (UnavailableKnowledgeRevisionHandler) HandleKnowledgeRevisionParse(context.Context, ParseRevisionArgs) error {
	return errors.Join(domain.ErrDependency, errors.New("knowledge parser orchestration is not configured"))
}

type KnowledgeRevisionProcessor struct {
	Service       *KnowledgeService
	Parser        DocumentParser
	Actor         identity.User
	ParserVersion string
}

func (p KnowledgeRevisionProcessor) HandleKnowledgeRevisionParse(ctx context.Context, args ParseRevisionArgs) error {
	if p.Service == nil || p.Parser == nil || p.Actor.ID == uuid.Nil || strings.TrimSpace(p.ParserVersion) == "" {
		return domain.ErrDependency
	}
	return p.Service.ProcessRevision(ctx, p.Actor, args, p.Parser, p.ParserVersion)
}

// DocumentParseRequest is the Go-side representation of the internal parser
// contract. The adapter serializes it with the Python-facing field names.
type DocumentParseRequest struct {
	RevisionID              uuid.UUID
	ObjectURL               string
	ContentSHA256           string
	ParserVersion           string
	Language                string
	FileMediaType           string
	ApplicableModels        []string
	LicenseRegistered       bool
	ModelMatched            bool
	AllowExternalProcessing bool
}

// DocumentParser is a narrow port for the future revision processor. It
// returns a candidate only; KnowledgeService remains responsible for quality
// gates, citation metadata, state transitions, idempotency, and persistence.
type DocumentParser interface {
	Parse(context.Context, DocumentParseRequest) (knowledge.ParsedDocument, error)
}

type DocumentParserFunc func(context.Context, DocumentParseRequest) (knowledge.ParsedDocument, error)

func (f DocumentParserFunc) Parse(ctx context.Context, request DocumentParseRequest) (knowledge.ParsedDocument, error) {
	if f == nil {
		return knowledge.ParsedDocument{}, domain.ErrDependency
	}
	return f(ctx, request)
}

var _ KnowledgeRevisionJobHandler = KnowledgeRevisionJobHandlerFunc(nil)
