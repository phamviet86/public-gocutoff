// Package audit writes audit events as OpenTelemetry logs.
package audit

import (
	"context"

	"go.opentelemetry.io/otel/log"
)

const scope = "example.com/audit"

// NewLogger returns the logger used for audit events.
func NewLogger(p log.LoggerProvider) log.Logger {
	return p.Logger(scope, log.WithInstrumentationVersion("1.0.0"))
}

// Heartbeat emits an empty record so that the pipeline can be monitored.
func Heartbeat(ctx context.Context, l log.Logger) {
	var r log.Record
	r.SetSeverity(log.SeverityDebug)
	l.Emit(ctx, r)
}
