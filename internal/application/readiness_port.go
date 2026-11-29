package application

import "context"

// ReadinessStore is deliberately separate from business repositories: a
// readiness endpoint may inspect dependency state but must not mutate it.
type ReadinessStore interface {
	Readiness(ctx context.Context) map[string]string
}
