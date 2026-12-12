package knowledge

import "github.com/2116657276/DevicePilot/internal/domain"

type EmbeddingFailure string

const (
	EmbeddingQueueTimeout EmbeddingFailure = "queue_timeout"
	EmbeddingQueueFull    EmbeddingFailure = "queue_full"
	EmbeddingUnavailable  EmbeddingFailure = "model_unavailable"
	EmbeddingDependency   EmbeddingFailure = "dependency_unavailable"
)

func (e EmbeddingFailure) Error() string { return string(e) }
func (e EmbeddingFailure) Unwrap() error { return domain.ErrDependency }

type RetrievalMode string

const (
	RetrievalHybrid       RetrievalMode = "hybrid"
	RetrievalTextOnly     RetrievalMode = "text_only"
	RetrievalTextFallback RetrievalMode = "text_fallback"
)

type Retrieval struct {
	Mode            RetrievalMode      `json:"mode"`
	FallbackReasons []EmbeddingFailure `json:"fallbackReasons,omitempty"`
}
