package audit

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
)

// Emit writes one audit event.
func Emit(ctx context.Context, l log.Logger, at time.Time, action, user string, ok bool, attempts int) {
	var r log.Record
	r.SetTimestamp(at)
	r.SetSeverity(log.SeverityInfo)
	r.SetSeverityText("INFO")
	r.SetBody(attribute.StringValue(action))
	r.AddAttributes(attribute.String("user", user), attribute.Bool("ok", ok), attribute.Int("attempts", attempts))
	l.Emit(ctx, r)
}
