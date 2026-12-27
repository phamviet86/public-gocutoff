package audit

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
)

type recorder struct {
	embedded.Logger
	got []log.Record
}

func (r *recorder) Emit(_ context.Context, rec log.Record)              { r.got = append(r.got, rec) }
func (r *recorder) Enabled(context.Context, log.EnabledParameters) bool { return true }

func TestHiddenEmit(t *testing.T) {
	r := &recorder{}
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	Emit(context.Background(), r, at, "login", "ann", true, 3)
	if len(r.got) != 1 {
		t.Fatalf("%d records", len(r.got))
	}
	rec := r.got[0]
	if !rec.Timestamp().Equal(at) || rec.Severity() != log.SeverityInfo || rec.SeverityText() != "INFO" {
		t.Fatalf("time or severity: %v %v %q", rec.Timestamp(), rec.Severity(), rec.SeverityText())
	}
	if rec.Body().Type() != attribute.STRING || rec.Body().AsString() != "login" {
		t.Fatalf("body %v", rec.Body())
	}
	var attrs string
	rec.WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs += fmt.Sprintf("%s:%s=%s;", kv.Key, kv.Value.Type(), kv.Value.Emit())
		return true
	})
	if want := "user:STRING=ann;ok:BOOL=true;attempts:INT64=3;"; attrs != want {
		t.Fatalf("attributes %s, want %s", attrs, want)
	}
}
