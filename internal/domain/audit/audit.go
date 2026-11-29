package audit

import (
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

type Entry struct {
	ID            uuid.UUID
	RequestID     string
	ActorID       uuid.UUID
	ActorRole     identity.Role
	ObjectType    string
	ObjectID      uuid.UUID
	Action        string
	ToolName      string
	ParameterHash string
	ResultSummary string
	ErrorClass    string
	FromStatus    string
	ToStatus      string
	DataVersion   string
	CorrelationID string
	CreatedAt     time.Time
}
