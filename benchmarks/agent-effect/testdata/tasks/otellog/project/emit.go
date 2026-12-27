package audit

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/log"
)

// Emit writes one audit event.
func Emit(ctx context.Context, l log.Logger, at time.Time, action, user string, ok bool, attempts int) {
	panic("not implemented")
}
